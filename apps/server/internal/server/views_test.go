package server

// Saved views: named search, filter, sort and hidden-column sets kept with the table, so anyone
// opening its link sees the same rows.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestSavedViews(t *testing.T) {
	t.Run("saves, lists, renames, updates and deletes a table's views, and the table's snapshot carries them", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		events := e.events(tb.id)
		email := tb.col("First name")
		view := map[string]any{
			"search":  "acme",
			"filters": []any{map[string]any{"columnId": email, "op": "not_empty", "value": ""}},
			"sort":    map[string]any{"columnId": tb.col("Last name"), "dir": "desc"},
			"hidden":  []any{tb.col("Website")},
		}
		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/views", map[string]any{"name": "  Has email  ", "view": view})
		testutil.Within(t, "saving a view", time.Since(start), 50*time.Millisecond)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "the saved view", res.obj(), map[string]any{"id": anyString, "tableId": tb.id, "name": "Has email", "view": view, "createdAt": anyString})
		id := res.obj()["id"].(string)
		second := e.call("POST", "/tables/"+tb.id+"/views", map[string]any{"name": "Everyone", "view": map[string]any{}})
		if second.status != 201 {
			t.Fatal(second.status, second.text)
		}
		// Missing parts are stored empty.
		expectMatch(t, "an empty view", second.obj()["view"], map[string]any{"search": "", "filters": []any{}, "sort": nil, "hidden": []any{}})

		start = time.Now()
		list := e.call("GET", "/tables/"+tb.id+"/views", nil)
		testutil.Within(t, "listing views", time.Since(start), 50*time.Millisecond)
		if len(list.list()) != 2 || path(list.list(), 0, "name") != "Has email" || path(list.list(), 1, "name") != "Everyone" {
			t.Fatal(list.text)
		}
		if snap := e.call("GET", "/tables/"+tb.id, nil).obj(); len(snap["views"].([]any)) != 2 {
			t.Fatal("snapshot views:", snap["views"])
		}

		upd := e.call("PATCH", "/tables/"+tb.id+"/views/"+id, map[string]any{"name": "With email", "view": map[string]any{"search": "globex"}})
		if upd.status != 200 {
			t.Fatal(upd.status, upd.text)
		}
		expectMatch(t, "after an update", upd.obj(), map[string]any{"name": "With email", "view": map[string]any{"search": "globex", "filters": []any{}, "hidden": []any{}}})
		// Only the name: the view stays.
		upd = e.call("PATCH", "/tables/"+tb.id+"/views/"+id, map[string]any{"name": "Globex"})
		expectMatch(t, "a rename keeps the view", upd.obj(), map[string]any{"name": "Globex", "view": map[string]any{"search": "globex"}})

		if res := e.call("DELETE", "/tables/"+tb.id+"/views/"+id, nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		if list := e.call("GET", "/tables/"+tb.id+"/views", nil); len(list.list()) != 1 {
			t.Fatal(list.text)
		}
		// Open tabs reload: one event per change (two saves, two updates, one delete).
		reloads := 0
		for _, ev := range events() {
			if ev.Type == "reload" {
				reloads++
			}
		}
		if reloads != 5 {
			t.Fatal("reload events:", reloads)
		}
	})

	t.Run("refuses bad views", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		base := "/tables/" + tb.id + "/views"
		if res := e.call("POST", base, map[string]any{"name": "Mine", "view": map[string]any{}}); res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		long := strings.Repeat("x", 81)
		for _, c := range []struct {
			body   map[string]any
			status int
			want   string
		}{
			{map[string]any{"view": map[string]any{}}, 400, "name is empty"},
			{map[string]any{"name": " ", "view": map[string]any{}}, 400, "name is empty"},
			{map[string]any{"name": long, "view": map[string]any{}}, 400, "name is too long (80 characters at most)"},
			{map[string]any{"name": "MINE", "view": map[string]any{}}, 409, "a view named MINE already exists"},
			{map[string]any{"name": "A", "view": "nope"}, 400, "view must be an object"},
			{map[string]any{"name": "A", "view": map[string]any{"search": 3}}, 400, "search must be text"},
			{map[string]any{"name": "A", "view": map[string]any{"filters": []any{map[string]any{"columnId": "c", "op": "smells_like", "value": ""}}}}, 400, "unknown filter smells_like"},
			{map[string]any{"name": "A", "view": map[string]any{"sort": map[string]any{"columnId": "c", "dir": "up"}}}, 400, "sort dir must be asc or desc"},
			{map[string]any{"name": "A", "view": map[string]any{"hidden": []any{1}}}, 400, "hidden must be a list of column ids"},
			{map[string]any{"name": "A", "view": map[string]any{"search": strings.Repeat("s", 501)}}, 400, "search is too long"},
		} {
			res := e.call("POST", base, c.body)
			if res.status != c.status || !strings.Contains(res.text, c.want) {
				t.Fatalf("%v: %d %s", c.body, res.status, res.text)
			}
		}
		if res := e.call("PATCH", base+"/view_nope", map[string]any{"name": "B"}); res.status != 404 {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("GET", "/tables/tbl_nope/views", nil); res.status != 404 {
			t.Fatal(res.status)
		}
		// A view of another table is not this table's.
		other := e.call("POST", "/tables", map[string]any{"name": "Other"}).obj()["id"].(string)
		mine := e.call("GET", base, nil).list()[0].(map[string]any)["id"].(string)
		if res := e.call("DELETE", "/tables/"+other+"/views/"+mine, nil); res.status != 404 {
			t.Fatal(res.status)
		}
	})

	t.Run("keeps at most 50 views a table, and they go with the table", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		for i := 0; i < MaxViews; i++ {
			if res := e.call("POST", "/tables/"+tb.id+"/views", map[string]any{"name": fmt.Sprint("View ", i), "view": map[string]any{}}); res.status != 201 {
				t.Fatal(i, res.status, res.text)
			}
		}
		if res := e.call("POST", "/tables/"+tb.id+"/views", map[string]any{"name": "One more", "view": map[string]any{}}); res.status != 409 || !strings.Contains(res.text, "50 views at most") {
			t.Fatal(res.status, res.text)
		}
		start := time.Now()
		if snap := e.call("GET", "/tables/"+tb.id, nil); len(snap.obj()["views"].([]any)) != MaxViews {
			t.Fatal("snapshot views")
		}
		testutil.Within(t, "a snapshot with 50 views", time.Since(start), 50*time.Millisecond)
		if res := e.call("DELETE", "/tables/"+tb.id, nil); res.status != 204 {
			t.Fatal(res.status)
		}
		var n int
		if err := e.store.DB.QueryRow("SELECT COUNT(*) FROM views").Scan(&n); err != nil || n != 0 {
			t.Fatal(n, err)
		}
	})
}
