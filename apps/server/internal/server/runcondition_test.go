package server

// Run conditions: a column with a "when" runs only on rows that match it, whether run by hand,
// auto-run or a scheduled refresh. Rows that don't match are skipped without spending anything.

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestRunConditions(t *testing.T) {
	hunterEnv := func(t *testing.T) *appEnv {
		return newAppEnv(t, "", map[string]string{"HUNTER_API_KEY": "test-key"})
	}
	// when sets the email column's condition and auto-run.
	when := func(e *appEnv, tb emailTable, cond any, autoRun bool) response {
		return e.call("PATCH", "/tables/"+tb.id+"/columns/"+tb.emailID, map[string]any{"config": e.configWith(tb, map[string]any{"when": cond, "autoRun": autoRun})})
	}
	rule := func(col, op, value string) map[string]any {
		return map[string]any{"columnId": col, "op": op, "value": value}
	}

	t.Run("a condition is checked when saved and comes back as saved", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(false)
		first := tb.col("First name")
		for _, c := range []struct {
			cond any
			want string
		}{
			{"yes", "the run condition must be an object"},
			{map[string]any{"match": "some", "rules": []any{rule(first, "equals", "Ada")}}, "the run condition must match all or any of its rules"},
			{map[string]any{"rules": []any{}}, "a run condition needs at least one rule"},
			{map[string]any{"rules": []any{rule("col_gone", "equals", "Ada")}}, "a run condition's rule: pick a column"},
			{map[string]any{"rules": []any{rule(tb.emailID, "is_empty", "")}}, "a run condition can't use the column's own value"},
			{map[string]any{"rules": []any{rule(first, "sounds_like", "Ada")}}, "unknown run condition test: sounds_like"},
			{map[string]any{"rules": []any{rule(first, "greater_than", "many")}}, "greater_than needs a number"},
			{map[string]any{"rules": []any{rule(first, "equals", "")}}, "equals needs a value"},
			{map[string]any{"rules": []any{rule(first, "contains", strings.Repeat("x", 501))}}, "a rule's value is too long (500 characters at most)"},
			{map[string]any{"rules": func() []any {
				var rs []any
				for i := 0; i < 11; i++ {
					rs = append(rs, rule(first, "not_empty", ""))
				}
				return rs
			}()}, "a run condition has 10 rules at most"},
		} {
			if res := when(e, tb, c.cond, false); res.status != 400 || !strings.Contains(res.text, c.want) {
				t.Fatalf("%v: %d %s", c.cond, res.status, res.text)
			}
		}
		start := time.Now()
		res := when(e, tb, map[string]any{"rules": []any{rule(first, "equals", " Ada "), rule(tb.col("Last name"), "not_empty", "ignored")}}, false)
		testutil.Within(t, "saving a run condition", time.Since(start), 50*time.Millisecond)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "saved", e.column(tb.emailID)["config"].(map[string]any)["when"], map[string]any{
			"match": "all", "rules": []any{rule(first, "equals", "Ada"), map[string]any{"columnId": tb.col("Last name"), "op": "not_empty"}},
		})
		// A column used by a condition can't be deleted from under it.
		if res := e.call("DELETE", "/tables/"+tb.id+"/columns/"+first, nil); res.status != 409 || !strings.Contains(res.text, "used by: Email") {
			t.Fatal(res.status, res.text)
		}
		// Clearing it.
		if res := when(e, tb, nil, false); res.status != 200 || strings.Contains(res.text, `"when"`) {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("a run skips rows that don't match, without spending on them, and says how many", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(false)
		alan := e.addPerson(tb, "Alan", "Example", "https://acme.io")
		when(e, tb, map[string]any{"match": "any", "rules": []any{rule(tb.col("First name"), "equals", "ada"), rule(tb.col("Last name"), "contains", "examp")}}, false)
		start := time.Now()
		res := e.run(tb.id, tb.emailID, map[string]any{})
		testutil.Within(t, "a run with a condition over 4 rows", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "started", res.obj(), map[string]any{"queued": 2, "skipped": 2})
		if e.hunters() != 2 {
			t.Fatalf("%d Hunter calls for 2 matching rows", e.hunters())
		}
		expectMatch(t, "alan", e.cell(alan, tb.emailID), map[string]any{"value": "alan@acme.io", "status": "done"})
		for _, row := range must(e.store.ListRows(tb.id)) {
			first := row.Cells[tb.col("First name")]
			name := first.Str()
			if c, ok := row.Cells[tb.emailID]; (name == "Nobody" || name == "Grace") && ok && c.Status != "idle" {
				t.Fatalf("%s's cell was touched: %+v", name, c)
			}
		}
		// Nothing matches: nothing runs, and the answer says why.
		when(e, tb, map[string]any{"rules": []any{rule(tb.col("Website"), "contains", "nowhere.example")}}, false)
		expectMatch(t, "none match", e.run(tb.id, tb.emailID, map[string]any{"mode": "all"}).obj(), map[string]any{"queued": 0, "skipped": 4})
		if e.hunters() != 2 {
			t.Fatal("ran rows that don't match")
		}
	})

	t.Run("numbers compare as numbers, and a rule on a missing value doesn't match", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(false)
		size := e.addColumn(tb.id, "Employees", map[string]any{"type": "text"})
		for i, row := range must(e.store.ListRows(tb.id)) {
			if i < 2 {
				e.call("PATCH", "/tables/"+tb.id+"/rows/"+row.ID, map[string]any{"columnId": size, "value": []string{"1,200", "9"}[i]})
			}
		}
		when(e, tb, map[string]any{"rules": []any{rule(size, "greater_than", "100")}}, false)
		expectMatch(t, "big companies", e.run(tb.id, tb.emailID, map[string]any{}).obj(), map[string]any{"queued": 1, "skipped": 2})
	})

	t.Run("auto-run only runs new rows that match", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(false)
		if res := when(e, tb, map[string]any{"rules": []any{rule(tb.col("Website"), "contains", "acme")}}, true); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		start := time.Now()
		in := e.addPerson(tb, "Alan", "Turing", "acme.io")
		out := e.addPerson(tb, "Edsger", "Dijkstra", "other.example")
		e.runner.Wait(tb.emailID)
		testutil.Within(t, "new rows -> the matching one enriched", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "matching", e.cell(in, tb.emailID), map[string]any{"value": "alan@acme.io", "status": "done"})
		if c, ok := must(e.store.GetRow(out)).Cells[tb.emailID]; ok && c.Status != "idle" {
			t.Fatalf("a row outside the condition ran: %+v", c)
		}
	})

	t.Run("when the value a condition reads changes, auto-run fills rows that now match, and doesn't re-run the rest", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(false)
		ready := e.addColumn(tb.id, "Ready", map[string]any{"type": "text"})
		if res := when(e, tb, map[string]any{"rules": []any{rule(ready, "equals", "yes")}}, true); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		ada := ""
		for _, row := range must(e.store.ListRows(tb.id)) {
			if first := row.Cells[tb.col("First name")]; first.Str() == "Ada" {
				ada = row.ID
			}
		}
		start := time.Now()
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+ada, map[string]any{"columnId": ready, "value": "yes"})
		e.runner.Wait(tb.emailID)
		testutil.Within(t, "condition met -> enriched", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "ada", e.cell(ada, tb.emailID), map[string]any{"value": "ada@acme.io", "status": "done"})
		if e.hunters() != 1 {
			t.Fatalf("%d Hunter calls", e.hunters())
		}
		// Still matching after another edit to the condition's column: the value stands, no new spend.
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+ada, map[string]any{"columnId": ready, "value": "YES"})
		e.runner.Wait(tb.emailID)
		if e.hunters() != 1 {
			t.Fatalf("re-ran a filled row: %d Hunter calls", e.hunters())
		}
	})
}

func TestRunConditionsOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Accounts", "columns": []string{"Company", "Employees"}})
	e.call(c, "write_rows", map[string]any{"table": "Accounts", "rows": []any{map[string]any{"Company": "Acme", "Employees": "40"}, map[string]any{"Company": "Beta", "Employees": "12"}}})
	e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "Summary", "type": "ai", "ai": map[string]any{"prompt": "One line on {{Company}}", "web_search": false}})

	tables, _ := e.store.ListTables()
	cols, _ := e.store.ListColumns(tables[0].ID)
	col := cols[len(cols)-1]
	col.Config.When = &core.RunCondition{Match: "any", Rules: []core.CondRule{{ColumnID: cols[1].ID, Op: "greater_than", Value: "1000"}, {ColumnID: cols[0].ID, Op: "equals", Value: "Zeta"}}}
	if err := e.store.UpdateColumn(col.ID, nil, &col.Config); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	run := e.call(c, "run_column", map[string]any{"table": "Accounts", "column": "Summary"})
	testutil.Within(t, "a run whose condition matches no row, over MCP", time.Since(start), 100*time.Millisecond)
	expectMatch(t, "run", run, map[string]any{"column": "Summary", "queued": 0, "skipped_by_run_condition": 2})
	status := e.call(c, "run_status", map[string]any{"table": "Accounts"})
	expectMatch(t, "status", path(status["columns"], 0), map[string]any{"column": "Summary", "runs_only_when": `Employees > "1000" or Company is "Zeta"`})
}

func TestRunConditionFromMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Accounts", "columns": []string{"Company", "Employees"}})
	start := time.Now()
	e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "Summary", "type": "ai", "ai": map[string]any{"prompt": "One line on {{Company}}", "web_search": false},
		"only_when": map[string]any{"match": "any", "rules": []any{map[string]any{"column": "employees", "test": "greater_than", "value": "1000"}, map[string]any{"column": "Company", "test": "is_empty"}}}})
	testutil.Within(t, "add_column with a run condition", time.Since(start), 100*time.Millisecond)
	status := e.call(c, "run_status", map[string]any{"table": "Accounts"})
	expectMatch(t, "status", path(status["columns"], 0), map[string]any{"column": "Summary", "runs_only_when": `Employees > "1000" or Company is empty`})
	mustMatch(t, "bad test", e.fail(c, "add_column", map[string]any{"table": "Accounts", "name": "Other", "type": "ai", "ai": map[string]any{"prompt": "x {{Company}}"},
		"only_when": map[string]any{"rules": []any{map[string]any{"column": "Company", "test": "greater_than", "value": "lots"}}}}), `greater_than needs a number`)
	mustMatch(t, "unknown column", e.fail(c, "add_column", map[string]any{"table": "Accounts", "name": "Other", "type": "ai", "ai": map[string]any{"prompt": "x {{Company}}"},
		"only_when": map[string]any{"rules": []any{map[string]any{"column": "Revenue", "test": "is_empty"}}}}), `Revenue`)
}
