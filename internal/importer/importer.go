// Package importer promotes one verified step into the user's real Terraform
// workspace using native `import {}` blocks. Terraformer supplies the
// discovery and generated config; the final state write goes through
// `terraform apply`, so it works with any backend and is covered by a plan.
package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclwrite"

	"tf-importium/internal/gate"
	"tf-importium/internal/model"
)

type Prepared struct {
	ConfigFile string
	ImportFile string
	Count      int
}

// Prepare writes stepN.tf (resource blocks lifted from the generated config)
// and stepN_imports.tf (import blocks) into target. Existing files are never
// overwritten.
func Prepare(cl *model.Checklist, step model.Step, target string) (*Prepared, error) {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return nil, err
	}
	p := &Prepared{
		ConfigFile: filepath.Join(target, fmt.Sprintf("importium_step%02d.tf", step.ID)),
		ImportFile: filepath.Join(target, fmt.Sprintf("importium_step%02d_imports.tf", step.ID)),
	}
	for _, f := range []string{p.ConfigFile, p.ImportFile} {
		if _, err := os.Stat(f); err == nil {
			return nil, fmt.Errorf("%s already exists; remove it or pick another target", f)
		}
	}
	imp := hclwrite.NewEmptyFile()
	renames := renameRules(cl)
	var cfg strings.Builder

	for _, addr := range step.Resources {
		r := cl.Resource(addr)
		if r == nil || r.ID == "" {
			return nil, fmt.Errorf("%s has no cloud ID; cannot import", addr)
		}
		if r.ManagedAs != "" {
			return nil, fmt.Errorf("%s is already managed as %s; skip it", addr, r.ManagedAs)
		}
		blk, err := findBlock(r.Dir, r.Type, r.Name)
		if err != nil {
			return nil, err
		}
		cfg.WriteString(rewrite(rewriteRemote(string(blk.BuildTokens(nil).Bytes()), cl), r, renames))
		cfg.WriteString("\n")
		ib := imp.Body().AppendNewBlock("import", nil)
		ib.Body().SetAttributeTraversal("to", hcl.Traversal{
			hcl.TraverseRoot{Name: r.Type}, hcl.TraverseAttr{Name: label(r)}})
		ib.Body().SetAttributeValue("id", ctyString(r.ID))
		imp.Body().AppendNewline()
		p.Count++
	}
	if err := os.WriteFile(p.ConfigFile, []byte(cfg.String()), 0o644); err != nil {
		return nil, err
	}
	return p, os.WriteFile(p.ImportFile, imp.Bytes(), 0o644)
}

func label(r *model.Resource) string {
	if r.TFName != "" {
		return r.TFName
	}
	return r.Name
}

type rename struct {
	re *regexp.Regexp
	to string
}

// renameRules maps every `type.tfer--old` reference to `type.clean_name`.
func renameRules(cl *model.Checklist) []rename {
	var out []rename
	for i := range cl.Resources {
		r := &cl.Resources[i]
		if label(r) == r.Name {
			continue
		}
		out = append(out, rename{
			re: regexp.MustCompile(`(^|[^\w.-])` + regexp.QuoteMeta(r.Type+"."+r.Name) + `([^\w-]|$)`),
			to: r.Type + "." + label(r),
		})
	}
	return out
}

var headerRe = regexp.MustCompile(`^(\s*resource\s+"[^"]+"\s+)"[^"]+"`)

// remoteRe matches terraformer's cross-service reference, whose output name is
// <type>_<original name>_<attribute>, for example aws_vpc_tfer--vpc-0abc_id.
var remoteRe = regexp.MustCompile(`data\.terraform_remote_state\.[\w-]+\.outputs\.([\w-]+)`)

// rewriteRemote turns remote-state references into direct references to the
// imported resource, which lives in the same workspace after the import.
func rewriteRemote(block string, cl *model.Checklist) string {
	if cl == nil {
		return block
	}
	return remoteRe.ReplaceAllStringFunc(block, func(m string) string {
		out := remoteRe.FindStringSubmatch(m)[1]
		best := -1
		var res *model.Resource
		attr := ""
		for i := range cl.Resources {
			r := &cl.Resources[i]
			pre := r.Type + "_" + r.Name + "_"
			if strings.HasPrefix(out, pre) && len(pre) > best {
				best, res, attr = len(pre), r, strings.TrimPrefix(out, pre)
			}
		}
		if res == nil || attr == "" {
			return m
		}
		return res.Type + "." + label(res) + "." + attr
	})
}

func rewrite(block string, self *model.Resource, rules []rename) string {
	block = headerRe.ReplaceAllString(block, `${1}"`+label(self)+`"`)
	for _, ru := range rules {
		for { // adjacent matches share a delimiter, so loop until stable
			next := ru.re.ReplaceAllString(block, "${1}"+ru.to+"${2}")
			if next == block {
				break
			}
			block = next
		}
	}
	return block
}

// Undo removes the files Prepare wrote (used when a gate fails).
func (p *Prepared) Undo() {
	_ = os.Remove(p.ConfigFile)
	_ = os.Remove(p.ImportFile)
}

func findBlock(dir, typ, name string) (*hclwrite.Block, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.tf"))
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		wf, diags := hclwrite.ParseConfig(src, f, hcl.InitialPos)
		if diags.HasErrors() {
			continue
		}
		for _, b := range wf.Body().Blocks() {
			l := b.Labels()
			if b.Type() == "resource" && len(l) == 2 && l[0] == typ && l[1] == name {
				return b, nil
			}
		}
	}
	return nil, fmt.Errorf("no generated config for %s.%s in %s", typ, name, dir)
}

// PlanTarget runs a plan in the user's workspace and applies the zero-diff
// gate in Import mode. It returns the verdict and the saved plan file path.
func PlanTarget(ctx context.Context, cl *model.Checklist, step model.Step, target, plansDir string, log io.Writer) (*model.Gate, string, error) {
	base := filepath.Join(plansDir, fmt.Sprintf("import-step-%d", step.ID))
	js, err := gate.PlanDir(ctx, target, nil, base, log)
	if err != nil {
		return nil, "", err
	}
	var want []string
	for _, a := range step.Resources {
		if r := cl.Resource(a); r != nil {
			want = append(want, r.Type+"."+label(r))
		}
	}
	g, err := gate.ParsePlan(js, want, gate.Import)
	if err != nil {
		return nil, "", err
	}
	g.PlanJSON = base + ".json"
	return g, base + ".bin", nil
}

// Backup saves `terraform state pull` before any write. A failed backup
// aborts the import; an empty state (new workspace) is recorded as such.
func Backup(ctx context.Context, target, backupsDir string) (string, error) {
	cmd := exec.CommandContext(ctx, "terraform", "state", "pull")
	cmd.Dir = target
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("state backup failed, refusing to continue: %w", err)
	}
	if len(strings.TrimSpace(string(out))) == 0 {
		out = []byte("{}\n")
	}
	path := filepath.Join(backupsDir, "state-"+time.Now().UTC().Format("20060102-150405")+".tfstate")
	return path, os.WriteFile(path, out, 0o600)
}

// Apply applies the saved, already-gated plan file. The plan is reused so
// what is applied is exactly what was shown, not a fresh plan.
func Apply(ctx context.Context, target, planBin string, log io.Writer) error {
	cmd := exec.CommandContext(ctx, "terraform", "apply", "-input=false", "-no-color", planBin)
	cmd.Dir = target
	cmd.Stdout, cmd.Stderr = log, log
	return cmd.Run()
}

// Targets lists the addresses of a step, for display.
func Targets(step model.Step) []string {
	out := append([]string(nil), step.Resources...)
	sort.Strings(out)
	return out
}

// ApplySuggestions edits the generated config in the scratch directory so it
// matches the live resource. Only scalar top-level attributes are touched,
// and only the suggestions passed in. It returns how many were applied.
func ApplySuggestions(cl *model.Checklist, sugg []model.Suggestion) (int, error) {
	n := 0
	for _, sg := range sugg {
		r := cl.Resource(addrFor(cl, sg.Address))
		if r == nil {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(r.Dir, "*.tf"))
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			wf, diags := hclwrite.ParseConfig(src, f, hcl.InitialPos)
			if diags.HasErrors() {
				continue
			}
			done := false
			for _, b := range wf.Body().Blocks() {
				l := b.Labels()
				if b.Type() != "resource" || len(l) != 2 || l[0] != r.Type || l[1] != r.Name {
					continue
				}
				if sg.Remove {
					b.Body().RemoveAttribute(sg.Attr)
				} else if v, ok := ctyScalar(sg); ok {
					b.Body().SetAttributeValue(sg.Attr, v)
				} else {
					continue
				}
				done = true
			}
			if done {
				if err := os.WriteFile(f, wf.Bytes(), 0o644); err != nil {
					return n, err
				}
				n++
				break
			}
		}
	}
	return n, nil
}

// addrFor maps a plan address (type.name, no @suffix) back to the checklist key.
func addrFor(cl *model.Checklist, planAddr string) string {
	for _, r := range cl.Resources {
		if r.Type+"."+r.Name == planAddr {
			return r.Address
		}
	}
	return planAddr
}

// Managed returns cloud ID -> address for everything already in the state of
// the workspace at dir. A workspace that is not initialised returns none.
func Managed(ctx context.Context, dir string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, "terraform", "show", "-json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return map[string]string{}, nil
	}
	var doc struct {
		Values struct {
			Root struct {
				Resources []mres `json:"resources"`
				Children  []struct {
					Resources []mres `json:"resources"`
				} `json:"child_modules"`
			} `json:"root_module"`
		} `json:"values"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	m := map[string]string{}
	add := func(rs []mres) {
		for _, r := range rs {
			if id, _ := r.Values["id"].(string); id != "" {
				m[id] = r.Address
			}
		}
	}
	add(doc.Values.Root.Resources)
	for _, c := range doc.Values.Root.Children {
		add(c.Resources)
	}
	return m, nil
}

type mres struct {
	Address string         `json:"address"`
	Values  map[string]any `json:"values"`
}

// Rollback undoes an applied import: it removes the files Prepare wrote and
// restores the pre-import state backup. An empty backup (a brand new
// workspace) is undone with `state rm` instead of a push.
func Rollback(ctx context.Context, cl *model.Checklist, step model.Step, log io.Writer) error {
	if step.Target == "" || step.Backup == "" {
		return fmt.Errorf("step %d has no recorded target or backup", step.ID)
	}
	raw, err := os.ReadFile(step.Backup)
	if err != nil {
		return fmt.Errorf("backup unreadable: %w", err)
	}
	if strings.TrimSpace(string(raw)) == "{}" {
		for _, a := range step.Resources {
			r := cl.Resource(a)
			if r == nil {
				continue
			}
			cmd := exec.CommandContext(ctx, "terraform", "state", "rm", r.Type+"."+label(r))
			cmd.Dir, cmd.Stdout, cmd.Stderr = step.Target, log, log
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("state rm %s: %w", a, err)
			}
		}
	} else {
		cmd := exec.CommandContext(ctx, "terraform", "state", "push", "-force", step.Backup)
		cmd.Dir, cmd.Stdout, cmd.Stderr = step.Target, log, log
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("state push: %w", err)
		}
	}
	(&Prepared{
		ConfigFile: filepath.Join(step.Target, fmt.Sprintf("importium_step%02d.tf", step.ID)),
		ImportFile: filepath.Join(step.Target, fmt.Sprintf("importium_step%02d_imports.tf", step.ID)),
	}).Undo()
	return nil
}
