// Package core is the Go port of packages/core: the data model, CSV, templates and formulas,
// recipes, providers and the waterfall. The web app keeps using packages/core (TypeScript);
// JSON shapes here match it exactly, so both read the same database and API.
package core

import (
	"encoding/json"
	"fmt"
)

// ColumnType is text, formula, enrich, ai or http.
type ColumnType = string

// IsRunnable reports whether a column type fetches something per row (can run, stop, auto-run).
func IsRunnable(t ColumnType) bool { return t == "enrich" || t == "ai" || t == "http" || t == "lookup" }

// SignalRule decides which changes from scheduled re-runs are worth an alert.
type SignalRule struct {
	When         string   `json:"when"`
	MinChangePct *float64 `json:"minChangePct,omitempty"`
	// Champions: when a job-change signal fires, add the person at their new company as a new row.
	Champions *ChampionRule `json:"champions,omitempty"`
}

// ChampionRule says where champion tracking adds people who moved: Table, or the same table when "".
type ChampionRule struct {
	Table string `json:"table,omitempty"`
}

// HTTPHeader is one header of an HTTP request column.
type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ColumnConfig is the union of every column type's settings, keyed by Type.
// It marshals to the same JSON as the TypeScript ColumnConfig for that type.
type ColumnConfig struct {
	Type string

	// formula
	Op       string
	Template string
	Source   string
	// ScoreRules are a lead score's rules (op "score").
	ScoreRules []ScoreRule

	// enrich
	Recipe        string
	Output        string
	Inputs        map[string]string
	Providers     []string
	MinConfidence *float64

	// ai
	Prompt    string
	WebSearch bool
	Model     string
	Effort    string
	// NoReasoning stops asking the model for the reasoning kept with each cell (JSON "reasoning": false).
	NoReasoning bool
	// Memory shows a re-run what the cell found last time, so it reports what changed (an account
	// agent); "NO CHANGE" keeps the cell as it is.
	Memory bool
	// Approve keeps a run's new answers beside the value as proposals until someone approves them.
	Approve bool

	// http
	Method  string
	URL     string
	Headers []HTTPHeader
	Body    *string
	Extract string

	// lookup: the rows of table LookupTable whose LookupMatch column equals this row's LookupKey column;
	// Output says what to show of their LookupReturn column: first, all or count.
	LookupTable  string
	LookupKey    string
	LookupMatch  string
	LookupReturn string

	// enrich, ai, http
	AutoRun bool
	Refresh string
	Signal  *SignalRule
	// Budget caps the credits the column may spend across all its runs (nil: no cap).
	Budget *float64
	// When limits runs to the rows that match it (nil: every row).
	When *RunCondition
}

type rawConfig struct {
	Type          string            `json:"type"`
	Op            string            `json:"op,omitempty"`
	Template      *string           `json:"template,omitempty"`
	Source        *string           `json:"source,omitempty"`
	Rules         []ScoreRule       `json:"rules,omitempty"`
	Recipe        string            `json:"recipe,omitempty"`
	Output        *string           `json:"output,omitempty"`
	Inputs        map[string]string `json:"inputs,omitempty"`
	Providers     []string          `json:"providers,omitempty"`
	MinConfidence *float64          `json:"minConfidence,omitempty"`
	Prompt        *string           `json:"prompt,omitempty"`
	WebSearch     *bool             `json:"webSearch,omitempty"`
	Model         string            `json:"model,omitempty"`
	Effort        string            `json:"effort,omitempty"`
	Reasoning     *bool             `json:"reasoning,omitempty"`
	Memory        bool              `json:"memory,omitempty"`
	Approve       bool              `json:"approve,omitempty"`
	Method        string            `json:"method,omitempty"`
	URL           *string           `json:"url,omitempty"`
	Headers       []HTTPHeader      `json:"headers,omitempty"`
	Body          *string           `json:"body,omitempty"`
	Extract       *string           `json:"extract,omitempty"`
	AutoRun       bool              `json:"autoRun,omitempty"`
	Refresh       string            `json:"refresh,omitempty"`
	Signal        *SignalRule       `json:"signal,omitempty"`
	Budget        *float64          `json:"budget,omitempty"`
	When          *RunCondition     `json:"when,omitempty"`
	Table         string            `json:"table,omitempty"`
	Key           string            `json:"key,omitempty"`
	Match         string            `json:"match,omitempty"`
	Return        string            `json:"return,omitempty"`
}

func strp(s string) *string { return &s }

func optp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// MarshalJSON writes the fields that belong to the column's type, as the TypeScript server does.
func (c ColumnConfig) MarshalJSON() ([]byte, error) {
	switch c.Type {
	case "text":
		return []byte(`{"type":"text"}`), nil
	case "formula":
		return json.Marshal(struct {
			Type     string      `json:"type"`
			Op       string      `json:"op"`
			Template *string     `json:"template,omitempty"`
			Source   *string     `json:"source,omitempty"`
			Rules    []ScoreRule `json:"rules,omitempty"`
		}{"formula", c.Op, optp(c.Template), optp(c.Source), c.ScoreRules})
	case "enrich":
		inputs, providers := c.Inputs, c.Providers
		if inputs == nil {
			inputs = map[string]string{}
		}
		if providers == nil {
			providers = []string{}
		}
		return json.Marshal(struct {
			Type          string            `json:"type"`
			Recipe        string            `json:"recipe"`
			Output        string            `json:"output"`
			Inputs        map[string]string `json:"inputs"`
			Providers     []string          `json:"providers"`
			MinConfidence *float64          `json:"minConfidence,omitempty"`
			AutoRun       bool              `json:"autoRun,omitempty"`
			Refresh       string            `json:"refresh,omitempty"`
			Signal        *SignalRule       `json:"signal,omitempty"`
			Budget        *float64          `json:"budget,omitempty"`
			When          *RunCondition     `json:"when,omitempty"`
		}{"enrich", c.Recipe, c.Output, inputs, providers, c.MinConfidence, c.AutoRun, c.Refresh, c.Signal, c.Budget, c.When})
	case "ai":
		return json.Marshal(struct {
			Type      string        `json:"type"`
			Prompt    string        `json:"prompt"`
			WebSearch bool          `json:"webSearch"`
			Model     string        `json:"model,omitempty"`
			Effort    string        `json:"effort,omitempty"`
			Reasoning *bool         `json:"reasoning,omitempty"`
			Memory    bool          `json:"memory,omitempty"`
			Approve   bool          `json:"approve,omitempty"`
			AutoRun   bool          `json:"autoRun,omitempty"`
			Refresh   string        `json:"refresh,omitempty"`
			Signal    *SignalRule   `json:"signal,omitempty"`
			Budget    *float64      `json:"budget,omitempty"`
			When      *RunCondition `json:"when,omitempty"`
		}{"ai", c.Prompt, c.WebSearch, c.Model, c.Effort, c.reasoningJSON(), c.Memory, c.Approve, c.AutoRun, c.Refresh, c.Signal, c.Budget, c.When})
	case "http":
		headers := c.Headers
		if headers == nil {
			headers = []HTTPHeader{}
		}
		return json.Marshal(struct {
			Type    string        `json:"type"`
			Method  string        `json:"method"`
			URL     string        `json:"url"`
			Headers []HTTPHeader  `json:"headers"`
			Body    *string       `json:"body,omitempty"`
			Extract *string       `json:"extract,omitempty"`
			AutoRun bool          `json:"autoRun,omitempty"`
			Refresh string        `json:"refresh,omitempty"`
			Signal  *SignalRule   `json:"signal,omitempty"`
			Budget  *float64      `json:"budget,omitempty"`
			When    *RunCondition `json:"when,omitempty"`
		}{"http", c.Method, c.URL, headers, c.Body, optp(c.Extract), c.AutoRun, c.Refresh, c.Signal, c.Budget, c.When})
	case "lookup":
		return json.Marshal(struct {
			Type    string        `json:"type"`
			Table   string        `json:"table"`
			Key     string        `json:"key"`
			Match   string        `json:"match"`
			Return  string        `json:"return,omitempty"`
			Output  string        `json:"output"`
			AutoRun bool          `json:"autoRun,omitempty"`
			Refresh string        `json:"refresh,omitempty"`
			Signal  *SignalRule   `json:"signal,omitempty"`
			Budget  *float64      `json:"budget,omitempty"`
			When    *RunCondition `json:"when,omitempty"`
		}{"lookup", c.LookupTable, c.LookupKey, c.LookupMatch, c.LookupReturn, c.Output, c.AutoRun, c.Refresh, c.Signal, c.Budget, c.When})
	}
	return nil, fmt.Errorf("unknown column type %q", c.Type)
}

// UnmarshalJSON reads any column type's JSON.
func (c *ColumnConfig) UnmarshalJSON(b []byte) error {
	var r rawConfig
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	*c = ColumnConfig{
		Type: r.Type, Op: r.Op, Template: deref(r.Template), Source: deref(r.Source), ScoreRules: r.Rules,
		Recipe: r.Recipe, Output: deref(r.Output), Inputs: r.Inputs, Providers: r.Providers, MinConfidence: r.MinConfidence,
		Prompt: deref(r.Prompt), WebSearch: r.WebSearch != nil && *r.WebSearch, Model: r.Model, Effort: r.Effort,
		NoReasoning: r.Reasoning != nil && !*r.Reasoning, Memory: r.Memory, Approve: r.Approve,
		Method: r.Method, URL: deref(r.URL), Headers: r.Headers, Body: r.Body, Extract: deref(r.Extract),
		AutoRun: r.AutoRun, Refresh: r.Refresh, Signal: r.Signal, Budget: r.Budget, When: r.When,
		LookupTable: r.Table, LookupKey: r.Key, LookupMatch: r.Match, LookupReturn: r.Return,
	}
	return nil
}

// Column is one column of a table.
type Column struct {
	ID       string       `json:"id"`
	TableID  string       `json:"tableId"`
	Name     string       `json:"name"`
	Type     ColumnType   `json:"type"`
	Config   ColumnConfig `json:"config"`
	Position int          `json:"position"`
}

// CellStatus is idle, queued, running, done, empty or error.
type CellStatus = string

// Attempt is one provider tried in a waterfall.
type Attempt struct {
	Provider   string   `json:"provider"`
	Outcome    string   `json:"outcome"`
	Ms         float64  `json:"ms"`
	Cached     bool     `json:"cached,omitempty"`
	Credits    float64  `json:"credits"`
	Confidence *float64 `json:"confidence,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// CellMeta says where a value came from.
type CellMeta struct {
	Provider      string    `json:"provider,omitempty"`
	Attempts      []Attempt `json:"attempts,omitempty"`
	Credits       float64   `json:"credits,omitempty"`
	Confidence    *float64  `json:"confidence,omitempty"`
	LowConfidence bool      `json:"lowConfidence,omitempty"`
	Error         string    `json:"error,omitempty"`
	Sources       []string  `json:"sources,omitempty"`
	Raw           string    `json:"raw,omitempty"`
	UpdatedAt     string    `json:"updatedAt,omitempty"`
	Previous      string    `json:"previous,omitempty"`
	ChangedAt     string    `json:"changedAt,omitempty"`
	CheckedAt     string    `json:"checkedAt,omitempty"`
	RefreshError  string    `json:"refreshError,omitempty"`
	SignalAt      string    `json:"signalAt,omitempty"`
	// Reasoning is how an AI cell's model got to its answer, and PromptVersion the column's prompt
	// version that filled it.
	Reasoning     string `json:"reasoning,omitempty"`
	PromptVersion int    `json:"promptVersion,omitempty"`
	// Score is a lead score's rules and which of them this row passed.
	Score []ScorePart `json:"score,omitempty"`
	// Fields are the provider answer's other fields (an enrichment's company domain beside the
	// company name it filled, say).
	Fields map[string]string `json:"fields,omitempty"`
	// Proposal is a new answer waiting for approval (columns that ask before changing a value).
	Proposal *Proposal `json:"proposal,omitempty"`
	// Rejected is the last proposed answer someone rejected, so it isn't proposed again.
	Rejected string `json:"rejected,omitempty"`
}

// Proposal is an answer a run found, kept beside the cell's value until it is approved or rejected.
type Proposal struct {
	Value     string   `json:"value"`
	At        string   `json:"at"`
	Sources   []string `json:"sources,omitempty"`
	Reasoning string   `json:"reasoning,omitempty"`
}

// Cell is one value in a row. Value is nil when empty.
type Cell struct {
	Value  *string    `json:"value"`
	Status CellStatus `json:"status"`
	Meta   *CellMeta  `json:"meta,omitempty"`
}

// Str returns the cell's value, or "" when it has none.
func (c *Cell) Str() string {
	if c == nil || c.Value == nil {
		return ""
	}
	return *c.Value
}

// Text makes a done cell holding v.
func Text(v string) Cell { return Cell{Value: strp(v), Status: "done"} }

// Row is one row of a table; Cells is keyed by column id.
type Row struct {
	ID       string          `json:"id"`
	TableID  string          `json:"tableId"`
	Position int             `json:"position"`
	Cells    map[string]Cell `json:"cells"`
}

// Table is a table without its rows.
type Table struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
	RowCount  *int   `json:"rowCount,omitempty"`
}

// CellRun is one run, scheduled re-run or hand edit of a cell, kept for its history.
type CellRun struct {
	At       string   `json:"at"`
	Kind     string   `json:"kind"`
	Status   string   `json:"status"`
	Value    *string  `json:"value"`
	Provider string   `json:"provider,omitempty"`
	Credits  *float64 `json:"credits,omitempty"`
	Error    string   `json:"error,omitempty"`
	Ms       *float64 `json:"ms,omitempty"`
}

// reasoningJSON is the AI config's "reasoning": false when it is off, and nothing when on.
func (c ColumnConfig) reasoningJSON() *bool {
	if c.NoReasoning {
		f := false
		return &f
	}
	return nil
}

// SamePrompt says whether two AI configs ask the same thing: prompt, model, effort and web search.
func SamePrompt(a, b ColumnConfig) bool {
	return a.Prompt == b.Prompt && a.Model == b.Model && a.Effort == b.Effort && a.WebSearch == b.WebSearch
}
