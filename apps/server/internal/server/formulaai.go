package server

// The AI formula helper: a formula described in plain words, written by Claude, then checked the
// same way a saved formula is and tried on the first rows, so nothing is saved unchecked.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

const (
	maxFormulaDescription = 1000
	formulaTries          = 2
	formulaPreviewRows    = 5
)

const formulaGuide = `You write formula columns for Dust, a spreadsheet for lead lists. A formula is computed from
other columns of the same row. These are the only formulas Dust has:

- {"op": "domain", "source": COLUMN}: the domain of a URL or an email address (https://www.acme.io/x -> acme.io)
- {"op": "first_name", "source": COLUMN} / {"op": "last_name", "source": COLUMN}: from a full name
- {"op": "lower", "source": COLUMN}: lowercase; {"op": "trim", "source": COLUMN}: without surrounding spaces
- {"op": "template", "template": "..."}: text with {{Column name}} placeholders filled from the row
- {"op": "score", "rules": [{"column": COLUMN, "test": TEST, "value": "...", "points": N}, ...]}: a lead score,
  the sum of the points of the rules a row passes. TEST is one of equals, not_equals, contains, not_contains,
  is_empty, not_empty, greater_than, less_than; is_empty and not_empty take no value; greater_than and
  less_than take a number. Points are a non-zero number from -10000 to 10000; at most 30 rules.

COLUMN is a column name exactly as listed. Answer with one JSON object and nothing else:
{"formula": {...}, "explanation": "one plain sentence on what it gives"}`

// FormulaSuggestion is a checked formula, what it means, and what it gives on the first rows.
type FormulaSuggestion struct {
	Config      core.ColumnConfig `json:"config"`
	Explanation string            `json:"explanation"`
	Preview     []FormulaPreview  `json:"preview"`
	Tries       int               `json:"tries"`
}

// FormulaPreview is the formula's value on one row.
type FormulaPreview struct {
	RowID string `json:"rowId"`
	Value string `json:"value"`
}

func (a *app) suggestFormula(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	description, _ := body["description"].(string)
	self, _ := body["columnId"].(string)
	if self != "" {
		if c, _ := a.Store.GetColumn(self); c == nil || c.TableID != t.ID {
			return httpErr(400, "columnId: no such column in this table")
		}
	}
	s, _, err := a.ops.SuggestFormula(r.Context(), a.Settings, t.ID, description, self)
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, s)
}

// SuggestFormula asks Claude for a formula described in words and checks it like a saved one:
// once more with the problem when it doesn't check out, then an error (422). self is the column
// whose formula is being rewritten, left out of the columns the formula may read. It returns the
// columns the formula was checked against, so callers can name them.
func (d *Ops) SuggestFormula(ctx context.Context, settings *Settings, tableID, description, self string) (FormulaSuggestion, []core.Column, error) {
	description = strings.TrimSpace(description)
	if description == "" {
		return FormulaSuggestion{}, nil, httpErr(400, "describe the formula, e.g. \"the domain of the Website column\"")
	}
	if len([]rune(description)) > maxFormulaDescription {
		return FormulaSuggestion{}, nil, httpErr(400, "a description has 1,000 characters at most")
	}
	all, err := d.Store.ListColumns(tableID)
	if err != nil {
		return FormulaSuggestion{}, nil, err
	}
	columns := make([]core.Column, 0, len(all))
	for _, c := range all {
		if c.ID != self {
			columns = append(columns, c)
		}
	}
	if d.Runner.o.MakeResearcher == nil {
		return FormulaSuggestion{}, nil, httpErr(503, "AI is off on this server")
	}
	researcher, err := d.Runner.o.MakeResearcher(settings.AnthropicKey())
	if err != nil {
		return FormulaSuggestion{}, nil, httpErr(502, "%s (%s)", NoKeyMessage, err.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	names := make([]string, len(columns))
	for i, c := range columns {
		quoted, _ := json.Marshal(c.Name) // a string always marshals
		names[i] = string(quoted)
	}
	prompt := "The table's columns: " + strings.Join(names, ", ") + "\n\nThe formula wanted: " + description
	var problem string
	for try := 1; try <= formulaTries; try++ {
		ask := prompt
		if problem != "" {
			ask += "\n\nYour last answer didn't work: " + problem + ". Answer again with a formula that fixes it."
		}
		res, err := researcher.Research(ctx, ResearchRequest{Prompt: ask, System: formulaGuide, Model: settings.AIModel()})
		if err != nil {
			return FormulaSuggestion{}, nil, httpErr(502, "%s", err.Error())
		}
		cfg, explanation, err := readFormula(res.Text, columns)
		if err != nil {
			problem = err.Error()
			continue
		}
		rows, err := d.Store.ListRows(tableID)
		if err != nil {
			return FormulaSuggestion{}, nil, err
		}
		preview := []FormulaPreview{}
		for _, row := range rows[:min(len(rows), formulaPreviewRows)] {
			value := core.EvaluateFormula(cfg, columns, row)
			if cfg.Op == "score" {
				total, _ := core.Score(cfg.ScoreRules, columns, row)
				value = core.FormatPoints(total)
			}
			preview = append(preview, FormulaPreview{RowID: row.ID, Value: value})
		}
		return FormulaSuggestion{Config: cfg, Explanation: explanation, Preview: preview, Tries: try}, columns, nil
	}
	return FormulaSuggestion{}, nil, httpErr(422, "Couldn't turn that into a formula (%s). Try describing it differently, naming the columns to use.", problem)
}

// readFormula reads Claude's answer: the JSON object in it, with columns named by name (any
// case), checked as a saved formula would be.
func readFormula(text string, columns []core.Column) (core.ColumnConfig, string, error) {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return core.ColumnConfig{}, "", errors.New("the answer had no JSON object")
	}
	var answer struct {
		Formula     map[string]any `json:"formula"`
		Explanation string         `json:"explanation"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &answer); err != nil || answer.Formula == nil {
		return core.ColumnConfig{}, "", errors.New(`the answer wasn't {"formula": {...}, "explanation": "..."}`)
	}
	byName := map[string]string{}
	for _, c := range columns {
		byName[strings.ToLower(strings.TrimSpace(c.Name))] = c.ID
	}
	ref := func(v any) (string, error) {
		name, _ := v.(string)
		id, ok := byName[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			return "", fmt.Errorf("there is no column %q", name)
		}
		return id, nil
	}
	f := answer.Formula
	cfg := map[string]any{"type": "formula", "op": f["op"]}
	if f["template"] != nil {
		cfg["template"] = f["template"]
	}
	if f["source"] != nil {
		id, err := ref(f["source"])
		if err != nil {
			return core.ColumnConfig{}, "", err
		}
		cfg["source"] = id
	}
	if list, ok := f["rules"].([]any); ok {
		rules := []any{}
		for _, item := range list {
			rule, _ := item.(map[string]any)
			id, err := ref(rule["column"])
			if err != nil {
				return core.ColumnConfig{}, "", err
			}
			rules = append(rules, map[string]any{"columnId": id, "op": rule["test"], "value": rule["value"], "points": rule["points"]})
		}
		cfg["rules"] = rules
	}
	// A template names columns in {{ }}: each must exist.
	if tpl, ok := cfg["template"].(string); ok {
		for _, n := range core.TemplateRefs(tpl) {
			if _, err := ref(n); err != nil {
				return core.ColumnConfig{}, "", err
			}
		}
	}
	checked, err := ValidateColumnConfig(cfg, columns)
	if err != nil {
		return core.ColumnConfig{}, "", err
	}
	return checked, strings.TrimSpace(answer.Explanation), nil
}
