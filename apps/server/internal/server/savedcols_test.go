package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// importNamed imports a CSV as a table and returns its id and column ids by name.
func (e *appEnv) importNamed(name, csv string) (string, map[string]string) {
	e.t.Helper()
	created := e.call("POST", "/tables/import?name="+name, csv)
	if created.status != 201 {
		e.t.Fatal(created.status, created.text)
	}
	id := created.obj()["id"].(string)
	cols := map[string]string{}
	for _, c := range e.call("GET", "/tables/"+id, nil).obj()["columns"].([]any) {
		cols[path(c, "name").(string)] = path(c, "id").(string)
	}
	return id, cols
}

func TestSavedColumns(t *testing.T) {
	e := newAppEnv(t, "", nil)
	src, cols := e.importNamed("Q1", "First name,Title,Employees,Website\nAda,VP Sales,1200,acme.example\n")
	score := e.call("POST", "/tables/"+src+"/columns", map[string]any{"name": "Fit score", "config": map[string]any{
		"type": "formula", "op": "score", "rules": []any{
			map[string]any{"columnId": cols["Title"], "op": "contains", "value": "VP", "points": 30},
			map[string]any{"columnId": cols["Employees"], "op": "greater_than", "value": "500", "points": 20},
		}}})
	opener := e.call("POST", "/tables/"+src+"/columns", map[string]any{"name": "Opener", "config": map[string]any{
		"type": "ai", "prompt": "Write one line to {{First name}} about {{Website}}. {{not a column}}", "webSearch": false,
		"when": map[string]any{"match": "all", "rules": []any{map[string]any{"columnId": cols["Title"], "op": "not_empty"}}}}})
	if score.status != 201 || opener.status != 201 {
		t.Fatal(score.text, opener.text)
	}

	t.Run("save a column: its inputs are kept by name", func(t *testing.T) {
		started := time.Now()
		res := e.call("POST", "/tables/"+src+"/columns/"+path(score.json, "id").(string)+"/save", map[string]any{})
		testutil.Within(t, "saving a column", time.Since(started), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "saved", res.json, map[string]any{"name": "Fit score", "type": "formula", "needs": []any{"Title", "Employees"},
			"config": map[string]any{"op": "score", "rules": []any{map[string]any{"columnId": "Title"}, map[string]any{"columnId": "Employees"}}}})
		res = e.call("POST", "/tables/"+src+"/columns/"+path(opener.json, "id").(string)+"/save", map[string]any{"name": "Personal opener"})
		// Template placeholders count only when they named a column.
		expectMatch(t, "saved AI", res.json, map[string]any{"name": "Personal opener", "type": "ai", "needs": []any{"Title", "First name", "Website"}})
		list := e.call("GET", "/saved-columns", nil).json.([]any)
		if len(list) != 2 || path(list[0], "name") != "Fit score" || path(list[1], "name") != "Personal opener" {
			t.Fatal(list)
		}
	})

	t.Run("saving again under the same name replaces it", func(t *testing.T) {
		e.call("POST", "/tables/"+src+"/columns/"+path(score.json, "id").(string)+"/save", map[string]any{"name": "fit SCORE"})
		if list := e.call("GET", "/saved-columns", nil).json.([]any); len(list) != 2 || path(list[0], "name") != "fit SCORE" {
			t.Fatal(list)
		}
	})

	t.Run("add it to another table: inputs found by name, or picked", func(t *testing.T) {
		dst, dcols := e.importNamed("Q2", "first name,Job title,Employees,Website\nGrace,VP Engineering,800,globex.example\n")
		list := e.call("GET", "/saved-columns", nil).json.([]any)
		scoreID, openerID := path(list[0], "id").(string), path(list[1], "id").(string)

		// Title has no column of that name here.
		res := e.call("POST", "/tables/"+dst+"/saved-columns/"+scoreID, map[string]any{})
		if res.status != 400 || !strings.Contains(res.text, "Pick a column for Title: this table has no column of that name.") {
			t.Fatal(res.status, res.text)
		}
		started := time.Now()
		res = e.call("POST", "/tables/"+dst+"/saved-columns/"+scoreID, map[string]any{"inputs": map[string]any{"Title": "Job title"}})
		testutil.Within(t, "adding a saved column", time.Since(started), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "score column", res.json, map[string]any{"name": "fit SCORE", "config": map[string]any{"rules": []any{
			map[string]any{"columnId": dcols["Job title"], "op": "contains", "value": "VP", "points": 30.0},
			map[string]any{"columnId": dcols["Employees"]},
		}}})
		// It computes like the original.
		snap := e.call("GET", "/tables/"+dst, nil).obj()
		if v := path(snap, "rows", 0, "cells", path(res.json, "id").(string), "value"); v != "50" {
			t.Fatal(v)
		}

		// The prompt's placeholders follow a picked column, by id or by name; names match case-insensitively.
		res = e.call("POST", "/tables/"+dst+"/saved-columns/"+openerID, map[string]any{"name": "Opener", "inputs": map[string]any{"Title": dcols["Job title"]}})
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "AI column", res.json, map[string]any{"name": "Opener", "config": map[string]any{
			"prompt": "Write one line to {{first name}} about {{Website}}. {{not a column}}",
			"when":   map[string]any{"rules": []any{map[string]any{"columnId": dcols["Job title"]}}},
		}})
		// The name is taken now.
		if res := e.call("POST", "/tables/"+dst+"/saved-columns/"+openerID, map[string]any{"name": "Opener", "inputs": map[string]any{"Title": "Job title"}}); res.status != 409 {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("POST", "/tables/"+dst+"/saved-columns/"+openerID, map[string]any{"name": "Opener 2", "inputs": map[string]any{"Title": "Nope"}}); res.status != 400 ||
			!strings.Contains(res.text, `Title: no column \"Nope\" in this table`) {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("delete; a deleted or unknown saved column is a 404", func(t *testing.T) {
		list := e.call("GET", "/saved-columns", nil).json.([]any)
		id := path(list[0], "id").(string)
		if res := e.call("DELETE", "/saved-columns/"+id, nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("DELETE", "/saved-columns/"+id, nil); res.status != 404 {
			t.Fatal(res.status)
		}
		if res := e.call("POST", "/tables/"+src+"/saved-columns/"+id, map[string]any{}); res.status != 404 {
			t.Fatal(res.status)
		}
		if list := e.call("GET", "/saved-columns", nil).json.([]any); len(list) != 1 {
			t.Fatal(list)
		}
	})

	t.Run("a text column has nothing to save", func(t *testing.T) {
		if res := e.call("POST", "/tables/"+src+"/columns/"+cols["Title"]+"/save", map[string]any{}); res.status != 400 || !strings.Contains(res.text, "Only enrichment, AI, HTTP, formula and lookup columns can be saved") {
			t.Fatal(res.status, res.text)
		}
	})
}
