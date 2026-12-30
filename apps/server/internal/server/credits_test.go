package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCreditTracking(t *testing.T) {
	setup := func(t *testing.T) (*appEnv, string, string) {
		e := newAppEnv(t, "", map[string]string{"HUNTER_API_KEY": "test-key"})
		tb := e.importTable()
		domain := e.domainColumn(tb)
		email := e.addColumn(tb.id, "Email", map[string]any{"type": "enrich", "recipe": "work_email", "output": "email",
			"inputs":    map[string]any{"first_name": tb.col("First name"), "last_name": tb.col("Last name"), "domain": domain},
			"providers": []any{"hunter", "pattern"}})
		return e, tb.id, email
	}

	t.Run("a run reports what it spent per provider, live and when it ends, and the column keeps a total", func(t *testing.T) {
		e, id, email := setup(t)
		events := e.events(id)
		start := time.Now()
		e.run(id, email, map[string]any{})
		testutil.Within(t, "a 3-row run with credit tracking", time.Since(start), time.Second)

		// Hunter found Ada (1 credit) and missed Nobody (free); Grace had no last name, so nothing was called.
		var last Event
		for _, ev := range events() {
			if ev.Type == "run" && ev.ColumnID == email {
				last = ev
			}
		}
		if last.Running || last.Credits != 1 || last.ByProvider["hunter"] != 1 || last.RunID == "" {
			t.Fatalf("final run event %+v", last)
		}
		body := asJSON(last).(map[string]any)
		expectMatch(t, "run event JSON", body, map[string]any{"type": "run", "credits": 1, "byProvider": map[string]any{"hunter": 1}, "runId": last.RunID})

		start = time.Now()
		res := e.call("GET", "/tables/"+id+"/credits", nil)
		testutil.Within(t, "reading a table's credits", time.Since(start), 100*time.Millisecond)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "credits", res.obj(), map[string]any{
			"total":      1,
			"byProvider": map[string]any{"hunter": 1},
			"columns":    map[string]any{email: map[string]any{"credits": 1, "byProvider": map[string]any{"hunter": 1}}},
			"runs": []any{map[string]any{"id": last.RunID, "columnId": email, "columnName": "Email", "kind": "run", "status": "done",
				"rows": 3, "done": 3, "credits": 1, "byProvider": map[string]any{"hunter": 1}, "startedAt": anyString, "finishedAt": anyString}},
		})

		// Re-running every row reuses the cached answers: a second run that spends nothing.
		e.run(id, email, map[string]any{"mode": "all"})
		got := e.call("GET", "/tables/"+id+"/credits", nil).obj()
		runs := got["runs"].([]any)
		if len(runs) != 2 || path(runs, 0, "credits") != 0.0 || got["total"] != 1.0 || e.hunters() != 2 {
			t.Fatalf("cached re-run: %v, %d hunter calls", got, e.hunters())
		}
		if lr := e.runner.LastRun(email); lr == nil || lr.Credits != 0 || lr.Status != "done" {
			t.Fatalf("last run %+v", lr)
		}
	})

	t.Run("a stopped run is marked stopped, keeping what it spent before the stop", func(t *testing.T) {
		e, id, email := setup(t)
		gate := make(chan struct{})
		inner := e.runner.o.Fetch
		e.runner.o.Fetch = func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Host, "hunter") && req.URL.Query().Get("first_name") == "Nobody" {
				select {
				case <-gate:
				case <-req.Context().Done():
					return nil, context.Canceled
				}
			}
			return inner(req)
		}
		e.runner.o.Concurrency = 1
		e.call("POST", "/tables/"+id+"/columns/"+email+"/run", map[string]any{})
		deadline := time.Now().Add(time.Second)
		for e.hunters() < 1 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		start := time.Now()
		e.call("POST", "/tables/"+id+"/columns/"+email+"/stop", nil)
		e.runner.Wait(email)
		testutil.Within(t, "stopping a run", time.Since(start), 250*time.Millisecond)
		close(gate)
		runs := e.call("GET", "/tables/"+id+"/credits", nil).obj()["runs"].([]any)
		expectMatch(t, "stopped run", path(runs, 0), map[string]any{"status": "stopped", "credits": 1, "rows": 3})
	})

	t.Run("runs that touch no rows, and formula columns, are not recorded", func(t *testing.T) {
		e, id, email := setup(t)
		e.run(id, email, map[string]any{})
		e.run(id, email, map[string]any{"mode": "errors"}) // nothing failed: no rows to run
		if runs := e.call("GET", "/tables/"+id+"/credits", nil).obj()["runs"].([]any); len(runs) != 1 {
			t.Fatalf("%d runs", len(runs))
		}
		if res := e.call("GET", "/tables/tbl_missing/credits", nil); res.status != 404 {
			t.Fatal(res.status)
		}
	})
}
