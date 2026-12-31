package server

// MCP server: lets Claude, coding agents and other MCP clients read and fill Dust tables.
//
// Served over Streamable HTTP at /mcp by the same process as the app and API, stateless
// (no sessions to keep or leak), with JSON responses.
// Access: when the server has DUST_TOKEN, every call needs `Authorization: Bearer <token>`,
// exactly like /api. Without a token, only requests addressed to this machine are answered
// (Host and Origin must be localhost, 127.0.0.1 or [::1], or a name in DUST_ALLOWED_HOSTS),
// which keeps a web page from reaching the server through DNS rebinding.
//
// Tools take tables and columns by name (or id), the way an agent sees them, and every
// change goes through Ops, so it behaves exactly like the same change in the app.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

const (
	mcpVersion    = "0.1.0"
	mcpReadLimit  = 200
	mcpWriteLimit = 1000
	// mcpMaxBody is the largest request /mcp reads.
	mcpMaxBody = 4 << 20
)

var localHosts = []string{"localhost", "127.0.0.1", "[::1]"}

const mcpInstructions = `Dust is a self-hosted lead-enrichment spreadsheet. Tables have rows and named columns.
Column kinds: text (typed or imported values), formula (computed from other columns), enrichment
(a waterfall across data providers, e.g. find a work email), ai (a Claude prompt per row, optionally
with web search) and http (calls an API per row).

Typical flow: list_tables -> describe_table -> read_rows. To fill a table, use write_rows (upsert with
match_on). To enrich, list_enrichments shows what can run and which providers have keys, add_column
creates the column, run_column runs it and waits for the result. suggest_formula writes a formula
from a plain-words description for add_column. import_google_sheet and export_to_google_sheet move
tables in and out of Google Sheets; import_from_postgres, import_from_bigquery, import_from_snowflake and import_from_databricks make a table from a read-only SQL query, and refresh_import runs it again to bring the table up to date. find_prospects builds a new table of people or companies from
scratch by searching a data provider. list_campaigns and send_to_campaign add a table's rows as leads
to a Smartlead, Instantly, Lemlist, Mailshake, Reply.io or Apollo campaign, matched by email, or a HeyReach
LinkedIn campaign, matched by LinkedIn profile. sync_with_crm keeps a table and a
HubSpot, Salesforce, Pipedrive or Attio object in step on a schedule.

Running enrichment, AI or HTTP columns, and find_prospects, call outside services and can spend the
user's provider credits: check with the user before running a column on many rows or searching.
send_to_campaign hands people to a tool that emails them: confirm the campaign and rows with the user first. Tables and columns are referred
to by name (case-insensitive) or id; rows by id (from read_rows).`

// toolErr is a mistake the agent can fix: returned as a tool error with this text.
func toolErr(format string, a ...any) error { return errors.New(fmt.Sprintf(format, a...)) }

// mcpHostname is the lower-case host name of "host[:port]" or a URL (IPv6 kept in brackets), or "".
func mcpHostname(hostOrURL string) string {
	s := hostOrURL
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return h
}

// MCPHandler serves /mcp: the access rules above, then the MCP server.
func MCPHandler(ops *Ops, settings *Settings, token string, allowedHosts []string) http.Handler {
	allowed := map[string]bool{}
	for _, h := range localHosts {
		allowed[h] = true
	}
	for _, h := range allowedHosts {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			allowed[h] = true
		}
	}
	server := newMCPServer(ops, settings)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, MaxRequestBodyBytes: mcpMaxBody,
		// The Host and Origin checks below replace the SDK's own, which would refuse a token-holding
		// client that reaches this server through a local reverse proxy.
		DisableLocalhostProtection: true,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			if !SafeEqual(r.Header.Get("Authorization"), "Bearer "+token) {
				_ = WriteJSON(w, 401, map[string]string{"error": "unauthorized"})
				return
			}
		} else {
			host := mcpHostname(r.Host)
			origin := r.Header.Get("Origin")
			if host == "" || !allowed[host] || (origin != "" && !allowed[mcpHostname(origin)]) {
				_ = WriteJSON(w, 403, map[string]string{"error": "this MCP server only answers requests addressed to this machine; set DUST_TOKEN to reach it from elsewhere, or add the host name to DUST_ALLOWED_HOSTS"})
				return
			}
		}
		if r.ContentLength > mcpMaxBody {
			_ = WriteJSON(w, 413, map[string]string{"error": "body over 4 MB"})
			return
		}
		handler.ServeHTTP(w, r)
	})
}

// args are a tool call's arguments, checked against the tool's schema with defaults filled in.
type args map[string]any

func (a args) str(k string) string {
	s, _ := a[k].(string)
	return s
}

func (a args) has(k string) bool { _, ok := a[k]; return ok && a[k] != nil }

func (a args) obj(k string) args {
	m, _ := a[k].(map[string]any)
	return m
}

func (a args) strs(k string) []string {
	list, _ := a[k].([]any)
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out
}

func (a args) num(k string) float64 {
	n, _ := a[k].(float64)
	return n
}

type mcpTools struct {
	ops      *Ops
	settings *Settings
}

func ptrBool(b bool) *bool { return &b }

var (
	readOnly = &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: ptrBool(false), IdempotentHint: true, OpenWorldHint: ptrBool(false)}
	writes   = &mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(false)}
)

const tableProp = `"table": {"type": "string", "description": "Table name (case-insensitive) or id"}`

// toolDef is one of Dust's tools, which the MCP server and the in-app agent both offer.
type toolDef struct {
	Name, Title, Desc string
	Ann               *mcp.ToolAnnotations
	Input             *jsonschema.Schema
	resolved          *jsonschema.Resolved
	run               func(ctx context.Context, a args, raw *core.JNode) (any, error)
}

// call checks the arguments against the tool's schema and runs it. Its answer is JSON; an error is
// the message for whoever called (a mistake it can fix, or what went wrong).
func (d *toolDef) call(ctx context.Context, rawArgs []byte) (string, error) {
	if len(rawArgs) == 0 || string(rawArgs) == "null" {
		rawArgs = []byte("{}")
	}
	a := map[string]any{}
	if err := json.Unmarshal(rawArgs, &a); err != nil {
		return "", errors.New("arguments must be a JSON object")
	}
	if err := d.resolved.ApplyDefaults(&a); err != nil {
		return "", err
	}
	if err := d.resolved.Validate(a); err != nil {
		return "", errors.New("invalid arguments: " + err.Error())
	}
	// The arguments as sent, keeping key order (rows' fields become columns in that order).
	tree, _ := core.ParseJSON(rawArgs)
	out, err := d.run(ctx, a, tree)
	if err != nil {
		return "", err
	}
	text, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(text), nil
}

func newMCPServer(ops *Ops, settings *Settings) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "dust", Version: mcpVersion}, &mcp.ServerOptions{Instructions: mcpInstructions})
	for _, d := range dustTools(ops, settings) {
		server.AddTool(&mcp.Tool{Name: d.Name, Title: d.Title, Description: d.Desc, Annotations: d.Ann, InputSchema: d.Input}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			text, err := d.call(ctx, req.Params.Arguments)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
			}
			var structured any
			_ = json.Unmarshal([]byte(text), &structured)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, StructuredContent: structured}, nil
		})
	}
	return server
}

// dustTools is every tool, in the order clients list them.
func dustTools(ops *Ops, settings *Settings) []*toolDef {
	var tools []*toolDef
	m := &mcpTools{ops, settings}
	// addCtx adds a tool whose work takes the call's context (cancelled when the caller gives up).
	addCtx := func(name, title, desc string, ann *mcp.ToolAnnotations, schema string, run func(ctx context.Context, a args, raw *core.JNode) (any, error)) {
		var s jsonschema.Schema
		if err := json.Unmarshal([]byte(`{"type": "object", "properties": {`+schema+`}}`), &s); err != nil {
			panic(fmt.Errorf("%s: schema: %w", name, err))
		}
		resolved, err := s.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
		if err != nil {
			panic(fmt.Errorf("%s: schema: %w", name, err))
		}
		tools = append(tools, &toolDef{Name: name, Title: title, Desc: desc, Ann: ann, Input: &s, resolved: resolved, run: run})
	}

	add := func(name, title, desc string, ann *mcp.ToolAnnotations, schema string, run func(a args, raw *core.JNode) (any, error)) {
		addCtx(name, title, desc, ann, schema, func(_ context.Context, a args, raw *core.JNode) (any, error) { return run(a, raw) })
	}

	// ------------------------------------------------------------------ read

	add("list_tables", "List tables", "Lists every table with its id, number of rows and column names. Start here to find the table to work on.", readOnly, ``, m.listTables)
	add("describe_table", "Describe a table",
		"Shows a table's columns: kind (text, formula, enrichment, ai, http), what each computes or calls, whether it runs automatically or on a schedule, and how many cells are filled, empty or failed. Use it before reading, writing or running columns.",
		readOnly, tableProp, m.describeTable)
	add("read_rows", "Read rows",
		fmt.Sprintf("Reads rows as {id, values: {column name: value}}, a page at a time (up to %d; follow next_offset). Optionally pick columns and filter on one column. Failed cells are listed under errors. Row ids are what update_cell, get_cell and run_column take.", mcpReadLimit),
		readOnly, tableProp+`,
		"columns": {"type": "array", "items": {"type": "string"}, "description": "Column names to include; default: all"},
		"where": {"type": "object", "required": ["column", "op"], "properties": {
			"column": {"type": "string"},
			"op": {"type": "string", "enum": ["equals", "contains", "empty", "not_empty"]},
			"value": {"type": "string", "description": "For equals and contains; case-insensitive"}}},
		"offset": {"type": "integer", "minimum": 0, "default": 0},
		"limit": {"type": "integer", "minimum": 1, "maximum": `+fmt.Sprint(mcpReadLimit)+`, "default": 50, "description": "Rows per page, at most `+fmt.Sprint(mcpReadLimit)+`"}`,
		m.readRows)
	add("get_cell", "Explain a cell",
		"Shows one cell in full: its value and status, which provider or source it came from, the confidence, the web sources an AI answer used, every provider tried in the waterfall, the error if it failed, and its last 10 runs and edits (newest first), so you can see what it said before.",
		readOnly, tableProp+`, "row": {"type": "string", "description": "Row id"}, "column": {"type": "string", "description": "Column name or id"}`, m.getCell)
	add("list_enrichments", "List enrichments",
		"Lists the enrichments add_column can create (find a work email, enrich a person or a company, verify an email, find a phone, detect a tech stack...), with their inputs and outputs, and which providers are ready (free, or with an API key set). Also says whether AI columns can run, and lists ready-made AI prompts (ai_presets: summarise, categorise, personalised opener, fit score...) that add_column takes as ai.preset.",
		readOnly, ``, m.listEnrichments)
	add("run_status", "Run status",
		"Shows, for each column that runs (enrichment, ai, http), whether it is running and how far along, and how many cells are filled, empty or failed.",
		readOnly, tableProp+`, "column": {"type": "string", "description": "Only this column"}`, m.runStatus)

	// ------------------------------------------------------------------ write

	add("create_table", "Create a table",
		"Creates an empty table with the given text columns (default: First name, Last name, Company domain). Fill it with write_rows.",
		writes, `"name": {"type": "string", "minLength": 1}, "columns": {"type": "array", "items": {"type": "string", "minLength": 1}, "maxItems": 100}`, m.createTable)
	add("write_rows", "Write rows",
		fmt.Sprintf("Adds rows (up to %d per call), each an object of {column name: value}. With match_on, a row whose value in that column matches (case-insensitive) is updated instead of added, so the same rows can be written again safely. Fields the table has no column for become new text columns unless add_columns is false. A blank value never clears a cell. Formula columns are computed and can't be written; auto-run columns start on the new rows.", mcpWriteLimit),
		writes, tableProp+`,
		"rows": {"type": "array", "minItems": 1, "maxItems": `+fmt.Sprint(mcpWriteLimit)+`, "items": {"type": "object", "additionalProperties": {"type": ["string", "number", "boolean", "null"]}}},
		"match_on": {"type": "string", "description": "Column whose value identifies a row, e.g. Email or Domain"},
		"add_columns": {"type": "boolean", "default": true}`, m.writeRows)
	add("update_cell", "Update a cell",
		"Sets one cell's value (null or an empty string clears it). Overrides an enriched value, noting it was set by an agent. Formula columns can't be set.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), IdempotentHint: true, OpenWorldHint: ptrBool(false)},
		tableProp+`, "row": {"type": "string", "description": "Row id"}, "column": {"type": "string"}, "value": {"type": ["string", "null"]}`, m.updateCell)
	add("add_column", "Add a column",
		`Adds a column. Kinds: text; formula ({op: domain|first_name|last_name|lower|trim, source: column} or {op: template, template: "{{First name}} {{Last name}}"} or a lead score {op: score, rules: [{column, test, value, points}]}, which adds up the points of the rules each row passes and recomputes whenever a cell changes); enrichment ({recipe, output, inputs: {recipe input: column}}, see list_enrichments; providers default to the recipe's ready ones, free first); ai ({prompt with {{Column}} placeholders, web_search}, or {preset} from list_enrichments' ai_presets, filled with this table's columns. Some presets have <angle bracket> parts only the user can decide, such as their categories: for those, pass the preset's prompt with them filled in as prompt instead); http ({url with {{Column}} placeholders, method, headers, body, extract: path into the JSON answer}). lookup ({table, key, match, return, output}): for each row, the rows of another table whose match column equals this row's key; free, and runs like an enrichment. Columns are referred to by name. auto_run fills new and changed rows by itself; schedule re-runs it hourly, daily or weekly, and signal raises a signal when a re-run finds a change. champions turns a job-change column into champion tracking. Adding a column doesn't run it: use run_column.`,
		writes, tableProp+`,
		"name": {"type": "string", "minLength": 1},
		"type": {"type": "string", "enum": ["text", "formula", "enrichment", "ai", "http", "lookup"]},
		"formula": {"type": "object", "required": ["op"], "properties": {
			"op": {"type": "string", "enum": ["template", "domain", "first_name", "last_name", "lower", "trim", "score"]},
			"source": {"type": "string"}, "template": {"type": "string"},
			"rules": {"type": "array", "maxItems": 30, "description": "For op score (a lead score): points added when a row passes each rule", "items": {"type": "object", "required": ["column", "test", "points"], "properties": {
				"column": {"type": "string"},
				"test": {"type": "string", "enum": ["equals", "not_equals", "contains", "not_contains", "is_empty", "not_empty", "greater_than", "less_than"]},
				"value": {"type": "string"},
				"points": {"type": "number", "description": "Non-zero, between -10000 and 10000; negative to count against"}}}}}},
		"enrichment": {"type": "object", "required": ["recipe", "output", "inputs"], "properties": {
			"recipe": {"type": "string"}, "output": {"type": "string"},
			"inputs": {"type": "object", "additionalProperties": {"type": "string"}, "description": "Recipe input name -> column name"},
			"providers": {"type": "array", "items": {"type": "string"}, "description": "Waterfall order; default: the recipe's ready providers"},
			"min_confidence": {"type": "integer", "minimum": 0, "maximum": 100}}},
		"ai": {"type": "object", "properties": {
			"prompt": {"type": "string"},
			"preset": {"type": "string", "description": "A preset id from list_enrichments' ai_presets; used when there's no prompt"},
			"web_search": {"type": "boolean", "description": "Default: true, or the preset's choice"},
			"model": {"type": "string"},
			"effort": {"type": "string", "enum": ["low", "medium", "high"]},
			"memory": {"type": "boolean", "description": "Remember what each cell found: re-runs are shown the last answer and report what changed, and NO CHANGE keeps the cell (an account agent; give it a schedule)"},
			"approve": {"type": "boolean", "description": "Ask before changing: a run's new answers wait beside the value as proposals (list_proposals) until approved (review_proposals), so nothing reaches formulas or a CRM push unapproved"}}},
		"http": {"type": "object", "required": ["url"], "properties": {
			"url": {"type": "string"},
			"method": {"type": "string", "enum": ["GET", "POST", "PUT", "PATCH", "DELETE"], "description": "Default: GET"},
			"headers": {"type": "object", "additionalProperties": {"type": "string"}},
			"body": {"type": "string"}, "extract": {"type": "string"}}},
		"lookup": {"type": "object", "required": ["table", "key", "match"], "properties": {
			"table": {"type": "string", "description": "The other table, by name or id"},
			"key": {"type": "string", "description": "This table's column to look up"},
			"match": {"type": "string", "description": "The other table's column to find it in (case and spaces ignored)"},
			"return": {"type": "string", "description": "The other table's column to show; not needed for count"},
			"output": {"type": "string", "enum": ["first", "all", "count"], "description": "Default: first (the first non-empty value); all joins every distinct value; count is how many rows match"}}},
		"auto_run": {"type": "boolean"},
		"only_when": {"type": "object", "description": "A run condition: the column only ever runs on rows that match all (or any) of these rules, and skips the rest for free", `+condSchema+`},
		"schedule": {"type": "string", "enum": ["hourly", "daily", "weekly"]},
		"signal": {"type": "string", "enum": ["changed", "increased", "decreased"], "description": "With schedule: raise a signal (sidebar feed and webhook) when a re-run finds the value changed, or a number went up or down."},
		"champions": {"type": "string", "description": "Champion tracking, on a job-change column (enrichment person_profile, output company_name, signal changed): when someone moves, add them at the new company as a new row, in \"this table\" or the named table."}`, m.addColumn)
	add("find_duplicates", "Find duplicate rows",
		"Finds rows that hold the same value in the given columns (all of them filled and matching), ignoring case, extra spaces, www. and URL paths, so acme.io and https://www.acme.io/about match. Lists up to 20 groups with their rows' values, how many empty cells a merge would fill, and the values it would drop (conflicts). Use it before merge_duplicates.",
		readOnly, tableProp+`, "columns": {"type": "array", "minItems": 1, "items": {"type": "string"}, "description": "Column names, e.g. [\"Email\"] or [\"First name\", \"Company\"]"}`, m.findDuplicates)
	add("merge_duplicates", "Merge duplicate rows",
		"Merges the duplicates find_duplicates found by the same columns: in each group the first row is kept, its empty cells are filled from the others, and the others are deleted. Values in conflict are dropped from the deleted rows. This deletes rows and can't be undone: show the user find_duplicates' result and confirm first.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(true), OpenWorldHint: ptrBool(false)},
		tableProp+`, "columns": {"type": "array", "minItems": 1, "items": {"type": "string"}}`, m.mergeDuplicates)
	addCtx("suggest_formula", "Write a formula from a description",
		"Asks Claude (the server's Anthropic key) for a formula column described in plain words, such as \"full name\", \"the domain of their email\" or \"score VPs at big companies higher\", and checks it like a saved formula: if it doesn't check out, Claude gets one more try with the problem. Returns the formula in the shape add_column takes (columns by name), what it does in a sentence, and its values on the first 5 rows. Changes nothing: show the user the explanation and preview, then pass formula to add_column with type formula. With column, it rewrites that formula column's formula, which then can't read the column itself.",
		&mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		tableProp+`, "description": {"type": "string", "minLength": 1, "maxLength": 1000, "description": "What the formula should give, in plain words"},
		"column": {"type": "string", "description": "A formula column whose formula this rewrites (left out of what the formula may read)"}`, m.suggestFormula)
	addCtx("import_google_sheet", "Import a Google Sheet",
		"Makes a new table from a Google Sheet's tab, its first row becoming the column names. The url is the sheet's link (the tab open in it is the one read) or its id. A sheet shared with anyone with the link needs no setup; a private one must be shared with the server's Google service account (Settings). With a service account, tab picks a tab by name. Returns the new table's id and name, its rows and columns.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"url": {"type": "string", "description": "The Google Sheet's link, e.g. https://docs.google.com/spreadsheets/d/.../edit#gid=0"},
		"tab": {"type": "string", "description": "A tab by name (needs a service account); default: the link's tab"},
		"name": {"type": "string", "description": "The new table's name; default: the tab's name"}`, m.importGoogleSheet)
	addCtx("import_from_postgres", "Import from Postgres",
		"Makes a new table from one SQL query run against the Postgres database connected in Dust's Settings (or DUST_POSTGRES_URL): each result column becomes a column, each row a row, values as Postgres prints them. The query runs in a read-only transaction, so it can only read: use a SELECT. At most 50,000 rows and 60 seconds. Returns the new table's id and name, its rows and columns.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"query": {"type": "string", "minLength": 1, "description": "One SELECT, e.g. SELECT name, domain FROM accounts WHERE customer"},
		"name": {"type": "string", "description": "The new table's name; default: Postgres import"}`, m.importFromPostgres)
	addCtx("import_from_bigquery", "Import from BigQuery",
		"Makes a new table from one GoogleSQL query run in BigQuery with the Google service account in Dust's Settings (the same key Google Sheets uses), in its project: each result column becomes a column, each row a row. A dry run checks the query first and only a SELECT runs, so it can only read; name tables as dataset.table. Queries are billed to the project by bytes scanned. At most 50,000 rows and 60 seconds. Returns the new table's id and name, its rows and columns.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"query": {"type": "string", "minLength": 1, "description": "One SELECT, e.g. SELECT name, domain FROM sales.accounts"},
		"name": {"type": "string", "description": "The new table's name; default: BigQuery import"}`, m.importFromBigQuery)
	addCtx("import_from_snowflake", "Import from Snowflake",
		"Makes a new table from one SQL query run in Snowflake as the user of the connection in Dust's Settings (or DUST_SNOWFLAKE_URL), on its warehouse: each result column becomes a column, each row a row. The query is first compiled as SELECT * FROM (query), which runs nothing and which only a query can be, so only a query ever runs. Warehouse time is billed to the account. At most 50,000 rows and 60 seconds. Returns the new table's id and name, its rows and columns.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"query": {"type": "string", "minLength": 1, "description": "One SELECT, e.g. SELECT NAME, DOMAIN FROM SALES.ACCOUNTS"},
		"name": {"type": "string", "description": "The new table's name; default: Snowflake import"}`, m.importFromSnowflake)
	addCtx("import_from_databricks", "Import from Databricks",
		"Makes a new table from one SQL query run on the Databricks SQL warehouse in Dust's Settings (or DUST_DATABRICKS_URL), as the access token's user: each result column becomes a column, each row a row. The query is first compiled as EXPLAIN SELECT * FROM (query), which runs nothing and which only a query can be, so only a query ever runs. Warehouse time is billed to the workspace. At most 50,000 rows and 60 seconds. Returns the new table's id and name, its rows and columns.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"query": {"type": "string", "minLength": 1, "description": "One SELECT, e.g. SELECT name, domain FROM main.sales.accounts"},
		"name": {"type": "string", "description": "The new table's name; default: Databricks import"}`, m.importFromDatabricks)
	addCtx("refresh_import", "Refresh a warehouse import",
		"Runs the query a table was imported with (from Postgres, BigQuery, Snowflake or Databricks) again and brings the table up to date, matched on its key column: new rows are added (auto-run columns then enrich them), changed values updated and new result columns added. Rows the query no longer returns stay, and a blank never clears a cell. Warehouse time is billed to the account. Returns how many rows were added, updated and are no longer in the query.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		tableProp, m.refreshImport)
	addCtx("find_prospects", "Find people or companies",
		"Builds a list from scratch: searches a data provider (Apollo, People Data Labs, Prospeo or Ocean.io, with the user's own key) for people or companies matching the filters, or for companies like some you name (similar_to, Ocean.io), and puts what it finds in a new table. People rows have first and last name, title, company, company domain, email, LinkedIn URL and location, ready for enrichment columns; company rows have name, domain, industry, employees, location, founded year and LinkedIn URL. Give at least one filter; values within a filter are alternatives, and every filter given must match. This spends provider credits (Apollo: 1 per person revealed or per 100 companies; People Data Labs: 1 per record; Ocean.io: 0.2 per company): confirm the search and its limit with the user first. Returns the new table, its columns, how many rows, the total that matched and the credits spent.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"kind": {"type": "string", "enum": ["people", "companies"], "description": "What to find"},
		"titles": {"type": "array", "items": {"type": "string"}, "description": "Job titles (people only), e.g. VP Sales; similar titles match too"},
		"keywords": {"type": "array", "items": {"type": "string"}, "description": "Industries or keywords of the company, e.g. fintech"},
		"locations": {"type": "array", "items": {"type": "string"}, "description": "Cities, regions or countries (for people, where they are)"},
		"domains": {"type": "array", "items": {"type": "string"}, "description": "Only these companies, by domain"},
		"similar_to": {"type": "array", "items": {"type": "string"}, "description": "Companies only: find lookalikes of these companies, by domain (Ocean.io only)"},
		"technologies": {"type": "array", "items": {"type": "string"}, "description": "Tools the company uses now, e.g. Salesforce, HubSpot (Apollo only)"},
		"hiring": {"type": "array", "items": {"type": "string"}, "description": "Companies only: job titles in their open job postings, e.g. SDR (Apollo only)"},
		"funded_since": {"type": "string", "description": "Companies only: latest funding round on or after this date, YYYY-MM-DD (Apollo only)"},
		"intent_product": {"type": "string", "description": "Companies only: your product on G2 (its slug, as in g2.com/products/<slug>, or id): find companies researching it, its category or its competitors (G2 buyer intent only)"},
		"min_intent": {"type": "integer", "minimum": 0, "maximum": 100, "description": "Lowest G2 intent score, 0 to 100 (G2 only)"},
		"active_days": {"type": "integer", "minimum": 1, "maximum": 365, "description": "Count G2 activity in the last this many days (default 30; G2 only)"},
		"min_employees": {"type": "integer", "minimum": 0, "description": "Fewest employees at the company"},
		"max_employees": {"type": "integer", "minimum": 0, "description": "Most employees at the company"},
		"limit": {"type": "integer", "minimum": 1, "maximum": 1000, "description": "Most records to find (default 100); each can cost a credit"},
		"provider": {"type": "string", "enum": ["apollo", "pdl", "prospeo", "ocean", "g2"], "description": "Default: the first with a key that can run the search (Ocean.io for similar_to, Apollo for technologies, hiring or funded_since, G2 for intent_product)"},
		"name": {"type": "string", "description": "The new table's name; default: named after the filters"}`, m.findProspects)
	addCtx("list_campaigns", "List sending-tool campaigns",
		"Lists the campaigns in Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach, Apollo, Outreach or Salesloft, and the audiences in Meta, LinkedIn Ads or Google Ads (the user's own keys) that send_to_campaign can add leads to: the tool given, or every tool with a key. Each has the tool, the campaign's id, name and status.",
		&mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		`"tool": {"type": "string", "enum": `+sendingToolEnum()+`, "description": "Default: every tool with a key"}`, m.listCampaigns)
	addCtx("send_to_campaign", "Add rows to a sending-tool campaign",
		"Adds a table's rows as leads to a Smartlead, Instantly, Lemlist or Mailshake campaign, a Reply.io or Apollo sequence, a HeyReach LinkedIn campaign, an Outreach sequence, a Salesloft cadence, or a Meta, LinkedIn or Google Ads audience (by id or name, from list_campaigns), matched by email (HeyReach: by LinkedIn profile URL; ad audiences: by email hashed with SHA-256): each person is sent once, rows without a usable email (or profile) are left out, and people already in a campaign are left alone by the tool. Lead fields (email, firstName, lastName, company, title, website, linkedin) are filled from columns guessed by name (Email, Work email, First name, Company, Title...) unless fields maps them to columns; custom adds the campaign's own template variables from columns. The campaign then emails these people: confirm the campaign and rows with the user first. Waits up to wait_seconds for the push to end and reports how many leads were added, already there, refused or left out.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		tableProp+`, "tool": {"type": "string", "enum": `+sendingToolEnum()+`, "description": "Default: the first tool with a key"},
		"campaign": {"type": "string", "description": "The campaign's id or name"},
		"from": {"type": "string", "description": "Outreach and Apollo: the mailbox, HeyReach: the LinkedIn account to send from, by id or email address (default: the only one)"},
		"fields": {"type": "object", "description": "Lead field -> column name, e.g. {\"email\": \"Work email\"}; overrides the guesses (an empty name unmaps one)", "additionalProperties": {"type": "string"}},
		"custom": {"type": "object", "description": "Template variable -> column name, e.g. {\"opener\": \"AI opener\"}", "additionalProperties": {"type": "string"}},
		"rows": {"type": "array", "items": {"type": "string"}, "description": "Only these row ids"},
		"wait_seconds": {"type": "number", "minimum": 0, "maximum": 300, "default": 60}`, m.sendToCampaign)
	addCtx("sync_with_crm", "Keep a table and a CRM in step",
		"Sets up, changes, runs or turns off a table's scheduled sync with HubSpot, Salesforce, Pipedrive or Attio. pull reads the CRM's records into the table, matched by its record ID column (tables imported from the CRM have one): new records become rows, so auto-run columns enrich them, and changed values are updated; a blank never clears a cell. push sends the table to the CRM with the column mapping saved by the table's last push, which overwrites the CRM's values for those fields: confirm with the user first. every is hourly, daily or weekly, or off to stop syncing. run_now runs the sync straight away and returns what it did. With only table, returns the current sync (or that there is none).",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(true), OpenWorldHint: ptrBool(true)},
		tableProp+`, "crm": {"type": "string", "enum": `+jsonList(CrmIDs)+`},
		"object": {"type": "string", "description": "contacts or companies (HubSpot); leads, contacts or accounts (Salesforce); persons or organizations (Pipedrive); people or companies (Attio)"},
		"every": {"type": "string", "enum": ["hourly", "daily", "weekly", "off"]},
		"pull": {"type": "boolean"}, "push": {"type": "boolean"},
		"run_now": {"type": "boolean", "description": "Run the sync now (after any change) and report what it did"}`, m.syncWithCrm)
	add("list_automations", "List a table's automations",
		"Lists a table's automations: each one's rule (when), what it does (then), whether it is on, how many rows it has acted on and its last run.",
		readOnly, tableProp, m.listAutomations)
	addCtx("automate", "Act on rows when they come to match",
		"Makes an automation: when a row of table comes to match when, the table acts on it once: campaign: true adds it to the campaign of the table's last send_to_campaign (same tool, campaign and fields), crm and object push it with the mapping of the table's last push there, webhook posts it as JSON. Edits, runs, imports, webhooks and CRM syncs all count. Rows that match already are left alone unless existing is true. With automation (its name or id): changes it (name, when, the action, enabled) or, with delete, deletes it. It sends rows out of Dust on its own from then on: confirm with the user first.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(true), OpenWorldHint: ptrBool(true)},
		tableProp+`, "name": {"type": "string", "maxLength": 100},
		"automation": {"type": "string", "description": "An existing automation to change or delete, by name or id"},
		"when": {"type": "object", "description": "The rows it acts on, each once, when they come to match", `+condSchema+`},
		"campaign": {"type": "boolean", "description": "Add rows to the campaign of the table's last send_to_campaign"},
		"crm": {"type": "string", "enum": `+jsonList(CrmIDs)+`}, "object": {"type": "string", "description": "With crm: contacts or companies (HubSpot); leads, contacts or accounts (Salesforce); persons or organizations (Pipedrive); people or companies (Attio)"},
		"webhook": {"type": "string", "description": "An http(s) URL to post rows to (a Slack incoming webhook works as is)"},
		"existing": {"type": "boolean", "description": "Also act on the rows that match now"},
		"enabled": {"type": "boolean"}, "delete": {"type": "boolean"}`, m.automate)
	addCtx("export_to_google_sheet", "Export a table to a Google Sheet",
		"Writes every row of a table into a tab of a Google Sheet, column names first, as plain values (a value starting with = stays text). The tab is created if it doesn't exist; if it does, what it held is replaced, which can't be undone: confirm with the user first. Needs the server's Google service account (Settings), and the sheet shared with its address as an editor. url and tab default to the table's last export, the tab to the table's name.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(true), OpenWorldHint: ptrBool(true)},
		tableProp+`, "url": {"type": "string", "description": "The Google Sheet's link; default: where the table was last exported"},
		"tab": {"type": "string", "maxLength": 100, "description": "The tab to write; default: the last export's, else the table's name"}`, m.exportToGoogleSheet)
	add("save_column", "Save a column for other tables",
		"Saves a column (enrichment, AI, HTTP, formula or lookup) as a reusable building block, under name (default: its own; the same name replaces an earlier one). The columns it reads are kept by name; add_saved_column adds it to another table.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), IdempotentHint: true, OpenWorldHint: ptrBool(false)},
		tableProp+`, "column": {"type": "string", "description": "The column to save, by name or id"}, "name": {"type": "string"}`, m.saveColumn)
	add("list_saved_columns", "List saved columns",
		"Lists the saved columns: reusable enrichments, AI prompts, HTTP calls, formulas and lookups, each with the columns it needs (by name) in the table it is added to.",
		readOnly, ``, m.listSavedColumns)
	add("add_saved_column", "Add a saved column",
		"Adds a saved column to a table. The columns it needs are found by name; inputs picks a column for any the table has under another name ({\"Domain\": \"Website domain\"}). Adding it doesn't run it: use run_column.",
		writes, tableProp+`, "saved": {"type": "string", "description": "The saved column, by name or id"}, "name": {"type": "string", "description": "The new column's name (default: the saved name)"},
		"inputs": {"type": "object", "description": "Needed column -> this table's column name", "additionalProperties": {"type": "string"}}`, m.addSavedColumn)
	add("create_audience", "Make an audience",
		"Makes a new table that keeps itself in step with the rows of other tables (an audience, or live segment): each source is a table, optionally narrowed by one of its saved views, and rows are merged on key, a column every source has (an email or a domain). The first source's values win. It refreshes on its own a moment after a source changes; columns added to it keep their values.",
		writes, `"name": {"type": "string"}, "key": {"type": "string", "description": "The column rows are matched on, in every source (any case)"},
		"sources": {"type": "array", "minItems": 1, "maxItems": 10, "items": {"type": "object", "required": ["table"], "properties": {
			"table": {"type": "string", "description": "Table name (case-insensitive) or id"}, "view": {"type": "string", "description": "A saved view of that table, by name or id; default: all its rows"}}}}`, m.createAudience)
	add("refresh_audience", "Refresh an audience",
		"Brings an audience in step with its sources now (it also does so on its own after they change) and says what changed.",
		writes, tableProp, m.refreshAudience)
	add("list_proposals", "List proposed changes",
		"Lists the changes waiting for approval in a table: answers that AI columns set to ask before changing (approve) found, each with the row, the column, the current value, the proposed one, when it was found and its sources. Nothing reaches the table until review_proposals approves it.",
		readOnly, tableProp, m.listProposals)
	add("review_proposals", "Approve or reject proposed changes",
		"Approves (writes them into the table, keeping the old value as the previous one, and lets formulas, auto-run columns and CRM pushes follow) or rejects proposed changes: those of some rows in column, every one in column, or every one in the table. Show the user what changes first.",
		writes, tableProp+`, "action": {"type": "string", "enum": ["approve", "reject"]}, "column": {"type": "string", "description": "Only this column's (name or id)"},
		"rows": {"type": "array", "items": {"type": "string"}, "description": "Only these row ids (needs column)"}`, m.reviewProposals)
	add("run_column", "Run a column",
		"Runs an enrichment, ai or http column: on empty cells (default), on every row (all), or only on failed cells (errors), optionally just for some row ids. Waits up to wait_seconds for it to finish and reports how many cells are filled, empty or failed, with a few example errors and the provider credits the run spent. This calls outside services and can spend the user's provider credits: confirm with the user before running many rows.",
		&mcp.ToolAnnotations{DestructiveHint: ptrBool(false), OpenWorldHint: ptrBool(true)},
		tableProp+`, "column": {"type": "string"},
		"mode": {"type": "string", "enum": ["empty", "all", "errors"], "default": "empty"},
		"rows": {"type": "array", "items": {"type": "string"}, "description": "Only these row ids"},
		"wait_seconds": {"type": "number", "minimum": 0, "maximum": 120, "default": 30}`, m.runColumn)
	return tools
}

// ------------------------------------------------------------------ lookups

func (m *mcpTools) findTable(ref string) (*core.Table, error) {
	if t, err := m.ops.Store.GetTable(ref); err != nil || t != nil {
		return t, err
	}
	all, err := m.ops.Store.ListTables()
	if err != nil {
		return nil, err
	}
	var hits []core.Table
	for _, t := range all {
		if norm(t.Name) == norm(ref) {
			hits = append(hits, t)
		}
	}
	if len(hits) == 1 {
		return &hits[0], nil
	}
	if len(hits) > 1 {
		ids := make([]string, len(hits))
		for i, t := range hits {
			ids[i] = t.ID
		}
		return nil, toolErr(`%d tables are called "%s": use an id (%s)`, len(hits), ref, strings.Join(ids, ", "))
	}
	names := make([]string, len(all))
	for i, t := range all {
		names[i] = t.Name + " (" + t.ID + ")"
	}
	list := strings.Join(names, ", ")
	if list == "" {
		list = "none yet"
	}
	return nil, toolErr(`no table "%s". Tables: %s`, ref, list)
}

func findColumn(table *core.Table, ref string, columns []core.Column) (*core.Column, error) {
	for i := range columns {
		if columns[i].ID == ref {
			return &columns[i], nil
		}
	}
	for i := range columns {
		if norm(columns[i].Name) == norm(ref) {
			return &columns[i], nil
		}
	}
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c.Name
	}
	list := strings.Join(names, ", ")
	if list == "" {
		list = "none"
	}
	return nil, toolErr(`no column "%s" in %s. Columns: %s`, ref, table.Name, list)
}

func (m *mcpTools) column(t *core.Table, ref string) (*core.Column, []core.Column, error) {
	cols, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, nil, err
	}
	c, err := findColumn(t, ref, cols)
	return c, cols, err
}

func columnKind(c *core.Column) string {
	if c.Config.Type == "enrich" {
		return "enrichment"
	}
	return c.Config.Type
}

type readiness struct {
	providers map[string]bool
	ai        bool
	model     string
}

func (m *mcpTools) ready() readiness {
	info := m.settings.Describe()
	r := readiness{providers: map[string]bool{}}
	for _, p := range info["providers"].([]map[string]any) {
		r.providers[p["id"].(string)] = p["keySource"] != nil
	}
	ai := info["ai"].(map[string]any)
	r.ai, r.model = ai["keySource"] != nil, ai["model"].(string)
	return r
}

func cellCounts(col *core.Column, rows []core.Row) map[string]int {
	filled, errs := 0, 0
	for _, r := range rows {
		cell, ok := r.Cells[col.ID]
		if ok && cell.Status == "error" {
			errs++
		} else if ok && strings.TrimSpace(cell.Str()) != "" {
			filled++
		}
	}
	return map[string]int{"filled": filled, "empty": len(rows) - filled - errs, "errors": errs}
}

func (m *mcpTools) describeColumn(col *core.Column, columns []core.Column, rows []core.Row) map[string]any {
	name := func(id string) string {
		for _, c := range columns {
			if c.ID == id {
				return c.Name
			}
		}
		return id
	}
	cfg := col.Config
	out := map[string]any{"id": col.ID, "name": col.Name, "type": columnKind(col)}
	set := func(k string, v string) {
		if v != "" {
			out[k] = v
		}
	}
	switch cfg.Type {
	case "formula":
		out["op"] = cfg.Op
		if cfg.Source != "" {
			out["source"] = name(cfg.Source)
		}
		if cfg.Op == "score" {
			parts := make([]string, len(cfg.ScoreRules))
			for i, r := range cfg.ScoreRules {
				sign := ""
				if r.Points > 0 {
					sign = "+"
				}
				parts[i] = sign + core.FormatPoints(r.Points) + " if " + core.DescribeRule(r.CondRule, name(r.ColumnID))
			}
			out["scores"] = strings.Join(parts, "; ")
		}
		set("template", cfg.Template)
	case "enrich":
		inputs := map[string]string{}
		for k, v := range cfg.Inputs {
			inputs[k] = name(v)
		}
		out["recipe"], out["output"], out["inputs"], out["providers"] = cfg.Recipe, cfg.Output, inputs, cfg.Providers
		if cfg.MinConfidence != nil {
			out["min_confidence"] = *cfg.MinConfidence
		}
	case "ai":
		out["prompt"], out["web_search"] = cfg.Prompt, cfg.WebSearch
		set("model", cfg.Model)
		set("effort", cfg.Effort)
		if cfg.Memory {
			out["memory"] = true
		}
		if cfg.Approve {
			out["approve"] = true
		}
	case "http":
		out["method"], out["url"] = cfg.Method, cfg.URL
		set("extract", cfg.Extract)
	case "lookup":
		out["looks_up"] = m.describeLookup(cfg)
		out["key"], out["output"] = name(cfg.LookupKey), cfg.Output
	}
	if cfg.AutoRun {
		out["auto_run"] = true
	}
	set("schedule", cfg.Refresh)
	if cfg.Signal != nil {
		out["signal"] = cfg.Signal
	}
	if run := m.ops.Runner.Status(col.ID); run.Running {
		out["running"] = map[string]int{"done": run.Done, "total": run.Total}
	}
	for k, v := range cellCounts(col, rows) {
		out[k] = v
	}
	return out
}

// ------------------------------------------------------------------ read

func (m *mcpTools) listTables(args, *core.JNode) (any, error) {
	all, err := m.ops.Store.ListTables()
	if err != nil {
		return nil, err
	}
	tables := []map[string]any{}
	for _, t := range all {
		cols, err := m.ops.Store.ListColumns(t.ID)
		if err != nil {
			return nil, err
		}
		names := make([]string, len(cols))
		for i, c := range cols {
			names[i] = c.Name
		}
		n := 0
		if t.RowCount != nil {
			n = *t.RowCount
		} else {
			rows, err := m.ops.Store.ListRows(t.ID)
			if err != nil {
				return nil, err
			}
			n = len(rows)
		}
		tables = append(tables, map[string]any{"id": t.ID, "name": t.Name, "rows": n, "columns": names, "created_at": t.CreatedAt})
	}
	return map[string]any{"tables": tables}, nil
}

func (m *mcpTools) describeTable(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	cols, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	rows, err := m.ops.Store.ListRows(t.ID)
	if err != nil {
		return nil, err
	}
	described := make([]map[string]any, len(cols))
	for i := range cols {
		described[i] = m.describeColumn(&cols[i], cols, rows)
	}
	return map[string]any{"id": t.ID, "name": t.Name, "rows": len(rows), "columns": described}, nil
}

func (m *mcpTools) readRows(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	all, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	cols := all
	if refs := a.strs("columns"); len(refs) > 0 {
		cols = nil
		for _, ref := range refs {
			c, err := findColumn(t, ref, all)
			if err != nil {
				return nil, err
			}
			cols = append(cols, *c)
		}
	}
	rows, err := m.ops.Store.ListRows(t.ID)
	if err != nil {
		return nil, err
	}
	total := len(rows)
	if where := a.obj("where"); where != nil {
		col, err := findColumn(t, where.str("column"), all)
		if err != nil {
			return nil, err
		}
		op := where.str("op")
		if (op == "equals" || op == "contains") && !where.has("value") {
			return nil, toolErr(`where.op "%s" needs a value`, op)
		}
		want := norm(where.str("value"))
		kept := rows[:0:0]
		for _, r := range rows {
			cell := r.Cells[col.ID]
			v := norm(cell.Str())
			if (op == "empty" && v == "") || (op == "not_empty" && v != "") || (op == "equals" && v == want) || (op == "contains" && strings.Contains(v, want)) {
				kept = append(kept, r)
			}
		}
		rows = kept
	}
	offset, limit := int(a.num("offset")), int(a.num("limit"))
	end := min(offset+limit, len(rows))
	page := []map[string]any{}
	for _, r := range rows[min(offset, len(rows)):end] {
		values := map[string]any{}
		errs := map[string]string{}
		for _, c := range cols {
			cell, ok := r.Cells[c.ID]
			values[c.Name] = nil
			if ok && cell.Value != nil {
				values[c.Name] = *cell.Value
			}
			if ok && cell.Status == "error" {
				msg := "failed"
				if cell.Meta != nil && cell.Meta.Error != "" {
					msg = cell.Meta.Error
				}
				errs[c.Name] = msg
			}
		}
		item := map[string]any{"id": r.ID, "values": values}
		if len(errs) > 0 {
			item["errors"] = errs
		}
		page = append(page, item)
	}
	var next any
	if offset+limit < len(rows) {
		next = offset + limit
	}
	return map[string]any{"table": t.Name, "total": total, "matched": len(rows), "offset": offset, "next_offset": next, "rows": page}, nil
}

func (m *mcpTools) getCell(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	row, err := m.ops.Store.GetRow(a.str("row"))
	if err != nil {
		return nil, err
	}
	if row == nil || row.TableID != t.ID {
		return nil, toolErr("row not found: %s", a.str("row"))
	}
	col, _, err := m.column(t, a.str("column"))
	if err != nil {
		return nil, err
	}
	cell, ok := row.Cells[col.ID]
	if !ok {
		cell = core.Cell{Status: "idle"}
		if col.Config.Type == "text" {
			cell.Status = "empty"
		}
	}
	out := map[string]any{"table": t.Name, "row": row.ID, "column": col.Name, "value": cell.Value, "status": cell.Status}
	if mt := cell.Meta; mt != nil {
		put := func(k, v string) {
			if v != "" {
				out[k] = v
			}
		}
		put("source", mt.Provider)
		if mt.Confidence != nil {
			out["confidence"] = *mt.Confidence
		}
		if mt.LowConfidence {
			out["low_confidence"] = true
		}
		if mt.Sources != nil {
			out["sources"] = mt.Sources
		}
		put("error", mt.Error)
		put("updated_at", mt.UpdatedAt)
		put("previous", mt.Previous)
		put("changed_at", mt.ChangedAt)
		if mt.Attempts != nil {
			attempts := make([]map[string]any, len(mt.Attempts))
			for i, at := range mt.Attempts {
				attempts[i] = map[string]any{"provider": at.Provider, "outcome": at.Outcome, "ms": at.Ms, "credits": at.Credits}
				if at.Cached {
					attempts[i]["cached"] = true
				}
				if at.Note != "" {
					attempts[i]["note"] = at.Note
				}
			}
			out["attempts"] = attempts
		}
	}
	if col.Config.Type != "text" {
		runs, err := m.ops.Store.ListCellRuns(row.ID, col.ID)
		if err != nil {
			return nil, err
		}
		history := []map[string]any{}
		for _, r := range runs[:min(10, len(runs))] {
			h := map[string]any{"at": r.At, "kind": r.Kind, "status": r.Status, "value": r.Value}
			if r.Provider != "" {
				h["source"] = r.Provider
			}
			if r.Credits != nil {
				h["credits"] = *r.Credits
			}
			if r.Error != "" {
				h["error"] = r.Error
			}
			if r.Ms != nil {
				h["ms"] = *r.Ms
			}
			history = append(history, h)
		}
		out["history"] = history
	}
	return out, nil
}

var presetSlot = regexp.MustCompile(`\{\{@(\w+)\}\}`)

func (m *mcpTools) listEnrichments(args, *core.JNode) (any, error) {
	r := m.ready()
	infos := map[string]core.ProviderInfo{}
	for _, p := range core.ProviderList {
		infos[p.Info().ID] = p.Info()
	}
	enrichments := []map[string]any{}
	for _, rec := range core.RecipeList {
		inputs := make([]map[string]any, len(rec.Inputs))
		for i, in := range rec.Inputs {
			inputs[i] = map[string]any{"name": in.Name, "label": in.Label, "required": in.Required}
		}
		providers := make([]map[string]any, len(rec.DefaultProviders))
		for i, id := range rec.DefaultProviders {
			info, known := infos[id]
			name := id
			if known {
				name = info.Name
			}
			providers[i] = map[string]any{"id": id, "name": name, "ready": r.providers[id], "free": info.KeyEnv == ""}
		}
		enrichments = append(enrichments, map[string]any{"id": rec.ID, "label": rec.Label, "description": rec.Description, "inputs": inputs, "outputs": rec.Outputs, "providers": providers})
	}
	presets := make([]map[string]any, len(core.AIPresets))
	for i, p := range core.AIPresets {
		presets[i] = map[string]any{"id": p.ID, "label": p.Label, "description": p.Description, "column_name": p.Name, "web_search": p.WebSearch, "prompt": presetSlot.ReplaceAllString(p.Template, "{{<${1} column>}}")}
	}
	return map[string]any{"enrichments": enrichments, "ai": map[string]any{"ready": r.ai, "model": r.model}, "ai_presets": presets}, nil
}

func (m *mcpTools) runStatus(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	all, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	var cols []core.Column
	if a.has("column") {
		c, err := findColumn(t, a.str("column"), all)
		if err != nil {
			return nil, err
		}
		cols = []core.Column{*c}
	} else {
		for _, c := range all {
			if core.IsRunnable(c.Config.Type) {
				cols = append(cols, c)
			}
		}
	}
	rows, err := m.ops.Store.ListRows(t.ID)
	if err != nil {
		return nil, err
	}
	totals, err := m.ops.Store.CreditTotals(t.ID)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for i := range cols {
		s := m.ops.Runner.Status(cols[i].ID)
		item := map[string]any{"column": cols[i].Name, "type": columnKind(&cols[i]), "running": s.Running, "done": s.Done, "total": s.Total, "credits_spent": totals[cols[i].ID].Credits}
		if b := cols[i].Config.Budget; b != nil {
			item["credit_budget"] = *b
		}
		if w := cols[i].Config.When; w != nil {
			item["runs_only_when"] = describeCondition(w, all)
		}
		for k, v := range cellCounts(&cols[i], rows) {
			item[k] = v
		}
		out = append(out, item)
	}
	return map[string]any{"columns": out}, nil
}

// ------------------------------------------------------------------ write

func (m *mcpTools) createTable(a args, _ *core.JNode) (any, error) {
	name := strings.TrimSpace(a.str("name"))
	if name == "" {
		return nil, toolErr("name is empty")
	}
	names := []string{"First name", "Last name", "Company domain"}
	if cols := a.strs("columns"); len(cols) > 0 {
		names = make([]string, len(cols))
		for i, c := range cols {
			names[i] = strings.TrimSpace(c)
		}
	}
	seen := map[string]bool{}
	for _, n := range names {
		if seen[norm(n)] {
			return nil, toolErr(`column "%s" is listed twice`, n)
		}
		seen[norm(n)] = true
	}
	var t core.Table
	err := m.ops.Store.Tx(func(tx *store.Store) error {
		var err error
		if t, err = tx.CreateTable(name); err != nil {
			return err
		}
		for _, n := range names {
			if _, err := tx.AddColumn(t.ID, n, core.ColumnConfig{Type: "text"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": t.ID, "name": t.Name, "columns": names}, nil
}

func (m *mcpTools) writeRows(a args, raw *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	match := ""
	if a.has("match_on") {
		col, _, err := m.column(t, a.str("match_on"))
		if err != nil {
			return nil, err
		}
		if col.Config.Type == "formula" {
			return nil, toolErr("%s is a formula column: its values are computed, so rows can't be matched on it. Match on the column it reads instead", col.Name)
		}
		match = col.ID
	}
	list := raw.Get("rows").Vals
	rows := make([]core.Fields, len(list))
	for i, item := range list {
		rows[i] = core.Fields{Values: map[string]string{}}
		for j, k := range item.Keys {
			rows[i].Set(k, item.Vals[j].Text())
		}
	}
	addColumns, _ := a["add_columns"].(bool)
	res, err := m.ops.UpsertRows(t.ID, rows, UpsertOptions{MatchColumnID: match, AddColumns: addColumns, Provider: "mcp", Reason: "rows written over MCP"})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (m *mcpTools) updateCell(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	col, _, err := m.column(t, a.str("column"))
	if err != nil {
		return nil, err
	}
	var value *string
	if v, ok := a["value"].(string); ok {
		value = &v
	}
	row, err := m.ops.SetCellValue(t.ID, a.str("row"), col.ID, value, "mcp")
	if err != nil {
		return nil, err
	}
	cell := row.Cells[col.ID]
	return map[string]any{"row": row.ID, "column": col.Name, "value": cell.Value}, nil
}

func (m *mcpTools) addColumn(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	columns, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	var signal map[string]any
	if a.has("signal") {
		if !a.has("schedule") {
			return nil, toolErr("signal needs a schedule: a signal fires when a scheduled re-run finds a change")
		}
		signal = map[string]any{"when": a.str("signal")}
	}
	if a.has("champions") {
		if signal == nil || signal["when"] != "changed" {
			return nil, toolErr(`champions needs signal "changed" (and a schedule): it acts when someone's company changes`)
		}
		target := strings.TrimSpace(a.str("champions"))
		if target == "" || strings.EqualFold(target, "this table") || target == t.ID || norm(target) == norm(t.Name) {
			signal["champions"] = map[string]any{}
		} else {
			other, err := m.findTable(target)
			if err != nil {
				return nil, err
			}
			signal["champions"] = map[string]any{"table": other.ID}
		}
	}
	ref := func(name string) (string, error) {
		c, err := findColumn(t, name, columns)
		if err != nil {
			return "", err
		}
		return c.ID, nil
	}
	typ := a.str("type")
	need := func(what, example string) error { return toolErr(`a %s column needs "%s": %s`, typ, what, example) }
	var when map[string]any
	if w := a.obj("only_when"); w != nil {
		if when, err = conditionArg(w, ref); err != nil {
			return nil, err
		}
	}
	extra := func(cfg map[string]any) map[string]any {
		if a["auto_run"] == true {
			cfg["autoRun"] = true
		}
		if when != nil {
			cfg["when"] = when
		}
		if a.has("schedule") {
			cfg["refresh"] = a.str("schedule")
		}
		if signal != nil {
			cfg["signal"] = signal
		}
		return cfg
	}
	var config map[string]any
	switch typ {
	case "text":
		config = map[string]any{"type": "text"}
	case "formula":
		f := a.obj("formula")
		if f == nil {
			return nil, need("formula", `{"op": "domain", "source": "Website"}`)
		}
		config = map[string]any{"type": "formula", "op": f.str("op")}
		if list, ok := f["rules"].([]any); ok {
			rules := []any{}
			for _, item := range list {
				r, _ := item.(map[string]any)
				id, err := ref(args(r).str("column"))
				if err != nil {
					return nil, err
				}
				rules = append(rules, map[string]any{"columnId": id, "op": args(r).str("test"), "value": r["value"], "points": r["points"]})
			}
			config["rules"] = rules
		}
		if f.has("template") {
			config["template"] = f.str("template")
		}
		if f.has("source") {
			if config["source"], err = ref(f.str("source")); err != nil {
				return nil, err
			}
		}
	case "enrichment":
		e := a.obj("enrichment")
		if e == nil {
			return nil, need("enrichment", `{"recipe": "work_email", "output": "email", "inputs": {"first_name": "First name", "last_name": "Last name", "domain": "Domain"}}`)
		}
		recipe, ok := core.Recipes[e.str("recipe")]
		if !ok {
			ids := make([]string, len(core.RecipeList))
			for i, r := range core.RecipeList {
				ids[i] = r.ID
			}
			return nil, toolErr(`no enrichment "%s". Enrichments: %s`, e.str("recipe"), strings.Join(ids, ", "))
		}
		providers := e.strs("providers")
		if len(providers) == 0 {
			r := m.ready()
			for _, p := range recipe.DefaultProviders {
				if r.providers[p] {
					providers = append(providers, p)
				}
			}
		}
		if len(providers) == 0 {
			return nil, toolErr("no provider for %s has an API key yet (%s); the user can add one in Settings", recipe.Label, strings.Join(recipe.DefaultProviders, ", "))
		}
		inputs := map[string]any{}
		for k, v := range e.obj("inputs") {
			s, _ := v.(string)
			if inputs[k], err = ref(s); err != nil {
				return nil, err
			}
		}
		config = extra(map[string]any{"type": "enrich", "recipe": recipe.ID, "output": e.str("output"), "inputs": inputs, "providers": providers})
		if e.has("min_confidence") {
			config["minConfidence"] = e.num("min_confidence")
		}
	case "ai":
		ai := a.obj("ai")
		prompt := ""
		if ai != nil {
			prompt = strings.TrimSpace(ai.str("prompt"))
		}
		if ai == nil || (prompt == "" && !ai.has("preset")) {
			return nil, toolErr(`an ai column needs a prompt or a preset: {"prompt": "What does {{Company}} sell?"} or {"preset": "summarise"}`)
		}
		var preset *core.AIPreset
		if prompt == "" {
			for i := range core.AIPresets {
				if core.AIPresets[i].ID == ai.str("preset") {
					preset = &core.AIPresets[i]
				}
			}
			if preset == nil {
				ids := make([]string, len(core.AIPresets))
				for i, p := range core.AIPresets {
					ids[i] = p.ID
				}
				return nil, toolErr(`no preset "%s". Presets: %s`, ai.str("preset"), strings.Join(ids, ", "))
			}
			names := make([]string, len(columns))
			for i, c := range columns {
				names[i] = c.Name
			}
			prompt = core.FillAIPreset(*preset, names)
		} else {
			prompt = ai.str("prompt")
		}
		webSearch := true
		if preset != nil {
			webSearch = preset.WebSearch
		}
		if w, ok := ai["web_search"].(bool); ok {
			webSearch = w
		}
		config = extra(map[string]any{"type": "ai", "prompt": prompt, "webSearch": webSearch})
		if m, _ := ai["memory"].(bool); m {
			config["memory"] = true
		}
		if ok, _ := ai["approve"].(bool); ok {
			config["approve"] = true
		}
		if ai.has("model") {
			config["model"] = ai.str("model")
		}
		if ai.has("effort") {
			config["effort"] = ai.str("effort")
		} else if preset != nil && preset.Effort != "" {
			config["effort"] = preset.Effort
		}
	case "http":
		h := a.obj("http")
		if h == nil {
			return nil, need("http", `{"url": "https://api.example.com/companies?domain={{Domain}}", "extract": "data.name"}`)
		}
		headerMap := h.obj("headers")
		keys := make([]string, 0, len(headerMap))
		for k := range headerMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		headers := []map[string]any{}
		for _, k := range keys {
			headers = append(headers, map[string]any{"name": k, "value": headerMap[k]})
		}
		// Defaulted here, not in the schema: a nested default would make an "http" object appear on
		// every call, which then fails its own "url" requirement.
		method := h.str("method")
		if method == "" {
			method = "GET"
		}
		config = extra(map[string]any{"type": "http", "method": method, "url": h.str("url"), "headers": headers})
		if h.has("body") {
			config["body"] = h.str("body")
		}
		if h.has("extract") {
			config["extract"] = h.str("extract")
		}
	}
	if typ == "lookup" {
		l := a.obj("lookup")
		if l == nil {
			return nil, need("lookup", `{"table": "Companies", "key": "Domain", "match": "Domain", "return": "Employees"}`)
		}
		other, err := m.findTable(l.str("table"))
		if err != nil {
			return nil, err
		}
		if other == nil {
			return nil, toolErr("no table named %s", l.str("table"))
		}
		otherCols, err := m.ops.Store.ListColumns(other.ID)
		if err != nil {
			return nil, err
		}
		key, err := ref(l.str("key"))
		if err != nil {
			return nil, err
		}
		match, err := findColumn(other, l.str("match"), otherCols)
		if err != nil {
			return nil, err
		}
		config = extra(map[string]any{"type": "lookup", "table": other.ID, "key": key, "match": match.ID, "output": l.str("output")})
		if l.has("return") {
			ret, err := findColumn(other, l.str("return"), otherCols)
			if err != nil {
				return nil, err
			}
			config["return"] = ret.ID
		}
	}
	// CreateColumn checks a config as decoded JSON, the way it arrives over the API.
	b, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	var decoded any
	if err := json.Unmarshal(b, &decoded); err != nil {
		return nil, err
	}
	col, err := m.ops.CreateColumn(t.ID, a.str("name"), decoded)
	if err != nil {
		return nil, err
	}
	cols, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	rows, err := m.ops.Store.ListRows(t.ID)
	if err != nil {
		return nil, err
	}
	return m.describeColumn(col, cols, rows), nil
}

func (m *mcpTools) runColumn(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	col, _, err := m.column(t, a.str("column"))
	if err != nil {
		return nil, err
	}
	if col.Config.Type == "text" {
		return nil, toolErr("%s is a text column: there is nothing to run", col.Name)
	}
	if col.Config.Type == "ai" && !m.ready().ai {
		return nil, toolErr("AI columns need an Anthropic API key; the user can add one in Settings")
	}
	var rowIDs []string
	if a.has("rows") {
		rowIDs = a.strs("rows")
	}
	started, err := m.ops.Runner.Start(t.ID, col.ID, RunOptions{Mode: a.str("mode"), RowIDs: rowIDs})
	queued := started.Queued
	if err != nil {
		if strings.Contains(err.Error(), "already running") {
			return nil, toolErr("%s is already running; check run_status", col.Name)
		}
		return nil, err
	}
	if wait := a.num("wait_seconds"); wait > 0 {
		done := make(chan struct{})
		go func() {
			m.ops.Runner.Wait(col.ID)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Duration(wait * float64(time.Second))):
		}
	}
	status := m.ops.Runner.Status(col.ID)
	rows, err := m.ops.Store.ListRows(t.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"column": col.Name, "queued": queued, "finished": !status.Running}
	if started.Skipped > 0 {
		out["skipped_by_run_condition"] = started.Skipped
	}
	if status.Running {
		out["done"], out["total"], out["hint"] = status.Done, status.Total, "still running: call run_status to follow it"
		out["credits"] = status.Credits
		if len(status.ByProvider) > 0 {
			out["credits_by_provider"] = status.ByProvider
		}
	} else if last := m.ops.Runner.LastRun(col.ID); last != nil && queued > 0 {
		out["credits"] = last.Credits
		if len(last.ByProvider) > 0 {
			out["credits_by_provider"] = last.ByProvider
		}
	}
	for k, v := range cellCounts(col, rows) {
		out[k] = v
	}
	var samples []map[string]any
	for _, r := range rows {
		if cell, ok := r.Cells[col.ID]; ok && cell.Status == "error" && len(samples) < 3 {
			msg := "failed"
			if cell.Meta != nil && cell.Meta.Error != "" {
				msg = cell.Meta.Error
			}
			samples = append(samples, map[string]any{"row": r.ID, "error": msg})
		}
	}
	if samples != nil {
		out["error_samples"] = samples
	}
	return out, nil
}

// describeCondition writes a run condition the way a person would say it.
func describeCondition(c *core.RunCondition, cols []core.Column) string {
	names := map[string]string{}
	for _, col := range cols {
		names[col.ID] = col.Name
	}
	words := map[string]string{
		"equals": "is", "not_equals": "is not", "contains": "contains", "not_contains": "doesn't contain",
		"is_empty": "is empty", "not_empty": "is not empty", "greater_than": ">", "less_than": "<",
	}
	parts := make([]string, len(c.Rules))
	for i, r := range c.Rules {
		parts[i] = names[r.ColumnID] + " " + words[r.Op]
		if r.Value != "" {
			parts[i] += " " + strconv.Quote(r.Value)
		}
	}
	join := " and "
	if c.Match == "any" {
		join = " or "
	}
	return strings.Join(parts, join)
}

// describeLookup names a lookup's other table and columns: "Companies › Domain → Employees".
func (m *mcpTools) describeLookup(cfg core.ColumnConfig) string {
	t, _ := m.ops.Store.GetTable(cfg.LookupTable)
	if t == nil {
		return "(a deleted table)"
	}
	cols, _ := m.ops.Store.ListColumns(t.ID)
	name := func(id string) string {
		for _, c := range cols {
			if c.ID == id {
				return c.Name
			}
		}
		return "(deleted column)"
	}
	s := t.Name + " › " + name(cfg.LookupMatch)
	if cfg.Output != "count" {
		s += " → " + name(cfg.LookupReturn)
	}
	return s
}

// dupKeys resolves the columns argument of the duplicate tools.
func (m *mcpTools) dupKeys(t *core.Table, a args) ([]string, []core.Column, error) {
	columns, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, nil, err
	}
	var keys []string
	for _, name := range a.strs("columns") {
		c, err := findColumn(t, name, columns)
		if err != nil {
			return nil, nil, err
		}
		keys = append(keys, c.ID)
	}
	if len(keys) == 0 {
		return nil, nil, toolErr("name the columns that identify a duplicate, e.g. [\"Email\"]")
	}
	return keys, columns, nil
}

func (m *mcpTools) findDuplicates(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	keys, columns, err := m.dupKeys(t, a)
	if err != nil {
		return nil, err
	}
	rows, err := m.ops.Store.ListRows(t.ID)
	if err != nil {
		return nil, err
	}
	groups := findDuplicates(rows, keys, columnIDs(columns))
	byID := map[string]core.Row{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	names := map[string]string{}
	for _, c := range columns {
		names[c.ID] = c.Name
	}
	dupes := 0
	out := []map[string]any{}
	for i, g := range groups {
		dupes += len(g.Rows) - 1
		if i >= 20 {
			continue
		}
		var list []map[string]any
		for _, id := range g.Rows {
			values := map[string]any{}
			for _, c := range columns {
				cell := byID[id].Cells[c.ID]
				if v := cell.Str(); v != "" {
					values[c.Name] = v
				}
			}
			list = append(list, map[string]any{"id": id, "values": values})
		}
		conflicts := []map[string]any{}
		for _, c := range g.Conflicts {
			conflicts = append(conflicts, map[string]any{"row": c.RowID, "column": names[c.ColumnID], "kept": c.Kept, "dropped": c.Dropped})
		}
		out = append(out, map[string]any{"keep": g.Keep, "rows": list, "fills": g.Fills, "conflicts": conflicts})
	}
	return map[string]any{"groups": len(groups), "duplicate_rows": dupes, "shown": out}, nil
}

func (m *mcpTools) mergeDuplicates(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	keys, _, err := m.dupKeys(t, a)
	if err != nil {
		return nil, err
	}
	res, err := m.ops.MergeDuplicates(t, keys, nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"groups_merged": res.Groups, "rows_removed": res.Removed, "cells_filled": res.Filled, "values_dropped": res.Conflicts}, nil
}

func (m *mcpTools) saveColumn(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	columns, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	c, err := findColumn(t, a.str("column"), columns)
	if err != nil {
		return nil, err
	}
	s, err := m.ops.SaveColumn(t.ID, c.ID, a.str("name"))
	if err != nil {
		return nil, mcpErr(err)
	}
	return map[string]any{"id": s.ID, "name": s.Name, "kind": s.Type, "needs": s.Needs}, nil
}

func (m *mcpTools) listSavedColumns(a args, _ *core.JNode) (any, error) {
	out := []map[string]any{}
	for _, s := range m.ops.SavedColumns() {
		out = append(out, map[string]any{"id": s.ID, "name": s.Name, "kind": s.Type, "needs": s.Needs})
	}
	return map[string]any{"saved_columns": out}, nil
}

func (m *mcpTools) addSavedColumn(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	inputs := map[string]string{}
	for k, v := range a.obj("inputs") {
		s, _ := v.(string)
		inputs[k] = s
	}
	col, err := m.ops.AddSavedColumn(t.ID, a.str("saved"), a.str("name"), inputs)
	if err != nil {
		return nil, mcpErr(err)
	}
	return map[string]any{"table": t.Name, "column": col.Name, "id": col.ID, "kind": string(col.Type)}, nil
}

// jsonList is a list of strings as a JSON array, for the tools' schemas.
func jsonList(l []string) string {
	b, _ := json.Marshal(l)
	return string(b)
}

// sendingToolEnum is every sending tool's id as a JSON array, for the tools' schemas.
func sendingToolEnum() string {
	ids := make([]string, 0, len(sending.Tools))
	for _, t := range sending.Tools {
		ids = append(ids, t.ID)
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// condSchema is a run condition's rules, by column name, as tools take them.
const condSchema = `"required": ["rules"], "properties": {
			"match": {"type": "string", "enum": ["all", "any"], "description": "Default: all"},
			"rules": {"type": "array", "maxItems": 10, "items": {"type": "object", "required": ["column", "test"], "properties": {
				"column": {"type": "string"},
				"test": {"type": "string", "enum": ["equals", "not_equals", "contains", "not_contains", "is_empty", "not_empty", "greater_than", "less_than"]},
				"value": {"type": "string", "description": "Not used by is_empty and not_empty; a number for greater_than and less_than"}}}}}`

// conditionArg turns a tool's {match, rules: [{column, test, value}]} into a run condition with column ids.
func conditionArg(w args, ref func(string) (string, error)) (map[string]any, error) {
	when := map[string]any{"match": w.str("match")}
	if when["match"] == "" {
		when["match"] = "all"
	}
	rules := []any{}
	list, _ := w["rules"].([]any)
	for _, item := range list {
		r, _ := item.(map[string]any)
		id, err := ref(args(r).str("column"))
		if err != nil {
			return nil, err
		}
		rules = append(rules, map[string]any{"columnId": id, "op": args(r).str("test"), "value": r["value"]})
	}
	when["rules"] = rules
	return when, nil
}
