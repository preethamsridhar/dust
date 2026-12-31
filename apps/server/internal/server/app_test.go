package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const hour = time.Hour

// appEnv is the TypeScript app tests' setup(): an in-memory store, fake APIs and a fake clock.
type appEnv struct {
	caller
	t         *testing.T
	store     *store.Store
	settings  *Settings
	bus       *EventBus
	runner    *Runner
	scheduler *Scheduler
	signals   *SignalHub
	// agentModel answers the in-app agent; set it before asking.
	agentModel AgentModel
	// refresher refreshes tables imported from a warehouse (Tick runs the due ones).
	refresher *WarehouseRefresher
	// tasks runs scheduled agent tasks (Tick starts the due ones, Wait waits for them).
	tasks *AgentTasks

	mu          sync.Mutex
	hunterCalls []string
	companyHits int
	webhooks    []map[string]any
	// fivetran is what the fake Fivetran webhook got: each row, and the secret header of each batch.
	fivetran        []map[string]any
	fivetranSecrets []string
	prompts         []ResearchRequest
	// aiReply, when set, is what the fake Claude answers.
	aiReply func(ResearchRequest) (string, error)
	// world is what the fake company API answers; tests change it to simulate the world changing.
	employees int
	down      bool
	now       time.Time
}

func (e *appEnv) setWorld(employees int, down bool) {
	e.mu.Lock()
	e.employees, e.down = employees, down
	e.mu.Unlock()
}

func (e *appEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func (e *appEnv) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *appEnv) hunters() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.hunterCalls)
}

func (e *appEnv) companyCalls() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.companyHits
}

func jsonResponse(status int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(b)))}
}

func textResponse(status int, body string, header ...string) *http.Response {
	h := http.Header{}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func (e *appEnv) fetch(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	q := req.URL.Query()
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case strings.HasPrefix(u, "https://api.hunter.io/v2/email-finder"):
		e.hunterCalls = append(e.hunterCalls, u)
		var email any
		if q.Get("first_name") != "Nobody" {
			email = strings.ToLower(q.Get("first_name")) + "@" + q.Get("domain")
		}
		return jsonResponse(200, map[string]any{"data": map[string]any{"email": email, "score": 91, "verification": map[string]any{"status": "valid"}}}), nil
	case strings.HasPrefix(u, "https://api.example.com/company"):
		e.companyHits++
		if e.down {
			return textResponse(503, "maintenance"), nil
		}
		if q.Get("domain") == "acme.io" {
			var auth any
			if k := req.Header.Get("X-Api-Key"); k != "" {
				auth = k
			}
			return jsonResponse(200, map[string]any{"company": map[string]any{"name": "Acme Rockets", "employees": e.employees}, "auth": auth}), nil
		}
		return jsonResponse(404, map[string]any{"error": "unknown company"}), nil
	case strings.HasPrefix(u, "https://hooks.example.com/"):
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		e.webhooks = append(e.webhooks, body)
		return textResponse(200, "ok"), nil
	case strings.HasPrefix(u, "https://webhooks.fivetran.com/webhooks/"):
		if !strings.HasSuffix(u, "/ft_ok") {
			return textResponse(404, "unknown endpoint"), nil
		}
		raw, _ := io.ReadAll(req.Body)
		var rows []map[string]any
		_ = json.Unmarshal(raw, &rows)
		e.fivetran = append(e.fivetran, rows...)
		e.fivetranSecrets = append(e.fivetranSecrets, req.Header.Get("X-Dust-Secret"))
		return textResponse(200, `{"status":"ok"}`), nil
	case strings.HasPrefix(u, "https://hooks-unreachable.example.com/"):
		return nil, &url.Error{Op: req.Method, URL: u, Err: errors.New("dial tcp 203.0.113.7:443: connect: connection refused")}
	case strings.HasPrefix(u, "https://hooks-down.example.com/"):
		return textResponse(500, "boom"), nil
	case u == "https://acme.io/":
		return textResponse(200, `<title>Acme | Rockets</title><meta name="description" content="Rockets.">`, "Content-Type", "text/html"), nil
	}
	return textResponse(404, "nope"), nil
}

type fakeResearcher struct{ e *appEnv }

func (f fakeResearcher) Research(ctx context.Context, req ResearchRequest) (ResearchResult, error) {
	f.e.mu.Lock()
	f.e.prompts = append(f.e.prompts, req)
	f.e.mu.Unlock()
	if f.e.aiReply != nil {
		text, err := f.e.aiReply(req)
		return ResearchResult{Text: text}, err
	}
	text := "Series B, 2025"
	if strings.Contains(req.Prompt, "Beta") {
		text = "Not found"
	}
	return ResearchResult{Text: text, Sources: []string{"https://news.example/acme"}}, nil
}

func newAppEnv(t *testing.T, token string, env map[string]string) *appEnv {
	if env == nil {
		env = map[string]string{}
	}
	e := &appEnv{t: t, employees: 42, now: time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)}
	e.store = memStore(t)
	e.settings = NewSettings(e.store, env)
	e.bus = NewEventBus()
	retryBase := 5 * time.Millisecond
	e.signals = &SignalHub{Store: e.store, Bus: e.bus, Settings: e.settings, Fetch: e.fetch,
		ResolveHost: func(ctx context.Context, h string) ([]string, error) {
			if strings.HasSuffix(h, ".internal.example") {
				return []string{"10.0.0.5"}, nil
			}
			return []string{"93.184.215.14"}, nil
		}}
	e.runner = NewRunner(RunnerOptions{
		Store: e.store, Settings: e.settings, Bus: e.bus,
		OnSignal:       e.signals.Record,
		MakeResearcher: func(string) (Researcher, error) { return fakeResearcher{e}, nil },
		Fetch:          e.fetch,
		ResolveMx: func(ctx context.Context, d string) ([]core.MX, error) {
			if d == "acme.io" {
				return []core.MX{{Exchange: "mx.acme.io", Priority: 1}}, nil
			}
			return nil, nil
		},
		ResolveHost:   func(context.Context, string) ([]string, error) { return []string{"93.184.215.14"}, nil },
		HTTPRetryBase: &retryBase,
	})
	e.scheduler = &Scheduler{Store: e.store, Runner: e.runner, Now: e.clock}
	e.refresher = &WarehouseRefresher{Store: e.store, Settings: e.settings, Runner: e.runner, Bus: e.bus, Now: e.clock}
	e.tasks = &AgentTasks{Store: e.store, Settings: e.settings, Now: e.clock}
	app := NewApp(AppDeps{Store: e.store, Settings: e.settings, Runner: e.runner, Bus: e.bus, Scheduler: e.scheduler, Token: token, Now: e.clock,
		Refresher:      e.refresher,
		AgentTasks:     e.tasks,
		MakeAgentModel: func(string) (AgentModel, error) { return e.agentModel, nil }})
	e.caller = caller{t, app}
	return e
}

const leadsCSV = "First name,Last name,Website\nAda,Lovelace,https://www.acme.io\nNobody,Here,acme.io\nGrace,,beta.dev\n"

type imported struct {
	id   string
	snap map[string]any
	cols map[string]string
}

func (i imported) col(name string) string { return i.cols[name] }

func (e *appEnv) importTable() imported {
	e.t.Helper()
	created := e.call("POST", "/tables/import?name=Leads", leadsCSV)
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

// addColumn posts a column and returns its id, failing the test unless it was created.
func (e *appEnv) addColumn(tableID, name string, config map[string]any) string {
	e.t.Helper()
	res := e.call("POST", "/tables/"+tableID+"/columns", map[string]any{"name": name, "config": config})
	if res.status != 201 {
		e.t.Fatal(res.status, res.text)
	}
	return res.obj()["id"].(string)
}

func (e *appEnv) domainColumn(tb imported) string {
	return e.addColumn(tb.id, "Domain", map[string]any{"type": "formula", "op": "domain", "source": tb.col("Website")})
}

func (e *appEnv) rows(tableID string) []any {
	return e.call("GET", "/tables/"+tableID, nil).obj()["rows"].([]any)
}

func (e *appEnv) cell(rowID, colID string) any {
	row := must(e.store.GetRow(rowID))
	c, ok := row.Cells[colID]
	if !ok {
		return nil
	}
	return asJSON(c)
}

func (e *appEnv) run(tableID, colID string, body any) response {
	res := e.call("POST", "/tables/"+tableID+"/columns/"+colID+"/run", body)
	e.runner.Wait(colID)
	return res
}

func (e *appEnv) events(tableID string) func() []Event {
	var mu sync.Mutex
	var got []Event
	e.bus.Subscribe(tableID, func(ev Event) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	return func() []Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]Event(nil), got...)
	}
}

func statusOf(cell any) string {
	if s, ok := path(cell, "status").(string); ok {
		return s
	}
	return "idle"
}

func TestApp(t *testing.T) {
	// ------------------------------------------------------------ tables and CSV

	t.Run("tables and CSV > imports a CSV into text columns and exports it back", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		expectMatch(t, "columns", tb.snap["columns"], []any{map[string]any{"name": "First name"}, map[string]any{"name": "Last name"}, map[string]any{"name": "Website"}})
		if n := len(tb.snap["rows"].([]any)); n != 3 {
			t.Fatal(n)
		}
		start := time.Now()
		out := e.call("GET", "/tables/"+tb.id+"/export.csv", nil)
		testutil.Within(t, "export", time.Since(start), testutil.ColdCall)
		if strings.Split(out.text, "\r\n")[0] != "First name,Last name,Website" || !strings.Contains(out.text, "Ada,Lovelace,https://www.acme.io") {
			t.Fatal(out.text)
		}
	})

	t.Run("tables and CSV > rejects a duplicate column name and bad configs", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		if s := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "website", "config": map[string]any{"type": "text"}}).status; s != 409 {
			t.Fatal(s)
		}
		start := time.Now()
		bad := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "Email",
			"config": map[string]any{"type": "enrich", "recipe": "work_email", "output": "email", "inputs": map[string]any{"first_name": tb.col("First name")}}})
		testutil.Within(t, "validation", time.Since(start), testutil.ColdCall)
		if bad.status != 400 || !strings.Contains(bad.obj()["error"].(string), "Last name: pick a column") {
			t.Fatal(bad.status, bad.text)
		}
	})

	t.Run("tables and CSV > computes formula columns and keeps them in step with edits", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		domain := e.domainColumn(tb)
		rows := e.rows(tb.id)
		var got []any
		for _, r := range rows {
			got = append(got, path(r, "cells", domain, "value"))
		}
		expectMatch(t, "domains", got, []any{"acme.io", "acme.io", "beta.dev"})
		rowID := path(rows, 0, "id").(string)
		start := time.Now()
		e.call("PATCH", "/tables/"+tb.id+"/rows/"+rowID, map[string]any{"columnId": tb.col("Website"), "value": "http://example.org/x"})
		testutil.Within(t, "edit + formula", time.Since(start), testutil.ColdCall)
		if v := path(e.rows(tb.id), 0, "cells", domain, "value"); v != "example.org" {
			t.Fatal(v)
		}
	})

	t.Run("tables and CSV > tells open browsers to reload when columns, rows or the name change", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		events := e.events(tb.id)
		c := e.domainColumn(tb)
		e.call("PATCH", "/tables/"+tb.id+"/columns/"+c, map[string]any{"name": "Company domain"})
		rows := e.call("POST", "/tables/"+tb.id+"/rows", map[string]any{"count": 2}).list()
		e.call("DELETE", "/tables/"+tb.id+"/rows", map[string]any{"ids": []any{path(rows, 0, "id"), path(rows, 1, "id")}})
		e.call("DELETE", "/tables/"+tb.id+"/columns/"+c, nil)
		e.call("PATCH", "/tables/"+tb.id, map[string]any{"name": "Renamed"})
		var reasons []string
		for _, ev := range events() {
			if ev.Type == "reload" {
				reasons = append(reasons, ev.Reason)
			}
		}
		want := "column added|column changed|rows added|rows deleted|column deleted|table renamed"
		if strings.Join(reasons, "|") != want {
			t.Fatal(reasons)
		}
	})

	t.Run("tables and CSV > won't delete a column another column depends on", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		e.domainColumn(tb)
		res := e.call("DELETE", "/tables/"+tb.id+"/columns/"+tb.col("Website"), nil)
		if res.status != 409 || !strings.Contains(res.obj()["error"].(string), "Domain") {
			t.Fatal(res.status, res.text)
		}
	})

	// ------------------------------------------------------------ enrichment runs

	emailColumn := func(e *appEnv) (string, string) {
		tb := e.importTable()
		domain := e.domainColumn(tb)
		email := e.addColumn(tb.id, "Email", map[string]any{"type": "enrich", "recipe": "work_email", "output": "email",
			"inputs":    map[string]any{"first_name": tb.col("First name"), "last_name": tb.col("Last name"), "domain": domain},
			"providers": []any{"hunter", "pattern"}})
		return tb.id, email
	}
	hunterEnv := func(t *testing.T) *appEnv { return newAppEnv(t, "", map[string]string{"HUNTER_API_KEY": "test-key"}) }

	t.Run("enrichment runs > runs the waterfall per row, streams events and records where each value came from", func(t *testing.T) {
		e := hunterEnv(t)
		id, emailID := emailColumn(e)
		events := e.events(id)
		start := time.Now()
		run := e.call("POST", "/tables/"+id+"/columns/"+emailID+"/run", map[string]any{})
		if run.status != 202 || run.obj()["queued"] != 3.0 {
			t.Fatal(run.status, run.text)
		}
		e.runner.Wait(emailID)
		// Three rows against in-process fakes should finish well under a second.
		testutil.Within(t, "3-row waterfall", time.Since(start), time.Second)
		rows := e.rows(id)
		expectMatch(t, "ada", path(rows, 0, "cells", emailID), map[string]any{"value": "ada@acme.io", "status": "done", "meta": map[string]any{"provider": "hunter", "credits": 1}})
		// Hunter missed; the pattern guess is below min confidence, so it's kept but flagged.
		expectMatch(t, "nobody", path(rows, 1, "cells", emailID), map[string]any{"value": "nobody.here@acme.io", "status": "done", "meta": map[string]any{"provider": "pattern", "lowConfidence": true}})
		// No last name: nothing is called and the cell says why.
		expectMatch(t, "grace", path(rows, 2, "cells", emailID), map[string]any{"value": nil, "status": "empty", "meta": map[string]any{"error": "missing input: Last name"}})
		if e.hunters() != 2 {
			t.Fatal(e.hunterCalls)
		}
		for _, u := range e.hunterCalls {
			if strings.Contains(u, "test-key") {
				t.Fatal("key in URL")
			}
		}
		all := events()
		var statuses []string
		for _, ev := range all {
			if ev.Type == "cell" {
				statuses = append(statuses, ev.Cell.Status)
			}
		}
		joined := strings.Join(statuses, ",")
		if !strings.Contains(joined, "queued") || !strings.Contains(joined, "running") {
			t.Fatal(statuses)
		}
		last := all[len(all)-1]
		if last.Type != "run" || last.Running || last.Done != 3 || last.Total != 3 {
			t.Fatalf("%+v", last)
		}
	})

	t.Run("enrichment runs > does not spend credits again on a re-run thanks to the cache", func(t *testing.T) {
		e := hunterEnv(t)
		id, emailID := emailColumn(e)
		e.run(id, emailID, map[string]any{})
		start := time.Now()
		e.run(id, emailID, map[string]any{"mode": "all"})
		testutil.Within(t, "cached re-run", time.Since(start), testutil.ColdCall)
		if e.hunters() != 2 {
			t.Fatal(e.hunters())
		}
		expectMatch(t, "meta", path(e.rows(id), 0, "cells", emailID, "meta"), map[string]any{"credits": zero})
	})

	t.Run("enrichment runs > only re-runs empty cells by default and refuses a second concurrent run", func(t *testing.T) {
		e := hunterEnv(t)
		id, emailID := emailColumn(e)
		e.call("POST", "/tables/"+id+"/columns/"+emailID+"/run", map[string]any{})
		if s := e.call("POST", "/tables/"+id+"/columns/"+emailID+"/run", map[string]any{}).status; s != 409 {
			t.Fatal(s)
		}
		e.runner.Wait(emailID)
		if q := e.call("POST", "/tables/"+id+"/columns/"+emailID+"/run", map[string]any{}).obj()["queued"]; q != 0.0 {
			t.Fatal(q)
		}
	})

	t.Run("enrichment runs > enriches a company from its website for free", func(t *testing.T) {
		e := hunterEnv(t)
		tb := e.importTable()
		res := e.call("POST", "/tables/"+tb.id+"/columns", map[string]any{"name": "Company",
			"config": map[string]any{"type": "enrich", "recipe": "company_profile", "output": "name", "inputs": map[string]any{"domain": tb.col("Website")}}})
		expectMatch(t, "providers", res.obj()["config"], map[string]any{"providers": []string{"website", "apollo", "pdl"}})
		id := res.obj()["id"].(string)
		// rowIds: [] means "no rows"; run everything instead
		e.call("POST", "/tables/"+tb.id+"/columns/"+id+"/run", map[string]any{"rowIds": []any{}})
		start := time.Now()
		e.run(tb.id, id, map[string]any{})
		testutil.Within(t, "website enrichment", time.Since(start), time.Second)
		expectMatch(t, "company", path(e.rows(tb.id), 0, "cells", id), map[string]any{"value": "Acme", "meta": map[string]any{"provider": "website", "credits": zero}})
	})

	// ------------------------------------------------------------ AI

	t.Run("AI research column > fills the prompt from the row and treats 'Not found' as empty", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		ai := e.addColumn(tb.id, "Funding", map[string]any{"type": "ai", "prompt": "Latest funding round for {{website}} ({{first name}})", "webSearch": true, "effort": "low"})
		start := time.Now()
		e.run(tb.id, ai, map[string]any{})
		testutil.Within(t, "AI run on fakes", time.Since(start), testutil.ColdCall)
		// Rows run in parallel, so find the first row's prompt rather than the first one sent.
		var p ResearchRequest
		for _, q := range e.prompts {
			if strings.HasSuffix(q.Prompt, "(Ada)") {
				p = q
			}
		}
		if p.Prompt != "Latest funding round for https://www.acme.io (Ada)" || !p.WebSearch || p.Effort != "low" || p.Model != "claude-opus-5-5" {
			t.Fatalf("%+v", p)
		}
		rows := e.rows(tb.id)
		expectMatch(t, "ai cell", path(rows, 0, "cells", ai), map[string]any{"value": "Series B, 2025", "meta": map[string]any{"sources": []string{"https://news.example/acme"}}})
	})

	t.Run("AI column without credentials > marks every queued cell as an error instead of leaving them stuck", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		runner := NewRunner(RunnerOptions{Store: e.store, Settings: e.settings, Bus: e.bus,
			MakeResearcher: func(string) (Researcher, error) {
				return nil, ExplainAuthError(errString("Could not resolve authentication method"))
			}})
		app := caller{t, NewApp(AppDeps{Store: e.store, Settings: e.settings, Runner: runner, Bus: e.bus})}
		tb := e.importTable()
		col := e.addColumn(tb.id, "Notes", map[string]any{"type": "ai", "prompt": "About {{Website}}", "webSearch": false})
		res := app.call("POST", "/tables/"+tb.id+"/columns/"+col+"/run", "{}")
		if res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		runner.Wait(col)
		for _, r := range e.rows(tb.id) {
			expectMatch(t, "cell", path(r, "cells", col), map[string]any{"status": "error", "meta": map[string]any{"error": re("Anthropic API key")}})
		}
		if runner.Status(col).Running {
			t.Fatal("still running")
		}
	})

	// ------------------------------------------------------------ settings and auth

	t.Run("settings and auth > never returns key values, and keys saved in Settings win over env", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"APOLLO_API_KEY": "env-apollo"})
		start := time.Now()
		put := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"hunter": "saved-hunter"}})
		testutil.Within(t, "save settings", time.Since(start), testutil.ColdCall)
		if strings.Contains(put.text, "saved-hunter") || strings.Contains(put.text, "env-apollo") {
			t.Fatal(put.text)
		}
		src := map[string]any{}
		for _, p := range put.obj()["providers"].([]any) {
			src[path(p, "id").(string)] = path(p, "keySource")
		}
		expectMatch(t, "sources", src, map[string]any{"hunter": "settings", "apollo": "env", "pdl": nil, "website": "free"})
		keys := e.settings.ProviderKeys()
		if keys["hunter"] != "saved-hunter" || keys["apollo"] != "env-apollo" {
			t.Fatal(keys)
		}
		if s := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"evil": "x"}}).status; s != 400 {
			t.Fatal(s)
		}
	})

	t.Run("settings and auth > requires the bearer token when one is set", func(t *testing.T) {
		e := newAppEnv(t, "s3cret", nil)
		start := time.Now()
		if s := e.call("GET", "/tables", nil).status; s != 401 {
			t.Fatal(s)
		}
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if s := e.call("GET", "/tables", nil, "Authorization", "Bearer wrong").status; s != 401 {
			t.Fatal(s)
		}
		if s := e.call("GET", "/tables", nil, "Authorization", "Bearer s3cret").status; s != 200 {
			t.Fatal(s)
		}
	})

	testAutoRun(t, hunterEnv)
	testRowsAndHTTP(t)
	testSchedules(t, hunterEnv)
	testSignals(t)
}

type errString string

func (e errString) Error() string { return string(e) }
