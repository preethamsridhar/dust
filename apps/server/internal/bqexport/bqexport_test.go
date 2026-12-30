package bqexport

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets"
	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func s(v string) *string { return &v }

func client(t *testing.T, g *gsheetsfake.Google) *Client {
	key, err := gsheets.ParseKey(g.KeyJSON())
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Key: key, BaseURL: g.BigQueryURL(), PollEvery: time.Millisecond}
}

func TestExport(t *testing.T) {
	g := gsheetsfake.New(t)
	c := client(t, g)
	target := Target{Dataset: "dust", Table: "leads"}
	// "Order" is a reserved word in BigQuery: it works only quoted.
	header := []pgexport.Column{{Key: "col_a", Name: "First name"}, {Key: "col_b", Name: "Email"}, {Key: "col_d", Name: "Order"}}

	started := time.Now()
	res, err := c.Export(context.Background(), target, header, []pgexport.Row{
		{ID: "row_1", Values: []*string{s("Ada"), s("ada@acme.example"), s("1")}},
		{ID: "row_2", Values: []*string{s("Grace"), nil, s("2")}},
	})
	testutil.Within(t, "a first export (create, load, merge)", time.Since(started), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != "proj-123.dust.leads" || res.Inserted != 2 || res.Updated != 0 || res.Deleted != 0 || strings.Join(res.Columns, ",") != "first_name,email,order" {
		t.Fatalf("%+v", res)
	}
	g.Mu.Lock()
	tbl := g.BQTables["dust.leads"]
	if g.BQDatasets["dust"] != "US" || len(tbl.Fields) != 5 || tbl.Fields[0] != (gsheetsfake.BQField{Name: "dust_row_id", Type: "STRING", Mode: "REQUIRED"}) ||
		tbl.Fields[4] != (gsheetsfake.BQField{Name: "dust_exported_at", Type: "TIMESTAMP", Mode: "NULLABLE"}) {
		t.Fatalf("%+v %+v", g.BQDatasets, tbl.Fields)
	}
	if tbl.Rows["row_1"]["email"] != "ada@acme.example" || tbl.Rows["row_2"]["email"] != nil || tbl.Rows["row_2"]["order"] != "2" {
		t.Fatal(tbl.Rows)
	}
	if len(g.BQTables) != 1 {
		t.Fatal("the staging table was left behind", g.BQTables)
	}
	g.Mu.Unlock()

	// Again: one changed, one gone, one new, and a new column.
	header = append(header, pgexport.Column{Key: "col_c", Name: "Score"})
	res, err = c.Export(context.Background(), target, header, []pgexport.Row{
		{ID: "row_1", Values: []*string{s("Ada"), s("ada@acme.example"), s("1"), s("50")}},
		{ID: "row_3", Values: []*string{s("Hedy"), nil, s("3"), s("20")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 1 || res.Updated != 1 || res.Deleted != 1 || strings.Join(res.Added, ",") != "score" {
		t.Fatalf("%+v", res)
	}
	g.Mu.Lock()
	if g.BQTables["dust.leads"].Rows["row_3"]["score"] != "20" || len(g.BQTables["dust.leads"].Fields) != 6 {
		t.Fatal(g.BQTables["dust.leads"])
	}
	g.Mu.Unlock()

	// Nothing to export still empties the table.
	if res, err := c.Export(context.Background(), target, header, nil); err != nil || res.Deleted != 2 {
		t.Fatal(res, err)
	}
}

func TestExportRefusals(t *testing.T) {
	g := gsheetsfake.New(t)
	c := client(t, g)
	header := []pgexport.Column{{Key: "col_a", Name: "Name"}}

	// A table Dust didn't make is left alone.
	g.Mu.Lock()
	g.BQDatasets = map[string]string{"crm": "EU"}
	g.BQTables = map[string]*gsheetsfake.BQTable{"crm.accounts": {Fields: []gsheetsfake.BQField{{Name: "id", Type: "INTEGER"}}}}
	g.Mu.Unlock()
	if _, err := c.Export(context.Background(), Target{Dataset: "crm", Table: "accounts"}, header, nil); err == nil ||
		!strings.Contains(err.Error(), "proj-123.crm.accounts already exists and wasn't made by Dust (it has no dust_row_id column): pick another table name") {
		t.Fatal(err)
	}

	g.Mu.Lock()
	g.BQDenied = true
	g.Mu.Unlock()
	if _, err := c.Export(context.Background(), Target{Dataset: "dust", Table: "leads"}, header, nil); err == nil ||
		!strings.Contains(err.Error(), "give dust@proj.iam.gserviceaccount.example the BigQuery Data Editor and BigQuery Job User roles") {
		t.Fatal(err)
	}

	// A rate limit is a 403 too, but no role would fix it.
	g.Mu.Lock()
	g.BQDenied, g.BQRateLimited = false, true
	g.Mu.Unlock()
	if _, err := c.Export(context.Background(), Target{Dataset: "dust", Table: "leads"}, header, nil); err == nil ||
		!strings.Contains(err.Error(), "BigQuery is limiting requests right now: try again in a minute") || strings.Contains(err.Error(), "roles") {
		t.Fatal(err)
	}

	for _, tc := range []struct{ target Target }{{Target{Dataset: "", Table: "x"}}, {Target{Dataset: "a-b", Table: "x"}}, {Target{Dataset: "d", Table: "has space"}}, {Target{Project: "Bad_Project", Dataset: "d", Table: "t"}}} {
		if err := tc.target.Check(); err == nil {
			t.Fatal(tc.target)
		}
	}
	if err := (Target{Project: "my-proj-1", Dataset: "Sales_2026", Table: "leads"}).Check(); err != nil {
		t.Fatal(err)
	}
}
