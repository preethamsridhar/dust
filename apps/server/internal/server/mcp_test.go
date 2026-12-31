package server

// The MCP server, driven the way Claude or a coding agent would: through the official MCP
// client, over Streamable HTTP, against the app in memory. Every step also has a time budget.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type mcpEnv struct {
	t       *testing.T
	app     http.Handler
	store   *store.Store
	mu      sync.Mutex
	prompts []string
	// aiReply, when set, is what the stub Claude answers (the formula helper's tests).
	aiReply func(ResearchRequest) (string, error)
	crm     *CrmPusher
}

type mcpOpts struct {
	token        string
	allowedHosts []string
	off          bool
	env          map[string]string                               // more server settings, e.g. a stand-in Google
	fetch        func(*http.Request) (*http.Response, error)     // stands in for outside APIs, e.g. Apollo
	crm          bool                                            // CRM push, import and sync, through fetch
	resolve      func(context.Context, string) ([]string, error) // stands in for DNS
}

type stubResearcher struct{ e *mcpEnv }

func (s stubResearcher) Research(_ context.Context, req ResearchRequest) (ResearchResult, error) {
	s.e.mu.Lock()
	s.e.prompts = append(s.e.prompts, req.Prompt)
	reply := s.e.aiReply
	s.e.mu.Unlock()
	if reply != nil {
		text, err := reply(req)
		return ResearchResult{Text: text}, err
	}
	words := strings.Fields(req.Prompt)
	return ResearchResult{Text: "About " + words[len(words)-1], Sources: []string{"https://news.example/a"}}, nil
}

func newMCPEnv(t *testing.T, o mcpOpts) *mcpEnv {
	s := memStore(t)
	env := map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"}
	maps.Copy(env, o.env)
	settings := NewSettings(s, env)
	bus := NewEventBus()
	e := &mcpEnv{t: t, store: s}
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: o.fetch, ResolveHost: o.resolve, MakeResearcher: func(string) (Researcher, error) { return stubResearcher{e}, nil }})
	if o.crm {
		e.crm = &CrmPusher{Store: s, Settings: settings, Bus: bus, Fetch: o.fetch, Sleep: func(context.Context, time.Duration) error { return nil }}
		t.Cleanup(e.crm.Wait)
	}
	e.app = NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus, Token: o.token, AllowedHosts: o.allowedHosts, DisableMCP: o.off, CRM: e.crm})
	return e
}

// handlerTransport sends the client's requests straight to the app, as if over the network.
type handlerTransport struct{ h http.Handler }

func (ht handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	in := httptest.NewRequest(req.Method, req.URL.String(), req.Body)
	in.Header = req.Header.Clone()
	in.Host = req.URL.Host
	in = in.WithContext(req.Context())
	rec := httptest.NewRecorder()
	ht.h.ServeHTTP(rec, in)
	return rec.Result(), nil
}

type headerTransport struct {
	base   http.RoundTripper
	header http.Header
}

func (h headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, v := range h.header {
		req.Header[k] = v
	}
	return h.base.RoundTrip(req)
}

func (e *mcpEnv) connect(host, token string) *mcp.ClientSession {
	e.t.Helper()
	if host == "" {
		host = "localhost:8787"
	}
	header := http.Header{}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "dust-test", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint:   "http://" + host + "/mcp",
		HTTPClient: &http.Client{Transport: headerTransport{handlerTransport{e.app}, header}},
		MaxRetries: -1,
	}
	cs, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		e.t.Fatal("connect: ", err)
	}
	e.t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// call calls a tool and returns its structured result; fails the test on a tool error.
func (e *mcpEnv) call(cs *mcp.ClientSession, name string, args any) map[string]any {
	e.t.Helper()
	out, err := e.try(cs, name, args)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *mcpEnv) try(cs *mcp.ClientSession, name string, args any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, err
	}
	if res.IsError {
		return nil, fmt.Errorf("%s failed: %s", name, toolText(res))
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out, nil
}

// fail calls a tool that should fail and returns its error text.
func (e *mcpEnv) fail(cs *mcp.ClientSession, name string, args any) string {
	e.t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		e.t.Fatal(err)
	}
	if !res.IsError {
		e.t.Fatalf("%s should fail", name)
	}
	return toolText(res)
}

// ping posts a raw JSON-RPC ping to /mcp with these headers.
func (e *mcpEnv) ping(headers map[string]string) int {
	req := httptest.NewRequest("POST", "http://localhost/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		if strings.EqualFold(k, "host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.app.ServeHTTP(rec, req)
	return rec.Code
}

func values(rows any, keys ...string) []any {
	var out []any
	for _, r := range rows.([]any) {
		out = append(out, path(r, append([]any{"values"}, anys(keys)...)...))
	}
	return out
}

func anys(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func mustMatch(t *testing.T, what, got, pattern string) {
	t.Helper()
	expectMatch(t, what, got, re(pattern))
}

var mcpToolNames = []string{"list_tables", "describe_table", "read_rows", "get_cell", "create_table", "write_rows", "update_cell", "list_enrichments", "add_column", "run_column", "run_status", "find_duplicates", "merge_duplicates", "suggest_formula", "import_google_sheet", "import_from_postgres", "import_from_bigquery", "import_from_snowflake", "import_from_databricks", "refresh_import", "export_to_google_sheet", "find_prospects", "list_campaigns", "send_to_campaign", "sync_with_crm", "list_automations", "automate", "save_column", "list_saved_columns", "add_saved_column", "create_audience", "refresh_audience", "list_proposals", "review_proposals"}

func TestMCP(t *testing.T) {
	t.Run("MCP server > lists every tool, marks the read-only ones, and answers fast", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		start := time.Now()
		c := e.connect("", "")
		res, err := c.ListTools(context.Background(), nil)
		testutil.Within(t, "connect + list tools", time.Since(start), 2*testutil.ColdCall)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]*mcp.Tool{}
		var names []string
		for _, tool := range res.Tools {
			byName[tool.Name] = tool
			names = append(names, tool.Name)
		}
		want := slices.Clone(mcpToolNames)
		sort.Strings(names)
		sort.Strings(want)
		if !slices.Equal(names, want) {
			t.Fatal(names)
		}
		// An agent can pick any sending tool Dust has, ad audiences included.
		var tools []any
		for _, st := range sending.Tools {
			tools = append(tools, st.ID)
		}
		for _, n := range []string{"list_campaigns", "send_to_campaign"} {
			schema, _ := json.Marshal(byName[n].InputSchema)
			var s struct {
				Properties struct {
					Tool struct {
						Enum []any `json:"enum"`
					} `json:"tool"`
				} `json:"properties"`
			}
			_ = json.Unmarshal(schema, &s)
			if !slices.Equal(s.Properties.Tool.Enum, tools) {
				t.Fatal(n, s.Properties.Tool.Enum)
			}
		}
		for _, n := range []string{"list_tables", "describe_table", "read_rows", "get_cell", "list_enrichments", "run_status", "find_duplicates", "suggest_formula", "list_campaigns", "list_saved_columns", "list_proposals"} {
			if !byName[n].Annotations.ReadOnlyHint {
				t.Fatal(n, "should be read-only")
			}
		}
		for _, n := range []string{"create_table", "write_rows", "update_cell", "add_column", "run_column", "import_google_sheet", "import_from_postgres", "import_from_bigquery", "import_from_snowflake", "import_from_databricks", "refresh_import", "export_to_google_sheet", "find_prospects", "send_to_campaign", "sync_with_crm", "automate", "save_column", "add_saved_column", "create_audience", "refresh_audience", "review_proposals"} {
			if byName[n].Annotations.ReadOnlyHint {
				t.Fatal(n, "should not be read-only")
			}
		}
		// Merging deletes rows: clients should confirm first.
		if d := byName["merge_duplicates"].Annotations.DestructiveHint; byName["merge_duplicates"].Annotations.ReadOnlyHint || d == nil || !*d {
			t.Fatal("merge_duplicates should be marked destructive")
		}
		// Exporting replaces what the tab held.
		if d := byName["export_to_google_sheet"].Annotations.DestructiveHint; d == nil || !*d {
			t.Fatal("export_to_google_sheet should be marked destructive")
		}
		// A sync can push the table over the CRM's values.
		if d := byName["sync_with_crm"].Annotations.DestructiveHint; d == nil || !*d {
			t.Fatal("sync_with_crm should be marked destructive")
		}
		// These reach Claude, Google, a data provider or a CRM.
		for _, n := range []string{"suggest_formula", "import_google_sheet", "import_from_postgres", "import_from_bigquery", "import_from_snowflake", "import_from_databricks", "refresh_import", "export_to_google_sheet", "find_prospects", "list_campaigns", "send_to_campaign", "sync_with_crm"} {
			if ow := byName[n].Annotations.OpenWorldHint; ow == nil || !*ow {
				t.Fatal(n, "should be open-world")
			}
		}
		// Running enrichments can spend provider credits: clients should ask before calling it.
		if ow := byName["run_column"].Annotations.OpenWorldHint; ow == nil || !*ow {
			t.Fatal("run_column should be open-world")
		}
		for _, tool := range res.Tools {
			if len(tool.Description) <= 40 {
				t.Fatal(tool.Name, "description too short")
			}
		}
	})

	t.Run("MCP server > an agent builds a table, fills it, adds a formula column and updates rows by key", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		made := e.call(c, "create_table", map[string]any{"name": "Leads", "columns": []string{"First name", "Website"}})
		expectMatch(t, "made", made, map[string]any{"name": "Leads", "columns": []string{"First name", "Website"}})

		start := time.Now()
		w1 := e.call(c, "write_rows", map[string]any{"table": "Leads", "rows": []any{
			map[string]any{"First name": "Ada", "Website": "https://www.acme.example/about"},
			map[string]any{"first name": "Grace", "website": "globex.example"},
			map[string]any{"First name": "Alan", "Website": "initech.example"},
		}})
		testutil.Within(t, "write 3 rows", time.Since(start), testutil.ColdCall)
		expectMatch(t, "w1", w1, map[string]any{"added": 3, "updated": 0, "columnsAdded": []string{}})
		if n := len(w1["rowIds"].([]any)); n != 3 {
			t.Fatal(n)
		}

		tables := e.call(c, "list_tables", nil)
		expectMatch(t, "tables", tables["tables"], []any{map[string]any{"id": made["id"], "name": "Leads", "rows": 3, "columns": []string{"First name", "Website"}}})

		// Columns are referenced by name, as the agent sees them.
		e.call(c, "add_column", map[string]any{"table": "Leads", "name": "Domain", "type": "formula", "formula": map[string]any{"op": "domain", "source": "Website"}})
		read := e.call(c, "read_rows", map[string]any{"table": made["id"]})
		if read["total"] != float64(3) {
			t.Fatal(read["total"])
		}
		var got []any
		for _, r := range read["rows"].([]any) {
			got = append(got, path(r, "values"))
		}
		expectMatch(t, "values", got, []any{
			map[string]any{"First name": "Ada", "Website": "https://www.acme.example/about", "Domain": "acme.example"},
			map[string]any{"First name": "Grace", "Website": "globex.example", "Domain": "globex.example"},
			map[string]any{"First name": "Alan", "Website": "initech.example", "Domain": "initech.example"},
		})

		// Upsert on a key column: one update, one new row, one new column, blanks never clear.
		start = time.Now()
		w2 := e.call(c, "write_rows", map[string]any{"table": "Leads", "match_on": "Website", "rows": []any{
			map[string]any{"Website": "globex.example", "Title": "Rear Admiral", "First name": ""},
			map[string]any{"Website": "hooli.example", "First name": "Gavin"},
		}})
		testutil.Within(t, "upsert", time.Since(start), testutil.ColdCall)
		expectMatch(t, "w2", w2, map[string]any{"added": 1, "updated": 1, "columnsAdded": []string{"Title"}})
		after := e.call(c, "read_rows", map[string]any{"table": "Leads", "columns": []string{"First name", "Title", "Domain"}})
		got = nil
		for _, r := range after["rows"].([]any) {
			got = append(got, path(r, "values"))
		}
		expectMatch(t, "after", got, []any{
			map[string]any{"First name": "Ada", "Title": nil, "Domain": "acme.example"},
			map[string]any{"First name": "Grace", "Title": "Rear Admiral", "Domain": "globex.example"},
			map[string]any{"First name": "Alan", "Title": nil, "Domain": "initech.example"},
			map[string]any{"First name": "Gavin", "Title": nil, "Domain": "hooli.example"},
		})

		// One cell by hand, then its details.
		alan := path(after["rows"], 2, "id")
		e.call(c, "update_cell", map[string]any{"table": "Leads", "row": alan, "column": "Title", "value": "Mathematician"})
		cell := e.call(c, "get_cell", map[string]any{"table": "Leads", "row": alan, "column": "title"})
		expectMatch(t, "cell", cell, map[string]any{"column": "Title", "value": "Mathematician", "status": "done"})

		// The browser sees the same table.
		snap := caller{t, e.app}.call("GET", "/tables/"+made["id"].(string), nil).obj()
		if n := len(snap["rows"].([]any)); n != 4 {
			t.Fatal(n)
		}
		var names []any
		for _, col := range snap["columns"].([]any) {
			names = append(names, path(col, "name"))
		}
		expectMatch(t, "columns", names, []any{"First name", "Website", "Domain", "Title"})
	})

	t.Run("MCP server > reads big tables a page at a time, with filters, quickly", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		e.call(c, "create_table", map[string]any{"name": "Big", "columns": []string{"Name", "Email"}})
		rows := make([]any, 2000)
		for i := range rows {
			email := ""
			if i%4 != 0 {
				email = fmt.Sprintf("p%d@acme.example", i)
			}
			rows[i] = map[string]any{"Name": fmt.Sprintf("Person %d", i), "Email": email}
		}
		e.call(c, "write_rows", map[string]any{"table": "Big", "rows": rows[:1000]})
		e.call(c, "write_rows", map[string]any{"table": "Big", "rows": rows[1000:]})

		e.call(c, "read_rows", map[string]any{"table": "Big", "limit": 5}) // warm
		page, d := testutil.Fastest(3, func() map[string]any {
			return e.call(c, "read_rows", map[string]any{"table": "Big", "offset": 100, "limit": 200})
		})
		testutil.Within(t, "read a 200-row page of 2,000", d, 100*time.Millisecond)
		expectMatch(t, "page", page, map[string]any{"total": 2000, "matched": 2000, "offset": 100, "next_offset": 300})
		if n := len(page["rows"].([]any)); n != 200 || path(page["rows"], 0, "values", "Name") != "Person 100" {
			t.Fatal(n)
		}

		_, err := e.try(c, "read_rows", map[string]any{"table": "Big", "limit": 100000})
		if err == nil {
			t.Fatal("limit not capped")
		}
		mustMatch(t, "capped", err.Error(), `(?i)limit`)

		empty := e.call(c, "read_rows", map[string]any{"table": "Big", "where": map[string]any{"column": "Email", "op": "empty"}, "limit": 3})
		if empty["matched"] != float64(500) {
			t.Fatal(empty["matched"])
		}
		expectMatch(t, "empty", values(empty["rows"], "Name"), []any{"Person 0", "Person 4", "Person 8"})
		hit := e.call(c, "read_rows", map[string]any{"table": "Big", "where": map[string]any{"column": "Name", "op": "contains", "value": "son 199"}, "limit": 50})
		expectMatch(t, "hit", values(hit["rows"], "Name"), []any{"Person 199", "Person 1990", "Person 1991", "Person 1992", "Person 1993", "Person 1994", "Person 1995", "Person 1996", "Person 1997", "Person 1998", "Person 1999"})
		if hit["next_offset"] != nil {
			t.Fatal(hit["next_offset"])
		}
	})

	t.Run("MCP server > adds an AI column, runs it, waits for the result and reports what happened", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		e.call(c, "create_table", map[string]any{"name": "Accounts", "columns": []string{"Company"}})
		e.call(c, "write_rows", map[string]any{"table": "Accounts", "rows": []any{map[string]any{"Company": "Acme"}, map[string]any{"Company": "Globex"}, map[string]any{}}})
		e.call(c, "write_rows", map[string]any{"table": "Accounts", "rows": []any{map[string]any{"Company": ""}}})
		col := e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "Summary", "type": "ai", "ai": map[string]any{"prompt": "One line on {{Company}}", "web_search": false}})
		expectMatch(t, "col", col, map[string]any{"name": "Summary", "type": "ai"})

		start := time.Now()
		run := e.call(c, "run_column", map[string]any{"table": "Accounts", "column": "Summary", "wait_seconds": 10})
		testutil.Within(t, "run 2 rows with a stub model and report", time.Since(start), time.Second)
		// A run says what it spent; an AI column spends no provider credits.
		expectMatch(t, "run", run, map[string]any{"finished": true, "filled": 2, "errors": 0, "credits": 0})
		e.mu.Lock()
		prompts := slices.Sorted(slices.Values(e.prompts))
		e.mu.Unlock()
		expectMatch(t, "prompts", prompts, []string{"One line on Acme", "One line on Globex"})

		rows := e.call(c, "read_rows", map[string]any{"table": "Accounts", "columns": []string{"Company", "Summary"}})
		// Rows with no values at all are never added.
		expectMatch(t, "summaries", values(rows["rows"], "Summary"), []any{"About Acme", "About Globex"})
		cell := e.call(c, "get_cell", map[string]any{"table": "Accounts", "row": path(rows["rows"], 0, "id"), "column": "Summary"})
		expectMatch(t, "cell", cell, map[string]any{"value": "About Acme", "status": "done", "sources": []string{"https://news.example/a"}})

		status := e.call(c, "run_status", map[string]any{"table": "Accounts"})
		expectMatch(t, "status", status["columns"], []any{map[string]any{"column": "Summary", "running": false, "filled": 2, "empty": 0, "errors": 0, "credits_spent": 0}})
	})

	t.Run("MCP server > adds an AI column from a preset and shows a cell's run history", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		e.call(c, "create_table", map[string]any{"name": "Accounts", "columns": []string{"Company name", "Website"}})
		e.call(c, "write_rows", map[string]any{"table": "Accounts", "rows": []any{map[string]any{"Company name": "Acme", "Website": "acme.example"}}})
		presets := e.call(c, "list_enrichments", nil)["ai_presets"].([]any)
		var summarise any
		for _, p := range presets {
			if path(p, "id") == "summarise" {
				summarise = p
			}
		}
		if summarise == nil || !strings.Contains(path(summarise, "prompt").(string), "{{<company column>}}") {
			t.Fatal(summarise)
		}
		expectMatch(t, "preset", presets[0], map[string]any{"id": anyString, "label": anyString, "description": anyString})
		if _, ok := path(presets[0], "web_search").(bool); !ok {
			t.Fatal("web_search is not a boolean")
		}

		col := e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "Summary", "type": "ai", "ai": map[string]any{"preset": "summarise", "web_search": false}})
		if !strings.Contains(col["prompt"].(string), "{{Company name}}") {
			t.Fatal(col["prompt"])
		}
		mustMatch(t, "nope", e.fail(c, "add_column", map[string]any{"table": "Accounts", "name": "X", "type": "ai", "ai": map[string]any{"preset": "nope"}}), `(?s)no preset "nope".*summarise`)
		mustMatch(t, "empty", e.fail(c, "add_column", map[string]any{"table": "Accounts", "name": "Y", "type": "ai", "ai": map[string]any{}}), `prompt or a preset`)

		e.call(c, "run_column", map[string]any{"table": "Accounts", "column": "Summary"})
		row := path(e.call(c, "read_rows", map[string]any{"table": "Accounts"})["rows"], 0, "id")
		e.call(c, "update_cell", map[string]any{"table": "Accounts", "row": row, "column": "Summary", "value": "Makes anvils"})
		start := time.Now()
		cell := e.call(c, "get_cell", map[string]any{"table": "Accounts", "row": row, "column": "Summary"})
		testutil.Within(t, "get_cell with history", time.Since(start), testutil.ColdCall)
		var history []any
		for _, h := range cell["history"].([]any) {
			history = append(history, []any{path(h, "kind"), path(h, "value"), path(h, "source")})
		}
		expectMatch(t, "history", history, []any{[]any{"edit", "Makes anvils", "mcp"}, []any{"run", anyString, "claude"}})
	})

	t.Run("MCP server > describes tables and enrichments so an agent can plan", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		e.call(c, "create_table", map[string]any{"name": "People", "columns": []string{"First name", "Last name", "Domain"}})
		e.call(c, "write_rows", map[string]any{"table": "People", "rows": []any{map[string]any{"First name": "Ada", "Last name": "Lovelace", "Domain": "acme.example"}}})

		start := time.Now()
		enrich := e.call(c, "list_enrichments", nil)
		testutil.Within(t, "list_enrichments", time.Since(start), testutil.ColdCall)
		var email any
		for _, x := range enrich["enrichments"].([]any) {
			if path(x, "id") == "work_email" {
				email = x
			}
		}
		var inputs, outputs []any
		for _, i := range path(email, "inputs").([]any) {
			inputs = append(inputs, path(i, "name"))
		}
		for _, o := range path(email, "outputs").([]any) {
			outputs = append(outputs, path(o, "name"))
		}
		expectMatch(t, "inputs", inputs, []any{"first_name", "last_name", "domain"})
		if !slices.Contains(outputs, any("email")) {
			t.Fatal(outputs)
		}
		providers := map[string]any{}
		for _, p := range path(email, "providers").([]any) {
			providers[path(p, "id").(string)] = p
		}
		expectMatch(t, "pattern", providers["pattern"], map[string]any{"ready": true})
		expectMatch(t, "hunter", providers["hunter"], map[string]any{"ready": false})
		expectMatch(t, "ai", enrich["ai"], map[string]any{"ready": true})

		e.call(c, "add_column", map[string]any{"table": "People", "name": "Email", "type": "enrichment",
			"enrichment": map[string]any{"recipe": "work_email", "output": "email", "inputs": map[string]any{"first_name": "First name", "last_name": "Last name", "domain": "Domain"}}})
		d := e.call(c, "describe_table", map[string]any{"table": "People"})
		expectMatch(t, "table", d, map[string]any{"name": "People", "rows": 1})
		var emailCol, domainCol any
		for _, col := range d["columns"].([]any) {
			switch path(col, "name") {
			case "Email":
				emailCol = col
			case "Domain":
				domainCol = col
			}
		}
		expectMatch(t, "email column", emailCol, map[string]any{"type": "enrichment", "recipe": "work_email", "output": "email",
			"inputs": map[string]any{"first_name": "First name", "last_name": "Last name", "domain": "Domain"}, "filled": 0, "empty": 1})
		// Only providers that have keys (or are free) are used when none are named.
		expectMatch(t, "providers", path(emailCol, "providers"), []any{"pattern"})
		expectMatch(t, "domain column", domainCol, map[string]any{"type": "text", "filled": 1})
	})

	t.Run("MCP server > explains mistakes instead of guessing", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		e.call(c, "create_table", map[string]any{"name": "Leads", "columns": []string{"Name"}})
		start := time.Now()
		mustMatch(t, "table", e.fail(c, "read_rows", map[string]any{"table": "Nope"}), `(?s)no table "Nope".*Leads`)
		testutil.Within(t, "a mistake", time.Since(start), testutil.ColdCall)
		mustMatch(t, "column", e.fail(c, "read_rows", map[string]any{"table": "Leads", "columns": []string{"Nmae"}}), `(?s)no column "Nmae".*Name`)
		mustMatch(t, "formula", e.fail(c, "add_column", map[string]any{"table": "Leads", "name": "X", "type": "formula"}), `formula`)
		mustMatch(t, "exists", e.fail(c, "add_column", map[string]any{"table": "Leads", "name": "Name", "type": "text"}), `already exists`)
		mustMatch(t, "row", e.fail(c, "update_cell", map[string]any{"table": "Leads", "row": "row_missing", "column": "Name", "value": "x"}), `row not found`)
		mustMatch(t, "match", e.fail(c, "write_rows", map[string]any{"table": "Leads", "match_on": "Email", "rows": []any{map[string]any{"Name": "x"}}}), `no column "Email"`)
		e.call(c, "create_table", map[string]any{"name": "leads", "columns": []string{"Name"}})
		mustMatch(t, "two", e.fail(c, "read_rows", map[string]any{"table": "LEADS"}), `2 tables are called`)
	})

	t.Run("MCP server > refuses a blank table name and matching on a computed column", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		c := e.connect("", "")
		mustMatch(t, "blank", e.fail(c, "create_table", map[string]any{"name": "   "}), `name is empty`)
		if tables, _ := e.store.ListTables(); len(tables) != 0 {
			t.Fatal(tables)
		}
		e.call(c, "create_table", map[string]any{"name": "Leads", "columns": []string{"Website"}})
		e.call(c, "add_column", map[string]any{"table": "Leads", "name": "Domain", "type": "formula", "formula": map[string]any{"op": "domain", "source": "Website"}})
		e.call(c, "write_rows", map[string]any{"table": "Leads", "rows": []any{map[string]any{"Website": "acme.example"}}})
		// Formula values can't be written, so nothing would ever match: every write would add a duplicate.
		start := time.Now()
		mustMatch(t, "formula", e.fail(c, "write_rows", map[string]any{"table": "Leads", "match_on": "Domain", "rows": []any{map[string]any{"Website": "acme.example"}}}), `Domain is a formula column`)
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if total := e.call(c, "read_rows", map[string]any{"table": "Leads"})["total"]; total != float64(1) {
			t.Fatal(total)
		}
	})

	t.Run("MCP access > needs the token when the server has one", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{token: "s3cret"})
		start := time.Now()
		if s := e.ping(map[string]string{"host": "localhost:8787"}); s != 401 {
			t.Fatal(s)
		}
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if s := e.ping(map[string]string{"host": "localhost:8787", "Authorization": "Bearer wrong"}); s != 401 {
			t.Fatal(s)
		}
		c := e.connect("dust.acme.example", "s3cret")
		res, err := c.ListTools(context.Background(), nil)
		if err != nil || len(res.Tools) != len(mcpToolNames) {
			t.Fatal(err, res)
		}
	})

	t.Run("MCP access > without a token, only answers requests addressed to this machine (no DNS rebinding)", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		start := time.Now()
		if s := e.ping(map[string]string{"host": "evil.example:8787"}); s != 403 {
			t.Fatal(s)
		}
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if s := e.ping(map[string]string{"host": "localhost:8787", "Origin": "http://evil.example"}); s != 403 {
			t.Fatal(s)
		}
		for _, host := range []string{"localhost:8787", "127.0.0.1:8787", "[::1]:8787"} {
			if s := e.ping(map[string]string{"host": host}); s != 200 {
				t.Fatal(host, s)
			}
		}
	})

	t.Run("MCP access > allows extra host names when configured", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{allowedHosts: []string{"dust.internal.example"}})
		start := time.Now()
		if s := e.ping(map[string]string{"host": "dust.internal.example"}); s != 200 {
			t.Fatal(s)
		}
		testutil.Within(t, "ping", time.Since(start), testutil.ColdCall)
		if s := e.ping(map[string]string{"host": "other.example"}); s != 403 {
			t.Fatal(s)
		}
	})

	t.Run("MCP access > refuses bodies over 4 MB, quickly", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{})
		big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("x", 5<<20) + `"}}`
		req := httptest.NewRequest("POST", "http://localhost/mcp", strings.NewReader(big))
		req.Host = "localhost:8787"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		start := time.Now()
		rec := httptest.NewRecorder()
		e.app.ServeHTTP(rec, req)
		testutil.Within(t, "refusing 5 MB", time.Since(start), testutil.ColdCall)
		if rec.Code != 413 {
			t.Fatal(rec.Code)
		}
	})

	t.Run("MCP access > can be turned off", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{off: true})
		start := time.Now()
		if s := e.ping(map[string]string{"host": "localhost:8787"}); s != 404 {
			t.Fatal(s)
		}
		testutil.Within(t, "404", time.Since(start), testutil.ColdCall)
	})
}
