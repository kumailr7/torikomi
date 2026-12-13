// Package viz exports the plan as a draw.io diagram and can launch rover on
// a dry-plan JSON. Both are read-only views.
package viz

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"tf-importium/internal/model"
)

var riskFill = map[model.Risk][2]string{
	model.RiskLow:    {"#e3f1e6", "#2f7d46"},
	model.RiskMedium: {"#fbefd5", "#a86b00"},
	model.RiskHigh:   {"#f8dcd8", "#b3261e"},
}

var waveNames = []string{"Foundation and network", "Identity and security", "Data", "Compute", "Edge and DNS"}

// DrawIO renders resources in wave columns, coloured by risk, with one edge
// per dependency. The result opens in draw.io desktop, the web app or the
// draw.io MCP server. Skipped resources are left out.
func DrawIO(cl *model.Checklist) []byte {
	const colW, cellW, cellH, gapY, pad = 300, 240, 44, 14, 40
	ids := map[string]int{}
	next := 10
	var cells bytes.Buffer
	byWave := map[int][]model.Resource{}
	for _, r := range cl.Resources {
		if r.Disposition == model.Skip {
			continue
		}
		byWave[r.Wave] = append(byWave[r.Wave], r)
	}
	waves := make([]int, 0, len(byWave))
	for w := range byWave {
		waves = append(waves, w)
	}
	sort.Ints(waves)
	for col, w := range waves {
		x := pad + col*colW
		name := "Wave " + fmt.Sprint(w)
		if w < len(waveNames) {
			name = waveNames[w]
		}
		fmt.Fprintf(&cells, `<mxCell id="h%d" value="%s" style="text;html=1;fontStyle=1;fontSize=14;align=left;" vertex="1" parent="1"><mxGeometry x="%d" y="%d" width="%d" height="24" as="geometry"/></mxCell>`+"\n",
			col, esc(name), x, 10, cellW)
		rs := byWave[w]
		sort.Slice(rs, func(i, j int) bool { return rs[i].Address < rs[j].Address })
		for row, r := range rs {
			ids[r.Address] = next
			c := riskFill[r.Risk]
			label := fmt.Sprintf("%s\n%s", shortType(r.Type), shortName(r.Name))
			fmt.Fprintf(&cells, `<mxCell id="n%d" value="%s" style="rounded=1;whiteSpace=wrap;html=0;fillColor=%s;strokeColor=%s;fontSize=11;" vertex="1" parent="1"><mxGeometry x="%d" y="%d" width="%d" height="%d" as="geometry"/></mxCell>`+"\n",
				next, esc(label), c[0], c[1], x, pad+row*(cellH+gapY), cellW, cellH)
			next++
		}
	}
	for _, r := range cl.Resources {
		from, ok := ids[r.Address]
		if !ok {
			continue
		}
		for _, d := range r.DependsOn {
			if to, ok := ids[d]; ok {
				fmt.Fprintf(&cells, `<mxCell id="e%d" style="endArrow=classic;html=1;strokeColor=#888888;" edge="1" parent="1" source="n%d" target="n%d"><mxGeometry relative="1" as="geometry"/></mxCell>`+"\n", next, from, to)
				next++
			}
		}
	}
	var out bytes.Buffer
	out.WriteString(`<mxfile host="tf-importium"><diagram name="Infrastructure"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>` + "\n")
	out.Write(cells.Bytes())
	out.WriteString("</root></mxGraphModel></diagram></mxfile>\n")
	return out.Bytes()
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return strings.ReplaceAll(b.String(), "\n", "&#10;")
}

func shortType(t string) string {
	for _, p := range []string{"aws_", "google_", "azurerm_"} {
		t = strings.TrimPrefix(t, p)
	}
	return t
}

func shortName(n string) string {
	n = strings.TrimPrefix(n, "tfer--")
	if len(n) > 34 {
		n = n[:34] + "…"
	}
	return n
}

// RoverCmd builds the docker command that serves rover for a plan.json.
// Rover reads the plan only and never touches state or cloud.
func RoverCmd(planJSON string, port int) (*exec.Cmd, error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, fmt.Errorf("docker not found; install it or open the .drawio export instead")
	}
	if _, err := os.Stat(planJSON); err != nil {
		return nil, fmt.Errorf("no plan at %s; run a dry plan first", planJSON)
	}
	return exec.Command("docker", "run", "--rm", "-p", fmt.Sprintf("127.0.0.1:%d:9000", port),
		"-v", planJSON+":/src/plan.json:ro", "im2nguyen/rover:latest", "-planJSONPath=plan.json"), nil
}
