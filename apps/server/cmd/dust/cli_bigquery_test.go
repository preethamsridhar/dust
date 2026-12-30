package main

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCLIBigQuery(t *testing.T) {
	t.Run("export-bq without a key says how to add one", func(t *testing.T) {
		env, _ := serveDust(t, nil)
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		if r := dust(env, "", "export-bq", "Leads"); r.code != 1 || !strings.Contains(r.err, "No Google service account key") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-bq"); r.code != 2 || !strings.Contains(r.err, "usage: dust export-bq <table> [--to dataset.table]") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-bq", "Leads", "--to", "a.b.c.d"); r.code != 2 || !strings.Contains(r.err, "--to is dataset.table or project.dataset.table") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("export-bq mirrors a table into BigQuery, and again to the same place", func(t *testing.T) {
		g := gsheetsfake.New(t)
		env, _ := serveDust(t, map[string]string{"DUST_BIGQUERY_URL": g.BigQueryURL(), "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()})
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		r := dust(env, "", "export-bq", "Leads", "--to", "sales.prospects")
		testutil.Within(t, "dust export-bq of 3 rows to a local fake", r.took, time.Second)
		if r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to proj-123.sales.prospects (3 new, 0 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "export-bq", "Leads"); r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to proj-123.sales.prospects (0 new, 3 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
	})
}
