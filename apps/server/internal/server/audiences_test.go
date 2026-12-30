package server

// Audiences: a table kept in step with the rows of other tables (each narrowed by a saved view),
// merged on a key column, refreshed on its own when a source changes.

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const contactsCSV = "Email,Name,Lifecycle\nada@acme.example,Ada Lovelace,lead\ngrace@globex.example,Grace Hopper,customer\nalan@initech.example,Alan Turing,lead\n"
const signalsCSV = "email,Name,Job change\nGRACE@globex.example,G. Hopper,New role: CTO\nkat@umbrella.example,Katherine Johnson,New role: VP Ops\n,No Email,ignored\n"

func (e *appEnv) importAs(name, csv string) imported {
	e.t.Helper()
	created := e.call("POST", "/tables/import?name="+name, csv)
	if created.status != 201 {
		e.t.Fatal(created.status, created.text)
	}
	id := created.obj()["id"].(string)
	snap := e.call("GET", "/tables/"+id, nil).obj()
	cols := map[string]string{}
	for _, c := range snap["columns"].([]any) {
		cols[path(c, "name").(string)] = path(c, "id").(string)
	}
	return imported{id, snap, cols}
}

// audienceRows is the audience's rows as column name -> value, by email.
func (e *appEnv) audienceRows(id string) map[string]map[string]string {
	e.t.Helper()
	snap := e.call("GET", "/tables/"+id, nil).obj()
	names := map[string]string{}
	for _, c := range snap["columns"].([]any) {
		names[path(c, "id").(string)] = path(c, "name").(string)
	}
	out := map[string]map[string]string{}
	for _, r := range snap["rows"].([]any) {
		row := map[string]string{}
		for colID, cell := range r.(map[string]any)["cells"].(map[string]any) {
			if v, ok := cell.(map[string]any)["value"].(string); ok {
				row[names[colID]] = v
			}
		}
		out[strings.ToLower(row["Email"])] = row
	}
	return out
}

func eventually(t *testing.T, what string, within time.Duration, ok func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !ok() {
		if time.Since(start) > within {
			t.Fatalf("%s: not within %v", what, within)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return time.Since(start)
}

func TestAudiences(t *testing.T) {
	e := newAppEnv(t, "", nil)
	contacts := e.importAs("Contacts", contactsCSV)
	signals := e.importAs("Signals", signalsCSV)
	view := e.call("POST", "/tables/"+contacts.id+"/views", map[string]any{"name": "Leads", "view": map[string]any{
		"filters": []any{map[string]any{"columnId": contacts.col("Lifecycle"), "op": "equals", "value": "lead"}}}})
	if view.status != 201 {
		t.Fatal(view.status, view.text)
	}
	viewID := view.obj()["id"].(string)

	t.Run("checks what it is given", func(t *testing.T) {
		for _, tc := range []struct {
			body map[string]any
			want string
		}{
			{map[string]any{"name": "X", "key": "Email", "sources": []any{}}, "Pick at least one source table"},
			{map[string]any{"name": "X", "key": "Email", "sources": []any{map[string]any{"tableId": "tbl_nope"}}}, "no table tbl_nope"},
			{map[string]any{"name": "X", "key": "Email", "sources": []any{map[string]any{"tableId": contacts.id, "viewId": "view_nope"}}}, "Contacts has no saved view view_nope"},
			{map[string]any{"name": "X", "key": "Phone", "sources": []any{map[string]any{"tableId": contacts.id}}}, "Contacts has no column Phone to match rows on"},
			{map[string]any{"name": "X", "key": "", "sources": []any{map[string]any{"tableId": contacts.id}}}, "Name the column rows are matched on"},
		} {
			if res := e.call("POST", "/audiences", tc.body); res.status != 400 || !strings.Contains(res.text, tc.want) {
				t.Fatal(tc.want, res.status, res.text)
			}
		}
	})

	var audID string
	t.Run("merges the sources on the key, the first source's values first, and skips rows without a key", func(t *testing.T) {
		start := time.Now()
		res := e.call("POST", "/audiences", map[string]any{"name": "Hot leads", "key": "email", "sources": []any{
			map[string]any{"tableId": contacts.id, "viewId": viewID}, map[string]any{"tableId": signals.id}}})
		testutil.Within(t, "creating and filling a small audience", time.Since(start), 250*time.Millisecond)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		audID = res.obj()["id"].(string)
		expectMatch(t, "created", res.obj(), map[string]any{"name": "Hot leads", "audience": map[string]any{"key": "email", "rows": 4.0, "added": 4.0}})
		rows := e.audienceRows(audID)
		if len(rows) != 4 || rows["ada@acme.example"]["Name"] != "Ada Lovelace" || rows["ada@acme.example"]["Lifecycle"] != "lead" ||
			rows["grace@globex.example"]["Name"] != "G. Hopper" || rows["grace@globex.example"]["Job change"] != "New role: CTO" ||
			rows["kat@umbrella.example"]["Job change"] != "New role: VP Ops" || rows["alan@initech.example"] == nil {
			t.Fatal(rows)
		}
		// Grace isn't a lead, so only Signals has her: its "email" column fills Email.
		expectMatch(t, "audience info", e.call("GET", "/tables/"+audID+"/audience", nil).obj(), map[string]any{"key": "email",
			"sources": []any{map[string]any{"tableId": contacts.id, "viewId": viewID, "tableName": "Contacts", "viewName": "Leads"}, map[string]any{"tableId": signals.id, "tableName": "Signals"}}})
		// The table's snapshot says it is an audience, so the app can show where its rows come from.
		expectMatch(t, "snapshot", e.call("GET", "/tables/"+audID, nil).obj()["audience"], map[string]any{"key": "email", "rows": 4.0,
			"sources": []any{map[string]any{"tableName": "Contacts", "viewName": "Leads"}, map[string]any{"tableName": "Signals"}}})
		if a, ok := e.call("GET", "/tables/"+contacts.id, nil).obj()["audience"]; !ok || a != nil {
			t.Fatal("a plain table's snapshot:", a, ok)
		}
		if res := e.call("GET", "/tables/"+contacts.id+"/audience", nil); res.status != 404 {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("stays live: a source change shows up in the audience on its own, and its own columns are kept", func(t *testing.T) {
		notes := e.addColumn(audID, "Notes", map[string]any{"type": "text"})
		snap := e.call("GET", "/tables/"+audID, nil).obj()
		for _, r := range snap["rows"].([]any) {
			id := r.(map[string]any)["id"].(string)
			if res := e.call("PATCH", "/tables/"+audID+"/rows/"+id, map[string]any{"columnId": notes, "value": "call back"}); res.status >= 300 {
				t.Fatal(res.status, res.text)
			}
		}

		// Ada stops being a lead: she leaves; Alan's name changes; a new lead arrives.
		crows := e.call("GET", "/tables/"+contacts.id, nil).obj()["rows"].([]any)
		e.call("PATCH", "/tables/"+contacts.id+"/rows/"+path(crows[0], "id").(string), map[string]any{"columnId": contacts.col("Lifecycle"), "value": "customer"})
		e.call("PATCH", "/tables/"+contacts.id+"/rows/"+path(crows[2], "id").(string), map[string]any{"columnId": contacts.col("Name"), "value": "A. M. Turing"})
		e.call("POST", "/tables/"+contacts.id+"/rows", map[string]any{"values": map[string]any{contacts.col("Email"): "hedy@wave.example", contacts.col("Name"): "Hedy Lamarr", contacts.col("Lifecycle"): "lead"}})

		took := eventually(t, "the audience following its sources", 3*time.Second, func() bool {
			rows := e.audienceRows(audID)
			return rows["ada@acme.example"] == nil && rows["hedy@wave.example"] != nil && rows["alan@initech.example"]["Name"] == "A. M. Turing"
		})
		testutil.Within(t, "a source change reaching the audience", took, 2*time.Second)
		rows := e.audienceRows(audID)
		if len(rows) != 4 || rows["alan@initech.example"]["Notes"] != "call back" || rows["hedy@wave.example"]["Notes"] != "" {
			t.Fatal(rows)
		}

		// A value cleared in the source is cleared in the audience too.
		srows := e.call("GET", "/tables/"+signals.id, nil).obj()["rows"].([]any)
		e.call("PATCH", "/tables/"+signals.id+"/rows/"+path(srows[1], "id").(string), map[string]any{"columnId": signals.col("Job change"), "value": nil})
		eventually(t, "a cleared value", 3*time.Second, func() bool { return e.audienceRows(audID)["kat@umbrella.example"]["Job change"] == "" })
	})

	t.Run("refreshes on demand, can't take itself as a source, and goes back to a plain table", func(t *testing.T) {
		res := e.call("POST", "/tables/"+audID+"/audience/refresh", nil)
		expectMatch(t, "refresh", res.obj(), map[string]any{"rows": 4.0, "added": 0.0, "removed": 0.0})
		if res := e.call("PUT", "/tables/"+audID+"/audience", map[string]any{"key": "Email", "sources": []any{map[string]any{"tableId": audID}}}); res.status != 400 || !strings.Contains(res.text, "An audience can't be its own source") {
			t.Fatal(res.status, res.text)
		}
		other := e.call("POST", "/audiences", map[string]any{"name": "Downstream", "key": "Email", "sources": []any{map[string]any{"tableId": audID}}})
		if other.status != 201 {
			t.Fatal(other.status, other.text)
		}
		if res := e.call("PUT", "/tables/"+audID+"/audience", map[string]any{"key": "Email", "sources": []any{map[string]any{"tableId": other.obj()["id"]}}}); res.status != 400 || !strings.Contains(res.text, "Downstream already takes its rows from Hot leads") {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("DELETE", "/tables/"+audID+"/audience", nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		crows := e.call("GET", "/tables/"+contacts.id, nil).obj()["rows"].([]any)
		e.call("DELETE", "/tables/"+contacts.id+"/rows", map[string]any{"ids": []any{path(crows[2], "id")}})
		time.Sleep(900 * time.Millisecond)
		if rows := e.audienceRows(audID); rows["alan@initech.example"] == nil {
			t.Fatal("a plain table changed with its old source", rows)
		}

		// Downstream still takes its rows from Hot leads, which can't be deleted from under it.
		if res := e.call("DELETE", "/tables/"+audID, nil); res.status != 409 || !strings.Contains(res.text, "Downstream takes its rows from this table: edit or stop that audience first") {
			t.Fatal(res.status, res.text)
		}
		e.call("DELETE", "/tables/"+other.obj()["id"].(string)+"/audience", nil)
		if res := e.call("DELETE", "/tables/"+audID, nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
	})
}
