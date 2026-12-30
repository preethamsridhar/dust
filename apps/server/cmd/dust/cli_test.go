package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/preethamsridhar/dust/apps/server/internal/cli"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type cliResult struct {
	out, err string
	code     int
	took     time.Duration
}

// dust runs the command line against a server, as `dust <args>` would.
func dust(env map[string]string, stdin string, args ...string) cliResult {
	var out, errb bytes.Buffer
	start := time.Now()
	code := cli.Run(context.Background(), args, env, strings.NewReader(stdin), &out, &errb)
	return cliResult{out.String(), errb.String(), code, time.Since(start)}
}

// serveDust starts a server on a fresh database and returns the CLI's environment for it.
func serveDust(t *testing.T, extra map[string]string) (map[string]string, string) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"PORT": "0", "DUST_DB": filepath.Join(dir, "dust.db"), "DUST_WEB_DIR": dir}
	for k, v := range extra {
		env[k] = v
	}
	url, _, stop := start(t, env)
	t.Cleanup(func() { _ = stop() })
	return map[string]string{"DUST_URL": url, "DUST_TOKEN": extra["DUST_TOKEN"]}, url
}

func apiJSON(t *testing.T, method, url string, body any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode >= 300 {
		t.Fatal(method, url, res.StatusCode, out)
	}
	return out
}

// crlf is how an export ends its lines (RFC 4180).
func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// Fictional people only.
const leadsCSV = "First name,Last name,Company\nAda,Lovelace,Acme\nGrace,Hopper,Globex\nAlan,Turing,Initech\n"

func TestCLI(t *testing.T) {
	t.Run("imports a CSV from a file or stdin, lists tables, and exports one back", func(t *testing.T) {
		env, _ := serveDust(t, nil)
		file := filepath.Join(t.TempDir(), "leads.csv")
		if err := os.WriteFile(file, []byte(leadsCSV), 0o600); err != nil {
			t.Fatal(err)
		}
		r := dust(env, "", "import", file, "--name", "Leads")
		testutil.Within(t, "dust import of a 3-row CSV", r.took, 500*time.Millisecond)
		if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || strings.Count(r.out, "\n") != 1 {
			t.Fatalf("code %d, out %q, err %q", r.code, r.out, r.err)
		}
		id := strings.TrimSpace(r.out)
		if !strings.Contains(r.err, "Imported 3 rows into Leads") {
			t.Fatal(r.err)
		}
		// No --name: the file's name. "-" reads standard input.
		if r := dust(env, "", "import", file); r.code != 0 || !strings.Contains(r.err, "into leads") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "Email\nada@acme.example\n", "import", "-", "--name", "Piped"); r.code != 0 || !strings.Contains(r.err, "Imported 1 row into Piped") {
			t.Fatal(r.code, r.err)
		}

		r = dust(env, "", "tables")
		testutil.Within(t, "dust tables", r.took, 250*time.Millisecond)
		if r.code != 0 || !strings.Contains(r.out, id+"\tLeads\t3\n") || !strings.Contains(r.out, "\tPiped\t1\n") {
			t.Fatalf("%d %q", r.code, r.out)
		}

		// A table by name (any case) or id; the CSV comes back as it went in.
		r = dust(env, "", "export", "leads")
		testutil.Within(t, "dust export", r.took, 250*time.Millisecond)
		if r.code != 0 || r.out != crlf(leadsCSV) {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		out := filepath.Join(t.TempDir(), "out.csv")
		if r := dust(env, "", "export", id, "-o", out); r.code != 0 {
			t.Fatal(r.err)
		}
		if b, _ := os.ReadFile(out); string(b) != crlf(leadsCSV) {
			t.Fatalf("%q", b)
		}
		// An exact name wins; a name that only matches several tables when case is ignored needs the id.
		if r := dust(env, "", "export", "lEaDs"); r.code != 1 || !strings.Contains(r.err, "more than one table matches lEaDs") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("dedupe finds duplicate rows and merges them with --merge", func(t *testing.T) {
		env, _ := serveDust(t, nil)
		csv := "Name,Email,Phone\nAda,ada@acme.example,\nADA ,Ada@Acme.example,+1 555 0100\nGrace,grace@globex.example,\n"
		dust(env, csv, "import", "-", "--name", "People")
		r := dust(env, "", "dedupe", "People", "--by", "email")
		testutil.Within(t, "dust dedupe", r.took, 500*time.Millisecond)
		if r.code != 0 || strings.TrimSpace(r.out) != "People: 1 duplicate row in 1 group by Email (a merge fills 1 empty cell, drops nothing). Merge with --merge." {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "dedupe", "People", "--by", "Email", "--merge"); r.code != 0 || strings.TrimSpace(r.out) != "People: merged 1 group · removed 1 row · filled 1 cell · dropped 0 values" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "dedupe", "People", "--by", "Email"); strings.TrimSpace(r.out) != "People: no duplicates by Email." {
			t.Fatalf("%q", r.out)
		}
		if r := dust(env, "", "dedupe", "People"); r.code != 2 || !strings.Contains(r.err, "usage: dust dedupe <table> --by <column>[,<column>] [--merge]") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "dedupe", "People", "--by", "Phone,Fax"); r.code != 1 || !strings.Contains(r.err, "no column named Fax in People") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("says how many rows a column's run condition skipped", func(t *testing.T) {
		env, url := serveDust(t, nil)
		id := strings.TrimSpace(dust(env, leadsCSV, "import", "-", "--name", "Leads").out)
		snap := apiJSON(t, "GET", url+"/api/tables/"+id, nil)
		company := columnID(snap, "Company")
		apiJSON(t, "POST", url+"/api/tables/"+id+"/columns", map[string]any{"name": "Pitch", "config": map[string]any{"type": "ai", "prompt": "One line on {{Company}}", "webSearch": false,
			"when": map[string]any{"rules": []any{map[string]any{"columnId": company, "op": "equals", "value": "acme"}}}}})
		r := dust(env, "", "run", "Leads", "Pitch")
		testutil.Within(t, "dust run with a condition", r.took, 2*time.Second)
		if r.code != 0 || strings.TrimSpace(r.out) != "Pitch: ran 1 row · 0 filled, 2 empty, 1 failed · 0 credits · 2 rows skipped by its run condition" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "run", "Leads", "Pitch", "--mode", "all", "--no-wait"); strings.TrimSpace(r.out) != "Pitch: started on 1 row · 2 rows skipped by its run condition" {
			t.Fatalf("%q", r.out)
		}
	})

	t.Run("runs a column by name, waits for it, and reports how it went", func(t *testing.T) {
		env, url := serveDust(t, nil)
		id := strings.TrimSpace(dust(env, leadsCSV, "import", "-", "--name", "Leads").out)
		// An AI column on a server without an Anthropic key: every cell fails at once, with no network.
		apiJSON(t, "POST", url+"/api/tables/"+id+"/columns", map[string]any{"name": "Summary", "config": map[string]any{"type": "ai", "prompt": "One line on {{Company}}", "webSearch": false}})

		r := dust(env, "", "run", "Leads", "summary")
		testutil.Within(t, "dust run on 3 rows, waiting for the end", r.took, 2*time.Second)
		if r.code != 0 {
			t.Fatal(r.code, r.err)
		}
		if strings.TrimSpace(r.out) != "Summary: ran 3 rows · 0 filled, 0 empty, 3 failed · 0 credits" {
			t.Fatalf("%q", r.out)
		}
		// --mode errors runs the failed ones again.
		if r := dust(env, "", "run", "Leads", "Summary", "--mode", "errors"); r.code != 0 || !strings.Contains(r.out, "ran 3 rows") {
			t.Fatalf("%d %q", r.code, r.out)
		}
		// --no-wait starts it and returns.
		if r := dust(env, "", "run", "Leads", "Summary", "--mode", "all", "--no-wait"); r.code != 0 || strings.TrimSpace(r.out) != "Summary: started on 3 rows" {
			t.Fatalf("%d %q", r.code, r.out)
		}

		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{"run", "Leads", "Nope"}, "no column named Nope in Leads"},
			{[]string{"run", "Leads", "Company"}, "text columns have nothing to run"},
			{[]string{"run", "Nowhere", "Summary"}, "no table named Nowhere"},
			{[]string{"run", "Leads", "Summary", "--mode", "some"}, "--mode must be empty, all or errors"},
		} {
			r := dust(env, "", c.args...)
			if r.code == 0 || !strings.Contains(r.err, c.want) {
				t.Fatalf("%v: %d %q", c.args, r.code, r.err)
			}
		}
	})

	t.Run("imports CRM records into a new table", func(t *testing.T) {
		hubspot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/crm/properties/2026-09/contacts":
				_, _ = w.Write([]byte(`{"results":[{"name":"email","label":"Email","type":"string"},{"name":"firstname","label":"First Name","type":"string"}]}`))
			case "/crm/objects/2026-09/contacts":
				_, _ = w.Write([]byte(`{"results":[{"id":"501","properties":{"email":"ada@acme.example","firstname":"Ada"}},{"id":"502","properties":{"email":"grace@globex.example","firstname":"Grace"}}]}`))
			default:
				w.WriteHeader(404)
			}
		}))
		defer hubspot.Close()
		env, _ := serveDust(t, map[string]string{"HUBSPOT_ACCESS_TOKEN": "pat-test", "DUST_HUBSPOT_API_URL": hubspot.URL})
		r := dust(env, "", "import-crm", "hubspot", "contacts", "--fields", "email,firstname", "--limit", "50")
		testutil.Within(t, "dust import-crm", r.took, time.Second)
		if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || !strings.Contains(r.err, "Imported 2 rows into HubSpot contacts") {
			t.Fatal(r.code, r.out, r.err)
		}
		if r := dust(env, "", "export", "HubSpot contacts"); r.out != crlf("Email,First Name,HubSpot contact ID\nada@acme.example,Ada,501\ngrace@globex.example,Grace,502\n") {
			t.Fatalf("%q", r.out)
		}
	})

	t.Run("says clearly when the server is down, wants a token, or the command is wrong", func(t *testing.T) {
		r := dust(map[string]string{"DUST_URL": "http://127.0.0.1:1"}, "", "tables")
		testutil.Within(t, "failing on a server that isn't there", r.took, time.Second)
		if r.code != 1 || !strings.Contains(r.err, "can't reach Dust at http://127.0.0.1:1") {
			t.Fatal(r.code, r.err)
		}

		env, _ := serveDust(t, map[string]string{"DUST_TOKEN": "s3cret-token"})
		if r := dust(env, "", "tables"); r.code != 0 {
			t.Fatal("with the token:", r.err)
		}
		if r := dust(map[string]string{"DUST_URL": env["DUST_URL"]}, "", "tables"); r.code != 1 || !strings.Contains(r.err, "set DUST_TOKEN") {
			t.Fatal(r.code, r.err)
		}

		if r := dust(nil, "", "help"); r.code != 0 || !strings.Contains(r.out, "dust import <file.csv | ->") {
			t.Fatal(r.code, r.out)
		}
		if r := dust(nil, "", "frobnicate"); r.code != 2 || !strings.Contains(r.err, "unknown command frobnicate") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(nil, "", "run", "OnlyTable"); r.code != 2 || !strings.Contains(r.err, "usage: dust run <table> <column>") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("knows its own commands, so the server still starts with no command or just flags", func(t *testing.T) {
		for _, c := range []struct {
			args []string
			cli  bool
		}{{nil, false}, {[]string{"-env-file", ".env"}, false}, {[]string{"serve"}, false}, {[]string{"tables"}, true}, {[]string{"help"}, true}, {[]string{"--help"}, true}, {[]string{"oops"}, true}} {
			if got := cli.IsCommand(c.args); got != c.cli {
				t.Fatalf("%v: %v", c.args, got)
			}
		}
	})
}

func TestCLIPostgres(t *testing.T) {
	t.Run("export-pg without a connection says how to add one", func(t *testing.T) {
		env, _ := serveDust(t, nil)
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		if r := dust(env, "", "export-pg", "Leads"); r.code != 1 || !strings.Contains(r.err, "No Postgres connection") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-pg"); r.code != 2 || !strings.Contains(r.err, "usage: dust export-pg <table>") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "import-pg", "SELECT 1"); r.code != 1 || !strings.Contains(r.err, "No Postgres connection") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "import-pg"); r.code != 2 || !strings.Contains(r.err, "usage: dust import-pg <query>") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("export-pg mirrors a table into Postgres, and again to the same place", func(t *testing.T) {
		url := os.Getenv("DUST_TEST_POSTGRES_URL")
		if url == "" {
			t.Skip("DUST_TEST_POSTGRES_URL is not set")
		}
		env, _ := serveDust(t, map[string]string{"DUST_POSTGRES_URL": url})
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		sc := fmt.Sprintf("dust_cli_%d", time.Now().UnixNano())
		t.Cleanup(func() {
			if conn, err := pgx.Connect(context.Background(), url); err == nil {
				_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+sc+" CASCADE")
				conn.Close(context.Background())
			}
		})
		r := dust(env, "", "export-pg", "Leads", "--to", sc+".prospects")
		testutil.Within(t, "dust export-pg of 3 rows", r.took, time.Second)
		if r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to "+sc+".prospects (3 new, 0 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		// No --to: where it went last time.
		if r := dust(env, "", "export-pg", "Leads"); r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to "+sc+".prospects (0 new, 3 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "export-pg", "Leads", "--to", "a.b.c"); r.code != 2 || !strings.Contains(r.err, "--to is a table or schema.table") {
			t.Fatal(r.code, r.err)
		}

		// And back: a query becomes a new table.
		r = dust(env, "", "import-pg", "SELECT * FROM "+sc+".prospects", "--name", "Back from Postgres")
		testutil.Within(t, "dust import-pg of 3 rows", r.took, time.Second)
		if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || strings.TrimSpace(r.err) != "Imported 3 rows into Back from Postgres." {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "import-pg", "DELETE FROM "+sc+".prospects"); r.code != 1 || !strings.Contains(r.err, "an import only reads") {
			t.Fatal(r.code, r.err)
		}
	})
}

// columnID is the id of the column with this name in a table snapshot.
func columnID(snap map[string]any, name string) string {
	for _, c := range snap["columns"].([]any) {
		if m := c.(map[string]any); m["name"] == name {
			return m["id"].(string)
		}
	}
	return ""
}
