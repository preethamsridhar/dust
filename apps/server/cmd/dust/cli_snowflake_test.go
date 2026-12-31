package main

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/sfexport/sffake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCLISnowflake(t *testing.T) {
	t.Run("export-snowflake without a connection says how to add one", func(t *testing.T) {
		env, _ := serveDust(t, nil)
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		if r := dust(env, "", "export-snowflake", "Leads"); r.code != 1 || !strings.Contains(r.err, "No Snowflake connection") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-snowflake"); r.code != 2 || !strings.Contains(r.err, "usage: dust export-snowflake <table> [--to schema.table]") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "export-snowflake", "Leads", "--to", "a.b.c.d"); r.code != 2 || !strings.Contains(r.err, "--to is schema.table or database.schema.table") {
			t.Fatal(r.code, r.err)
		}
	})

	t.Run("export-snowflake mirrors a table into Snowflake, and again to the same place", func(t *testing.T) {
		f := sffake.New(t)
		env, _ := serveDust(t, map[string]string{"DUST_SNOWFLAKE_API_URL": f.URL(), "DUST_SNOWFLAKE_URL": f.ConnURL(), "DUST_SNOWFLAKE_PRIVATE_KEY": f.KeyPEM()})
		dust(env, leadsCSV, "import", "-", "--name", "Leads")
		r := dust(env, "", "export-snowflake", "Leads", "--to", "sales.prospects")
		testutil.Within(t, "dust export-snowflake of 3 rows to a local fake", r.took, time.Second)
		if r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to ANALYTICS.SALES.PROSPECTS (3 new, 0 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "export-snowflake", "Leads"); r.code != 0 || strings.TrimSpace(r.out) != "Exported 3 rows to ANALYTICS.SALES.PROSPECTS (0 new, 0 updated, 0 removed)" {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
	})

	t.Run("import-snowflake makes a table from a read-only query", func(t *testing.T) {
		f := sffake.New(t)
		s := func(v string) *string { return &v }
		q := "SELECT NAME FROM SALES.ACCOUNTS"
		f.Results = map[string]*sffake.QueryResult{q: {Columns: []sffake.Column{{Name: "NAME", Type: "text"}}, Rows: [][]*string{{s("Acme")}, {s("Globex")}}}}
		env, _ := serveDust(t, map[string]string{"DUST_SNOWFLAKE_API_URL": f.URL(), "DUST_SNOWFLAKE_URL": f.ConnURL(), "DUST_SNOWFLAKE_PRIVATE_KEY": f.KeyPEM()})
		r := dust(env, "", "import-snowflake", q, "--name", "Accounts")
		testutil.Within(t, "dust import-snowflake of 2 rows from a local fake", r.took, time.Second)
		if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || strings.TrimSpace(r.err) != "Imported 2 rows into Accounts." {
			t.Fatalf("%d %q %q", r.code, r.out, r.err)
		}
		if r := dust(env, "", "import-snowflake", "DELETE FROM SALES.ACCOUNTS"); r.code != 1 || !strings.Contains(r.err, "an import only reads") {
			t.Fatal(r.code, r.err)
		}
		if r := dust(env, "", "import-snowflake"); r.code != 2 || !strings.Contains(r.err, "usage: dust import-snowflake <query>") {
			t.Fatal(r.code, r.err)
		}
	})
}
