package core

import (
	"math"
	"strconv"
	"strings"
)

// RunCondition limits a column to the rows that match it: all of its rules, or any of them.
type RunCondition struct {
	// Match is "all" or "any".
	Match string     `json:"match"`
	Rules []CondRule `json:"rules"`
}

// CondRule tests one column's value. Value is unused by is_empty and not_empty.
type CondRule struct {
	ColumnID string `json:"columnId"`
	Op       string `json:"op"`
	Value    string `json:"value,omitempty"`
}

// CondOps are the tests a rule can use, and whether each needs a value.
var CondOps = map[string]bool{
	"equals": true, "not_equals": true, "contains": true, "not_contains": true,
	"is_empty": false, "not_empty": false, "greater_than": true, "less_than": true,
}

// MaxCondRules is how many rules a run condition holds.
const MaxCondRules = 10

// CondNumber reads a number as people write it in a cell: "1,200", " 42 ", "3.5".
func CondNumber(s string) (float64, bool) {
	t := strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if t == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(t, 64)
	return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

func (r CondRule) matches(row Row) bool {
	cell := row.Cells[r.ColumnID]
	value := strings.TrimSpace(cell.Str())
	switch r.Op {
	case "is_empty":
		return value == ""
	case "not_empty":
		return value != ""
	case "equals":
		return strings.EqualFold(value, r.Value)
	case "not_equals":
		return !strings.EqualFold(value, r.Value)
	case "contains":
		return strings.Contains(strings.ToLower(value), strings.ToLower(r.Value))
	case "not_contains":
		return !strings.Contains(strings.ToLower(value), strings.ToLower(r.Value))
	case "greater_than", "less_than":
		n, ok := CondNumber(value)
		target, tok := CondNumber(r.Value)
		if !ok || !tok {
			return false
		}
		if r.Op == "greater_than" {
			return n > target
		}
		return n < target
	}
	return false
}

// Matches is true when the row passes the condition. A nil condition matches every row.
func (c *RunCondition) Matches(row Row) bool {
	if c == nil || len(c.Rules) == 0 {
		return true
	}
	any := c.Match == "any"
	for _, r := range c.Rules {
		if r.matches(row) == any {
			return any
		}
	}
	return !any
}

// Columns are the column ids the condition reads.
func (c *RunCondition) Columns() []string {
	if c == nil {
		return nil
	}
	out := make([]string, 0, len(c.Rules))
	for _, r := range c.Rules {
		out = append(out, r.ColumnID)
	}
	return out
}
