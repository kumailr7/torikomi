package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"tf-importium/internal/provider"
)

// EnsurePlugin makes the provider plugin terraformer expects available in
// ~/.terraform.d/plugins/<os>_<arch>/. Terraformer loads the provider binary
// from there; without it, it exits with "no such file or directory".
// The binary comes from a normal `terraform init` in a temp directory.
func EnsurePlugin(ctx context.Context, p provider.Provider, log io.Writer) error {
	constraint := p.PluginConstraint()
	if constraint == "" || p.Engine() != "terraformer" {
		return nil
	}
	src, name := p.TerraformProvider()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dest := filepath.Join(home, ".terraform.d", "plugins", runtime.GOOS+"_"+runtime.GOARCH)
	if m, _ := filepath.Glob(filepath.Join(dest, "terraform-provider-"+name+"_*")); len(m) > 0 {
		return nil
	}
	fmt.Fprintf(log, "preparing the %s provider plugin for terraformer in %s\n", name, dest)
	tmp, err := os.MkdirTemp("", "tfi-plugin-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	short := strings.TrimPrefix(src, "registry.terraform.io/")
	cfg := fmt.Sprintf("terraform {\n  required_providers {\n    %s = {\n      source  = %q\n      version = %q\n    }\n  }\n}\n", name, short, constraint)
	if err := os.WriteFile(filepath.Join(tmp, "versions.tf"), []byte(cfg), 0o600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "terraform", "init", "-input=false", "-no-color")
	cmd.Dir, cmd.Stdout, cmd.Stderr = tmp, log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("terraform init for the %s provider: %w", name, err)
	}
	var bin string
	_ = filepath.WalkDir(filepath.Join(tmp, ".terraform", "providers"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "terraform-provider-"+name+"_") {
			bin = path
		}
		return nil
	})
	if bin == "" {
		return fmt.Errorf("provider binary for %s not found after init", name)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	in, err := os.Open(bin)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(filepath.Join(dest, filepath.Base(bin)), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
