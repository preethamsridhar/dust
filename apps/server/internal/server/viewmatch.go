package server

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

var numberLike = regexp.MustCompile(`(?i)^-?\d*\.?\d+(e-?\d+)?$`)

// viewNumber reads a value as the web app does: commas dropped, plain decimals only.
func viewNumber(s string) (float64, bool) {
	t := strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if t == "" || !numberLike.MatchString(t) {
		return 0, false
	}
	n, err := strconv.ParseFloat(t, 64)
	return n, err == nil
}

const recentChange = 7 * 24 * time.Hour

// MatchView is whether a row passes a view's search and filters, read exactly as the web app
// reads them (apps/web/src/lib/view.ts): incomplete filters and filters on deleted columns are
// ignored, and every other filter must match.
func MatchView(v ViewConfig, columns []core.Column, now time.Time) func(core.Row) bool {
	ids := make([]string, len(columns))
	has := make(map[string]bool, len(columns))
	for i, c := range columns {
		ids[i], has[c.ID] = c.ID, true
	}
	type filter struct {
		ViewFilter
		needle string
		target float64
	}
	var filters []filter
	for _, f := range v.Filters {
		if !has[f.ColumnID] {
			continue
		}
		fl := filter{ViewFilter: f, needle: strings.ToLower(strings.TrimSpace(f.Value))}
		switch f.Op {
		case "contains", "not_contains", "equals":
			if fl.needle == "" {
				continue
			}
		case "greater_than", "less_than":
			n, ok := viewNumber(f.Value)
			if !ok {
				continue
			}
			fl.target = n
		case "is_empty", "not_empty", "has_error", "low_confidence", "changed_recently":
		default:
			continue
		}
		filters = append(filters, fl)
	}
	search := strings.ToLower(strings.TrimSpace(v.Search))
	return func(r core.Row) bool {
		if search != "" {
			found := false
			for _, id := range ids {
				if c, ok := r.Cells[id]; ok && strings.Contains(strings.ToLower(c.Str()), search) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		for _, f := range filters {
			c, ok := r.Cells[f.ColumnID]
			value := ""
			if ok {
				value = c.Str()
			}
			var pass bool
			switch f.Op {
			case "contains":
				pass = strings.Contains(strings.ToLower(value), f.needle)
			case "not_contains":
				pass = !strings.Contains(strings.ToLower(value), f.needle)
			case "equals":
				pass = strings.ToLower(strings.TrimSpace(value)) == f.needle
			case "is_empty":
				pass = strings.TrimSpace(value) == ""
			case "not_empty":
				pass = strings.TrimSpace(value) != ""
			case "has_error":
				pass = ok && c.Status == "error"
			case "low_confidence":
				pass = ok && c.Meta != nil && c.Meta.LowConfidence && value != ""
			case "changed_recently":
				if ok && value != "" && c.Meta != nil && c.Meta.ChangedAt != "" {
					if at, err := time.Parse(time.RFC3339, c.Meta.ChangedAt); err == nil {
						pass = now.Sub(at) <= recentChange
					}
				}
			case "greater_than", "less_than":
				n, isNum := viewNumber(value)
				pass = isNum && ((f.Op == "greater_than" && n > f.target) || (f.Op == "less_than" && n < f.target))
			}
			if !pass {
				return false
			}
		}
		return true
	}
}
