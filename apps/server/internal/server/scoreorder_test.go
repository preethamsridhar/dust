package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A score left of the formula it reads still sees that formula's new value in the same recompute.
func TestScoreReadsAFormulaToItsRight(t *testing.T) {
	e := newAppEnv(t, "", nil)
	tb := e.importCSV("Order", "First name,Website\nAda,https://www.acme.io/x\nGrace,https://beta.dev\n")
	rule := func(col string) []any {
		return []any{map[string]any{"columnId": col, "op": "equals", "value": "acme.io", "points": 10}}
	}
	score := e.addColumn(tb.id, "Score", map[string]any{"type": "formula", "op": "score", "rules": rule(tb.col("Website"))})
	domain := e.domainColumn(tb) // to the right of Score
	if res := e.call("PATCH", "/tables/"+tb.id+"/columns/"+score, map[string]any{"config": map[string]any{"type": "formula", "op": "score", "rules": rule(domain)}}); res.status != 200 {
		t.Fatal(res.status, res.text)
	}
	expectMatch(t, "scores", e.byFirstName(tb, score), map[string]any{"Ada": map[string]any{"value": "10"}, "Grace": map[string]any{"value": "0"}})

	// Grace's site changes: her domain and then her score follow, in one edit.
	grace := e.rowOf(tb, "Grace")
	start := time.Now()
	if res := e.call("PATCH", "/tables/"+tb.id+"/rows/"+grace, map[string]any{"columnId": tb.col("Website"), "value": "https://acme.io"}); res.status != 200 {
		t.Fatal(res.status, res.text)
	}
	testutil.Within(t, "an edit with its formulas and score", time.Since(start), 100*time.Millisecond)
	expectMatch(t, "after", e.byFirstName(tb, score), map[string]any{"Grace": map[string]any{"value": "10"}})
}

func TestScorePointsHaveTwoDecimals(t *testing.T) {
	e := newAppEnv(t, "", nil)
	tb := e.importCSV("P", "First name\nAda\n")
	res := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "S", "config": map[string]any{"type": "formula", "op": "score", "rules": []any{
		map[string]any{"columnId": tb.col("First name"), "op": "not_empty", "points": 0.001},
	}}})
	if res.status != 400 || !strings.Contains(res.text, "2 decimals at most") {
		t.Fatal(res.status, res.text)
	}
}
