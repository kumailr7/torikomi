// Package gate is the safety core: a step is green only when a real
// `terraform plan` shows nothing to add, change or destroy. The verdict comes
// from parsing the plan JSON, never from a model.
package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"tf-importium/internal/analyze"
	"tf-importium/internal/model"
)

type Mode int

const (
	// Discovery checks the engine's generated config against its generated state.
	Discovery Mode = iota
	// Import checks a target workspace where import blocks have been written:
	// every step resource must show as an import with no other change.
	Import
)

type planDoc struct {
	ResourceChanges []struct {
		Address string `json:"address"`
		Change  struct {
			Actions   []string       `json:"actions"`
			Before    map[string]any `json:"before"`
			After     map[string]any `json:"after"`
			Importing *struct{}      `json:"importing"`
		} `json:"change"`
	} `json:"resource_changes"`
}

// ParsePlan turns `terraform show -json` output into a Gate verdict for the
// given step addresses. Attribute values are never copied into the result,
// only attribute names, because they may be secrets.
func ParsePlan(js []byte, want []string, mode Mode) (*model.Gate, error) {
	var doc planDoc
	if err := json.Unmarshal(js, &doc); err != nil {
		return nil, fmt.Errorf("plan json: %w", err)
	}
	g := &model.Gate{RanAt: time.Now().UTC()}
	importing := map[string]bool{}
	for _, rc := range doc.ResourceChanges {
		acts := strings.Join(rc.Change.Actions, ",")
		if rc.Change.Importing != nil {
			g.Import++
			importing[rc.Address] = true
		}
		switch acts {
		case "no-op", "read", "":
		case "create":
			g.Add++
			g.Problems = append(g.Problems, rc.Address+": would be created (not in state)")
		case "update":
			if keys := changedKeys(rc.Change.Before, rc.Change.After); len(keys) > 0 && allClientSide(keys) {
				g.Notes = append(g.Notes, fmt.Sprintf("%s: only client-side defaults differ (%s); nothing changes in the cloud", rc.Address, strings.Join(keys, ", ")))
				continue
			}
			g.Change++
			g.Problems = append(g.Problems, fmt.Sprintf("%s: config differs from live (%s)", rc.Address, diffKeys(rc.Change.Before, rc.Change.After)))
			g.Suggest = append(g.Suggest, suggestions(rc.Address, rc.Change.Before, rc.Change.After)...)
		case "delete":
			g.Destroy++
			g.Problems = append(g.Problems, rc.Address+": would be DESTROYED")
		case "delete,create", "create,delete":
			g.Add++
			g.Destroy++
			g.Problems = append(g.Problems, fmt.Sprintf("%s: would be REPLACED (%s)", rc.Address, diffKeys(rc.Change.Before, rc.Change.After)))
		default:
			g.Change++
			g.Problems = append(g.Problems, rc.Address+": unexpected action "+acts)
		}
	}
	if mode == Import {
		for _, a := range want {
			if !importing[strip(a)] {
				g.Problems = append(g.Problems, strip(a)+": not planned as an import")
			}
		}
	}
	g.Green = g.Add == 0 && g.Change == 0 && g.Destroy == 0 && !hasMissingImport(g.Problems)
	sort.Strings(g.Problems)
	return g, nil
}

func hasMissingImport(p []string) bool {
	for _, s := range p {
		if strings.HasSuffix(s, "not planned as an import") {
			return true
		}
	}
	return false
}

func strip(addr string) string {
	if i := strings.Index(addr, "@"); i >= 0 {
		return addr[:i]
	}
	return addr
}

// clientSide lists provider arguments that exist only in Terraform and are
// never sent to the cloud API as a change to the resource. terraformer cannot
// know them, so every import shows them as an in-place update. A plan whose
// ONLY differences are these is treated as clean, and reported in Notes.
var clientSide = map[string]bool{
	"revoke_rules_on_delete": true, "timeouts": true, "force_destroy": true, "skip_final_snapshot": true,
	"final_snapshot_identifier": true, "apply_immediately": true, "delete_automated_backups": true,
	"force_detach_policies": true, "force_delete": true, "wait_for_deployment": true, "ignore_changes": true,
}

func changedKeys(before, after map[string]any) []string {
	var keys []string
	seen := map[string]bool{}
	for k, v := range after {
		seen[k] = true
		if fmt.Sprint(v) != fmt.Sprint(before[k]) {
			keys = append(keys, k)
		}
	}
	for k := range before {
		if !seen[k] && before[k] != nil {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func allClientSide(keys []string) bool {
	for _, k := range keys {
		if !clientSide[k] {
			return false
		}
	}
	return true
}

func diffKeys(before, after map[string]any) string {
	var keys []string
	seen := map[string]bool{}
	for k, v := range after {
		if fmt.Sprint(v) != fmt.Sprint(before[k]) {
			keys = append(keys, k)
		}
		seen[k] = true
	}
	for k := range before {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) > 8 {
		keys = append(keys[:8], "…")
	}
	return strings.Join(keys, ", ")
}

// DryRun plans one step inside the engine's scratch directories. It reads
// cloud state (refresh) but never applies anything.
func DryRun(ctx context.Context, cl *model.Checklist, step model.Step, plansDir string, log io.Writer) (*model.Gate, error) {
	byDir := map[string][]string{}
	for _, a := range step.Resources {
		r := cl.Resource(a)
		if r == nil {
			return nil, fmt.Errorf("unknown resource %s", a)
		}
		byDir[r.Dir] = append(byDir[r.Dir], strip(a))
	}
	total := &model.Gate{RanAt: time.Now().UTC(), Green: true}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for i, dir := range dirs {
		js, err := PlanDir(ctx, dir, byDir[dir], filepath.Join(plansDir, fmt.Sprintf("step-%d-%d", step.ID, i)), log)
		var te *TFError
		if errors.As(err, &te) {
			total.Green = false
			total.Problems = append(total.Problems, te.Msg)
			total.Suggest = append(total.Suggest, te.Fixes...)
			continue
		}
		if err != nil {
			return nil, err
		}
		g, err := ParsePlan(js, byDir[dir], Discovery)
		if err != nil {
			return nil, err
		}
		merge(total, g)
		if total.PlanJSON == "" {
			total.PlanJSON = filepath.Join(plansDir, fmt.Sprintf("step-%d-%d.json", step.ID, i))
		}
	}
	return total, nil
}

func merge(t, g *model.Gate) {
	t.Import += g.Import
	t.Add += g.Add
	t.Change += g.Change
	t.Destroy += g.Destroy
	t.Problems = append(t.Problems, g.Problems...)
	t.Suggest = append(t.Suggest, g.Suggest...)
	t.Notes = append(t.Notes, g.Notes...)
	t.Green = t.Green && g.Green
}

// PlanDir runs init + targeted plan + show -json in dir and returns the plan
// JSON, also writing it to base+".json" (mode 0600) for the visualiser.
func PlanDir(ctx context.Context, dir string, targets []string, base string, log io.Writer) ([]byte, error) {
	if _, err := os.Stat(filepath.Join(dir, ".terraform")); err != nil {
		if err := tf(ctx, dir, log, "init", "-input=false", "-no-color"); err != nil {
			return nil, err
		}
	}
	args := []string{"plan", "-input=false", "-lock=false", "-no-color", "-out=" + base + ".bin"}
	for _, t := range targets {
		args = append(args, "-target="+t)
	}
	if err := tf(ctx, dir, log, args...); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "terraform", "show", "-json", base+".bin")
	cmd.Dir = dir
	js, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("terraform show: %w", err)
	}
	if err := os.WriteFile(base+".json", js, 0o600); err != nil {
		return nil, err
	}
	return js, nil
}

func tf(ctx context.Context, dir string, log io.Writer, args ...string) error {
	fmt.Fprintf(log, "$ (cd %s) terraform %s\n", filepath.Base(dir), strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, "terraform", args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.MultiWriter(log, &buf), io.MultiWriter(log, &buf)
	if err := cmd.Run(); err != nil {
		return &TFError{Msg: fmt.Sprintf("terraform %s failed: %s", args[0], diagnostics(buf.String())), Fixes: validationFixes(buf.String())}
	}
	return nil
}

// diagnostics keeps the readable part of terraform's error output.
func diagnostics(out string) string {
	var keep []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(strings.Trim(l, "│╷╵ "))
		if l == "" || strings.HasPrefix(l, "$") {
			continue
		}
		keep = append(keep, l)
	}
	i := 0
	for j, l := range keep {
		if strings.HasPrefix(l, "Error:") {
			i = j
			break
		}
	}
	msg := strings.Join(keep[i:], " ")
	if len(msg) > 500 {
		msg = msg[:500] + "…"
	}
	if msg == "" {
		msg = "no output"
	}
	return msg
}

var skipAttr = map[string]bool{"id": true, "arn": true, "tags_all": true, "owner_id": true}

// suggestions lists scalar top-level attributes where making the config
// equal to the live value would remove the diff. Sensitive-looking
// attributes are skipped so no secret is ever stored or shown.
func suggestions(addr string, before, after map[string]any) []model.Suggestion {
	var out []model.Suggestion
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if skipAttr[k] || strings.HasSuffix(k, "_all") {
			continue
		}
		b, a := before[k], after[k]
		if fmt.Sprint(b) == fmt.Sprint(a) {
			continue
		}
		if _, masked := analyze.Redact(map[string]string{k: "x"}); masked > 0 {
			continue
		}
		sg := model.Suggestion{Address: addr, Attr: k}
		switch v := b.(type) {
		case nil:
			if _, isScalar := a.(map[string]any); isScalar {
				continue
			}
			if _, isList := a.([]any); isList {
				continue
			}
			sg.Remove = true
		case string:
			sg.Kind, sg.Live = "string", v
		case float64:
			sg.Kind, sg.Live = "number", fmt.Sprint(v)
		case bool:
			sg.Kind, sg.Live = "bool", fmt.Sprint(v)
		default:
			continue // maps and lists need a human
		}
		if sg.Kind == "string" {
			if _, masked := analyze.Redact(map[string]string{k: sg.Live}); masked > 0 {
				continue
			}
		}
		out = append(out, sg)
	}
	return out
}

// TFError is a terraform failure (usually a provider validation error in the
// generated config) with any fixes that can be derived from it.
type TFError struct {
	Msg   string
	Fixes []model.Suggestion
}

func (e *TFError) Error() string { return e.Msg }

var validationRe = regexp.MustCompile(`with ([\w.\-]+),\s*\n\s*on \S+ line \d+, in resource[^\n]*\n\s*\d+:( +)([A-Za-z0-9_]+)\s+=`)

// validationFixes finds top-level attributes the provider rejected, such as
// zero values terraformer wrote out. Removing the attribute lets the provider
// default apply; the next dry plan then shows whether live differs.
func validationFixes(out string) []model.Suggestion {
	var fixes []model.Suggestion
	seen := map[string]bool{}
	for _, m := range validationRe.FindAllStringSubmatch(out, -1) {
		if len(m[2]) != 3 { // terraform prints "N: " then the line; a two-space indent means top-level, deeper means nested
			continue
		}
		key := m[1] + "/" + m[3]
		if seen[key] {
			continue
		}
		seen[key] = true
		fixes = append(fixes, model.Suggestion{Address: m[1], Attr: m[3], Remove: true})
	}
	return fixes
}
