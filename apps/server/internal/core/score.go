package core

import (
	"math"
	"strconv"
)

// ScoreRule adds Points to a lead score when the row passes its test.
type ScoreRule struct {
	CondRule
	Points float64 `json:"points"`
}

// ScorePart is one rule of a score as a cell explains it: the rule in words, its points and
// whether this row passed it.
type ScorePart struct {
	Rule   string  `json:"rule"`
	Points float64 `json:"points"`
	Hit    bool    `json:"hit,omitempty"`
}

// MaxScoreRules is how many rules a lead score holds; MaxScorePoints bounds each rule's points.
const (
	MaxScoreRules  = 30
	MaxScorePoints = 10_000
)

// DescribeRule puts a rule in words with the column's name: Employees > 1000, Title contains "vp".
func DescribeRule(r CondRule, name string) string {
	q := strconv.Quote(r.Value)
	switch r.Op {
	case "equals":
		return name + " is " + q
	case "not_equals":
		return name + " is not " + q
	case "contains":
		return name + " contains " + q
	case "not_contains":
		return name + " doesn't contain " + q
	case "is_empty":
		return name + " is empty"
	case "not_empty":
		return name + " is filled"
	case "greater_than":
		return name + " > " + r.Value
	case "less_than":
		return name + " < " + r.Value
	}
	return name + " " + r.Op
}

// FormatPoints writes a score as people read it: 50, -15.5, never 1e+06.
func FormatPoints(n float64) string {
	v := math.Round(n*100) / 100
	if v == 0 {
		v = 0 // never "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// Score adds up the points of the rules the row passes, with every rule's part in order.
func Score(rules []ScoreRule, columns []Column, row Row) (float64, []ScorePart) {
	names := make(map[string]string, len(columns))
	for _, c := range columns {
		names[c.ID] = c.Name
	}
	total := 0.0
	parts := make([]ScorePart, len(rules))
	for i, r := range rules {
		name, ok := names[r.ColumnID]
		if !ok {
			name = "(deleted column)"
		}
		hit := r.matches(row)
		if hit {
			total += r.Points
		}
		parts[i] = ScorePart{Rule: DescribeRule(r.CondRule, name), Points: r.Points, Hit: hit}
	}
	return total, parts
}
