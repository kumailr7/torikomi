// Package analyze turns discovery output into a risk-ranked, ordered checklist.
// Risk is decided by deterministic rules. The optional agent only explains.
package analyze

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// raw is one resource read out of a tfstate file, before classification.
type raw struct {
	Type  string
	Name  string
	ID    string
	Dir   string
	Attrs map[string]any
}

// LoadStates walks root and reads every terraform.tfstate it finds.
// It understands state v3 (terraformer's native output) and v4.
func LoadStates(root string) ([]raw, error) {
	var out []raw
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "terraform.tfstate" {
			return nil
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		rs, perr := parseState(b, filepath.Dir(path))
		if perr != nil {
			return fmt.Errorf("%s: %w", path, perr)
		}
		out = append(out, rs...)
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Name < out[j].Name
	})
	return out, err
}

func parseState(b []byte, dir string) ([]raw, error) {
	var head struct {
		Version   int `json:"version"`
		Resources []struct {
			Mode      string `json:"mode"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Instances []struct {
				Attributes     map[string]any    `json:"attributes"`
				AttributesFlat map[string]string `json:"attributes_flat"` // terraformer's format
			} `json:"instances"`
		} `json:"resources"`
		Modules []struct {
			Resources map[string]struct {
				Type    string `json:"type"`
				Primary struct {
					ID         string            `json:"id"`
					Attributes map[string]string `json:"attributes"`
				} `json:"primary"`
			} `json:"resources"`
		} `json:"modules"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, err
	}
	var out []raw
	for _, r := range head.Resources { // v4
		if r.Mode != "" && r.Mode != "managed" {
			continue
		}
		for _, in := range r.Instances {
			attrs := in.Attributes
			if len(attrs) == 0 && len(in.AttributesFlat) > 0 {
				attrs = make(map[string]any, len(in.AttributesFlat))
				for k, v := range in.AttributesFlat {
					attrs[k] = v
				}
			}
			id, _ := attrs["id"].(string)
			out = append(out, raw{Type: r.Type, Name: r.Name, ID: id, Dir: dir, Attrs: attrs})
		}
	}
	for _, m := range head.Modules { // v3
		for addr, r := range m.Resources {
			name := strings.TrimPrefix(addr, r.Type+".")
			attrs := map[string]any{}
			for k, v := range r.Primary.Attributes {
				attrs[k] = v
			}
			out = append(out, raw{Type: r.Type, Name: name, ID: r.Primary.ID, Dir: dir, Attrs: attrs})
		}
	}
	return out, nil
}

// flatten walks nested attributes into dotted keys with string values.
func flatten(prefix string, v any, out map[string]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flatten(key, x, out)
		}
	case []any:
		for i, x := range t {
			flatten(fmt.Sprintf("%s.%d", prefix, i), x, out)
		}
	case nil:
	case string:
		out[prefix] = t
	default:
		out[prefix] = fmt.Sprint(t)
	}
}
