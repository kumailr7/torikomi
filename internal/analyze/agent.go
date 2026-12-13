package analyze

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"torikomi/internal/llm"
	"torikomi/internal/model"
)

type agentOut struct {
	Narrative string         `json:"narrative"`
	WatchOuts []string       `json:"watch_outs"`
	StepNotes map[string]any `json:"step_notes"`
}

// Enrich asks the configured LLM to explain the plan in plain language and add per-step
// advice. It receives only redacted metadata (types, categories, rule-based
// risks, counts) and never IDs, attribute values or state. It cannot change
// risk tiers, dispositions or the gate; those stay deterministic.
func Enrich(ctx context.Context, cl *model.Checklist, sel llm.Selection) error {
	client, err := llm.Resolve(sel)
	if err != nil {
		return err
	}

	type stepIn struct {
		ID        int      `json:"id"`
		Title     string   `json:"title"`
		Risk      string   `json:"risk"`
		Types     []string `json:"resource_types"`
		Reasons   []string `json:"rule_reasons"`
		DependsOn []int    `json:"depends_on_steps"`
	}
	owner := map[string]int{}
	for _, s := range cl.Steps {
		for _, a := range s.Resources {
			owner[a] = s.ID
		}
	}
	var steps []stepIn
	for _, s := range cl.Steps {
		si := stepIn{ID: s.ID, Title: s.Title, Risk: string(s.Risk)}
		seenT, seenR, seenD := map[string]bool{}, map[string]bool{}, map[int]bool{}
		for _, a := range s.Resources {
			r := cl.Resource(a)
			if !seenT[r.Type] {
				seenT[r.Type] = true
				si.Types = append(si.Types, r.Type)
			}
			for _, why := range r.Reasons {
				if !seenR[why] {
					seenR[why] = true
					si.Reasons = append(si.Reasons, why)
				}
			}
			for _, d := range r.DependsOn {
				if o := owner[d]; o != 0 && o != s.ID && !seenD[o] {
					seenD[o] = true
					si.DependsOn = append(si.DependsOn, o)
				}
			}
		}
		steps = append(steps, si)
	}
	payload, _ := json.Marshal(map[string]any{
		"provider": cl.Session.Provider, "summary": cl.Summary, "steps": steps,
	})

	system := `You advise an engineer who is importing existing cloud infrastructure into Terraform state.
You get an already-classified plan: steps with rule-based risk tiers. You cannot change tiers, skip steps or approve anything; a separate machine check decides that.
Reply with ONLY a JSON object: {"narrative": string (max 120 words, plain prose), "watch_outs": [string] (max 5), "step_notes": {"<step id>": string (max 40 words, concrete: what to verify before importing)}}.
Do not invent resources, numbers or account details. No markdown.`

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	text, err := client.Complete(ctx, system, string(payload), 2500)
	if err != nil {
		return err
	}
	if err := applyAgent(cl, text); err != nil {
		return err
	}
	cl.AgentModel = client.P.ID + " / " + client.Model
	return nil
}

func applyAgent(cl *model.Checklist, text string) error {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "```json"), "```")
	text = strings.TrimSuffix(text, "```")
	var out agentOut
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &out); err != nil {
		return fmt.Errorf("agent returned non-JSON: %w", err)
	}
	if out.Narrative != "" {
		cl.Narrative = truncate(out.Narrative, 900) + "\n\n" + cl.Narrative
	}
	for _, w := range out.WatchOuts {
		if len(cl.WatchOuts) < 12 {
			cl.WatchOuts = append(cl.WatchOuts, truncate(w, 300))
		}
	}
	for i := range cl.Steps {
		if v, ok := out.StepNotes[fmt.Sprint(cl.Steps[i].ID)]; ok {
			if s, ok := v.(string); ok {
				cl.Steps[i].Note = truncate(s, 400)
			}
		}
	}
	cl.AgentUsed = true
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
