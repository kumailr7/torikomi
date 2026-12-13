package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"
	"torikomi/internal/llm"

	"golang.org/x/term"

	"torikomi/internal/gate"
	"torikomi/internal/model"
	"torikomi/internal/pipeline"
	"torikomi/internal/setup"
	"torikomi/internal/store"
	"torikomi/internal/tui"
	"torikomi/internal/ui"
	"torikomi/internal/viz"
)

const usage = `Torikomi: bring existing cloud infrastructure under Terraform, safely.

  torikomi                 guided flow: pick a cloud, connect, analyze, open the UI
  torikomi scan            non-interactive scan (flags below)
  torikomi ui              open the review UI for the current workspace
  torikomi status          print the checklist
  torikomi plan [--step N] dry-plan one step, or all pending steps
  torikomi run [--step N]  walk the steps: dry plan, confirm, import
  torikomi fix --step N    apply suggested config fixes for a blocked step, then re-plan
  torikomi rollback --step N  undo an import from its state backup
  torikomi diagram         write infrastructure.drawio
  torikomi rover [--step N]  view a dry plan in rover (needs docker)
  torikomi setup           install missing tools (--provider aws|gcp|azure, --yes)
  torikomi llm             choose the AI provider and save its API key (list|set|use|remove|test)
  torikomi doctor          check external tools

non-interactive: run --step N --target DIR --confirm "import K"   (the phrase the prompt asks for)
                 rollback --step N --confirm "rollback N"

scan flags: --provider aws|gcp|azure  --region R  --profile P  --project ID
            --resource-group RG  --resources a,b,c  --from-dir PATH
            --agent [--llm PROVIDER] [--model NAME]   AI summary from masked metadata only
            --managed-dir DIR   mark resources already in that workspace's state as skip
global:     --workspace DIR (default .torikomi)

Safety: scanning is read-only. A step is clean only when its dry plan shows zero
add, zero change and zero destroy. Imports need a typed confirmation, and a state
backup is taken first.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// tools installed by `setup` live here; engines inherit this PATH
	_ = os.Setenv("PATH", setup.BinDir()+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	if err := dispatch(ctx, cmd, args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	ws := fs.String("workspace", ".torikomi", "workspace directory")
	prov := fs.String("provider", "", "aws|gcp|azure")
	region := fs.String("region", "", "")
	profile := fs.String("profile", "", "")
	project := fs.String("project", "", "")
	rg := fs.String("resource-group", "", "")
	res := fs.String("resources", "", "")
	from := fs.String("from-dir", "", "")
	agent := fs.Bool("agent", false, "")
	llmProv := fs.String("llm", "", "")
	llmModel := fs.String("model", "", "")
	baseURL := fs.String("base-url", "", "")
	step := fs.Int("step", 0, "")
	target := fs.String("target", "", "")
	port := fs.Int("port", 0, "")
	noOpen := fs.Bool("no-open", false, "")
	managed := fs.String("managed-dir", "", "")
	yes := fs.Bool("yes", false, "")
	confirm := fs.String("confirm", "", "")
	unverified := fs.Bool("allow-unverified", false, "")
	fs.Usage = func() { fmt.Print(usage) }
	if cmd == "help" {
		fmt.Print(usage)
		return nil
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cmd == "setup" {
		return tui.Setup(ctx, *prov, *yes, *unverified)
	}
	if cmd == "llm" {
		return llmCmd(ctx, fs.Args(), *llmModel, *baseURL)
	}
	if cmd == "doctor" {
		pipeline.Doctor(os.Stdout)
		return nil
	}
	st, err := store.Open(*ws)
	if err != nil {
		return err
	}
	interactive := term.IsTerminal(int(os.Stdin.Fd()))

	switch cmd {
	case "", "wizard":
		if !interactive {
			fmt.Print(usage)
			return nil
		}
		if _, err := tui.Wizard(ctx, st); err != nil {
			return err
		}
		return serve(ctx, st, *port, *noOpen)
	case "scan":
		scope := map[string]string{"region": *region, "profile": *profile, "project": *project, "resource_group": *rg, "resources": *res}
		cl, err := pipeline.Scan(ctx, st, pipeline.Options{Provider: *prov, Scope: scope, FromDir: *from, UseAgent: *agent, LLM: llm.Selection{Provider: *llmProv, Model: *llmModel}, ManagedDir: *managed}, os.Stderr)
		if err != nil {
			return err
		}
		tui.PrintSummary(cl)
		fmt.Printf("\nChecklist saved. Next: torikomi ui\n")
		return nil
	case "ui":
		return serve(ctx, st, *port, *noOpen)
	case "status":
		cl, err := st.Load()
		if err != nil {
			return fmt.Errorf("no checklist: run `torikomi scan` first")
		}
		for _, s := range cl.Steps {
			fmt.Printf("%2d  %-9s %-7s %s\n", s.ID, s.Status, s.Risk, s.Title)
		}
		return nil
	case "plan":
		return planSteps(ctx, st, *step)
	case "run":
		if *step != 0 && *confirm != "" {
			return tui.Import(ctx, st, *step, *target, *confirm)
		}
		return tui.Walk(ctx, st, *step, *target)
	case "fix":
		if *step == 0 {
			return fmt.Errorf("fix needs --step N")
		}
		return tui.Fix(ctx, st, *step, *yes)
	case "rollback":
		if *step == 0 {
			return fmt.Errorf("rollback needs --step N")
		}
		return tui.Rollback(ctx, st, *step, *confirm)
	case "diagram":
		cl, err := st.Load()
		if err != nil {
			return err
		}
		out := "infrastructure.drawio"
		if err := os.WriteFile(out, viz.DrawIO(cl), 0o644); err != nil {
			return err
		}
		fmt.Println("wrote", out, "(open in draw.io desktop, diagrams.net, or the draw.io MCP server)")
		return nil
	case "rover":
		cl, err := st.Load()
		if err != nil {
			return err
		}
		pj := ""
		for _, s := range cl.Steps {
			if s.Gate != nil && s.Gate.PlanJSON != "" && (*step == 0 || s.ID == *step) {
				pj = s.Gate.PlanJSON
			}
		}
		c, err := viz.RoverCmd(pj, 9000)
		if err != nil {
			return err
		}
		fmt.Println("rover on http://127.0.0.1:9000 (Ctrl-C to stop)")
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c.Run()
	}
	fmt.Print(usage)
	return fmt.Errorf("unknown command %q", cmd)
}

func planSteps(ctx context.Context, st *store.Store, only int) error {
	cl, err := st.Load()
	if err != nil {
		return err
	}
	for i := range cl.Steps {
		s := &cl.Steps[i]
		if (only != 0 && s.ID != only) || (only == 0 && s.Status != model.StatusPending && s.Status != model.StatusRed) {
			continue
		}
		fmt.Printf("step %d: %s\n", s.ID, s.Title)
		g, err := gate.DryRun(ctx, cl, *s, st.Path("plans"), os.Stderr)
		if err != nil {
			s.Status = model.StatusRed
			fmt.Println("  failed:", err)
			continue
		}
		s.Gate = g
		s.Status = model.StatusRed
		if g.Green {
			s.Status = model.StatusGreen
			fmt.Println("  clean")
		} else {
			fmt.Printf("  blocked: %d add, %d change, %d destroy\n", g.Add, g.Change, g.Destroy)
			for _, p := range g.Problems {
				fmt.Println("   -", p)
			}
		}
		if err := st.Save(cl); err != nil {
			return err
		}
	}
	return nil
}

func serve(ctx context.Context, st *store.Store, port int, noOpen bool) error {
	srv := ui.New(st)
	ln, url, err := srv.Listen(port)
	if err != nil {
		return err
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); _ = hs.Shutdown(context.Background()) }()
	fmt.Println("review UI:", url, "(Ctrl-C to stop)")
	if !noOpen {
		open := "xdg-open"
		if runtime.GOOS == "darwin" {
			open = "open"
		}
		_ = exec.Command(open, url).Start()
	}
	if err := hs.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
