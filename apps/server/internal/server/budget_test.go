package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCreditBudget(t *testing.T) {
	// The Leads table plus four more people Hunter finds: five rows that cost 1 credit each
	// (Grace has no last name, Nobody isn't found, so those two cost nothing).
	setup := func(t *testing.T, autoRun bool, budget any) (*appEnv, emailTable) {
		e := newAppEnv(t, "", map[string]string{"HUNTER_API_KEY": "test-key"})
		e.runner.o.Concurrency = 1
		tb := e.newEmailTable(false)
		for _, first := range []string{"Alan", "Edsger", "Barbara", "Donald"} {
			e.addPerson(tb, first, "Example", "https://acme.io")
		}
		if budget != nil || autoRun {
			e.setBudget(tb, budget, autoRun)
		}
		return e, tb
	}

	t.Run("a run stops when the column reaches its budget, and the rows it didn't reach go back to idle", func(t *testing.T) {
		e, tb := setup(t, false, 2)
		events := e.events(tb.id)
		start := time.Now()
		res := e.run(tb.id, tb.emailID, map[string]any{})
		testutil.Within(t, "a run that stops at its budget", time.Since(start), time.Second)
		if res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		// Ada (1 credit), Grace (no call), Nobody (a free miss), Alan (1 credit): then it stops.
		if e.hunters() != 3 {
			t.Fatalf("%d Hunter calls past a 2-credit budget", e.hunters())
		}
		var last Event
		for _, ev := range events() {
			if ev.Type == "run" && ev.ColumnID == tb.emailID {
				last = ev
			}
		}
		if last.Running || last.Stopped != "budget" || last.Credits != 2 {
			t.Fatalf("final run event %+v", last)
		}
		expectMatch(t, "run event JSON", asJSON(last), map[string]any{"type": "run", "stopped": "budget", "credits": 2, "budget": 2})

		credits := e.call("GET", "/tables/"+tb.id+"/credits", nil).obj()
		expectMatch(t, "the run", path(credits, "runs", 0), map[string]any{"status": "budget", "credits": 2, "rows": 7})
		expectMatch(t, "the column", path(credits, "columns", tb.emailID), map[string]any{"credits": 2, "budget": 2})

		idle := 0
		for _, row := range must(e.store.ListRows(tb.id)) {
			switch c := row.Cells[tb.emailID]; c.Status {
			case "queued", "running":
				t.Fatalf("row %s left %s", row.ID, c.Status)
			case "", "idle":
				idle++
			}
		}
		if idle == 0 {
			t.Fatal("no row was left for later")
		}
	})

	t.Run("with 8 rows running at once, paid calls still stop at the budget", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"HUNTER_API_KEY": "test-key"})
		tb := e.newEmailTable(false)
		for i := range 20 {
			e.addPerson(tb, fmt.Sprintf("Person%d", i), "Example", "https://acme.io")
		}
		e.setBudget(tb, 2, false)
		start := time.Now()
		e.run(tb.id, tb.emailID, map[string]any{})
		testutil.Within(t, "a parallel run that stops at its budget", time.Since(start), time.Second)
		credits := e.call("GET", "/tables/"+tb.id+"/credits", nil).obj()
		expectMatch(t, "the column", path(credits, "columns", tb.emailID), map[string]any{"credits": 2, "budget": 2})
		if n := e.hunters(); n > 3 {
			t.Fatalf("%d paid calls past a 2-credit budget", n)
		}
	})

	t.Run("a column at its budget won't start; raising the budget lets it go on", func(t *testing.T) {
		e, tb := setup(t, false, 2)
		e.run(tb.id, tb.emailID, map[string]any{})

		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/columns/"+tb.emailID+"/run", map[string]any{})
		testutil.Within(t, "refusing a run over budget", time.Since(start), 100*time.Millisecond)
		if res.status != 409 || !strings.Contains(res.text, "Email has used its 2-credit budget") {
			t.Fatal(res.status, res.text)
		}
		if e.hunters() != 3 {
			t.Fatal(e.hunters())
		}

		e.setBudget(tb, 10, false)
		e.run(tb.id, tb.emailID, map[string]any{})
		if e.hunters() != 6 {
			t.Fatalf("%d Hunter calls after raising the budget", e.hunters())
		}
		credits := e.call("GET", "/tables/"+tb.id+"/credits", nil).obj()
		expectMatch(t, "the column", path(credits, "columns", tb.emailID), map[string]any{"credits": 5, "budget": 10})
		expectMatch(t, "the second run", path(credits, "runs", 0), map[string]any{"status": "done", "credits": 3})

		// No budget at all: nothing stops it.
		e.setBudget(tb, nil, false)
		if got := e.column(tb.emailID)["config"].(map[string]any)["budget"]; got != nil {
			t.Fatalf("budget still set: %v", got)
		}
	})

	t.Run("auto-run and scheduled re-runs stay inside the budget too", func(t *testing.T) {
		e, tb := setup(t, true, 1)
		for _, first := range []string{"Frances", "John"} {
			e.addPerson(tb, first, "Example", "https://acme.io")
		}
		deadline := time.Now().Add(time.Second)
		for e.hunters() < 1 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		e.runner.Wait(tb.emailID)
		time.Sleep(20 * time.Millisecond) // a second auto-run would have started by now
		e.runner.Wait(tb.emailID)
		if e.hunters() != 1 {
			t.Fatalf("%d Hunter calls on a 1-credit budget", e.hunters())
		}
		// A re-run now (as the schedule would start one) is refused the same way.
		if res := e.call("POST", "/tables/"+tb.id+"/columns/"+tb.emailID+"/refresh", nil); res.status != 409 || !strings.Contains(res.text, "1-credit budget") {
			t.Fatal(res.status, res.text)
		}
		if e.hunters() != 1 {
			t.Fatal(e.hunters())
		}
	})

	t.Run("a budget must be a positive number of credits", func(t *testing.T) {
		e, tb := setup(t, false, nil)
		for _, bad := range []any{0, -5, "ten", 1e9} {
			res := e.call("PATCH", "/tables/"+tb.id+"/columns/"+tb.emailID, map[string]any{"config": e.configWith(tb, map[string]any{"budget": bad})})
			if res.status != 400 || !strings.Contains(res.text, "budget") {
				t.Fatalf("budget %v: %d %s", bad, res.status, res.text)
			}
		}
		// Formula and text columns spend nothing, so they have no budget.
		if got := e.column(tb.domainID)["config"].(map[string]any)["budget"]; got != nil {
			t.Fatal(got)
		}
	})
}

// configWith is the email column's config with some fields changed.
func (e *appEnv) configWith(tb emailTable, changes map[string]any) map[string]any {
	cfg := e.column(tb.emailID)["config"].(map[string]any)
	for k, v := range changes {
		if v == nil {
			delete(cfg, k)
		} else {
			cfg[k] = v
		}
	}
	return cfg
}

// setBudget sets (or with nil clears) the email column's credit budget.
func (e *appEnv) setBudget(tb emailTable, budget any, autoRun bool) {
	e.t.Helper()
	res := e.call("PATCH", "/tables/"+tb.id+"/columns/"+tb.emailID, map[string]any{"config": e.configWith(tb, map[string]any{"budget": budget, "autoRun": autoRun})})
	if res.status != 200 {
		e.t.Fatal(res.status, res.text)
	}
}

// column is a column as the API returns it.
func (e *appEnv) column(id string) map[string]any {
	e.t.Helper()
	col, err := e.store.GetColumn(id)
	if err != nil || col == nil {
		e.t.Fatal(id, err)
	}
	return asJSON(col).(map[string]any)
}

func TestCreditBudgetOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Accounts", "columns": []string{"Company"}})
	e.call(c, "write_rows", map[string]any{"table": "Accounts", "rows": []any{map[string]any{"Company": "Acme"}}})
	e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "Summary", "type": "ai", "ai": map[string]any{"prompt": "One line on {{Company}}", "web_search": false}})

	// Give the column a 3-credit budget it has already spent.
	tables, _ := e.store.ListTables()
	cols, _ := e.store.ListColumns(tables[0].ID)
	col := cols[len(cols)-1]
	budget := 3.0
	col.Config.Budget = &budget
	if err := e.store.UpdateColumn(col.ID, nil, &col.Config); err != nil {
		t.Fatal(err)
	}
	run := store.ColumnRun{ID: store.NewID("run"), TableID: col.TableID, ColumnID: col.ID, Kind: "run", Status: "running", Rows: 1, ByProvider: map[string]float64{}, StartedAt: store.NowISO()}
	if err := e.store.StartColumnRun(run); err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddRunCredits(run.ID, col.TableID, col.ID, map[string]float64{"apollo": 3}); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	msg := e.fail(c, "run_column", map[string]any{"table": "Accounts", "column": "Summary"})
	testutil.Within(t, "refusing a run over budget over MCP", time.Since(start), 100*time.Millisecond)
	mustMatch(t, "refusal", msg, `Summary has used its 3-credit budget`)

	status := e.call(c, "run_status", map[string]any{"table": "Accounts"})
	expectMatch(t, "status", path(status["columns"], 0), map[string]any{"column": "Summary", "credits_spent": 3, "credit_budget": 3})
}
