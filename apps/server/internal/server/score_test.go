package server

// Lead score columns: a formula that adds up points for the rules a row passes, and says per cell
// which rules counted.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Fictional people only.
const prospectsCSV = "First name,Employees,Title,Email\n" +
	"Ada,\"1,200\",VP Sales,ada@acme.example\n" +
	"Grace,40,Engineer,\n" +
	"Alan,,CTO,alan@initech.example\n"

func scoreRules(tb imported) []any {
	return []any{
		map[string]any{"columnId": tb.col("Employees"), "op": "greater_than", "value": "1000", "points": 30},
		map[string]any{"columnId": tb.col("Title"), "op": "contains", "value": "vp", "points": 20},
		map[string]any{"columnId": tb.col("Title"), "op": "equals", "value": "CTO", "points": 25},
		map[string]any{"columnId": tb.col("Email"), "op": "is_empty", "points": -10},
	}
}

func TestLeadScores(t *testing.T) {
	setup := func(t *testing.T) (*appEnv, imported, string) {
		e := newAppEnv(t, "", nil)
		tb := e.importCSV("Prospects", prospectsCSV)
		start := time.Now()
		id := e.addColumn(tb.id, "Score", map[string]any{"type": "formula", "op": "score", "rules": scoreRules(tb)})
		testutil.Within(t, "adding a score column to 3 rows", time.Since(start), 100*time.Millisecond)
		return e, tb, id
	}

	t.Run("adds up the points of the rules each row passes, and says which counted", func(t *testing.T) {
		e, tb, score := setup(t)
		expectMatch(t, "scores", e.byFirstName(tb, score), map[string]any{
			"Ada":   map[string]any{"value": "50", "status": "done"},
			"Grace": map[string]any{"value": "-10"},
			"Alan":  map[string]any{"value": "25"},
		})
		expectMatch(t, "ada's breakdown", e.byFirstName(tb, score)["Ada"], map[string]any{"meta": map[string]any{"provider": "score", "score": []any{
			map[string]any{"rule": "Employees > 1000", "points": 30.0, "hit": true},
			map[string]any{"rule": `Title contains "vp"`, "points": 20.0, "hit": true},
			map[string]any{"rule": `Title is "CTO"`, "points": 25.0},
			map[string]any{"rule": "Email is empty", "points": -10.0},
		}}})
		col := e.column(score)
		cfg := col["config"].(map[string]any)
		expectMatch(t, "config", cfg, map[string]any{"type": "formula", "op": "score"})
		expectMatch(t, "first rule", cfg["rules"].([]any)[0], map[string]any{"columnId": tb.col("Employees"), "op": "greater_than", "value": "1000", "points": 30.0})
	})

	t.Run("a row's score changes as soon as a cell it reads does", func(t *testing.T) {
		e, tb, score := setup(t)
		var grace string
		for _, r := range must(e.store.ListRows(tb.id)) {
			if c := r.Cells[tb.col("First name")]; c.Str() == "Grace" {
				grace = r.ID
			}
		}
		start := time.Now()
		res := e.call("PATCH", "/tables/"+tb.id+"/rows/"+grace, map[string]any{"columnId": tb.col("Employees"), "value": "5000"})
		testutil.Within(t, "edit -> new score", time.Since(start), 50*time.Millisecond)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "grace", e.cell(grace, score), map[string]any{"value": "20"})
	})

	t.Run("changing the rules rescores every row, and a score can't be typed over", func(t *testing.T) {
		e, tb, score := setup(t)
		rules := scoreRules(tb)
		rules[3].(map[string]any)["points"] = -15.5
		res := e.call("PATCH", "/tables/"+tb.id+"/columns/"+score, map[string]any{"config": map[string]any{"type": "formula", "op": "score", "rules": rules}})
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "rescored", e.byFirstName(tb, score), map[string]any{"Grace": map[string]any{"value": "-15.5"}, "Ada": map[string]any{"value": "50"}})
		row := must(e.store.ListRows(tb.id))[0]
		if res := e.call("PATCH", "/tables/"+tb.id+"/rows/"+row.ID, map[string]any{"columnId": score, "value": "99"}); res.status != 400 {
			t.Fatal("a score was typed over:", res.status, res.text)
		}
	})

	t.Run("rules are checked", func(t *testing.T) {
		e, tb, score := setup(t)
		rule := func(changes map[string]any) []any {
			r := map[string]any{"columnId": tb.col("Employees"), "op": "greater_than", "value": "10", "points": 5}
			for k, v := range changes {
				if v == nil {
					delete(r, k)
				} else {
					r[k] = v
				}
			}
			return []any{r}
		}
		many := make([]any, 31)
		for i := range many {
			many[i] = rule(nil)[0]
		}
		for want, rules := range map[string]any{
			"a lead score needs at least one rule":          []any{},
			"a lead score has 30 rules at most":             many,
			"a score rule: pick a column":                   rule(map[string]any{"columnId": "col_nope"}),
			"unknown score rule test: bigger":               rule(map[string]any{"op": "bigger"}),
			"greater_than needs a number":                   rule(map[string]any{"value": "lots"}),
			"each rule needs points: a number other than 0": rule(map[string]any{"points": 0}),
			"points are between -10,000 and 10,000":         rule(map[string]any{"points": 20000}),
		} {
			res := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "S2", "config": map[string]any{"type": "formula", "op": "score", "rules": rules}})
			if res.status != 400 || !strings.Contains(res.text, want) {
				t.Fatal(want, res.status, res.text)
			}
		}
		if res := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "S2", "config": map[string]any{"type": "formula", "op": "score", "rules": rule(map[string]any{"points": nil})}}); res.status != 400 || !strings.Contains(res.text, "each rule needs points") {
			t.Fatal(res.status, res.text)
		}
		res := e.call("PATCH", "/tables/"+tb.id+"/columns/"+score, map[string]any{"config": map[string]any{"type": "formula", "op": "score", "rules": rule(map[string]any{"columnId": score})}})
		if res.status != 400 || !strings.Contains(res.text, "a score can't use its own value") {
			t.Fatal(res.status, res.text)
		}
		// A column a score reads can't be deleted from under it.
		if res := e.call("DELETE", "/tables/"+tb.id+"/columns/"+tb.col("Title"), nil); res.status != 409 || !strings.Contains(res.text, "used by: Score") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("scores 10,000 rows with 10 rules in well under a second", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		var b strings.Builder
		b.WriteString("First name,Employees,Title,Email\n")
		for i := range 10_000 {
			fmt.Fprintf(&b, "P%d,%d,%s,%s\n", i, i%3000, []string{"VP Sales", "Engineer", "CTO"}[i%3], []string{"", "p@acme.example"}[i%2])
		}
		tb := e.importCSV("Big", b.String())
		rules := []any{}
		for i := range 10 {
			rules = append(rules, map[string]any{"columnId": tb.col("Employees"), "op": "greater_than", "value": fmt.Sprint(i * 250), "points": 1})
		}
		start := time.Now()
		score := e.addColumn(tb.id, "Score", map[string]any{"type": "formula", "op": "score", "rules": rules})
		t.Log("scoring 10,000 rows:", time.Since(start))
		testutil.Within(t, "scoring 10,000 rows", time.Since(start), 800*time.Millisecond)
		row := must(e.store.ListRows(tb.id))[2999]
		expectMatch(t, "2,999 employees passes every rule", e.cell(row.ID, score), map[string]any{"value": "10"})
	})
}

func TestLeadScoresOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Prospects", "columns": []string{"Name", "Employees", "Title"}})
	e.call(c, "write_rows", map[string]any{"table": "Prospects", "rows": []any{
		map[string]any{"Name": "Ada", "Employees": "1200", "Title": "VP Sales"},
		map[string]any{"Name": "Grace", "Employees": "40", "Title": "Engineer"},
	}})
	start := time.Now()
	added := e.call(c, "add_column", map[string]any{"table": "Prospects", "name": "Fit", "type": "formula", "formula": map[string]any{"op": "score", "rules": []any{
		map[string]any{"column": "employees", "test": "greater_than", "value": "1000", "points": 30},
		map[string]any{"column": "Title", "test": "contains", "value": "VP", "points": 20},
	}}})
	testutil.Within(t, "adding a score over MCP", time.Since(start), 100*time.Millisecond)
	expectMatch(t, "added", added, map[string]any{"name": "Fit"})
	desc := e.call(c, "describe_table", map[string]any{"table": "Prospects"})
	if s := desc["columns"].([]any)[3].(map[string]any)["scores"]; s != `+30 if Employees > 1000; +20 if Title contains "VP"` {
		t.Fatal(s)
	}
	rows := e.call(c, "read_rows", map[string]any{"table": "Prospects", "columns": []string{"Name", "Fit"}})
	if s := string(must(json.Marshal(rows))); !strings.Contains(s, `"Fit":"50"`) {
		t.Fatal(s)
	}
	mustMatch(t, "bad rule", e.fail(c, "add_column", map[string]any{"table": "Prospects", "name": "Bad", "type": "formula", "formula": map[string]any{"op": "score", "rules": []any{
		map[string]any{"column": "Title", "test": "contains", "value": "VP"},
	}}}), "points")
}
