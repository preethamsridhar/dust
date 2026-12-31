package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type emailTable struct {
	imported
	domainID, emailID string
}

// newEmailTable is the Leads table + Domain formula + a Hunter email column.
func (e *appEnv) newEmailTable(autoRun bool) emailTable {
	tb := e.importTable()
	domain := e.domainColumn(tb)
	res := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "Email", "config": map[string]any{
		"type": "enrich", "recipe": "work_email", "output": "email",
		"inputs":    map[string]any{"first_name": tb.col("First name"), "last_name": tb.col("Last name"), "domain": domain},
		"providers": []any{"hunter"}, "autoRun": autoRun,
	}})
	if res.status != 201 {
		e.t.Fatal(res.status, res.text)
	}
	if got, _ := path(res.json, "config", "autoRun").(bool); got != autoRun {
		e.t.Fatal(res.text)
	}
	return emailTable{tb, domain, res.obj()["id"].(string)}
}

func (e *appEnv) addPerson(tb emailTable, first, last, site string) string {
	added := e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"values": map[string]any{tb.col("First name"): first, tb.col("Last name"): last, tb.col("Website"): site}})
	if added.status != 201 {
		e.t.Fatal(added.status, added.text)
	}
	return path(added.json, 0, "id").(string)
}

func testAutoRun(t *testing.T, hunterEnv func(*testing.T) *appEnv) {
	t.Run("auto-run on new and changed rows > enriches a row added through the API without anyone pressing run", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(true)
		start := time.Now()
		row := e.addPerson(tb, "Alan", "Turing", "acme.io")
		e.runner.Wait(tb.emailID)
		expectMatch(t, "cell", e.cell(row, tb.emailID), map[string]any{"value": "alan@acme.io", "status": "done"})
		testutil.Within(t, "new row -> enriched cell", time.Since(start), 500*time.Millisecond)
	})

	t.Run("auto-run on new and changed rows > leaves new rows alone when the column isn't set to auto-run", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(false)
		row := e.addPerson(tb, "Alan", "Turing", "acme.io")
		e.runner.Wait(tb.emailID)
		if e.hunters() != 0 || statusOf(e.cell(row, tb.emailID)) != "idle" {
			t.Fatal(e.hunters(), e.cell(row, tb.emailID))
		}
	})

	t.Run("auto-run on new and changed rows > doesn't queue blank rows (no 'missing input' noise, no spend)", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(true)
		start := time.Now()
		added := e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"count": 3}).list()
		testutil.Within(t, "add 3 rows", time.Since(start), testutil.ColdCall)
		e.runner.Wait(tb.emailID)
		if e.hunters() != 0 {
			t.Fatal(e.hunters())
		}
		for _, r := range added {
			if s := statusOf(e.cell(path(r, "id").(string), tb.emailID)); s != "idle" {
				t.Fatal(s)
			}
		}
	})

	t.Run("auto-run on new and changed rows > fills a blank row once its inputs are typed in, then re-runs when an input changes", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(true)
		row := path(e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"count": 1}).json, 0, "id").(string)
		edit := func(name, value string) {
			e.call("PATCH", "/tables/"+tb.id+"/rows/"+row, map[string]any{"columnId": tb.col(name), "value": value})
		}
		edit("First name", "Alan")
		edit("Last name", "Turing")
		if e.hunters() != 0 {
			t.Fatal("ran without a domain")
		}
		start := time.Now()
		edit("Website", "https://www.acme.io/about")
		e.runner.Wait(tb.emailID)
		testutil.Within(t, "edit -> enriched cell", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "cell", e.cell(row, tb.emailID), map[string]any{"value": "alan@acme.io"})
		// Changing the website changes the Domain formula, which re-runs the email.
		edit("Website", "globex.io")
		e.runner.Wait(tb.emailID)
		expectMatch(t, "cell", e.cell(row, tb.emailID), map[string]any{"value": "alan@globex.io"})
		if e.hunters() != 2 {
			t.Fatal(e.hunters())
		}
		// An edit that doesn't touch the inputs doesn't spend anything.
		notes := e.addColumn(tb.id, "Notes", map[string]any{"type": "text"})
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+row, map[string]any{"columnId": notes, "value": "met at a conference"})
		e.runner.Wait(tb.emailID)
		if e.hunters() != 2 {
			t.Fatal(e.hunters())
		}
	})

	t.Run("auto-run on new and changed rows > never overwrites a value someone typed in by hand", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(true)
		row := e.addPerson(tb, "Alan", "Turing", "acme.io")
		e.runner.Wait(tb.emailID)
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+row, map[string]any{"columnId": tb.emailID, "value": "alan.t@acme.io"})
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+row, map[string]any{"columnId": tb.col("Website"), "value": "globex.io"})
		e.runner.Wait(tb.emailID)
		expectMatch(t, "cell", e.cell(row, tb.emailID), map[string]any{"value": "alan.t@acme.io"})
		if e.hunters() != 1 {
			t.Fatal(e.hunters())
		}
	})

	t.Run("auto-run on new and changed rows > chains: an auto-run AI column runs once the email it reads is found", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(true)
		ai := e.addColumn(tb.id, "Research", map[string]any{"type": "ai", "prompt": "Who is {{Email}}?", "webSearch": false, "autoRun": true})
		start := time.Now()
		e.addPerson(tb, "Alan", "Turing", "acme.io")
		e.runner.Wait(tb.emailID)
		e.runner.Wait(ai)
		testutil.Within(t, "row -> email -> AI", time.Since(start), 500*time.Millisecond)
		if len(e.prompts) != 1 || e.prompts[0].Prompt != "Who is alan@acme.io?" {
			t.Fatalf("%+v", e.prompts)
		}
	})

	t.Run("auto-run on new and changed rows > queues rows that arrive while the column is already running", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.newEmailTable(true)
		names := []string{"Ann", "Bob", "Cat"}
		ids := make([]string, 3)
		var wg sync.WaitGroup
		for i, n := range names {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ids[i] = e.addPerson(tb, n, "X", "acme.io")
			}()
		}
		wg.Wait()
		for i := 0; i < 5 && e.runner.Status(tb.emailID).Running; i++ {
			e.runner.Wait(tb.emailID)
		}
		for i, n := range names {
			expectMatch(t, n, e.cell(ids[i], tb.emailID), map[string]any{"value": strings.ToLower(n) + "@acme.io", "status": "done"})
		}
	})
}

func testRowsAndHTTP(t *testing.T) {
	t.Run("adding rows from scripts and webhooks > accepts values keyed by column name (any case) as well as column id", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"values": map[string]any{"first name": "Alan", tb.col("Last name"): "Turing", "WEBSITE": "acme.io"}})
		testutil.Within(t, "add row", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		cells := path(res.json, 0, "cells")
		if path(cells, tb.col("First name"), "value") != "Alan" || path(cells, tb.col("Last name"), "value") != "Turing" || path(cells, tb.col("Website"), "value") != "acme.io" {
			t.Fatal(res.text)
		}
	})

	t.Run("adding rows from scripts and webhooks > rejects unknown columns and computed columns instead of silently dropping data", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		bad := e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"values": map[string]any{"Phone": "555"}})
		if bad.status != 400 || !strings.Contains(bad.obj()["error"].(string), "unknown column: Phone") {
			t.Fatal(bad.status, bad.text)
		}
		f := e.domainColumn(tb)
		computed := e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"values": map[string]any{f: "x.io"}})
		if computed.status != 400 || !strings.Contains(computed.obj()["error"].(string), "Domain is a formula") {
			t.Fatal(computed.status, computed.text)
		}
	})

	secretEnv := func(t *testing.T) *appEnv {
		return newAppEnv(t, "", map[string]string{"DUST_SECRET_EXAMPLE_KEY": "k-123"})
	}
	httpCol := func(e *appEnv, id string, extra map[string]any) response {
		cfg := map[string]any{"type": "http", "method": "GET", "url": "https://api.example.com/company?domain={{Domain}}",
			"headers": []any{map[string]any{"name": "X-Api-Key", "value": "{{secret:EXAMPLE_KEY}}"}}, "extract": "company.employees"}
		for k, v := range extra {
			cfg[k] = v
		}
		return e.call("POST", "/tables/"+id+"/columns", map[string]any{"name": "Employees", "config": cfg})
	}

	t.Run("HTTP request columns > calls the API once per row, extracts the field, and explains each cell", func(t *testing.T) {
		e := secretEnv(t)
		tb := e.importTable()
		e.domainColumn(tb)
		c := httpCol(e, tb.id, nil)
		if c.status != 201 || c.obj()["type"] != "http" {
			t.Fatal(c.status, c.text)
		}
		id := c.obj()["id"].(string)
		start := time.Now()
		if s := e.run(tb.id, id, map[string]any{}).status; s != 202 {
			t.Fatal(s)
		}
		testutil.Within(t, "3 rows through a local API", time.Since(start), 500*time.Millisecond)
		rows := e.rows(tb.id)
		expectMatch(t, "row 1", path(rows, 0, "cells", id), map[string]any{"value": "42", "status": "done", "meta": map[string]any{"provider": "http", "sources": []string{"https://api.example.com/company?domain=acme.io"}}})
		expectMatch(t, "row 3", path(rows, 2, "cells", id), map[string]any{"status": "error", "meta": map[string]any{"error": re(`HTTP 404.*unknown company`)}})
	})

	t.Run("HTTP request columns > sends secrets from the server environment, and never stores or returns them", func(t *testing.T) {
		e := secretEnv(t)
		tb := e.importTable()
		e.domainColumn(tb)
		id := httpCol(e, tb.id, map[string]any{"extract": "auth"}).obj()["id"].(string)
		e.run(tb.id, id, map[string]any{})
		snap := e.call("GET", "/tables/"+tb.id, nil)
		// The fake API echoes the key back as the value, proving it was sent...
		rows := must(e.store.ListRows(tb.id))
		if v := rows[0].Cells[id]; v.Value == nil || *v.Value != "k-123" {
			t.Fatal(v)
		}
		// ...but the column config only ever holds the reference.
		col := must(e.store.GetColumn(id))
		if b, _ := json.Marshal(col.Config); strings.Contains(string(b), "k-123") {
			t.Fatal(string(b))
		}
		if b, _ := json.Marshal(snap.obj()["columns"]); strings.Contains(string(b), "k-123") {
			t.Fatal("secret in columns")
		}
		for _, r := range snap.obj()["rows"].([]any) {
			if b, _ := json.Marshal(path(r, "cells", id, "meta", "sources")); strings.Contains(string(b), "k-123") {
				t.Fatal("secret in sources")
			}
		}
		meta := e.call("GET", "/meta", nil)
		if strings.Contains(meta.text, "k-123") {
			t.Fatal("secret in meta")
		}
		expectMatch(t, "secrets", meta.obj()["secrets"], []string{"EXAMPLE_KEY"})
	})

	t.Run("HTTP request columns > rejects unsafe or broken configs with readable errors", func(t *testing.T) {
		e := secretEnv(t)
		tb := e.importTable()
		bad := func(extra map[string]any) string {
			s, _ := httpCol(e, tb.id, extra).obj()["error"].(string)
			return s
		}
		start := time.Now()
		checks := []struct {
			extra map[string]any
			want  string
		}{
			{map[string]any{"url": "ftp://x.example/{{Website}}"}, "http:// or https://"},
			{map[string]any{"url": "{{Website}}"}, "http:// or https://"},
			{map[string]any{"method": "TRACE"}, "method"},
			{map[string]any{"headers": []any{map[string]any{"name": "Bad Header", "value": "x"}}}, "header name"},
			{map[string]any{"extract": "a..b"}, "extract path"},
			{map[string]any{"url": "https://api.example.com/{{Nope}}"}, `no column named "Nope"`},
		}
		for _, c := range checks {
			if got := bad(c.extra); !strings.Contains(got, c.want) {
				t.Fatalf("%v: %q", c.extra, got)
			}
		}
		testutil.Within(t, "6 rejected configs", time.Since(start), testutil.ColdCall)
	})

	t.Run("HTTP request columns > auto-runs on new rows like any other enrichment column", func(t *testing.T) {
		e := secretEnv(t)
		tb := e.importTable()
		e.domainColumn(tb)
		id := httpCol(e, tb.id, map[string]any{"autoRun": true}).obj()["id"].(string)
		start := time.Now()
		row := path(e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"values": map[string]any{"Website": "https://acme.io"}}).json, 0, "id").(string)
		e.runner.Wait(id)
		testutil.Within(t, "new row -> HTTP cell", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "cell", e.cell(row, id), map[string]any{"value": "42"})
	})

	t.Run("trying an HTTP column before saving it > runs the request on the first row that has the inputs and shows the raw answer", func(t *testing.T) {
		e := secretEnv(t)
		tb := e.importTable()
		e.domainColumn(tb)
		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/http-preview", map[string]any{"config": map[string]any{"type": "http", "method": "GET",
			"url": "https://api.example.com/company?domain={{Domain}}", "headers": []any{}, "extract": "company.name"}})
		testutil.Within(t, "preview", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "preview", res.json, map[string]any{"value": "Acme Rockets", "url": "https://api.example.com/company?domain=acme.io", "rowLabel": "Row 1"})
		var raw any
		_ = json.Unmarshal([]byte(res.obj()["raw"].(string)), &raw)
		expectMatch(t, "raw", raw, map[string]any{"company": map[string]any{"employees": 42}})
		if n := len(must(e.store.ListColumns(tb.id))); n != 4 {
			t.Fatal(n) // nothing was saved
		}
	})

	t.Run("trying an HTTP column before saving it > explains errors instead of failing the request", func(t *testing.T) {
		e := secretEnv(t)
		tb := e.importTable()
		res := e.call("POST", "/tables/"+tb.id+"/http-preview", map[string]any{"config": map[string]any{"type": "http", "method": "GET", "url": "http://127.0.0.1:8787/api/settings", "headers": []any{}}})
		if res.status != 200 || !strings.Contains(fmt.Sprint(res.obj()["error"]), "private or local") {
			t.Fatal(res.status, res.text)
		}
		if s := e.call("POST", "/tables/"+tb.id+"/http-preview", map[string]any{"config": map[string]any{"type": "http", "method": "GET", "url": "nope"}}).status; s != 400 {
			t.Fatal(s)
		}
	})
}

type refreshTable struct {
	imported
	colID, domainID string
	rows            []core.Row
}

func (e *appEnv) refreshTable(refresh any) refreshTable {
	tb := e.importTable()
	domain := e.domainColumn(tb)
	cfg := map[string]any{"type": "http", "method": "GET", "url": "https://api.example.com/company?domain={{Domain}}", "headers": []any{}, "extract": "company.employees"}
	if refresh != nil {
		cfg["refresh"] = refresh
	}
	col := e.addColumn(tb.id, "Employees", cfg)
	e.run(tb.id, col, map[string]any{})
	return refreshTable{tb, col, domain, must(e.store.ListRows(tb.id))}
}

func (r refreshTable) cell(e *appEnv, i int) any { return e.cell(r.rows[i].ID, r.colID) }

// tick runs the scheduler once and waits for what it started.
func (e *appEnv) tick() ([]string, time.Duration) {
	start := time.Now()
	ran := e.scheduler.Tick()
	for _, id := range ran {
		e.runner.Wait(id)
	}
	return ran, time.Since(start)
}

func testSchedules(t *testing.T, hunterEnv func(*testing.T) *appEnv) {
	t.Run("scheduled re-runs > saves the schedule and reports when the next run is", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		if must(e.store.GetColumn(tb.colID)).Config.Refresh != "daily" {
			t.Fatal("not saved")
		}
		start := time.Now()
		snap := e.call("GET", "/tables/"+tb.id, nil)
		testutil.Within(t, "snapshot", time.Since(start), testutil.ColdCall)
		expectMatch(t, "refresh", path(snap.json, "refresh", tb.colID), map[string]any{"every": "daily", "lastAt": "2026-12-29T09:00:00.000Z", "nextAt": "2026-12-30T09:00:00.000Z"})
	})

	t.Run("scheduled re-runs > re-runs nothing before it's due", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		before := e.companyCalls()
		e.advance(23 * hour)
		if ran, _ := e.tick(); len(ran) != 0 {
			t.Fatal(ran)
		}
		if e.companyCalls() != before || path(tb.cell(e, 0), "meta", "checkedAt") != nil {
			t.Fatal("re-ran early")
		}
	})

	t.Run("scheduled re-runs > re-runs the column when due and records what changed", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		expectMatch(t, "first", tb.cell(e, 0), map[string]any{"value": "42"})
		e.setWorld(58, false)
		e.advance(24 * hour)
		ran, d := e.tick()
		if len(ran) != 1 || ran[0] != tb.colID {
			t.Fatal(ran)
		}
		testutil.Within(t, "due check + 3-row re-run", d, 500*time.Millisecond)
		expectMatch(t, "re-run", tb.cell(e, 0), map[string]any{"value": "58", "status": "done", "meta": map[string]any{"previous": "42", "changedAt": anyString, "checkedAt": anyString}})
		// Next run is a full interval after this one, not a catch-up loop.
		if ran, _ := e.tick(); len(ran) != 0 {
			t.Fatal(ran)
		}
		e.advance(24 * hour)
		e.tick()
		// Same value again: the last change is kept, so filters on "changed" still find it.
		expectMatch(t, "kept", path(tb.cell(e, 0), "meta"), map[string]any{"previous": "42"})
	})

	t.Run("scheduled re-runs > keeps good values when the API is down during a re-run", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		e.setWorld(42, true)
		e.advance(24 * hour)
		e.tick()
		expectMatch(t, "kept", tb.cell(e, 0), map[string]any{"value": "42", "status": "done", "meta": map[string]any{"refreshError": re("HTTP 503")}})
	})

	t.Run("scheduled re-runs > never re-runs a value typed in by hand, or a row missing its inputs", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+tb.rows[0].ID, map[string]any{"columnId": tb.colID, "value": "1000"})
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+tb.rows[1].ID, map[string]any{"columnId": tb.col("Website"), "value": ""})
		before := e.companyCalls()
		e.advance(24 * hour)
		e.tick()
		expectMatch(t, "typed", tb.cell(e, 0), map[string]any{"value": "1000"})
		if n := e.companyCalls() - before; n != 1 { // only row 3 (beta.dev)
			t.Fatal(n)
		}
	})

	t.Run("scheduled re-runs > asks paid providers again instead of answering from the 30-day cache", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.importTable()
		domain := e.domainColumn(tb)
		email := e.addColumn(tb.id, "Email", map[string]any{"type": "enrich", "recipe": "work_email", "output": "email",
			"inputs":    map[string]any{"first_name": tb.col("First name"), "last_name": tb.col("Last name"), "domain": domain},
			"providers": []any{"hunter"}, "refresh": "weekly"})
		e.run(tb.id, email, map[string]any{})
		first := e.hunters()
		if first == 0 {
			t.Fatal("no calls")
		}
		e.advance(7 * 24 * hour)
		_, d := e.tick()
		testutil.Within(t, "weekly re-run", d, 500*time.Millisecond)
		if e.hunters() != first*2 {
			t.Fatal(e.hunters())
		}
	})

	t.Run("scheduled re-runs > feeds changes on to formulas that read the column", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		label := e.addColumn(tb.id, "Label", map[string]any{"type": "formula", "op": "template", "template": "{{Employees}} people"})
		e.setWorld(99, false)
		e.advance(24 * hour)
		e.tick()
		if v := path(e.cell(tb.rows[0].ID, label), "value"); v != "99 people" {
			t.Fatal(v)
		}
	})

	t.Run("scheduled re-runs > starts counting from when the schedule is turned on, and stops when it's turned off", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable(nil)
		e.advance(30 * 24 * hour)
		cfg := asJSON(must(e.store.GetColumn(tb.colID)).Config).(map[string]any)
		cfg["refresh"] = "hourly"
		e.call("PATCH", "/tables/"+tb.id+"/columns/"+tb.colID, map[string]any{"config": cfg})
		if ran, _ := e.tick(); len(ran) != 0 { // not immediately: it was just turned on
			t.Fatal(ran)
		}
		e.advance(hour)
		if ran, _ := e.tick(); len(ran) != 1 || ran[0] != tb.colID {
			t.Fatal(ran)
		}
		delete(cfg, "refresh")
		e.call("PATCH", "/tables/"+tb.id+"/columns/"+tb.colID, map[string]any{"config": cfg})
		e.advance(10 * hour)
		if ran, _ := e.tick(); len(ran) != 0 {
			t.Fatal(ran)
		}
	})

	t.Run("scheduled re-runs > catches up once after downtime, from what's saved in the database", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.refreshTable("daily")
		e.advance(5 * 24 * hour) // the server was off for days
		fresh := &Scheduler{Store: e.store, Runner: e.runner, Now: e.clock}
		if ran := fresh.Tick(); len(ran) != 1 || ran[0] != tb.colID {
			t.Fatal(ran)
		}
		e.runner.Wait(tb.colID)
		if ran := fresh.Tick(); len(ran) != 0 {
			t.Fatal(ran)
		}
	})

	t.Run("scheduled re-runs > rejects an unknown schedule", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.importTable()
		bad := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "X", "config": map[string]any{"type": "ai", "prompt": "hi {{Website}}", "webSearch": false, "refresh": "every minute"}})
		if bad.status != 400 || !strings.Contains(bad.obj()["error"].(string), "refresh") {
			t.Fatal(bad.status, bad.text)
		}
	})

	t.Run("scheduled re-runs > checks 300 scheduled columns that aren't due in under 30 ms", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.importTable()
		for i := range 300 {
			must(e.store.AddColumn(tb.id, fmt.Sprintf("AI %d", i), core.ColumnConfig{Type: "ai", Prompt: "{{Website}}", Refresh: "daily"}))
		}
		e.scheduler.Tick() // first sight: starts their clocks
		ran, d := testutil.Fastest(5, e.scheduler.Tick)
		if len(ran) != 0 {
			t.Fatal(ran)
		}
		testutil.Within(t, "300-column due check", d, 30*time.Millisecond)
	})
}

func testSignals(t *testing.T) {
	type watchedTable struct {
		imported
		colID string
	}
	watched := func(e *appEnv, signal map[string]any) watchedTable {
		if signal == nil {
			signal = map[string]any{"when": "changed"}
		}
		tb := e.importTable()
		e.domainColumn(tb)
		col := e.addColumn(tb.id, "Employees", map[string]any{"type": "http", "method": "GET", "url": "https://api.example.com/company?domain={{Domain}}",
			"headers": []any{}, "extract": "company.employees", "refresh": "daily", "signal": signal})
		e.run(tb.id, col, map[string]any{})
		return watchedTable{tb, col}
	}
	nextDay := func(e *appEnv) {
		e.advance(24 * hour)
		e.tick()
		e.signals.Flush()
	}
	feed := func(e *appEnv, q string) []any { return e.call("GET", "/signals"+q, nil).list() }

	t.Run("signals > records a change from a scheduled re-run and posts it to the webhook", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		saved := e.call("PUT", "/settings", map[string]any{"signalWebhook": "https://hooks.example.com/services/T0/B0/s3cretpath"})
		if saved.obj()["signalWebhook"] != "hooks.example.com" {
			t.Fatal(saved.text)
		}
		if strings.Contains(e.call("GET", "/meta", nil).text, "s3cretpath") {
			t.Fatal("webhook path leaked")
		}
		w := watched(e, nil)
		if len(feed(e, "")) != 0 {
			t.Fatal("the first run is a baseline, not news")
		}
		e.setWorld(58, false)
		start := time.Now()
		nextDay(e)
		testutil.Within(t, "re-run -> signal stored and delivered", time.Since(start), 500*time.Millisecond)
		items := feed(e, "")
		if len(items) != 2 { // both acme.io rows changed; the 404 row stays an error
			t.Fatal(items)
		}
		var ada any
		for _, i := range items {
			if path(i, "rowLabel") == "Ada Lovelace" {
				ada = i
			}
		}
		expectMatch(t, "ada", ada, map[string]any{"tableName": "Leads", "columnName": "Employees", "rowLabel": "Ada Lovelace", "previous": "42", "value": "58", "delivery": "sent"})
		if len(e.webhooks) != 2 {
			t.Fatal(e.webhooks)
		}
		var texts []string
		for _, h := range e.webhooks {
			texts = append(texts, h["text"].(string))
		}
		if !strings.Contains(strings.Join(texts, " | "), "Ada Lovelace") || !strings.Contains(texts[0], "42 → 58") {
			t.Fatal(texts)
		}
		expectMatch(t, "payload", e.webhooks[0]["signal"], map[string]any{"table": "Leads", "column": "Employees", "previous": "42", "value": "58"})
		row := must(e.store.ListRows(w.id))[0]
		if path(e.cell(row.ID, w.colID), "meta", "signalAt") == nil {
			t.Fatal("no signalAt")
		}
	})

	t.Run("signals > only fires past the growth threshold", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		watched(e, map[string]any{"when": "increased", "minChangePct": 50})
		e.setWorld(58, false) // +38%
		nextDay(e)
		if len(feed(e, "")) != 0 {
			t.Fatal("fired under the threshold")
		}
		e.setWorld(90, false) // +55% on 58
		nextDay(e)
		var got []string
		for _, s := range feed(e, "") {
			got = append(got, fmt.Sprint(path(s, "previous"), "->", path(s, "value")))
		}
		if strings.Join(got, ",") != "58->90,58->90" {
			t.Fatal(got)
		}
	})

	t.Run("signals > stays quiet without a rule, without a change, and on ordinary runs", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		w := watched(e, nil)
		nextDay(e) // same value
		e.setWorld(77, false)
		e.run(w.id, w.colID, map[string]any{"mode": "all"}) // a manual re-run, not a scheduled one
		e.signals.Flush()
		if len(feed(e, "")) != 0 || len(e.webhooks) != 0 {
			t.Fatal("fired")
		}
	})

	t.Run("signals > streams each signal to open tabs", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		w := watched(e, nil)
		events := e.events(w.id)
		e.setWorld(60, false)
		nextDay(e)
		n := 0
		for _, ev := range events() {
			if ev.Type == "signal" {
				n++
			}
		}
		if n != 2 {
			t.Fatal(n)
		}
	})

	t.Run("signals > refuses to post signals to a private address, but still records them", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		e.call("PUT", "/settings", map[string]any{"signalWebhook": "https://hooks.internal.example/x"})
		watched(e, nil)
		e.setWorld(61, false)
		nextDay(e)
		items := feed(e, "")
		if len(items) == 0 || !re(`failed: .*private or local`)(path(items, 0, "delivery")) || len(e.webhooks) != 0 {
			t.Fatal(items, e.webhooks)
		}
	})

	t.Run("signals > records a failed delivery", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		e.call("PUT", "/settings", map[string]any{"signalWebhook": "https://hooks-down.example.com/x"})
		watched(e, nil)
		e.setWorld(62, false)
		nextDay(e)
		if d := path(feed(e, ""), 0, "delivery"); !re(`failed: .*500`)(d) {
			t.Fatal(d)
		}
	})

	t.Run("signals > an unreachable webhook isn't quoted back: its URL is often the secret", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		e.call("PUT", "/settings", map[string]any{"signalWebhook": "https://hooks-unreachable.example.com/services/T000/B000/s3cretpath"})
		watched(e, nil)
		e.setWorld(63, false)
		start := time.Now()
		nextDay(e)
		testutil.Within(t, "a day of signals with an unreachable webhook", time.Since(start), testutil.ColdCall)
		d, _ := path(feed(e, ""), 0, "delivery").(string)
		if !strings.HasPrefix(d, "failed: ") || strings.Contains(d, "s3cretpath") || !strings.Contains(d, "connection refused") {
			t.Fatal(d)
		}
	})

	t.Run("signals > rejects a webhook that isn't an http(s) URL", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		bad := e.call("PUT", "/settings", map[string]any{"signalWebhook": "ftp://hooks.example.com/x"})
		if bad.status != 400 || !strings.Contains(bad.obj()["error"].(string), "webhook") {
			t.Fatal(bad.status, bad.text)
		}
	})

	t.Run("signals > 'Refresh now' re-runs a column at once, with change tracking and signals", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		w := watched(e, nil)
		e.setWorld(70, false)
		start := time.Now()
		res := e.call("POST", "/tables/"+w.id+"/columns/"+w.colID+"/refresh", map[string]any{})
		if res.status != 202 || res.obj()["queued"] != 3.0 {
			t.Fatal(res.status, res.text)
		}
		e.runner.Wait(w.colID)
		e.signals.Flush()
		testutil.Within(t, "refresh now -> signal", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "signal", path(feed(e, ""), 0), map[string]any{"previous": "42", "value": "70"})
		// ...and the schedule counts from now.
		if last := path(e.call("GET", "/tables/"+w.id, nil).json, "refresh", w.colID, "lastAt"); last != store.NowISOAt(e.clock()) {
			t.Fatal(last)
		}
	})

	t.Run("signals > filters the feed by table, and deleting a table deletes its signals", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		w := watched(e, nil)
		e.setWorld(80, false)
		nextDay(e)
		if len(feed(e, "?tableId="+w.id)) != 2 || len(feed(e, "?tableId=tbl_other")) != 0 {
			t.Fatal("filter")
		}
		e.call("DELETE", "/tables/"+w.id, nil)
		if len(feed(e, "")) != 0 {
			t.Fatal("signals kept")
		}
	})

	t.Run("signals > every ready-made signal saves as a valid column", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		domain := e.domainColumn(tb)
		start := time.Now()
		for _, p := range core.SignalPresets {
			var config map[string]any
			if p.Kind == "ai" {
				config = map[string]any{"type": "ai", "prompt": p.Prompt("Website", "Domain", "SOC 2"), "webSearch": p.WebSearch, "refresh": p.Refresh, "signal": asJSON(p.Signal)}
			} else {
				config = map[string]any{"type": "enrich", "recipe": p.Recipe, "output": p.Output, "providers": p.Providers,
					"inputs":  map[string]any{"first_name": tb.col("First name"), "last_name": tb.col("Last name"), "domain": domain},
					"refresh": p.Refresh, "signal": asJSON(p.Signal)}
			}
			res := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": p.Name, "config": config})
			if res.status != 201 {
				t.Fatalf("%s: %s", p.ID, res.text)
			}
			expectMatch(t, p.ID, res.obj()["config"], map[string]any{"refresh": p.Refresh, "signal": asJSON(p.Signal)})
		}
		testutil.Within(t, "save every preset", time.Since(start), testutil.ColdCall)
	})

	t.Run("signals > rejects a broken signal rule", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		bad := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "X", "config": map[string]any{"type": "ai", "prompt": "{{Website}}", "webSearch": false, "refresh": "daily", "signal": map[string]any{"when": "sometimes"}}})
		if bad.status != 400 || !strings.Contains(bad.obj()["error"].(string), "signal") {
			t.Fatal(bad.status, bad.text)
		}
	})

	t.Run("signals > lists 2,000 signals in under 100 ms", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		w := watched(e, nil)
		row := must(e.store.ListRows(w.id))[0]
		err := e.store.Tx(func(tx *store.Store) error {
			for i := range 2000 {
				at := time.UnixMilli(1_800_000_000_000 + int64(i)).UTC().Format("2006-01-02T15:04:05.000Z")
				if _, err := tx.AddSignal(store.NewSignal{TableID: w.id, ColumnID: w.colID, RowID: row.ID, Previous: fmt.Sprint(i), Value: fmt.Sprint(i + 1), At: at}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		// The fastest of three, so one busy moment on a shared machine doesn't fail the budget.
		items, took := testutil.Fastest(3, func() []any { return feed(e, "?limit=2000") })
		testutil.Within(t, "list 2,000 signals", took, 100*time.Millisecond)
		if len(items) != 2000 || path(items, 0, "value") != "2000" { // newest first
			t.Fatal(len(items), path(items, 0, "value"))
		}
	})
}
