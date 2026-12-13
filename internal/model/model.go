// Package model holds the data shapes shared by every Torikomi stage.
package model

import "time"

type Risk string

const (
	RiskLow    Risk = "low"
	RiskMedium Risk = "medium"
	RiskHigh   Risk = "high"
)

// Rank orders risks so the worst one can win a merge.
func (r Risk) Rank() int {
	switch r {
	case RiskHigh:
		return 3
	case RiskMedium:
		return 2
	}
	return 1
}

func MaxRisk(a, b Risk) Risk {
	if b.Rank() > a.Rank() {
		return b
	}
	return a
}

// Disposition is the analyzer's advice for one resource.
type Disposition string

const (
	Import Disposition = "import"
	Review Disposition = "review" // import only after a human looked at it
	Skip   Disposition = "skip"   // provider defaults and other noise
)

type Status string

const (
	StatusPending    Status = "pending"
	StatusGreen      Status = "green" // dry plan is clean
	StatusRed        Status = "red"   // dry plan shows add/change/destroy
	StatusImported   Status = "imported"
	StatusRolledBack Status = "rolledback"
	StatusSkipped    Status = "skipped"
)

type Session struct {
	Provider  string            `json:"provider"`
	Engine    string            `json:"engine"`
	Identity  string            `json:"identity"`
	Scope     map[string]string `json:"scope"`
	SourceDir string            `json:"sourceDir"` // engine output directory
	CreatedAt time.Time         `json:"createdAt"`
}

type Resource struct {
	Address     string            `json:"address"` // type.name
	Type        string            `json:"type"`
	Name        string            `json:"name"`
	ID          string            `json:"id"`
	Dir         string            `json:"dir"`      // engine output dir holding its config+state
	Category    string            `json:"category"` // network, identity, data, compute, edge, other
	Wave        int               `json:"wave"`
	Risk        Risk              `json:"risk"`
	Reasons     []string          `json:"reasons"`
	Disposition Disposition       `json:"disposition"`
	Complexity  int               `json:"complexity"` // 1..10
	DependsOn   []string          `json:"dependsOn"`  // addresses
	UsedBy      []string          `json:"usedBy"`
	TFName      string            `json:"tfName"`              // clean Terraform label used in the target workspace
	ManagedAs   string            `json:"managedAs,omitempty"` // address if already in another state
	Attrs       map[string]string `json:"attrs"`               // redacted, truncated
	Redactions  int               `json:"redactions"`
}

// Gate is the outcome of one machine-checked dry plan.
type Gate struct {
	RanAt     time.Time    `json:"ranAt"`
	Import    int          `json:"import"`
	Add       int          `json:"add"`
	Change    int          `json:"change"`
	Destroy   int          `json:"destroy"`
	Green     bool         `json:"green"`
	Problems  []string     `json:"problems"`
	Notes     []string     `json:"notes,omitempty"` // client-side-only differences that do not block
	Suggest   []Suggestion `json:"suggest,omitempty"`
	PlanJSON  string       `json:"planJson,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

// Suggestion proposes making the generated config match the live resource.
// Values for sensitive-looking attributes are never stored.
type Suggestion struct {
	Address string `json:"address"`
	Attr    string `json:"attr"`
	Kind    string `json:"kind"`   // string | number | bool
	Live    string `json:"live"`   // value in the cloud (what the config should say)
	Remove  bool   `json:"remove"` // config sets it but live has none
}

type Step struct {
	ID        int      `json:"id"`
	Title     string   `json:"title"`
	Wave      int      `json:"wave"`
	Category  string   `json:"category"`
	Risk      Risk     `json:"risk"`
	Resources []string `json:"resources"` // addresses
	Status    Status   `json:"status"`
	Gate      *Gate    `json:"gate,omitempty"`
	Note      string   `json:"note,omitempty"`   // advisory text from the analyzer agent
	Target    string   `json:"target,omitempty"` // workspace the step was imported into
	Backup    string   `json:"backup,omitempty"` // state backup taken before the import
	Fixed     []string `json:"fixed,omitempty"`  // address/attr already edited by `fix`; never edited twice
}

type Summary struct {
	Total      int            `json:"total"`
	ByRisk     map[Risk]int   `json:"byRisk"`
	ByCategory map[string]int `json:"byCategory"`
	Skippable  int            `json:"skippable"`
	Redactions int            `json:"redactions"`
	Complexity string         `json:"complexity"` // simple, moderate, complex
}

type Checklist struct {
	Session     Session    `json:"session"`
	Resources   []Resource `json:"resources"`
	Steps       []Step     `json:"steps"`
	Summary     Summary    `json:"summary"`
	Narrative   string     `json:"narrative"`
	WatchOuts   []string   `json:"watchOuts"`
	AgentUsed   bool       `json:"agentUsed"`
	AgentModel  string     `json:"agentModel,omitempty"`
	GeneratedAt time.Time  `json:"generatedAt"`
}

func (c *Checklist) Resource(addr string) *Resource {
	for i := range c.Resources {
		if c.Resources[i].Address == addr {
			return &c.Resources[i]
		}
	}
	return nil
}
