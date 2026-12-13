// Package ui serves the local review UI. It binds to loopback only. It can
// run dry plans and skip steps; it cannot apply an import. Applying always
// happens in the terminal behind a typed confirmation.
package ui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"torikomi/internal/gate"
	"torikomi/internal/llm"
	"torikomi/internal/model"
	"torikomi/internal/pipeline"
	"torikomi/internal/provider"
	"torikomi/internal/store"
	"torikomi/internal/viz"
)

//go:embed all:dist
var webFS embed.FS

type Server struct {
	St *store.Store

	mu      sync.Mutex
	running map[int]bool
	log     strings.Builder
	scan    scanState
}

func New(st *store.Store) *Server { return &Server{St: st, running: map[int]bool{}} }

func (s *Server) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log.Write(p)
	if s.log.Len() > 64<<10 {
		t := s.log.String()
		s.log.Reset()
		s.log.WriteString(t[len(t)-32<<10:])
	}
	return len(p), nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "dist")
	mux.Handle("GET /", http.FileServer(http.FS(sub)))
	mux.HandleFunc("GET /api/checklist", s.getChecklist)
	mux.HandleFunc("GET /api/jobs", s.getJobs)
	mux.HandleFunc("GET /api/providers", s.getProviders)
	mux.HandleFunc("POST /api/connect", s.connect)
	mux.HandleFunc("GET /api/llm", s.getLLM)
	mux.HandleFunc("POST /api/llm", s.saveLLM)
	mux.HandleFunc("POST /api/llm/remove", s.removeLLM)
	mux.HandleFunc("POST /api/llm/test", s.testLLM)
	mux.HandleFunc("POST /api/scan", s.startScan)
	mux.HandleFunc("GET /api/diagram.drawio", s.getDrawio)
	mux.HandleFunc("POST /api/steps/{id}/dryplan", s.dryPlan)
	mux.HandleFunc("POST /api/steps/{id}/skip", s.setSkipped(true))
	mux.HandleFunc("POST /api/steps/{id}/unskip", s.setSkipped(false))
	return s.guard(mux)
}

// guard blocks cross-site requests: mutating calls need a custom header and a
// same-host Origin, and the Host header must be loopback (DNS-rebinding defence).
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "[::1]" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-Torikomi") != "1" {
				http.Error(w, "missing header", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || (u.Host != r.Host && o != os.Getenv("TORIKOMI_DEV_ORIGIN")) {
					http.Error(w, "bad origin", http.StatusForbidden)
					return
				}
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) getChecklist(w http.ResponseWriter, _ *http.Request) {
	cl, err := s.St.Load()
	if err != nil {
		http.Error(w, "no checklist yet: run `torikomi scan` first", http.StatusNotFound)
		return
	}
	writeJSON(w, cl)
}

func (s *Server) getJobs(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []int{}
	for id := range s.running {
		ids = append(ids, id)
	}
	writeJSON(w, map[string]any{"running": ids, "log": s.log.String(), "scan": s.scan})
}

func (s *Server) getDrawio(w http.ResponseWriter, _ *http.Request) {
	cl, err := s.St.Load()
	if err != nil {
		http.Error(w, "no checklist", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.jgraph.mxfile")
	w.Header().Set("Content-Disposition", `attachment; filename="infrastructure.drawio"`)
	_, _ = w.Write(viz.DrawIO(cl))
}

func (s *Server) dryPlan(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	cl, err := s.St.Load()
	if err != nil {
		http.Error(w, "no checklist", http.StatusNotFound)
		return
	}
	var step *model.Step
	for i := range cl.Steps {
		if cl.Steps[i].ID == id {
			step = &cl.Steps[i]
		}
	}
	if step == nil {
		http.Error(w, "no such step", http.StatusNotFound)
		return
	}
	if step.Status == model.StatusImported {
		http.Error(w, "step already imported", http.StatusConflict)
		return
	}
	s.mu.Lock()
	if s.running[id] {
		s.mu.Unlock()
		http.Error(w, "already running", http.StatusConflict)
		return
	}
	s.running[id] = true
	s.mu.Unlock()
	snapshot := *step
	go func() {
		defer func() { s.mu.Lock(); delete(s.running, id); s.mu.Unlock() }()
		fmt.Fprintf(s, "== dry plan for step %d: %s\n", id, snapshot.Title)
		g, err := gate.DryRun(context.Background(), cl, snapshot, s.St.Path("plans"), s)
		_ = s.St.Update(func(c *model.Checklist) error {
			for i := range c.Steps {
				if c.Steps[i].ID != id {
					continue
				}
				if err != nil {
					c.Steps[i].Status = model.StatusRed
					c.Steps[i].Gate = &model.Gate{Problems: []string{"dry plan failed: " + err.Error()}}
				} else {
					c.Steps[i].Gate = g
					c.Steps[i].Status = model.StatusRed
					if g.Green {
						c.Steps[i].Status = model.StatusGreen
					}
				}
			}
			return nil
		})
	}()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) setSkipped(skip bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		err := s.St.Update(func(c *model.Checklist) error {
			for i := range c.Steps {
				if c.Steps[i].ID != id || c.Steps[i].Status == model.StatusImported {
					continue
				}
				if skip {
					c.Steps[i].Status = model.StatusSkipped
				} else {
					c.Steps[i].Status = model.StatusPending
					c.Steps[i].Gate = nil
				}
			}
			return nil
		})
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Listen starts the server on 127.0.0.1:port (0 = pick a free port).
func (s *Server) Listen(port int) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, "", err
	}
	return ln, "http://" + ln.Addr().String(), nil
}

// ---- connect and scan from the UI ----------------------------------------

type scanState struct {
	State string `json:"state"` // idle | running | done | error
	Error string `json:"error,omitempty"`
}

var scopeValue = regexp.MustCompile(`^[A-Za-z0-9_.,:/@ -]{0,200}$`)

type scanReq struct {
	Provider string            `json:"provider"`
	Scope    map[string]string `json:"scope"`
	UseAgent bool              `json:"useAgent"`
}

func (q *scanReq) validate() (provider.Provider, error) {
	p, err := provider.Get(q.Provider)
	if err != nil {
		return nil, err
	}
	clean := map[string]string{}
	allowed := map[string]bool{}
	for _, f := range p.Fields() {
		allowed[f.Key] = true
	}
	for k, v := range q.Scope {
		v = strings.TrimSpace(v)
		if !allowed[k] || !scopeValue.MatchString(v) || strings.HasPrefix(v, "-") {
			return nil, fmt.Errorf("invalid value for %q", k)
		}
		clean[k] = v
	}
	for _, f := range p.Fields() {
		if f.Required && clean[f.Key] == "" {
			return nil, fmt.Errorf("%s is required", f.Label)
		}
	}
	q.Scope = clean
	return p, nil
}

func (s *Server) getProviders(w http.ResponseWriter, _ *http.Request) {
	type field struct {
		Key, Label, Default, Placeholder string
		Required                         bool
	}
	type prov struct {
		Name, Label, Engine string
		Fields              []field
		Missing             []string
	}
	out := []prov{}
	for _, p := range provider.All() {
		pr := prov{Name: p.Name(), Label: p.Label(), Engine: p.Engine(), Missing: provider.Missing(p)}
		for _, f := range p.Fields() {
			pr.Fields = append(pr.Fields, field{f.Key, f.Label, f.Default, f.Placeholder, f.Required})
		}
		out = append(out, pr)
	}
	writeJSON(w, map[string]any{"providers": out, "agentAvailable": llm.Current(llm.Selection{}) != "", "agent": llm.Current(llm.Selection{})})
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	var q scanReq
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p, err := q.validate()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if miss := provider.Missing(p); len(miss) > 0 {
		http.Error(w, "missing tools on PATH: "+strings.Join(miss, ", "), http.StatusFailedDependency)
		return
	}
	id, err := p.Identity(r.Context(), q.Scope)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]string{"identity": id})
}

func (s *Server) startScan(w http.ResponseWriter, r *http.Request) {
	var q scanReq
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if _, err := q.validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if s.scan.State == "running" {
		s.mu.Unlock()
		http.Error(w, "a scan is already running", http.StatusConflict)
		return
	}
	s.scan = scanState{State: "running"}
	s.log.Reset()
	s.mu.Unlock()
	go func() {
		_, err := pipeline.Scan(context.Background(), s.St, pipeline.Options{Provider: q.Provider, Scope: q.Scope, UseAgent: q.UseAgent}, s)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.scan = scanState{State: "error", Error: err.Error()}
		} else {
			s.scan = scanState{State: "done"}
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

// ---- AI provider (optional) -------------------------------------------------
// Keys are write-only: they can be saved or removed here but are never sent
// back to the browser. Base URLs cannot be set from the UI, so a page can never
// point a saved key at another host.

func (s *Server) getLLM(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"providers": llm.List(), "current": llm.Current(llm.Selection{})})
}

func (s *Server) saveLLM(w http.ResponseWriter, r *http.Request) {
	var q struct{ Provider, Model, APIKey string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := llm.Save(q.Provider, strings.TrimSpace(q.APIKey), strings.TrimSpace(q.Model), ""); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.getLLM(w, r)
}

func (s *Server) removeLLM(w http.ResponseWriter, r *http.Request) {
	var q struct{ Provider string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := llm.Remove(q.Provider); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.getLLM(w, r)
}

func (s *Server) testLLM(w http.ResponseWriter, r *http.Request) {
	c, err := llm.Resolve(llm.Selection{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if _, err := c.Complete(ctx, "Reply with the single word: ok", "ping", 16); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]string{"ok": c.P.ID + " / " + c.Model})
}
