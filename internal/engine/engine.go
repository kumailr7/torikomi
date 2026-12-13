// Package engine runs the read-only discovery tool (terraformer or aztfexport)
// into a scratch directory. Nothing here writes to a cloud or a real backend.
package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"tf-importium/internal/provider"
)

// Discover inventories the cloud into outDir and normalises the result so
// modern Terraform can read the generated state.
func Discover(ctx context.Context, p provider.Provider, scope map[string]string, outDir string, log io.Writer) error {
	if miss := provider.Missing(p); len(miss) > 0 {
		return fmt.Errorf("missing tools on PATH: %s", strings.Join(miss, ", "))
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := EnsurePlugin(ctx, p, log); err != nil {
		return err
	}
	scope = withValidResources(ctx, p, scope, log)
	bin, args, err := p.DiscoverArgs(scope, outDir)
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "$ %s %s\n", bin, strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s failed: %w", bin, err)
	}
	return NormalizeState(ctx, p, outDir, log)
}

// withValidResources drops resource names the installed engine does not know.
// Terraformer's catalogue differs between releases, so a stale name must not
// abort a whole scan.
func withValidResources(ctx context.Context, p provider.Provider, scope map[string]string, log io.Writer) map[string]string {
	bin, args := p.ListArgs(scope)
	if bin == "" {
		return scope
	}
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return scope
	}
	known := map[string]bool{}
	for _, f := range strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' || r == ' ' || r == ',' }) {
		known[strings.TrimSpace(f)] = true
	}
	want := scope["resources"]
	var list []string
	if want == "" {
		list = p.DefaultResources()
	} else {
		list = strings.Split(want, ",")
	}
	var keep, drop []string
	for _, r := range list {
		r = strings.TrimSpace(r)
		if known[r] {
			keep = append(keep, r)
		} else if r != "" {
			drop = append(drop, r)
		}
	}
	if len(drop) > 0 {
		fmt.Fprintf(log, "note: this %s build does not list %s; skipping them\n", bin, strings.Join(drop, ", "))
	}
	if len(keep) == 0 {
		return scope
	}
	cp := map[string]string{}
	for k, v := range scope {
		cp[k] = v
	}
	cp["resources"] = strings.Join(keep, ",")
	return cp
}

// NormalizeState rewrites the legacy `registry.terraform.io/-/<name>` provider
// address that terraformer emits so Terraform >= 0.13 accepts the state.
func NormalizeState(ctx context.Context, p provider.Provider, root string, log io.Writer) error {
	src, name := p.TerraformProvider()
	if _, err := exec.LookPath("terraform"); err != nil {
		return nil
	}
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "terraform.tfstate" {
			return nil
		}
		b, _ := os.ReadFile(path)
		if !strings.Contains(string(b), "registry.terraform.io/-/"+name) && !strings.Contains(string(b), `"provider.`+name) {
			return nil
		}
		cmd := exec.CommandContext(ctx, "terraform", "state", "replace-provider", "-auto-approve",
			"-state="+path, "registry.terraform.io/-/"+name, src)
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(log, "warn: replace-provider on %s: %s\n", path, strings.TrimSpace(string(out)))
		}
		return nil
	})
}
