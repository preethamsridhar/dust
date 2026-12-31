package main

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/dbxexport/dbxfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCLIDatabricks(t *testing.T) {
	t.Run("export-databricks without a connection says how to add one", func(t *testing.T) {
		env, _ := serveDust(t, nil)
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		if r := dust(env, "", "export-databricks", "Leads"); r.code != 1 || !strings.Contains(r.err, "No Databricks connection") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-databricks"); r.code != 2 || !strings.Contains(r.err, "usage: dust export-databricks <table> [--to schema.table]") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-databricks", "Leads", "--to", "a.b.c.d"); r.code != 2 || !strings.Contains(r.err, "--to is schema.table or catalog.schema.table") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("export-databricks mirrors a table into Databricks, and again to the same place", func(t *testing.T) {
		f := dbxfake.New(t)
		env, _ := serveDust(t, map[string]string{"DUST_DATABRICKS_API_URL": f.URL(), "DUST_DATABRICKS_URL": f.ConnURL("main"), "DUST_DATABRICKS_TOKEN": dbxfake.Token})
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		r := dust(env, "", "export-databricks", "Leads", "--to", "sales.prospects")
		testutil.Within(t, "dust export-databricks of 3 rows to a local fake", r.took, time.Second)
		if r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to main.sales.prospects (3 new, 0 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "export-databricks", "Leads"); r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to main.sales.prospects (0 new, 0 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
	})
}
