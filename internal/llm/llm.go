// Package llm talks to the optional "analyzer agent" model. Two wire formats
// cover every provider: Anthropic's Messages API and the OpenAI-compatible
// chat completions API (OpenAI, Gemini, Mistral, Groq, xAI, DeepSeek,
// OpenRouter, Together, Fireworks, Cohere, Ollama, Azure OpenAI and any custom
// endpoint). Keys come from environment variables first, then from a 0600
// file in ~/.torikomi. A key is only ever sent to its provider's own host.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Style string

const (
	Anthropic Style = "anthropic"
	OpenAI    Style = "openai"
	Azure     Style = "azure"
)

type Provider struct {
	ID, Label string
	Style     Style
	BaseURL   string   // API root; empty when the user must supply one
	KeyEnv    []string // environment variables checked for the key, in order
	Model     string   // default model; empty means the user must choose
	NoKey     bool     // local servers need no key
	NeedsURL  bool     // endpoint is user-supplied (azure, custom)
	URLEnv    string   // env var holding the endpoint, when user-supplied or overridable
	Hint      string
}

// Providers is ordered; auto-detection takes the first one whose key is set.
var Providers = []Provider{
	{ID: "anthropic", Label: "Anthropic Claude", Style: Anthropic, BaseURL: "https://api.anthropic.com", KeyEnv: []string{"ANTHROPIC_API_KEY"}, Model: "claude-sonnet-5-5"},
	{ID: "openai", Label: "OpenAI", Style: OpenAI, BaseURL: "https://api.openai.com/v1", KeyEnv: []string{"OPENAI_API_KEY"}, Model: "gpt-4.1"},
	{ID: "gemini", Label: "Google Gemini", Style: OpenAI, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", KeyEnv: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, Model: "gemini-2.5-flash"},
	{ID: "azure", Label: "Azure OpenAI", Style: Azure, NeedsURL: true, URLEnv: "AZURE_OPENAI_ENDPOINT", KeyEnv: []string{"AZURE_OPENAI_API_KEY"}, Hint: "model = your deployment name; endpoint like https://NAME.openai.azure.com"},
	{ID: "mistral", Label: "Mistral", Style: OpenAI, BaseURL: "https://api.mistral.ai/v1", KeyEnv: []string{"MISTRAL_API_KEY"}, Model: "mistral-large-latest"},
	{ID: "groq", Label: "Groq", Style: OpenAI, BaseURL: "https://api.groq.com/openai/v1", KeyEnv: []string{"GROQ_API_KEY"}, Model: "llama-3.3-70b-versatile"},
	{ID: "xai", Label: "xAI Grok", Style: OpenAI, BaseURL: "https://api.x.ai/v1", KeyEnv: []string{"XAI_API_KEY"}, Model: "grok-4"},
	{ID: "deepseek", Label: "DeepSeek", Style: OpenAI, BaseURL: "https://api.deepseek.com/v1", KeyEnv: []string{"DEEPSEEK_API_KEY"}, Model: "deepseek-chat"},
	{ID: "openrouter", Label: "OpenRouter", Style: OpenAI, BaseURL: "https://openrouter.ai/api/v1", KeyEnv: []string{"OPENROUTER_API_KEY"}, Model: "anthropic/claude-sonnet-4.5"},
	{ID: "together", Label: "Together AI", Style: OpenAI, BaseURL: "https://api.together.xyz/v1", KeyEnv: []string{"TOGETHER_API_KEY"}, Model: "meta-llama/Llama-3.3-70B-Instruct-Turbo"},
	{ID: "fireworks", Label: "Fireworks AI", Style: OpenAI, BaseURL: "https://api.fireworks.ai/inference/v1", KeyEnv: []string{"FIREWORKS_API_KEY"}, Model: "accounts/fireworks/models/llama-v3p3-70b-instruct"},
	{ID: "cohere", Label: "Cohere", Style: OpenAI, BaseURL: "https://api.cohere.ai/compatibility/v1", KeyEnv: []string{"COHERE_API_KEY"}, Model: "command-r-plus"},
	{ID: "ollama", Label: "Ollama (local, no key)", Style: OpenAI, BaseURL: "http://127.0.0.1:11434/v1", NoKey: true, URLEnv: "OLLAMA_BASE_URL", Model: "llama3.1", Hint: "runs on your machine; nothing leaves it"},
	{ID: "custom", Label: "Custom OpenAI-compatible endpoint", Style: OpenAI, NeedsURL: true, URLEnv: "TORIKOMI_LLM_BASE_URL", KeyEnv: []string{"TORIKOMI_LLM_API_KEY"}, Hint: "vLLM, LM Studio, LiteLLM, a gateway; set the base URL and model"},
}

func Get(id string) (Provider, bool) {
	for _, p := range Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// ---- saved configuration ---------------------------------------------------

type Config struct {
	Provider string            `json:"provider,omitempty"`
	Models   map[string]string `json:"models,omitempty"`
	URLs     map[string]string `json:"urls,omitempty"`
	Keys     map[string]string `json:"keys,omitempty"`
}

func Home() string {
	if h := os.Getenv("TORIKOMI_HOME"); h != "" {
		return h
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".torikomi"
	}
	return filepath.Join(h, ".torikomi")
}

func configPath() string { return filepath.Join(Home(), "llm.json") }

func LoadConfig() (Config, error) {
	var c Config
	b, err := os.ReadFile(configPath())
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("%s is not valid JSON: %w", configPath(), err)
	}
	return c, nil
}

func (c Config) Save() error {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp, err := os.CreateTemp(Home(), ".llm-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), configPath())
}

// ---- resolution ------------------------------------------------------------

type Selection struct{ Provider, Model string } // overrides, usually empty

type Client struct {
	P       Provider
	Model   string
	Key     string
	BaseURL string
}

func envKey(p Provider) string {
	for _, e := range p.KeyEnv {
		if v := strings.TrimSpace(os.Getenv(e)); v != "" {
			return v
		}
	}
	return ""
}

func keyFor(p Provider, c Config) (key, source string) {
	if v := envKey(p); v != "" {
		return v, "env"
	}
	if v := strings.TrimSpace(c.Keys[p.ID]); v != "" {
		return v, "saved"
	}
	if p.NoKey {
		return "", "local"
	}
	return "", "none"
}

func baseFor(p Provider, c Config) string {
	if p.URLEnv != "" {
		if v := strings.TrimSpace(os.Getenv(p.URLEnv)); v != "" {
			return v
		}
		if v := strings.TrimSpace(c.URLs[p.ID]); v != "" {
			return v
		}
	}
	return p.BaseURL
}

// ValidBaseURL requires https, or plain http only to this machine. This stops
// a key being sent in clear text across the network.
func ValidBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("base URL is not valid")
	}
	h := u.Hostname()
	loop := h == "localhost" || h == "127.0.0.1" || h == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loop) {
		return errors.New("base URL must be https (http is allowed only for localhost)")
	}
	return nil
}

func active(sel Selection, c Config) (Provider, error) {
	id := sel.Provider
	if id == "" {
		id = os.Getenv("TORIKOMI_LLM_PROVIDER")
	}
	if id == "" {
		id = c.Provider
	}
	if id != "" {
		p, ok := Get(id)
		if !ok {
			return Provider{}, fmt.Errorf("unknown LLM provider %q (see: torikomi llm list)", id)
		}
		return p, nil
	}
	for _, p := range Providers {
		if k, _ := keyFor(p, c); k != "" && !p.NoKey {
			return p, nil
		}
	}
	return Provider{}, errors.New("no LLM provider configured: set a provider key such as ANTHROPIC_API_KEY or OPENAI_API_KEY, or run `torikomi llm set <provider>`")
}

func Resolve(sel Selection) (*Client, error) {
	c, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	p, err := active(sel, c)
	if err != nil {
		return nil, err
	}
	key, _ := keyFor(p, c)
	if key == "" && !p.NoKey && !(p.ID == "custom") {
		return nil, fmt.Errorf("%s has no API key: set %s or run `torikomi llm set %s`", p.Label, strings.Join(p.KeyEnv, " or "), p.ID)
	}
	mdl := sel.Model
	if mdl == "" {
		mdl = os.Getenv("TORIKOMI_MODEL")
	}
	if mdl == "" {
		mdl = c.Models[p.ID]
	}
	if mdl == "" {
		mdl = p.Model
	}
	if mdl == "" {
		return nil, fmt.Errorf("%s needs a model: pass --model or run `torikomi llm set %s --model NAME`", p.Label, p.ID)
	}
	base := strings.TrimRight(baseFor(p, c), "/")
	if base == "" {
		return nil, fmt.Errorf("%s needs a base URL: set %s or run `torikomi llm set %s --base-url URL`", p.Label, p.URLEnv, p.ID)
	}
	if err := ValidBaseURL(base); err != nil {
		return nil, err
	}
	return &Client{P: p, Model: mdl, Key: key, BaseURL: base}, nil
}

// ---- status (never contains a key) ------------------------------------------

type Status struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Model    string `json:"model"`
	Source   string `json:"source"` // env | saved | local | none
	NeedsKey bool   `json:"needsKey"`
	NeedsURL bool   `json:"needsUrl"`
	KeyEnv   string `json:"keyEnv"`
	Hint     string `json:"hint,omitempty"`
	Active   bool   `json:"active"`
}

func List() []Status {
	c, _ := LoadConfig()
	cur, _ := active(Selection{}, c)
	out := make([]Status, 0, len(Providers))
	for _, p := range Providers {
		_, src := keyFor(p, c)
		m := c.Models[p.ID]
		if m == "" {
			m = p.Model
		}
		out = append(out, Status{ID: p.ID, Label: p.Label, Model: m, Source: src, NeedsKey: !p.NoKey,
			NeedsURL: p.NeedsURL, KeyEnv: strings.Join(p.KeyEnv, " / "), Hint: p.Hint, Active: p.ID == cur.ID})
	}
	return out
}

// Current describes the provider a scan would use, or "" when none.
func Current(sel Selection) string {
	cl, err := Resolve(sel)
	if err != nil {
		return ""
	}
	return cl.P.ID + " / " + cl.Model
}

// ---- calls -------------------------------------------------------------------

var httpClient = &http.Client{
	Timeout: 90 * time.Second,
	// Never follow redirects: custom auth headers would travel with them.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *Client) Complete(ctx context.Context, system, user string, maxTokens int) (string, error) {
	var (
		u       string
		body    map[string]any
		headers = map[string]string{"content-type": "application/json"}
	)
	msgs := []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}}
	switch c.P.Style {
	case Anthropic:
		u = c.BaseURL + "/v1/messages"
		body = map[string]any{"model": c.Model, "max_tokens": maxTokens, "system": system,
			"messages": []map[string]string{{"role": "user", "content": user}}}
		headers["x-api-key"] = c.Key
		headers["anthropic-version"] = "2023-06-01"
	case Azure:
		u = c.BaseURL + "/openai/deployments/" + url.PathEscape(c.Model) + "/chat/completions?api-version=2024-10-21"
		body = map[string]any{"messages": msgs, "max_completion_tokens": maxTokens}
		headers["api-key"] = c.Key
	default:
		u = c.BaseURL + "/chat/completions"
		field := "max_tokens"
		if c.P.ID == "openai" {
			field = "max_completion_tokens"
		}
		body = map[string]any{"model": c.Model, "messages": msgs, field: maxTokens}
		if c.Key != "" {
			headers["authorization"] = "Bearer " + c.Key
		}
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", u, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", scrub(err.Error(), c.Key)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != 200 {
		return "", scrub(fmt.Sprintf("%s api %d: %s", c.P.ID, resp.StatusCode, truncate(string(raw), 300)), c.Key)
	}
	if c.P.Style == Anthropic {
		var env struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &env) != nil || len(env.Content) == 0 {
			return "", errors.New("unexpected api response")
		}
		return env.Content[0].Text, nil
	}
	var env struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Choices) == 0 {
		return "", errors.New("unexpected api response")
	}
	return env.Choices[0].Message.Content, nil
}

func scrub(s, key string) error {
	if key != "" {
		s = strings.ReplaceAll(s, key, "[redacted]")
	}
	return errors.New(s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ---- editing the saved config (CLI and UI) --------------------------------------

// ValidKey rejects values that cannot be an API key, so a pasted command or
// multi-line text never ends up in a header.
func ValidKey(k string) error {
	if len(k) < 8 || len(k) > 512 {
		return errors.New("that does not look like an API key")
	}
	for _, r := range k {
		if r <= ' ' || r == 0x7f {
			return errors.New("an API key has no spaces or line breaks")
		}
	}
	return nil
}

func ValidModel(m string) error {
	if len(m) == 0 || len(m) > 120 {
		return errors.New("model name is empty or too long")
	}
	for _, r := range m {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:/@-", r)) {
			return errors.New("model name has unexpected characters")
		}
	}
	return nil
}

// Save stores any of key, model and base URL for a provider and makes it the
// active one. Empty values are left unchanged.
func Save(id, key, model, baseURL string) error {
	p, ok := Get(id)
	if !ok {
		return fmt.Errorf("unknown LLM provider %q", id)
	}
	c, err := LoadConfig()
	if err != nil {
		return err
	}
	if key != "" {
		if p.NoKey {
			return fmt.Errorf("%s does not use an API key", p.Label)
		}
		if err := ValidKey(key); err != nil {
			return err
		}
		if c.Keys == nil {
			c.Keys = map[string]string{}
		}
		c.Keys[id] = key
	}
	if model != "" {
		if err := ValidModel(model); err != nil {
			return err
		}
		if c.Models == nil {
			c.Models = map[string]string{}
		}
		c.Models[id] = model
	}
	if baseURL != "" {
		if p.URLEnv == "" {
			return fmt.Errorf("%s has a fixed endpoint", p.Label)
		}
		if err := ValidBaseURL(baseURL); err != nil {
			return err
		}
		if c.URLs == nil {
			c.URLs = map[string]string{}
		}
		c.URLs[id] = strings.TrimRight(baseURL, "/")
	}
	c.Provider = id
	return c.Save()
}

// Remove deletes the saved key for a provider.
func Remove(id string) error {
	if _, ok := Get(id); !ok {
		return fmt.Errorf("unknown LLM provider %q", id)
	}
	c, err := LoadConfig()
	if err != nil {
		return err
	}
	delete(c.Keys, id)
	if c.Provider == id {
		c.Provider = ""
	}
	return c.Save()
}

// IDs lists provider ids, for help text.
func IDs() string {
	ids := make([]string, 0, len(Providers))
	for _, p := range Providers {
		ids = append(ids, p.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, ", ")
}
