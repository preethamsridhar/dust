package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A source that can't be read (its key column renamed, its view deleted) must not empty the
// audience: rows and their own columns stay until it is fixed, and the note says why.
func TestAudienceKeepsRowsWhileASourceIsBroken(t *testing.T) {
	e := newAppEnv(t, "", nil)
	contacts := e.importAs("Contacts", contactsCSV)
	signals := e.importAs("Signals", signalsCSV)
	view := e.call("POST", "/tables/"+contacts.id+"/views", map[string]any{"name": "Leads", "view": map[string]any{
		"filters": []any{map[string]any{"columnId": contacts.col("Lifecycle"), "op": "equals", "value": "lead"}}}})
	made := e.call("POST", "/audiences", map[string]any{"name": "Hot", "key": "Email", "sources": []any{
		map[string]any{"tableId": contacts.id, "viewId": view.obj()["id"]}, map[string]any{"tableId": signals.id}}})
	if made.status != 201 {
		t.Fatal(made.status, made.text)
	}
	audID := made.obj()["id"].(string)
	before := e.audienceRows(audID)
	if len(before) != 4 || before["ada@acme.example"]["Lifecycle"] != "lead" {
		t.Fatal(before)
	}

	check := func(what, note string) {
		t.Helper()
		start := time.Now()
		res := e.call("POST", "/tables/"+audID+"/audience/refresh", nil)
		testutil.Within(t, what, time.Since(start), testutil.ColdCall)
		if res.status != 200 || !strings.Contains(res.text, note) || !strings.Contains(res.text, "no rows are removed until it's fixed") {
			t.Fatal(what, res.status, res.text)
		}
		if res.obj()["removed"].(float64) != 0 || res.obj()["rows"].(float64) != 4 {
			t.Fatal(what, res.text)
		}
		after := e.audienceRows(audID)
		if len(after) != 4 || after["ada@acme.example"]["Lifecycle"] != "lead" || after["alan@initech.example"]["Name"] != "Alan Turing" {
			t.Fatal(what, after)
		}
	}

	// The key column renamed in Signals: Grace and Katherine stay.
	if res := e.call("PATCH", "/tables/"+signals.id+"/columns/"+signals.col("email"), map[string]any{"name": "Work email"}); res.status != 200 {
		t.Fatal(res.status, res.text)
	}
	check("refresh with a renamed key column", "Signals has no Email column any more")
	if res := e.call("PATCH", "/tables/"+signals.id+"/columns/"+signals.col("email"), map[string]any{"name": "email"}); res.status != 200 {
		t.Fatal(res.status, res.text)
	}

	// The Leads view deleted: Ada and Alan stay, and their values aren't cleared.
	if res := e.call("DELETE", "/tables/"+contacts.id+"/views/"+view.obj()["id"].(string), nil); res.status != 204 {
		t.Fatal(res.status, res.text)
	}
	check("refresh with a deleted view", "a saved view of Contacts was deleted")
}
