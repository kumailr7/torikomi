package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("TORIKOMI_HOME", t.TempDir())
	for _, p := range Providers {
		for _, e := range p.KeyEnv {
			t.Setenv(e, "")
		}
		if p.URLEnv != "" {
			t.Setenv(p.URLEnv, "")
		}
	}
	t.Setenv("TORIKOMI_LLM_PROVIDER", "")
	t.Setenv("TORIKOMI_MODEL", "")
}

func TestAutoDetectFromEnv(t *testing.T) {
	isolate(t)
	if _, err := Resolve(Selection{}); err == nil {
		t.Fatal("expected an error when nothing is configured")
	}
	t.Setenv("GROQ_API_KEY", "gsk_testtesttest")
	c, err := Resolve(Selection{})
	if err != nil || c.P.ID != "groq" || c.Model != "llama-3.3-70b-versatile" {
		t.Fatalf("got %+v %v", c, err)
	}
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-testtest")
	if c, _ = Resolve(Selection{}); c.P.ID != "anthropic" {
		t.Fatalf("anthropic should win auto-detect, got %s", c.P.ID)
	}
	if c, _ = Resolve(Selection{Provider: "groq", Model: "x/y"}); c.P.ID != "groq" || c.Model != "x/y" {
		t.Fatalf("override ignored: %+v", c)
	}
}

func TestSavedKeyPermsAndEnvWins(t *testing.T) {
	isolate(t)
	if err := Save("openai", "sk-saved-123456", "gpt-test", ""); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(configPath())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config must be 0600: %v %v", fi, err)
	}
	c, err := Resolve(Selection{})
	if err != nil || c.Key != "sk-saved-123456" || c.Model != "gpt-test" || c.P.ID != "openai" {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv("OPENAI_API_KEY", "sk-env-123456")
	if c, _ = Resolve(Selection{}); c.Key != "sk-env-123456" {
		t.Fatal("environment must win over the saved key")
	}
	raw, _ := json.Marshal(List())
	if strings.Contains(string(raw), "sk-saved") || strings.Contains(string(raw), "sk-env") {
		t.Fatal("status must never contain a key")
	}
	if err := Remove("openai"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := LoadConfig(); cfg.Keys["openai"] != "" {
		t.Fatal("key not removed")
	}
}

func TestValidation(t *testing.T) {
	isolate(t)
	for _, bad := range []string{"short", "has space in it 12345", "line\nbreak12345", strings.Repeat("a", 600)} {
		if ValidKey(bad) == nil {
			t.Errorf("key %q should be rejected", bad)
		}
	}
	for _, bad := range []string{"", "a b", "x;rm", "m$(x)"} {
		if ValidModel(bad) == nil {
			t.Errorf("model %q should be rejected", bad)
		}
	}
	for _, u := range []string{"http://example.com/v1", "ftp://x", "https://user:pw@h/", "notaurl"} {
		if ValidBaseURL(u) == nil {
			t.Errorf("base url %q should be rejected", u)
		}
	}
	for _, u := range []string{"https://api.example.com/v1", "http://127.0.0.1:11434/v1", "http://localhost:8000/v1"} {
		if err := ValidBaseURL(u); err != nil {
			t.Errorf("base url %q should be allowed: %v", u, err)
		}
	}
	if err := Save("anthropic", "", "", "https://evil.example"); err == nil {
		t.Error("a fixed-endpoint provider must refuse a base URL")
	}
	if err := Save("ollama", "somekey1234", "", ""); err == nil {
		t.Error("ollama takes no key")
	}
	if err := Save("custom", "", "m", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(Selection{}); err == nil {
		t.Error("custom without a base URL must fail")
	}
}

func TestWireFormats(t *testing.T) {
	isolate(t)
	var gotPath, gotAuth, gotXKey, gotAPIKey string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotXKey, gotAPIKey = r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("x-api-key"), r.Header.Get("api-key")
		b, _ := io.ReadAll(r.Body)
		gotBody = nil
		_ = json.Unmarshal(b, &gotBody)
		if strings.HasSuffix(r.URL.Path, "/messages") {
			io.WriteString(w, `{"content":[{"text":"hello-a"}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"hello-o"}}]}`)
	}))
	defer srv.Close()
	ctx := context.Background()

	a := &Client{P: Providers[0], Model: "m", Key: "k-anthropic", BaseURL: srv.URL}
	if out, err := a.Complete(ctx, "sys", "usr", 10); err != nil || out != "hello-a" || gotPath != "/v1/messages" || gotXKey != "k-anthropic" || gotBody["system"] != "sys" {
		t.Fatalf("anthropic: %q %v %s %v", out, err, gotPath, gotBody)
	}
	o := &Client{P: Providers[1], Model: "m", Key: "k-openai", BaseURL: srv.URL}
	if out, err := o.Complete(ctx, "sys", "usr", 10); err != nil || out != "hello-o" || gotPath != "/chat/completions" || gotAuth != "Bearer k-openai" || gotBody["max_completion_tokens"] == nil {
		t.Fatalf("openai: %q %v %s %v", out, err, gotPath, gotBody)
	}
	g, _ := Get("groq")
	g.BaseURL = srv.URL
	if _, err := (&Client{P: g, Model: "m", Key: "k", BaseURL: srv.URL}).Complete(ctx, "s", "u", 5); err != nil || gotBody["max_tokens"] == nil {
		t.Fatalf("compat max_tokens: %v %v", err, gotBody)
	}
	az, _ := Get("azure")
	if _, err := (&Client{P: az, Model: "my-dep", Key: "k-azure", BaseURL: srv.URL}).Complete(ctx, "s", "u", 5); err != nil ||
		!strings.HasPrefix(gotPath, "/openai/deployments/my-dep/chat/completions?api-version=") || gotAPIKey != "k-azure" || gotAuth != "" {
		t.Fatalf("azure: %v %s", err, gotPath)
	}
	ol, _ := Get("ollama")
	if _, err := (&Client{P: ol, Model: "llama3.1", BaseURL: srv.URL}).Complete(ctx, "s", "u", 5); err != nil || gotAuth != "" {
		t.Fatalf("ollama sends no auth: %v %q", err, gotAuth)
	}
}

func TestErrorsNeverEchoKeyAndRedirectsAreNotFollowed(t *testing.T) {
	isolate(t)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect was followed")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages" {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(401)
		io.WriteString(w, "bad key sk-secret-value-123")
	}))
	defer srv.Close()
	a := &Client{P: Providers[0], Model: "m", Key: "sk-secret-value-123", BaseURL: srv.URL}
	if _, err := a.Complete(context.Background(), "s", "u", 5); err == nil || strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("redirect should fail without leaking: %v", err)
	}
	o := &Client{P: Providers[1], Model: "m", Key: "sk-secret-value-123", BaseURL: srv.URL}
	_, err := o.Complete(context.Background(), "s", "u", 5)
	if err == nil || strings.Contains(err.Error(), "sk-secret-value-123") {
		t.Fatalf("error must redact the key: %v", err)
	}
}
