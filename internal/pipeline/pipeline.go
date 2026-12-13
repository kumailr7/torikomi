// Package pipeline wires connect, discover, analyze and persist into one call
// shared by the wizard and the flag-driven CLI.
package pipeline

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"torikomi/internal/analyze"
	"torikomi/internal/engine"
	"torikomi/internal/importer"
	"torikomi/internal/llm"
	"torikomi/internal/model"
	"torikomi/internal/provider"
	"torikomi/internal/store"
)

type Options struct {
	Provider   string
	Scope      map[string]string
	FromDir    string // analyze an existing engine output instead of scanning
	UseAgent   bool
	LLM        llm.Selection
	ManagedDir string // workspace whose state marks resources as already managed
}

// Scan runs discovery (unless FromDir is set), builds the checklist and
// saves it. Discovery is read-only against the cloud and writes only into
// the workspace.
func Scan(ctx context.Context, st *store.Store, o Options, log io.Writer) (*model.Checklist, error) {
	p, err := provider.Get(o.Provider)
	if err != nil {
		return nil, err
	}
	sess := model.Session{Provider: p.Name(), Engine: p.Engine(), Scope: o.Scope, CreatedAt: time.Now().UTC()}
	if o.FromDir != "" {
		abs, err := filepath.Abs(o.FromDir)
		if err != nil {
			return nil, err
		}
		sess.SourceDir = abs
		sess.Identity = "existing output (no cloud connection)"
	} else {
		id, err := p.Identity(ctx, o.Scope)
		if err != nil {
			return nil, fmt.Errorf("could not verify cloud identity: %w", err)
		}
		sess.Identity = id
		fmt.Fprintf(log, "connected as %s\n", id)
		sess.SourceDir = st.Path("discovery", time.Now().UTC().Format("20060102-150405"))
		if err := engine.Discover(ctx, p, o.Scope, sess.SourceDir, log); err != nil {
			return nil, err
		}
	}
	cl, err := analyze.Build(sess)
	if err != nil {
		return nil, err
	}
	if o.ManagedDir != "" {
		m, err := importer.Managed(ctx, o.ManagedDir)
		if err != nil {
			return nil, err
		}
		n := markManaged(cl, m)
		fmt.Fprintf(log, "%d resources are already managed in %s and are skipped\n", n, o.ManagedDir)
		cl.Steps = analyze.Steps(cl)
		cl.Summary = analyze.Summarize(cl)
		cl.Narrative, cl.WatchOuts = analyze.Narrative(cl)
	}
	if o.UseAgent {
		if err := analyze.Enrich(ctx, cl, o.LLM); err != nil {
			fmt.Fprintf(log, "agent skipped: %v (using the rule-based summary)\n", err)
		}
	}
	return cl, st.Save(cl)
}

func markManaged(cl *model.Checklist, managed map[string]string) int {
	n := 0
	for i := range cl.Resources {
		r := &cl.Resources[i]
		if owner, ok := managed[r.ID]; ok && r.ID != "" {
			r.ManagedAs = owner
			r.Disposition = model.Skip
			r.Reasons = append(r.Reasons, "Already managed in the target workspace as "+owner+".")
			n++
		}
	}
	return n
}

// Doctor reports which external tools are present.
func Doctor(w io.Writer) {
	for _, p := range provider.All() {
		miss := provider.Missing(p)
		if len(miss) == 0 {
			fmt.Fprintf(w, "ok       %-6s all tools present (%s)\n", p.Name(), p.Engine())
		} else {
			fmt.Fprintf(w, "missing  %-6s %v  (fix: torikomi setup --provider %s)\n", p.Name(), miss, p.Name())
		}
	}
	if cur := llm.Current(llm.Selection{}); cur == "" {
		fmt.Fprintln(w, "info     agent  no LLM configured: rule-based summary will be used (torikomi llm list)")
	} else {
		fmt.Fprintf(w, "ok       agent  %s\n", cur)
	}
}
