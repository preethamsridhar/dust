// Package cli is Dust's command line: import, run and export tables from scripts and cron. It talks
// to a running Dust server over its HTTP API (DUST_URL, DUST_TOKEN), so it works the same against a
// local server, a Docker container or a remote one.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Usage is the help text.
const Usage = `Dust command line. It talks to a running Dust server.

  dust tables                              list tables: id, name, rows (tab-separated)
  dust import <file.csv | -> [--name N]    import a CSV into a new table; prints its id
  dust import-crm <hubspot|salesforce|pipedrive|attio> <object> [--fields a,b] [--limit N] [--name N]
                                           import CRM records into a new table; prints its id
  dust run <table> <column> [--mode empty|all|errors] [--no-wait]
                                           run a column and wait for it to finish
  dust export <table> [-o file.csv]        write a table as CSV (to standard output by default)
  dust backup [file.db] [--dir D]          save a consistent copy of the whole database while Dust runs
                                           (admins; named dust-backup-<time>.db by default)
  dust export-pg <table> [--to schema.table] copy a table into Postgres (DUST_POSTGRES_URL or Settings);
                                           again to the same place by default
  dust import-pg <query> [--name N]        make a new table from one read-only SELECT against that
                                           Postgres; prints its id
  dust export-bq <table> [--to dataset.table] copy a table into BigQuery with the Google service
                                           account; again to the same place by default
  dust import-bq <query> [--name N]        make a new table from one read-only GoogleSQL SELECT, run in
                                           BigQuery with that service account; prints its id
  dust export-snowflake <table> [--to schema.table] copy a table into Snowflake (DUST_SNOWFLAKE_URL
                                           and key, or Settings); again to the same place by default
  dust import-snowflake <query> [--name N] make a new table from one read-only query, run in Snowflake
                                           as that user; prints its id
  dust export-databricks <table> [--to schema.table] copy a table into Databricks (DUST_DATABRICKS_URL
                                           and token, or Settings); again to the same place by default
  dust import-databricks <query> [--name N] make a new table from one read-only query, run on that
                                           Databricks warehouse; prints its id
  dust export-fivetran <table> [--url URL] [--header NAME --secret S] send every row to a Fivetran
                                           Webhooks connection, which loads it into your warehouse; again
                                           to the same place by default
  dust refresh <table>                     run a warehouse import's query again: new rows added, changed
                                           ones updated, matched on its key column
  dust dedupe <table> --by <column>[,<column>] [--merge]
                                           find rows that match on those columns; --merge keeps the
                                           first of each group, fills its gaps and deletes the rest
  dust formula <table> "<description>" [--add <name> | --column <formula column>]
                                           ask Claude for a formula column described in words; shows it
                                           and its first values, --add adds it, --column rewrites one
  dust find <people|companies> [--title T] [--keyword K] [--location L] [--domain D]
            [--min-employees N] [--max-employees N] [--limit N] [--provider apollo|pdl|prospeo] [--name N]
                                           search a provider for people or companies into a new table
                                           (your own key; it spends provider credits); prints its id
  dust campaigns [smartlead|instantly|lemlist|replyio|mailshake|heyreach|apollo|outreach|salesloft|meta|linkedinads|googleads]
                                           list sending-tool campaigns: tool, id, name, status
  dust send <table> --campaign C [--tool T] [--field email=Column] [--custom var=Column] [--row id]
                                           add a table's rows as leads to a campaign, by email; lead
                                           fields are guessed from column names unless --field sets them
  dust sync <table> [--crm hubspot|salesforce|pipedrive|attio --object O --every hourly|daily|weekly --pull --push]
            [--now] [--off]           keep a table and a CRM in step on a schedule: pull new and
                                           changed records in, push the table out; shows the sync
                                           with no flags, --now runs it, --off stops it
  dust automations <table> [--on NAME | --off NAME | --delete NAME]
                                           list a table's automations (rule, action, rows acted on,
                                           last run), or turn one on or off, or delete it
  dust import-sheet <link> [--tab T] [--name N]
                                           import a Google Sheet's tab into a new table; prints its id
  dust export-sheet <table> [--url <link>] [--tab T]
                                           write a table into a Google Sheet's tab, replacing it (needs a
                                           service account); again to the same place by default
  dust serve [-env-file .env]              start the server (what plain "dust" does)

Tables and columns are named by id or by name (any case). Settings:
  DUST_URL    the server (default http://127.0.0.1:8787, or the PORT it uses)
  DUST_TOKEN  the server's token, if it has one
`

var commands = []string{"tables", "import", "import-crm", "find", "campaigns", "send", "sync", "automations", "run", "export", "export-pg", "import-pg", "export-bq", "import-bq", "export-snowflake", "import-snowflake", "export-databricks", "import-databricks", "export-fivetran", "refresh", "dedupe", "formula", "import-sheet", "export-sheet", "backup", "help"}

// IsCommand is true when the arguments are a command line, not the server's own flags.
func IsCommand(args []string) bool {
	if len(args) == 0 || args[0] == "serve" {
		return false
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "-help" {
		return true
	}
	return !strings.HasPrefix(args[0], "-")
}

// usageError is a wrong command line: exit code 2.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// Run runs one command and returns its exit code: 0 done, 1 failed, 2 wrong usage.
func Run(ctx context.Context, args []string, env map[string]string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" || args[0] == "-help" {
		fmt.Fprint(stdout, Usage)
		return 0
	}
	c := &client{base: baseURL(env), token: env["DUST_TOKEN"], http: &http.Client{Timeout: 5 * time.Minute}, ctx: ctx}
	cmd, rest := args[0], args[1:]
	var err error
	switch cmd {
	case "tables":
		err = c.tables(stdout)
	case "import":
		err = c.importCSV(rest, stdin, stdout, stderr)
	case "import-crm":
		err = c.importCRM(rest, stdout, stderr)
	case "run":
		err = c.run(rest, stdout)
	case "export":
		err = c.export(rest, stdout)
	case "backup":
		err = c.backup(rest, stdout)
	case "import-pg":
		err = c.importQuery("import-pg", "/tables/import/postgres", `"SELECT name, domain FROM accounts"`, rest, stdout, stderr)
	case "import-bq":
		err = c.importQuery("import-bq", "/tables/import/bigquery", "\"SELECT name, domain FROM `sales.accounts`\"", rest, stdout, stderr)
	case "import-snowflake":
		err = c.importQuery("import-snowflake", "/tables/import/snowflake", `"SELECT NAME, DOMAIN FROM SALES.ACCOUNTS"`, rest, stdout, stderr)
	case "import-databricks":
		err = c.importQuery("import-databricks", "/tables/import/databricks", `"SELECT name, domain FROM main.sales.accounts"`, rest, stdout, stderr)
	case "refresh":
		err = c.refresh(rest, stdout)
	case "export-pg":
		err = c.exportPostgres(rest, stdout)
	case "export-bq":
		err = c.exportBigQuery(rest, stdout)
	case "export-fivetran":
		err = c.exportFivetran(rest, stdout)
	case "export-snowflake":
		err = c.exportSnowflake(rest, stdout)
	case "export-databricks":
		err = c.exportWarehouse("export-databricks", "databricks", "catalog", rest, stdout)
	case "dedupe":
		err = c.dedupe(rest, stdout)
	case "formula":
		err = c.formula(rest, stdout)
	case "campaigns":
		err = c.campaigns(rest, stdout)
	case "send":
		err = c.send(rest, stdout, stderr)
	case "sync":
		err = c.sync(rest, stdout)
	case "automations":
		err = c.automations(rest, stdout)
	case "find":
		err = c.find(rest, stdout, stderr)
	case "import-sheet":
		err = c.importSheet(rest, stdout, stderr)
	case "export-sheet":
		err = c.exportSheet(rest, stdout)
	default:
		err = usageError{fmt.Sprintf("unknown command %s (commands: %s)", cmd, strings.Join(commands, ", "))}
	}
	var ue usageError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ue):
		fmt.Fprintln(stderr, "dust:", ue.msg)
		fmt.Fprintln(stderr, `Run "dust help" for the commands.`)
		return 2
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(stderr, "dust: interrupted")
		return 130
	default:
		fmt.Fprintln(stderr, "dust:", err)
		return 1
	}
}

func baseURL(env map[string]string) string {
	if u := strings.TrimRight(env["DUST_URL"], "/"); u != "" {
		return u
	}
	port := env["PORT"]
	if port == "" || port == "0" {
		port = "8787"
	}
	return "http://127.0.0.1:" + port
}

// flags parses a command's flags, which may come before or after its arguments.
func flags(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, usageError{err.Error()}
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

// ---------------------------------------------------------------- HTTP

type client struct {
	base, token string
	http        *http.Client
	ctx         context.Context
}

// do calls the API and returns the body of a 2xx answer; anything else becomes a plain error.
func (c *client) do(method, path, contentType string, body io.Reader) ([]byte, error) {
	res, err := c.request(method, path, contentType, body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// request calls the API and returns a 2xx answer for the caller to read (and close); anything else
// becomes a plain error.
func (c *client) request(method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(c.ctx, method, c.base+"/api"+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if c.ctx.Err() != nil {
			return nil, c.ctx.Err()
		}
		return nil, fmt.Errorf("can't reach Dust at %s: is the server running? (start it with \"dust\", or set DUST_URL)", c.base)
	}
	if res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == 401 {
		if c.token == "" {
			return nil, errors.New("the server wants a token: set DUST_TOKEN")
		}
		return nil, errors.New("the server refused DUST_TOKEN")
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return nil, errors.New(e.Error)
	}
	return nil, fmt.Errorf("%s %s: HTTP %d", method, path, res.StatusCode)
}

func (c *client) getJSON(path string, v any) error {
	b, err := c.do("GET", path, "", nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (c *client) postJSON(path string, body, v any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	b, err := c.do("POST", path, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	return json.Unmarshal(b, v)
}

// ---------------------------------------------------------------- names

type table struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RowCount *int   `json:"rowCount"`
}

type column struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// pick finds what a name or id means: the id, else the exact name, else the name in any case.
func pick[T any](what, ref string, items []T, id, name func(T) string) (T, error) {
	var zero T
	for _, it := range items {
		if id(it) == ref {
			return it, nil
		}
	}
	var exact, folded []T
	for _, it := range items {
		if name(it) == ref {
			exact = append(exact, it)
		} else if strings.EqualFold(name(it), ref) {
			folded = append(folded, it)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return zero, fmt.Errorf("more than one %s is named %s: use its id", what, ref)
	case len(folded) == 1:
		return folded[0], nil
	case len(folded) > 1:
		return zero, fmt.Errorf("more than one %s matches %s: use its id", what, ref)
	}
	return zero, fmt.Errorf("no %s named %s", what, ref)
}

func (c *client) table(ref string) (table, error) {
	var all []table
	if err := c.getJSON("/tables", &all); err != nil {
		return table{}, err
	}
	return pick("table", ref, all, func(t table) string { return t.ID }, func(t table) string { return t.Name })
}

// ---------------------------------------------------------------- commands

func (c *client) tables(out io.Writer) error {
	var all []table
	if err := c.getJSON("/tables", &all); err != nil {
		return err
	}
	for _, t := range all {
		n := 0
		if t.RowCount != nil {
			n = *t.RowCount
		}
		fmt.Fprintf(out, "%s\t%s\t%d\n", t.ID, t.Name, n)
	}
	return nil
}

func rowsWord(n int) string {
	if n == 1 {
		return "1 row"
	}
	return strconv.Itoa(n) + " rows"
}

func (c *client) importCSV(args []string, stdin io.Reader, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	name := fs.String("name", "", "table name")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust import <file.csv | -> [--name N]"}
	}
	var data []byte
	if pos[0] == "-" {
		data, err = io.ReadAll(stdin)
		if *name == "" {
			*name = "Imported table"
		}
	} else {
		data, err = os.ReadFile(pos[0])
		if *name == "" {
			base := pos[0][strings.LastIndexAny(pos[0], `/\`)+1:]
			for _, ext := range []string{".csv", ".tsv", ".txt"} {
				if strings.HasSuffix(strings.ToLower(base), ext) {
					base = base[:len(base)-len(ext)]
				}
			}
			*name = base
		}
	}
	if err != nil {
		return err
	}
	b, err := c.do("POST", "/tables/import?name="+url.QueryEscape(*name), "text/csv", bytes.NewReader(data))
	if err != nil {
		return err
	}
	var t table
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	n := 0
	if t.RowCount != nil {
		n = *t.RowCount
	}
	fmt.Fprintln(out, t.ID)
	fmt.Fprintf(errOut, "Imported %s into %s.\n", rowsWord(n), t.Name)
	return nil
}

func (c *client) importCRM(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("import-crm", flag.ContinueOnError)
	fields := fs.String("fields", "", "comma-separated field names")
	limit := fs.Int("limit", 0, "most records")
	name := fs.String("name", "", "table name")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageError{"usage: dust import-crm <hubspot|salesforce|pipedrive|attio> <object> [--fields a,b] [--limit N] [--name N]"}
	}
	body := map[string]any{}
	if *fields != "" {
		var list []string
		for _, f := range strings.Split(*fields, ",") {
			if f = strings.TrimSpace(f); f != "" {
				list = append(list, f)
			}
		}
		body["fields"] = list
	}
	if *limit != 0 {
		body["limit"] = *limit
	}
	if *name != "" {
		body["name"] = *name
	}
	var res struct {
		Table table `json:"table"`
		Rows  int   `json:"rows"`
	}
	if err := c.postJSON("/crm/"+url.PathEscape(pos[0])+"/"+url.PathEscape(pos[1])+"/import", body, &res); err != nil {
		return err
	}
	fmt.Fprintln(out, res.Table.ID)
	fmt.Fprintf(errOut, "Imported %s into %s.\n", rowsWord(res.Rows), res.Table.Name)
	return nil
}

func (c *client) export(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	file := fs.String("o", "", "write to this file")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust export <table> [-o file.csv]"}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	b, err := c.do("GET", "/tables/"+t.ID+"/export.csv", "", nil)
	if err != nil {
		return err
	}
	if *file != "" {
		return os.WriteFile(*file, b, 0o644)
	}
	_, err = out.Write(b)
	return err
}

// runStatus is GET /tables/{id}/columns/{colId}/run.
type runStatus struct {
	Running bool `json:"running"`
	Filled  int  `json:"filled"`
	Empty   int  `json:"empty"`
	Errors  int  `json:"errors"`
	Last    *struct {
		Status     string             `json:"status"`
		Rows       int                `json:"rows"`
		Done       int                `json:"done"`
		Credits    float64            `json:"credits"`
		ByProvider map[string]float64 `json:"byProvider"`
	} `json:"last"`
}

func credits(n float64, by map[string]float64) string {
	s := strconv.FormatFloat(n, 'f', -1, 64) + " credits"
	if n == 1 {
		s = "1 credit"
	}
	if len(by) == 0 {
		return s
	}
	ids := make([]string, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return by[ids[i]] > by[ids[j]] || by[ids[i]] == by[ids[j]] && ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id + " " + strconv.FormatFloat(by[id], 'f', -1, 64)
	}
	return s + " (" + strings.Join(parts, ", ") + ")"
}

func (c *client) run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	mode := fs.String("mode", "empty", "empty, all or errors")
	noWait := fs.Bool("no-wait", false, "start the run and return")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageError{"usage: dust run <table> <column> [--mode empty|all|errors] [--no-wait]"}
	}
	if !slices.Contains([]string{"empty", "all", "errors"}, *mode) {
		return usageError{"--mode must be empty, all or errors"}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var snap struct {
		Columns []column `json:"columns"`
	}
	if err := c.getJSON("/tables/"+t.ID, &snap); err != nil {
		return err
	}
	col, err := pick("column", pos[1], snap.Columns, func(c column) string { return c.ID }, func(c column) string { return c.Name })
	if err != nil {
		return fmt.Errorf("%w in %s", err, t.Name)
	}
	var started struct {
		Queued  int `json:"queued"`
		Skipped int `json:"skipped"`
	}
	if err := c.postJSON("/tables/"+t.ID+"/columns/"+col.ID+"/run", map[string]any{"mode": *mode}, &started); err != nil {
		return err
	}
	skipped := ""
	if started.Skipped > 0 {
		skipped = " · " + rowsWord(started.Skipped) + " skipped by its run condition"
	}
	statusPath := "/tables/" + t.ID + "/columns/" + col.ID + "/run"
	var s runStatus
	if started.Queued == 0 {
		if err := c.getJSON(statusPath, &s); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: nothing to run (%d filled, %d empty, %d failed)%s\n", col.Name, s.Filled, s.Empty, s.Errors, skipped)
		return nil
	}
	if *noWait {
		fmt.Fprintf(out, "%s: started on %s%s\n", col.Name, rowsWord(started.Queued), skipped)
		return nil
	}
	for wait := 20 * time.Millisecond; ; wait = min(wait*2, 500*time.Millisecond) {
		if err := c.getJSON(statusPath, &s); err != nil {
			return err
		}
		if !s.Running {
			break
		}
		select {
		case <-c.ctx.Done():
			return fmt.Errorf("%w (the run goes on in Dust)", c.ctx.Err())
		case <-time.After(wait):
		}
	}
	counts := fmt.Sprintf("%d filled, %d empty, %d failed", s.Filled, s.Empty, s.Errors)
	if s.Last == nil {
		fmt.Fprintf(out, "%s: ran · %s\n", col.Name, counts)
		return nil
	}
	l := s.Last
	switch l.Status {
	case "budget":
		return fmt.Errorf("%s: stopped at its credit budget after %d of %s · %s · %s", col.Name, l.Done, rowsWord(l.Rows), counts, credits(l.Credits, l.ByProvider))
	case "stopped":
		return fmt.Errorf("%s: stopped after %d of %s · %s · %s", col.Name, l.Done, rowsWord(l.Rows), counts, credits(l.Credits, l.ByProvider))
	}
	fmt.Fprintf(out, "%s: ran %s · %s · %s%s\n", col.Name, rowsWord(l.Rows), counts, credits(l.Credits, l.ByProvider), skipped)
	return nil
}

func (c *client) exportPostgres(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export-pg", flag.ContinueOnError)
	to := fs.String("to", "", "table or schema.table")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust export-pg <table> [--to schema.table]"}
	}
	body := map[string]any{}
	if *to != "" {
		parts := strings.Split(*to, ".")
		switch len(parts) {
		case 1:
			body["table"] = parts[0]
		case 2:
			body["schema"], body["table"] = parts[0], parts[1]
		default:
			return usageError{"--to is a table or schema.table"}
		}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var res struct {
		Name                             string
		Rows, Inserted, Updated, Deleted int
	}
	if err := c.postJSON("/tables/"+t.ID+"/export/postgres", body, &res); err != nil {
		return err
	}
	fmt.Fprintf(out, "Exported %s to %s (%d new, %d updated, %d removed)\n", rowsWord(res.Rows), res.Name, res.Inserted, res.Updated, res.Deleted)
	return nil
}

func (c *client) exportBigQuery(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export-bq", flag.ContinueOnError)
	to := fs.String("to", "", "dataset.table or project.dataset.table")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust export-bq <table> [--to dataset.table]"}
	}
	body := map[string]any{}
	if *to != "" {
		parts := strings.Split(*to, ".")
		switch len(parts) {
		case 2:
			body["dataset"], body["table"] = parts[0], parts[1]
		case 3:
			body["project"], body["dataset"], body["table"] = parts[0], parts[1], parts[2]
		default:
			return usageError{"--to is dataset.table or project.dataset.table"}
		}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var res struct {
		Name                             string
		Rows, Inserted, Updated, Deleted int
	}
	if err := c.postJSON("/tables/"+t.ID+"/export/bigquery", body, &res); err != nil {
		return err
	}
	fmt.Fprintf(out, "Exported %s to %s (%d new, %d updated, %d removed)\n", rowsWord(res.Rows), res.Name, res.Inserted, res.Updated, res.Deleted)
	return nil
}

func (c *client) exportSnowflake(args []string, out io.Writer) error {
	return c.exportWarehouse("export-snowflake", "snowflake", "database", args, out)
}

// exportWarehouse is export-snowflake and export-databricks: outer names the level above the schema.
func (c *client) exportWarehouse(cmd, path, outer string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	to := fs.String("to", "", "schema.table or "+outer+".schema.table")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust " + cmd + " <table> [--to schema.table]"}
	}
	body := map[string]any{}
	if *to != "" {
		parts := strings.Split(*to, ".")
		switch len(parts) {
		case 2:
			body["schema"], body["table"] = parts[0], parts[1]
		case 3:
			body[outer], body["schema"], body["table"] = parts[0], parts[1], parts[2]
		default:
			return usageError{"--to is schema.table or " + outer + ".schema.table"}
		}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var res struct {
		Name                             string
		Rows, Inserted, Updated, Deleted int
	}
	if err := c.postJSON("/tables/"+t.ID+"/export/"+path, body, &res); err != nil {
		return err
	}
	fmt.Fprintf(out, "Exported %s to %s (%d new, %d updated, %d removed)\n", rowsWord(res.Rows), res.Name, res.Inserted, res.Updated, res.Deleted)
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func (c *client) dedupe(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("dedupe", flag.ContinueOnError)
	by := fs.String("by", "", "the columns that identify a duplicate, comma-separated")
	merge := fs.Bool("merge", false, "merge the duplicates")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(*by) == "" {
		return usageError{"usage: dust dedupe <table> --by <column>[,<column>] [--merge]"}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var cols []column
	if err := c.getJSON("/tables/"+t.ID+"/columns", &cols); err != nil {
		return err
	}
	var ids, names []string
	for _, ref := range strings.Split(*by, ",") {
		col, err := pick("column", strings.TrimSpace(ref), cols, func(c column) string { return c.ID }, func(c column) string { return c.Name })
		if err != nil {
			return fmt.Errorf("%w in %s", err, t.Name)
		}
		ids, names = append(ids, col.ID), append(names, col.Name)
	}
	byNames := strings.Join(names, ", ")
	if *merge {
		var res struct{ Groups, Removed, Filled, Conflicts int }
		if err := c.postJSON("/tables/"+t.ID+"/duplicates/merge", map[string]any{"columns": ids}, &res); err != nil {
			return err
		}
		if res.Groups == 0 {
			fmt.Fprintf(out, "%s: no duplicates by %s.\n", t.Name, byNames)
			return nil
		}
		fmt.Fprintf(out, "%s: merged %s · removed %s · filled %s · dropped %s\n", t.Name, plural(res.Groups, "group", "groups"),
			rowsWord(res.Removed), plural(res.Filled, "cell", "cells"), plural(res.Conflicts, "value", "values"))
		return nil
	}
	var found struct {
		Duplicates int
		More       int
		Groups     []struct {
			Fills     int
			Conflicts []struct{}
		}
	}
	if err := c.postJSON("/tables/"+t.ID+"/duplicates", map[string]any{"columns": ids}, &found); err != nil {
		return err
	}
	if found.Duplicates == 0 {
		fmt.Fprintf(out, "%s: no duplicates by %s.\n", t.Name, byNames)
		return nil
	}
	fills, drops := 0, 0
	for _, g := range found.Groups {
		fills += g.Fills
		drops += len(g.Conflicts)
	}
	dropped := "drops nothing"
	if drops > 0 {
		dropped = "drops " + plural(drops, "value", "values") + " in conflict"
	}
	approx := ""
	if found.More > 0 {
		approx = " in the first 500 groups"
	}
	fmt.Fprintf(out, "%s: %s in %s by %s (a merge fills %s, %s%s). Merge with --merge.\n", t.Name,
		plural(found.Duplicates, "duplicate row", "duplicate rows"), plural(len(found.Groups)+found.More, "group", "groups"), byNames,
		plural(fills, "empty cell", "empty cells"), dropped, approx)
	return nil
}

func (c *client) exportFivetran(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export-fivetran", flag.ContinueOnError)
	url := fs.String("url", "", "the webhook URL of a Fivetran Webhooks connection")
	header := fs.String("header", "", "the header Fivetran checks the secret in, if it is set to")
	secret := fs.String("secret", "", "that secret")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust export-fivetran <table> [--url URL] [--header NAME --secret S]"}
	}
	body := map[string]any{}
	if *url != "" {
		body["url"] = *url
	}
	if *header != "" || *secret != "" {
		body["header"], body["secret"] = *header, *secret
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var res struct{ Rows int }
	if err := c.postJSON("/tables/"+t.ID+"/export/fivetran", body, &res); err != nil {
		return err
	}
	var info struct{ Last struct{ URL string } }
	_ = c.getJSON("/tables/"+t.ID+"/export/fivetran", &info)
	where := info.Last.URL
	if i := strings.Index(where, "/webhooks/"); i >= 0 {
		where = where[i+1:]
	}
	fmt.Fprintf(out, "Sent %s to Fivetran (%s)\n", rowsWord(res.Rows), where)
	return nil
}

// backup saves GET /backup, a consistent copy of the database, to a new file: it never overwrites one.
func (c *client) backup(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	dir := fs.String("dir", ".", "the folder for a file named by the time")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usageError{"usage: dust backup [file.db] [--dir D]"}
	}
	file := filepath.Join(*dir, "dust-backup-"+time.Now().UTC().Format("20060102-150405")+".db")
	if len(pos) == 1 {
		file = pos[0]
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists: pick another file", file)
		}
		return err
	}
	res, err := c.request("GET", "/backup", "", nil)
	if err == nil {
		_, err = io.Copy(f, res.Body)
		res.Body.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(file)
		return err
	}
	_, err = fmt.Fprintf(out, "Saved a backup of Dust to %s\n", file)
	return err
}
