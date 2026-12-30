package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestColumnRunStatus(t *testing.T) {
	t.Run("a column's run status says whether it runs, how far it got, what it spent and how its cells stand", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"HUNTER_API_KEY": "test-key"})
		tb := e.newEmailTable(false)
		url := "/tables/" + tb.id + "/columns/" + tb.emailID + "/run"

		before := e.call("GET", url, nil)
		if before.status != 200 {
			t.Fatal(before.status, before.text)
		}
		expectMatch(t, "before any run", before.obj(), map[string]any{"running": false, "filled": 0, "errors": 0, "empty": 3})
		if before.obj()["last"] != nil {
			t.Fatal("a last run before any run")
		}

		e.run(tb.id, tb.emailID, map[string]any{})
		start := time.Now()
		after := e.call("GET", url, nil)
		testutil.Within(t, "reading a column's run status", time.Since(start), 50*time.Millisecond)
		// Ada is found (1 credit); Grace has no last name and Nobody isn't found.
		expectMatch(t, "after a run", after.obj(), map[string]any{
			"running": false, "filled": 1, "errors": 0, "empty": 2,
			"last": map[string]any{"status": "done", "rows": 3, "done": 3, "credits": 1, "byProvider": map[string]any{"hunter": 1}},
		})

		if res := e.call("GET", "/tables/"+tb.id+"/columns/col_missing/run", nil); res.status != 404 {
			t.Fatal(res.status)
		}
	})
}
