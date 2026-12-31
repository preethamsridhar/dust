package dbxexport

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/dbxexport/dbxfake"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func s(v string) *string { return &v }

func client(t *testing.T, f *dbxfake.Databricks, token string) *Client {
	t.Helper()
	conn, err := ParseURL(f.ConnURL("main"))
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Conn: conn, Token: token, BaseURL: f.URL(), PollEvery: time.Millisecond}
}

func TestParseURL(t *testing.T) {
	got, err := ParseURL(" https://dbc-a1b2.cloud.databricks.com/sql/1.0/warehouses/abc123?catalog=Main ")
	if err != nil || got != (Conn{Host: "dbc-a1b2.cloud.databricks.com", Warehouse: "abc123", Catalog: "main"}) {
		t.Fatalf("%+v %v", got, err)
	}
	equalS(t, got.String(), "https://dbc-a1b2.cloud.databricks.com/sql/1.0/warehouses/abc123?catalog=main")
	for in, want := range map[string]string{
		"http://dbc.cloud.databricks.com/sql/1.0/warehouses/abc?catalog=main":       "https://",
		"https://dbc.cloud.databricks.com/sql/1.0/endpoints/abc?catalog=main":       "/sql/1.0/warehouses/",
		"https://dbc.cloud.databricks.com/sql/1.0/warehouses/abc":                   "?catalog=",
		"https://dbc.cloud.databricks.com/sql/1.0/warehouses/a-b?catalog=main":      "warehouse id",
		"https://u:pw@dbc.cloud.databricks.com/sql/1.0/warehouses/abc?catalog=main": "no password",
		"https://dbc.cloud.databricks.com/sql/1.0/warehouses/abc?catalog=ma`in":     "catalog",
	} {
		if _, err := ParseURL(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v", in, err)
		}
	}
}

func equalS(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExport(t *testing.T) {
	f := dbxfake.New(t)
	f.Pending = true // every statement is followed until it's done
	c := client(t, f, dbxfake.Token)
	header := []pgexport.Column{{Key: "a", Name: "Name"}, {Key: "b", Name: "Domain"}}
	rows := []pgexport.Row{{ID: "r1", Values: []*string{s("Acme"), s("acme.example")}}, {ID: "r2", Values: []*string{s("Globex"), nil}}}
	target := Target{Schema: "dust", Table: "Accounts"}

	start := time.Now()
	res, err := c.Export(context.Background(), target, header, rows)
	testutil.Within(t, "a first export of 2 rows", time.Since(start), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != "main.dust.accounts" || res.Inserted != 2 || res.Updated != 0 || res.Deleted != 0 || strings.Join(res.Columns, ",") != "name,domain" {
		t.Fatalf("%+v", res)
	}
	cols, got := f.Table("main.dust.accounts")
	equalS(t, strings.Join(cols, ","), "dust_row_id,name,domain,dust_exported_at")
	if len(got) != 2 || *got[0][1] != "Acme" || got[1][2] != nil {
		t.Fatalf("%v", got)
	}

	// Again, with one row changed, one gone, one new and a new column: one MERGE mirrors it.
	header = append(header, pgexport.Column{Key: "c", Name: "Owner"})
	rows = []pgexport.Row{{ID: "r1", Values: []*string{s("Acme"), s("acme.example"), s("Ada")}}, {ID: "r3", Values: []*string{s("Initech"), s("initech.example"), nil}}}
	res, err = c.Export(context.Background(), target, header, rows)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 1 || res.Updated != 1 || res.Deleted != 1 || strings.Join(res.Added, ",") != "owner" {
		t.Fatalf("%+v", res)
	}
	merges := 0
	for _, st := range f.Statements {
		if strings.HasPrefix(st, "MERGE") {
			merges++
			if !strings.Contains(st, "WHEN NOT MATCHED BY SOURCE THEN DELETE") {
				t.Fatal(st)
			}
		}
		if strings.Contains(st, "Acme") {
			t.Fatal("a value went into the SQL instead of a parameter:", st)
		}
	}
	if merges != 2 {
		t.Fatal(merges)
	}
	if _, rows := f.Table("main.dust.dust_stage"); rows != nil {
		t.Fatal("stage left behind")
	}
	for _, st := range f.Statements {
		if strings.HasPrefix(st, "CREATE TABLE `main`.`dust`.`dust_stage_") {
			name := strings.Fields(st)[2]
			if c, _ := f.Table(unquoteAll(name)); c != nil {
				t.Fatal("stage left behind:", name)
			}
		}
	}
}

func unquoteAll(s string) string { return strings.ReplaceAll(s, "`", "") }

func TestExportRefusals(t *testing.T) {
	f := dbxfake.New(t)
	header := []pgexport.Column{{Key: "a", Name: "Name"}}
	rows := []pgexport.Row{{ID: "r1", Values: []*string{s("Acme")}}}

	_, err := client(t, f, "wrong").Export(context.Background(), Target{Schema: "dust", Table: "t"}, header, rows)
	if err == nil || !strings.Contains(err.Error(), "Databricks didn't accept the access token") {
		t.Fatal(err)
	}
	if err := (Target{Schema: "dust", Table: "a b"}).Check(); err == nil {
		t.Fatal("a name with a space")
	}

	// A table Dust didn't make is left alone.
	c := client(t, f, dbxfake.Token)
	f.Statements = nil
	if _, err := c.run(context.Background(), "CREATE TABLE `main`.`dust`.`theirs` (`id` STRING)", nil); err != nil {
		t.Fatal(err)
	}
	_, err = c.Export(context.Background(), Target{Schema: "dust", Table: "theirs"}, header, rows)
	if err == nil || !strings.Contains(err.Error(), "wasn't made by Dust") {
		t.Fatal(err)
	}

	f.Fail["CREATE SCHEMA"] = "[INSUFFICIENT_PERMISSIONS] User does not have USE CATALOG on Catalog 'main'."
	_, err = c.Export(context.Background(), Target{Schema: "dust", Table: "t"}, header, rows)
	if err == nil || !strings.Contains(err.Error(), "grant the token's user USE CATALOG on main") {
		t.Fatal(err)
	}
}
