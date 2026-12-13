package analyze

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"tf-importium/internal/model"
)

const maxStepSize = 20

// Build reads every tfstate under sess.SourceDir and produces the checklist.
func Build(sess model.Session) (*model.Checklist, error) {
	raws, err := LoadStates(sess.SourceDir)
	if err != nil {
		return nil, err
	}
	if len(raws) == 0 {
		return nil, fmt.Errorf("no resources found under %s (expected terraform.tfstate files from the engine)", sess.SourceDir)
	}
	cl := &model.Checklist{Session: sess, GeneratedAt: time.Now().UTC()}

	seen := map[string]int{}
	flats := make([]map[string]string, len(raws))
	for i, x := range raws {
		flats[i] = map[string]string{}
		flatten("", x.Attrs, flats[i])
		addr := x.Type + "." + x.Name
		if seen[addr]++; seen[addr] > 1 {
			addr += "@" + filepath.Base(x.Dir)
		}
		rl, known := classify(x.Type)
		attrs, nred := Redact(flats[i])
		res := model.Resource{
			Address: addr, Type: x.Type, Name: x.Name, ID: x.ID, Dir: x.Dir,
			Category: rl.category, Wave: categoryWave[rl.category], Risk: rl.risk,
			Disposition: rl.disp, Attrs: attrs, Redactions: nred,
		}
		if rl.reason != "" {
			res.Reasons = append(res.Reasons, rl.reason)
		}
		if !known {
			res.Reasons = append(res.Reasons, "Unclassified type.")
		}
		if isProviderDefault(x.Type, flats[i]) {
			res.Disposition = model.Skip
			res.Risk = model.RiskLow
			res.Reasons = append(res.Reasons, "Marked as a provider default.")
		}
		if nred > 0 {
			res.Risk = model.MaxRisk(res.Risk, model.RiskMedium)
			res.Reasons = append(res.Reasons, fmt.Sprintf("%d sensitive attribute(s) found; values are masked everywhere.", nred))
		}
		cl.Resources = append(cl.Resources, res)
	}

	assignNames(cl)
	linkDependencies(cl, flats)
	for i := range cl.Resources {
		res := &cl.Resources[i]
		if n := len(res.UsedBy); n >= 10 {
			res.Risk = model.RiskHigh
			res.Reasons = append(res.Reasons, fmt.Sprintf("%d resources depend on it; a mistake here spreads.", n))
		} else if n >= 5 {
			res.Risk = model.MaxRisk(res.Risk, model.RiskMedium)
			res.Reasons = append(res.Reasons, fmt.Sprintf("%d resources depend on it.", n))
		}
		res.Complexity = complexity(res)
	}
	relaxWaves(cl)
	cl.Steps = buildSteps(cl)
	cl.Summary = summarize(cl)
	cl.Narrative, cl.WatchOuts = localNarrative(cl)
	return cl, nil
}

func isProviderDefault(typ string, a map[string]string) bool {
	if a["default"] == "true" || a["is_default"] == "true" {
		return true
	}
	return typ == "aws_security_group" && a["name"] == "default"
}

// linkDependencies finds edges by matching one resource's attribute values to
// another resource's cloud ID. This works across service directories.
func linkDependencies(cl *model.Checklist, flats []map[string]string) {
	byID := map[string]string{}
	for _, r := range cl.Resources {
		if len(r.ID) >= 5 {
			byID[r.ID] = r.Address
		}
	}
	idx := map[string]int{}
	for i, r := range cl.Resources {
		idx[r.Address] = i
	}
	for i := range cl.Resources {
		deps := map[string]bool{}
		for k, v := range flats[i] {
			if k == "id" || k == "arn" || k == "self_link" || strings.HasSuffix(k, ".self_link") || v == "" {
				continue
			}
			if a, ok := byID[v]; ok && a != cl.Resources[i].Address {
				deps[a] = true
			}
			if j := strings.LastIndex(v, "/"); j > 0 && j < len(v)-5 {
				if a, ok := byID[v[j+1:]]; ok && a != cl.Resources[i].Address {
					deps[a] = true
				}
			}
		}
		for d := range deps {
			cl.Resources[i].DependsOn = append(cl.Resources[i].DependsOn, d)
			cl.Resources[idx[d]].UsedBy = append(cl.Resources[idx[d]].UsedBy, cl.Resources[i].Address)
		}
		sort.Strings(cl.Resources[i].DependsOn)
	}
	for i := range cl.Resources {
		sort.Strings(cl.Resources[i].UsedBy)
	}
}

// relaxWaves guarantees nothing is imported before something it depends on.
func relaxWaves(cl *model.Checklist) {
	idx := map[string]int{}
	for i, r := range cl.Resources {
		idx[r.Address] = i
	}
	for pass := 0; pass < 6; pass++ {
		changed := false
		for i := range cl.Resources {
			for _, d := range cl.Resources[i].DependsOn {
				if w := cl.Resources[idx[d]].Wave; w > cl.Resources[i].Wave {
					cl.Resources[i].Wave = w
					changed = true
				}
			}
		}
		if !changed {
			return
		}
	}
}

func complexity(r *model.Resource) int {
	c := 1 + len(r.Attrs)/15 + len(r.DependsOn) + len(r.UsedBy)/2
	if r.Risk == model.RiskHigh {
		c += 2
	}
	if c > 10 {
		c = 10
	}
	return c
}

func buildSteps(cl *model.Checklist) []model.Step {
	type key struct {
		wave int
		cat  string
	}
	groups := map[key][]string{}
	var solo []model.Step
	for _, r := range cl.Resources {
		if r.Disposition == model.Skip {
			continue
		}
		if r.Risk == model.RiskHigh {
			solo = append(solo, model.Step{Title: r.Address, Wave: r.Wave, Category: r.Category,
				Risk: model.RiskHigh, Resources: []string{r.Address}, Status: model.StatusPending})
			continue
		}
		k := key{r.Wave, r.Category}
		groups[k] = append(groups[k], r.Address)
	}
	var steps []model.Step
	for k, addrs := range groups {
		sort.Strings(addrs)
		for i := 0; i < len(addrs); i += maxStepSize {
			end := i + maxStepSize
			if end > len(addrs) {
				end = len(addrs)
			}
			chunk := addrs[i:end]
			risk := model.RiskLow
			for _, a := range chunk {
				risk = model.MaxRisk(risk, cl.Resource(a).Risk)
			}
			steps = append(steps, model.Step{Title: fmt.Sprintf("%s (%d)", title(k.cat), len(chunk)),
				Wave: k.wave, Category: k.cat, Risk: risk, Resources: chunk, Status: model.StatusPending})
		}
	}
	steps = append(steps, solo...)
	sort.SliceStable(steps, func(i, j int) bool {
		a, b := steps[i], steps[j]
		if a.Wave != b.Wave {
			return a.Wave < b.Wave
		}
		if (len(a.Resources) == 1 && a.Risk == model.RiskHigh) != (len(b.Resources) == 1 && b.Risk == model.RiskHigh) {
			return !(len(a.Resources) == 1 && a.Risk == model.RiskHigh)
		}
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		return a.Title < b.Title
	})
	for i := range steps {
		steps[i].ID = i + 1
	}
	return steps
}

func title(cat string) string {
	if cat == "" {
		return "Other"
	}
	return strings.ToUpper(cat[:1]) + cat[1:]
}

func summarize(cl *model.Checklist) model.Summary {
	s := model.Summary{ByRisk: map[model.Risk]int{}, ByCategory: map[string]int{}}
	for _, r := range cl.Resources {
		s.Total++
		s.Redactions += r.Redactions
		if r.Disposition == model.Skip {
			s.Skippable++
			continue
		}
		s.ByRisk[r.Risk]++
		s.ByCategory[r.Category]++
	}
	hi := s.ByRisk[model.RiskHigh]
	switch {
	case s.Total > 150 || hi > 10:
		s.Complexity = "complex"
	case s.Total < 30 && hi < 3:
		s.Complexity = "simple"
	default:
		s.Complexity = "moderate"
	}
	return s
}

func localNarrative(cl *model.Checklist) (string, []string) {
	s := cl.Summary
	n := fmt.Sprintf("Found %d resources: %d low risk, %d medium, %d high. %d look like provider defaults and are skipped by default. Overall complexity: %s. The plan has %d steps, ordered network, identity, data, compute, edge. Every high-risk resource is a step of its own so one failure stays contained.",
		s.Total, s.ByRisk[model.RiskLow], s.ByRisk[model.RiskMedium], s.ByRisk[model.RiskHigh], s.Skippable, s.Complexity, len(cl.Steps))
	var w []string
	if s.Redactions > 0 {
		w = append(w, fmt.Sprintf("%d sensitive values were masked. The generated state files in the scratch directory still contain them, so keep that directory out of git.", s.Redactions))
	}
	unknown := 0
	for _, r := range cl.Resources {
		if r.Disposition == model.Review {
			unknown++
		}
	}
	if unknown > 0 {
		w = append(w, fmt.Sprintf("%d resource(s) have no rule yet and need a manual look.", unknown))
	}
	w = append(w, "A step is green only when its dry plan shows zero add, zero change and zero destroy. Anything else stays red.")
	return n, w
}

var badLabel = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// CleanName turns terraformer's tfer--xxx labels into readable ones.
func CleanName(name string) string {
	n := strings.TrimPrefix(name, "tfer--")
	n = strings.Trim(badLabel.ReplaceAllString(n, "_"), "_")
	if n == "" || (n[0] >= '0' && n[0] <= '9') {
		n = "r_" + n
	}
	return strings.ToLower(n)
}

// assignNames gives every resource a unique, clean label per type so the
// import can rename without collisions.
func assignNames(cl *model.Checklist) {
	used := map[string]int{}
	for i := range cl.Resources {
		r := &cl.Resources[i]
		base := CleanName(r.Name)
		key := r.Type + "." + base
		used[key]++
		if used[key] > 1 {
			base = fmt.Sprintf("%s_%d", base, used[key])
		}
		r.TFName = base
	}
}

// Exported wrappers so a later pass (for example marking managed resources)
// can rebuild the derived parts of a checklist.
func Steps(cl *model.Checklist) []model.Step           { return buildSteps(cl) }
func Summarize(cl *model.Checklist) model.Summary      { return summarize(cl) }
func Narrative(cl *model.Checklist) (string, []string) { return localNarrative(cl) }
