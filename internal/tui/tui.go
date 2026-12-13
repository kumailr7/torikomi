// Package tui holds the interactive terminal flows, built on the Charm
// libraries (huh, lipgloss) that gum itself is made from.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/huh/spinner"
	"github.com/charmbracelet/lipgloss"

	"tf-importium/internal/gate"
	"tf-importium/internal/importer"
	"tf-importium/internal/model"
	"tf-importium/internal/pipeline"
	"tf-importium/internal/provider"
	"tf-importium/internal/setup"
	"tf-importium/internal/store"
)

var (
	bold = lipgloss.NewStyle().Bold(true)
	dim  = lipgloss.NewStyle().Faint(true)
	good = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	bad  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	warn = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
)

func riskStyle(r model.Risk) string {
	switch r {
	case model.RiskHigh:
		return bad.Render("high")
	case model.RiskMedium:
		return warn.Render("medium")
	}
	return good.Render("low")
}

// Wizard asks for the cloud, collects scope, verifies the connection, then
// scans and analyzes.
func Wizard(ctx context.Context, st *store.Store) (*model.Checklist, error) {
	var name string
	opts := []huh.Option[string]{}
	for _, p := range provider.All() {
		opts = append(opts, huh.NewOption(p.Label(), p.Name()))
	}
	if err := huh.NewSelect[string]().Title("Which cloud are you importing from?").Options(opts...).Value(&name).Run(); err != nil {
		return nil, err
	}
	p, _ := provider.Get(name)
	if miss := provider.Missing(p); len(miss) > 0 {
		install := true
		_ = huh.NewConfirm().Title("Missing tools: " + strings.Join(miss, ", ")).Description("Install them now? You will see exactly what runs before each one.").Value(&install).Run()
		if !install {
			return nil, fmt.Errorf("install these first: %s (or run tf-importium setup)", strings.Join(miss, ", "))
		}
		if err := Setup(ctx, name, false, false); err != nil {
			return nil, err
		}
	}
	scope := map[string]string{}
	var fields []huh.Field
	vals := map[string]*string{}
	for _, f := range p.Fields() {
		v := f.Default
		vals[f.Key] = &v
		in := huh.NewInput().Title(f.Label).Placeholder(f.Placeholder).Value(&v)
		if f.Required {
			in = in.Validate(func(s string) error {
				if strings.TrimSpace(s) == "" {
					return errors.New("required")
				}
				return nil
			})
		}
		fields = append(fields, in)
	}
	if err := huh.NewForm(huh.NewGroup(fields...)).Run(); err != nil {
		return nil, err
	}
	for k, v := range vals {
		scope[k] = strings.TrimSpace(*v)
	}

	var id string
	var idErr error
	_ = spinner.New().Title("Checking your " + p.Label() + " connection (read-only)").Action(func() {
		id, idErr = p.Identity(ctx, scope)
	}).Run()
	if idErr != nil {
		return nil, fmt.Errorf("connection failed: %w", idErr)
	}
	fmt.Println(good.Render("Connected as ") + id)

	useAgent := false
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		_ = huh.NewConfirm().Title("Let the analyzer agent write the summary?").
			Description("It receives only resource types, rule-based risks and counts. No IDs, no attribute values, no state.").
			Value(&useAgent).Run()
	}

	var cl *model.Checklist
	var scanErr error
	log := &strings.Builder{}
	_ = spinner.New().Title("Discovering and analyzing (this can take a few minutes)").Action(func() {
		cl, scanErr = pipeline.Scan(ctx, st, pipeline.Options{Provider: name, Scope: scope, UseAgent: useAgent}, log)
	}).Run()
	if scanErr != nil {
		fmt.Fprintln(os.Stderr, dim.Render(log.String()))
		return nil, scanErr
	}
	PrintSummary(cl)
	return cl, nil
}

func PrintSummary(cl *model.Checklist) {
	s := cl.Summary
	fmt.Println(bold.Render(fmt.Sprintf("\n%d resources, complexity %s", s.Total, s.Complexity)))
	fmt.Printf("  %s low   %s medium   %s high   %d skipped as defaults\n",
		good.Render(fmt.Sprint(s.ByRisk[model.RiskLow])), warn.Render(fmt.Sprint(s.ByRisk[model.RiskMedium])),
		bad.Render(fmt.Sprint(s.ByRisk[model.RiskHigh])), s.Skippable)
	fmt.Println()
	fmt.Println(cl.Narrative)
	fmt.Println()
	for _, w := range cl.WatchOuts {
		fmt.Println(warn.Render("  ! ") + w)
	}
}

// Walk guides the user through the steps one at a time: dry plan, then a
// typed confirmation, then import. Nothing is applied without both.
func Walk(ctx context.Context, st *store.Store, only int, target string) error {
	cl, err := st.Load()
	if err != nil {
		return errors.New("no checklist: run `tf-importium scan` first")
	}
	if target == "" {
		if err := huh.NewInput().Title("Terraform directory to import into").
			Description("Your real workspace, with its backend and provider configured. Files are only added, never overwritten.").
			Value(&target).Run(); err != nil {
			return err
		}
	}
	for {
		var step *model.Step
		for i := range cl.Steps {
			s := &cl.Steps[i]
			if (only == 0 && (s.Status == model.StatusPending || s.Status == model.StatusGreen || s.Status == model.StatusRed)) || (only != 0 && s.ID == only) {
				step = s
				break
			}
		}
		if step == nil {
			fmt.Println(good.Render("Nothing left to do."))
			return nil
		}
		if step.Status == model.StatusImported {
			return fmt.Errorf("step %d is already imported", step.ID)
		}
		fmt.Println(bold.Render(fmt.Sprintf("\nStep %d: %s", step.ID, step.Title)) + "  risk " + riskStyle(step.Risk))
		if step.Note != "" {
			fmt.Println(dim.Render(step.Note))
		}
		for _, a := range importer.Targets(*step) {
			r := cl.Resource(a)
			fmt.Printf("  %-8s %s  %s\n", riskStyle(r.Risk), a, dim.Render(strings.Join(r.Reasons, " ")))
		}
		choice := "plan"
		menu := []huh.Option[string]{huh.NewOption("Dry plan this step in the scratch directory", "plan")}
		if step.Gate != nil && len(step.Gate.Suggest) > 0 {
			menu = append(menu, huh.NewOption(fmt.Sprintf("Apply %d suggested config fixes, then re-plan", len(step.Gate.Suggest)), "fix"))
		}
		if err := huh.NewSelect[string]().Title("What now?").Options(append(menu,
			huh.NewOption("Import into "+target+" (plan first, then confirm)", "import"),
			huh.NewOption("Skip this step", "skip"),
			huh.NewOption("Stop here", "stop"))...,
		).Value(&choice).Run(); err != nil {
			return err
		}
		switch choice {
		case "stop":
			return nil
		case "skip":
			step.Status = model.StatusSkipped
		case "fix":
			if err := applyFixes(cl, step, false); err != nil {
				fmt.Println(bad.Render(err.Error()))
				break
			}
			fallthrough
		case "plan":
			var g *model.Gate
			var perr error
			_ = spinner.New().Title("Planning").Action(func() {
				g, perr = gate.DryRun(ctx, cl, *step, st.Path("plans"), os.Stderr)
			}).Run()
			if perr != nil {
				fmt.Println(bad.Render("dry plan failed: " + perr.Error()))
				step.Status = model.StatusRed
			} else {
				step.Gate = g
				printGate(g)
				step.Status = model.StatusRed
				if g.Green {
					step.Status = model.StatusGreen
				}
			}
		case "import":
			if err := importStep(ctx, st, cl, step, target, ""); err != nil {
				fmt.Println(bad.Render(err.Error()))
			}
		}
		if err := st.Save(cl); err != nil {
			return err
		}
		if only != 0 {
			return nil
		}
	}
}

func printSuggestions(g *model.Gate) {
	for _, sg := range g.Suggest {
		if sg.Remove {
			fmt.Printf("  %s: remove %s\n", sg.Address, sg.Attr)
		} else {
			fmt.Printf("  %s: set %s = %q (live value)\n", sg.Address, sg.Attr, sg.Live)
		}
	}
}

// applyFixes edits the generated config in the scratch directory only, after
// showing exactly what changes. Sensitive attributes are never suggested.
func applyFixes(cl *model.Checklist, step *model.Step, yes bool) error {
	if step.Gate == nil || len(step.Gate.Suggest) == 0 {
		return errors.New("no suggested fixes for this step")
	}
	// never edit the same attribute twice: that is how fixes start to oscillate
	var fresh []model.Suggestion
	done := map[string]bool{}
	for _, k := range step.Fixed {
		done[k] = true
	}
	for _, sg := range step.Gate.Suggest {
		if !done[sg.Address+"/"+sg.Attr] {
			fresh = append(fresh, sg)
		}
	}
	if len(fresh) == 0 {
		return errors.New("every suggestion was already tried once; the remaining differences need a manual edit of the generated config")
	}
	step.Gate.Suggest = fresh
	fmt.Println(bold.Render("Suggested changes to the generated config (scratch directory only):"))
	printSuggestions(step.Gate)
	ok := yes
	if !yes {
		if err := huh.NewConfirm().Title("Apply these edits?").Description("Your real workspace is not touched. Maps and lists need a manual edit.").Value(&ok).Run(); err != nil || !ok {
			return errors.New("not applied")
		}
	}
	n, err := importer.ApplySuggestions(cl, step.Gate.Suggest)
	if err != nil {
		return err
	}
	for _, sg := range step.Gate.Suggest {
		step.Fixed = append(step.Fixed, sg.Address+"/"+sg.Attr)
	}
	fmt.Println(good.Render(fmt.Sprintf("Edited %d files.", n)))
	return nil
}

// Fix applies the suggestions of one step, then dry-plans it again.
func Fix(ctx context.Context, st *store.Store, id int, yes bool) error {
	cl, err := st.Load()
	if err != nil {
		return errors.New("no checklist: run `tf-importium scan` first")
	}
	for i := range cl.Steps {
		step := &cl.Steps[i]
		if step.ID != id {
			continue
		}
		if err := applyFixes(cl, step, yes); err != nil {
			return err
		}
		g, err := gate.DryRun(ctx, cl, *step, st.Path("plans"), os.Stderr)
		if err != nil {
			return err
		}
		step.Gate = g
		step.Status = model.StatusRed
		if g.Green {
			step.Status = model.StatusGreen
		}
		printGate(g)
		if !g.Green {
			printSuggestions(g)
		}
		return st.Save(cl)
	}
	return fmt.Errorf("no step %d", id)
}

// Rollback restores the state backup taken before an import and removes the
// files the import added. It needs a typed confirmation.
func Rollback(ctx context.Context, st *store.Store, id int, confirm string) error {
	cl, err := st.Load()
	if err != nil {
		return errors.New("no checklist: run `tf-importium scan` first")
	}
	for i := range cl.Steps {
		step := &cl.Steps[i]
		if step.ID != id {
			continue
		}
		if step.Status != model.StatusImported {
			return fmt.Errorf("step %d was not imported", id)
		}
		fmt.Printf("Roll back step %d in %s using backup %s\n", id, step.Target, step.Backup)
		var typed string
		want := fmt.Sprintf("rollback %d", id)
		if confirm != "" {
			typed = confirm
		} else if err := huh.NewInput().Title(fmt.Sprintf("Type %q to restore that state", want)).Value(&typed).Run(); err != nil {
			return err
		}
		if strings.TrimSpace(typed) != want {
			return errors.New("confirmation did not match; nothing changed")
		}
		if err := importer.Rollback(ctx, cl, *step, os.Stderr); err != nil {
			return err
		}
		step.Status = model.StatusPending
		step.Gate = nil
		fmt.Println(good.Render(fmt.Sprintf("Step %d rolled back.", id)))
		return st.Save(cl)
	}
	return fmt.Errorf("no step %d", id)
}

func printGate(g *model.Gate) {
	if g.Green {
		fmt.Println(good.Render("Clean: zero add, zero change, zero destroy."))
		return
	}
	fmt.Println(bad.Render(fmt.Sprintf("Blocked: %d add, %d change, %d destroy.", g.Add, g.Change, g.Destroy)))
	for _, p := range g.Problems {
		fmt.Println("  - " + p)
	}
}

func importStep(ctx context.Context, st *store.Store, cl *model.Checklist, step *model.Step, target, confirm string) error {
	if step.Status == model.StatusImported {
		return fmt.Errorf("step %d is already imported (into %s); roll it back first if you want to redo it", step.ID, step.Target)
	}
	if step.Status != model.StatusGreen {
		return errors.New("this step has no clean dry plan yet; run the dry plan first")
	}
	if managed, err := importer.Managed(ctx, target); err == nil {
		for _, a := range step.Resources {
			if r := cl.Resource(a); r != nil {
				if owner, ok := managed[r.ID]; ok {
					r.ManagedAs = owner
					return fmt.Errorf("%s is already managed in %s as %s; skip this step or remove the resource from it", a, target, owner)
				}
			}
		}
	}
	prep, err := importer.Prepare(cl, *step, target)
	if err != nil {
		return err
	}
	g, planBin, err := importer.PlanTarget(ctx, cl, *step, target, st.Path("plans"), os.Stderr)
	if err != nil {
		prep.Undo()
		return fmt.Errorf("plan in %s failed: %w", target, err)
	}
	printGate(g)
	for _, n := range g.Notes {
		fmt.Println(dim.Render("  note: " + n))
	}
	fmt.Printf("  %d to import\n", g.Import)
	if !g.Green {
		prep.Undo()
		fmt.Println(dim.Render("Removed the files it added. Nothing was changed."))
		step.Status = model.StatusRed
		step.Gate = g
		return errors.New("import blocked by the safety gate")
	}
	var typed string
	want := fmt.Sprintf("import %d", g.Import)
	if confirm != "" {
		typed = confirm // same phrase the user would type; for scripts and CI
	} else if err := huh.NewInput().Title(fmt.Sprintf("Type %q to write %d resources into the state of %s", want, g.Import, target)).Value(&typed).Run(); err != nil {
		prep.Undo()
		return err
	}
	if strings.TrimSpace(typed) != want {
		prep.Undo()
		return errors.New("confirmation did not match; nothing changed")
	}
	backup, err := importer.Backup(ctx, target, st.Path("backups"))
	if err != nil {
		prep.Undo()
		return err
	}
	fmt.Println(dim.Render("state backup: " + backup))
	if err := importer.Apply(ctx, target, planBin, os.Stderr); err != nil {
		return fmt.Errorf("apply failed (backup at %s): %w", backup, err)
	}
	step.Status = model.StatusImported
	step.Target, step.Backup = target, backup
	step.Gate = g
	fmt.Println(good.Render(fmt.Sprintf("Imported step %d.", step.ID)))
	return nil
}

// Setup installs missing tools after showing exactly what will run.
// Unverifiable downloads need allowUnverified.
func Setup(ctx context.Context, provName string, yes, allowUnverified bool) error {
	var ps []provider.Provider
	if provName == "" || provName == "all" {
		ps = provider.All()
	} else {
		p, err := provider.Get(provName)
		if err != nil {
			return err
		}
		ps = []provider.Provider{p}
	}
	missing := setup.Missing(ps)
	if len(missing) == 0 {
		fmt.Println(good.Render("Everything needed is already installed."))
		return nil
	}
	plan := setup.Plan(missing, setup.HasBrew(), runtime.GOOS)
	fmt.Println(bold.Render("Missing: ") + strings.Join(missing, ", "))
	for _, a := range plan {
		fmt.Printf("  %-12s %s\n", a.Tool, a.Describe)
	}
	fmt.Println()
	for _, a := range plan {
		if a.Method == setup.Manual {
			fmt.Println(warn.Render("manual   ") + a.Tool + ": " + a.Describe)
			continue
		}
		if a.Unverified && !allowUnverified {
			fmt.Println(warn.Render("skipped  ") + a.Tool + ": no published checksum. Install Homebrew, or re-run with --allow-unverified.")
			continue
		}
		if !yes {
			ok := false
			if err := huh.NewConfirm().Title("Install " + a.Tool + "?").Description(a.Describe).Value(&ok).Run(); err != nil {
				return err
			}
			if !ok {
				continue
			}
		}
		fmt.Println(bold.Render("Installing " + a.Tool))
		if err := setup.Run(ctx, a, os.Stdout); err != nil {
			fmt.Println(bad.Render("failed: " + err.Error()))
			continue
		}
		fmt.Println(good.Render("installed " + a.Tool))
	}
	if still := setup.Missing(ps); len(still) > 0 {
		return fmt.Errorf("still missing: %s", strings.Join(still, ", "))
	}
	self, _ := os.Executable()
	fmt.Println(good.Render("\nAll set. Start with: " + self))
	return nil
}

// Import runs one step's import without the menu. confirm must equal the
// phrase the prompt would ask for ("import N"), or be empty to be asked.
func Import(ctx context.Context, st *store.Store, id int, target, confirm string) error {
	cl, err := st.Load()
	if err != nil {
		return errors.New("no checklist: run `tf-importium scan` first")
	}
	for i := range cl.Steps {
		if cl.Steps[i].ID == id {
			err := importStep(ctx, st, cl, &cl.Steps[i], target, confirm)
			if serr := st.Save(cl); serr != nil && err == nil {
				err = serr
			}
			return err
		}
	}
	return fmt.Errorf("no step %d", id)
}
