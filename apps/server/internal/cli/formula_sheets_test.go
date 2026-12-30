package cli

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestDescribeFormula(t *testing.T) {
	cols := []column{{ID: "c1", Name: "Title"}, {ID: "c2", Name: "Website"}}
	cases := map[string]formulaConfig{
		"score: +20 if Title contains VP; -5 if Website is empty": {Op: "score", Rules: []formulaRule{{ColumnID: "c1", Op: "contains", Value: "VP", Points: 20}, {ColumnID: "c2", Op: "is_empty", Points: -5}}},
		"domain of Website":        {Op: "domain", Source: "c2"},
		"first name of Title":      {Op: "first_name", Source: "c1"},
		"{{Title}} at {{Website}}": {Op: "template", Template: "{{Title}} at {{Website}}"},
	}
	start := time.Now()
	for want, cfg := range cases {
		if got := describeFormula(cfg, cols); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	testutil.Within(t, "describe 4 formulas", time.Since(start), 5*time.Millisecond)
}
