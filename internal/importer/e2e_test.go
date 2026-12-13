package importer

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tf-importium/internal/gate"
	"tf-importium/internal/model"
)

func tfrun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("terraform", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("terraform %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// Full offline loop using the built-in terraform_data resource: discovery dir
// with config+state -> dry plan gate -> import into a fresh workspace.
func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("terraform not installed")
	}
	ctx := context.Background()
	root := t.TempDir()
	disc := filepath.Join(root, "disc", "svc")
	target := filepath.Join(root, "target")
	os.MkdirAll(disc, 0o755)
	os.MkdirAll(target, 0o755)
	os.WriteFile(filepath.Join(disc, "main.tf"), []byte("resource \"terraform_data\" \"tfer--x\" {}\n"), 0o644)
	tfrun(t, disc, "init", "-input=false")
	tfrun(t, disc, "apply", "-auto-approve", "-input=false")

	var st struct {
		Resources []struct {
			Instances []struct{ Attributes struct{ ID string } }
		}
	}
	b, _ := os.ReadFile(filepath.Join(disc, "terraform.tfstate"))
	json.Unmarshal(b, &st)
	id := st.Resources[0].Instances[0].Attributes.ID

	cl := &model.Checklist{Resources: []model.Resource{{Address: "terraform_data.tfer--x", Type: "terraform_data", Name: "tfer--x", ID: id, Dir: disc, TFName: "x"}}}
	step := model.Step{ID: 1, Resources: []string{"terraform_data.tfer--x"}}

	// 1. clean generated config -> green
	g, err := gate.DryRun(ctx, cl, step, root, io.Discard)
	if err != nil || !g.Green {
		t.Fatalf("expected clean gate, got %+v err=%v", g, err)
	}

	// 2. drifted config -> must be blocked
	os.WriteFile(filepath.Join(disc, "main.tf"), []byte(`resource "terraform_data" "tfer--x" {
  input = "different"
}
`), 0o644)
	g, err = gate.DryRun(ctx, cl, step, root, io.Discard)
	if err != nil || g.Green || g.Change != 1 {
		t.Fatalf("drift must block: %+v err=%v", g, err)
	}
	os.WriteFile(filepath.Join(disc, "main.tf"), []byte("resource \"terraform_data\" \"tfer--x\" {}\n"), 0o644)

	// 2b. the fix suggestion repairs the drifted config
	os.WriteFile(filepath.Join(disc, "main.tf"), []byte("resource \"terraform_data\" \"tfer--x\" {\n  input = \"different\"\n}\n"), 0o644)
	g, _ = gate.DryRun(ctx, cl, step, root, io.Discard)
	if len(g.Suggest) == 0 {
		t.Fatalf("expected a suggestion, got %+v", g)
	}
	if n, err := ApplySuggestions(cl, g.Suggest); err != nil || n == 0 {
		t.Fatalf("apply suggestions: n=%d err=%v", n, err)
	}
	if g, _ = gate.DryRun(ctx, cl, step, root, io.Discard); !g.Green {
		t.Fatalf("config should be clean after the fix: %+v", g)
	}

	// 3. import into target workspace
	p, err := Prepare(cl, step, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(cl, step, target); err == nil {
		t.Error("Prepare must refuse to overwrite existing files")
	}
	tfrun(t, target, "init", "-input=false")
	tg, planBin, err := PlanTarget(ctx, cl, step, target, root, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !tg.Green || tg.Import != 1 {
		t.Fatalf("import gate: %+v", tg)
	}
	backup, err := Backup(ctx, target, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Error("backup missing")
	}
	if err := Apply(ctx, target, planBin, io.Discard); err != nil {
		t.Fatal(err)
	}
	if out := tfrun(t, target, "state", "list"); !strings.Contains(out, "terraform_data.x") {
		t.Errorf("not in state: %s", out)
	}
	_ = p

	// 4. already-managed detection sees it
	m, _ := Managed(ctx, target)
	if m[id] != "terraform_data.x" {
		t.Errorf("Managed should report the imported id, got %v", m)
	}

	// 5. rollback removes it again (backup was an empty state)
	step.Target, step.Backup = target, backup
	if err := Rollback(ctx, cl, step, io.Discard); err != nil {
		t.Fatal(err)
	}
	if out := tfrun(t, target, "state", "list"); strings.Contains(out, "terraform_data.x") {
		t.Errorf("still in state after rollback: %s", out)
	}
	if _, err := os.Stat(p.ConfigFile); err == nil {
		t.Error("config file should be removed by rollback")
	}
}
