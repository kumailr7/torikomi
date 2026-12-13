// Package provider describes each cloud: how to verify read-only identity
// and how to ask the discovery engine to inventory it.
package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Field is one scope question the wizard asks.
type Field struct {
	Key         string
	Label       string
	Default     string
	Placeholder string
	Required    bool
}

type Provider interface {
	Name() string
	Label() string
	Engine() string     // terraformer | aztfexport
	Binaries() []string // external tools that must be on PATH
	Fields() []Field    // scope questions
	Identity(ctx context.Context, scope map[string]string) (string, error)
	// DiscoverArgs returns the engine binary and args that write into outDir.
	DiscoverArgs(scope map[string]string, outDir string) (string, []string, error)
	// ListArgs returns the engine command that lists importable resource types, or nil.
	ListArgs(scope map[string]string) (string, []string)
	DefaultResources() []string
	TerraformProvider() (source, name string) // for state replace-provider
	PluginConstraint() string                 // provider version terraformer can drive, "" = none needed
}

var registry = []Provider{AWS{}, GCP{}, Azure{}}

func All() []Provider { return registry }

func Get(name string) (Provider, error) {
	for _, p := range registry {
		if p.Name() == name {
			return p, nil
		}
	}
	return nil, fmt.Errorf("unknown provider %q (aws, gcp, azure)", name)
}

// Missing returns the binaries not found on PATH.
func Missing(p Provider) []string {
	var out []string
	for _, b := range p.Binaries() {
		if _, err := exec.LookPath(b); err != nil {
			out = append(out, b)
		}
	}
	return out
}

func run(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func csv(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func jsonString(b []byte, key string) string {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}
