package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestAutomations(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	tbl, _ := s.CreateTable("Leads")
	other, _ := s.CreateTable("Other")
	rows, _ := s.AddRows(tbl.ID, []map[string]core.Cell{{}, {}, {}})
	ids := []string{rows[0].ID, rows[1].ID, rows[2].ID}

	a := Automation{ID: "auto_1", TableID: tbl.ID, Name: "Hot leads to Smartlead", Enabled: true, When: `{"match":"all","rules":[]}`, Action: `{"kind":"webhook"}`, CreatedAt: "2026-12-31T09:00:00.000Z"}
	if err := s.SaveAutomation(a); err != nil {
		t.Fatal(err)
	}
	_ = s.SaveAutomation(Automation{ID: "auto_2", TableID: other.ID, Name: "Off", Enabled: false, When: "{}", Action: "{}", CreatedAt: a.CreatedAt})

	t.Run("saved, listed per table and across tables when on", func(t *testing.T) {
		got, _ := s.ListAutomations(tbl.ID)
		if len(got) != 1 || got[0] != a {
			t.Fatalf("%+v", got)
		}
		on, _ := s.EnabledAutomations()
		if len(on) != 1 || on[0].ID != "auto_1" {
			t.Fatalf("%+v", on)
		}
		if g, _ := s.GetAutomation("auto_1"); g == nil || g.Name != a.Name {
			t.Fatal(g)
		}
	})

	t.Run("a row is claimed once, fast, and can be released when its action couldn't start", func(t *testing.T) {
		start := time.Now()
		first, err := s.ClaimRows("auto_1", ids[:2], 1)
		testutil.Within(t, "claiming 2 rows", time.Since(start), 20*time.Millisecond)
		if err != nil || !slices.Equal(first, ids[:2]) {
			t.Fatal(first, err)
		}
		second, _ := s.ClaimRows("auto_1", ids, 2)
		if !slices.Equal(second, ids[2:]) {
			t.Fatal(second)
		}
		_ = s.ReleaseRows("auto_1", ids[2:])
		fired, _ := s.ClaimedRows("auto_1")
		if len(fired) != 2 || !fired[ids[0]] || fired[ids[2]] {
			t.Fatal(fired)
		}
		// A row claimed at 0 matched when the automation was made: it is skipped, not fired.
		if skipped, _ := s.ClaimRows("auto_1", ids[2:], 0); len(skipped) != 1 {
			t.Fatal(skipped)
		}
		if n, _ := s.FiredCount("auto_1"); n != 2 {
			t.Fatal(n)
		}
	})

	t.Run("its log keeps the newest 50", func(t *testing.T) {
		for i := range 55 {
			_ = s.LogAutomation(AutomationRun{AutomationID: "auto_1", At: int64(i), Rows: 1, Status: "started", Detail: "ok"})
		}
		log, _ := s.AutomationLog("auto_1")
		if len(log) != 50 || log[0].At != 54 {
			t.Fatal(len(log), log[0])
		}
	})

	t.Run("deleting a row forgets it; deleting the automation or table removes everything", func(t *testing.T) {
		if err := s.DeleteRows(tbl.ID, ids[:1]); err != nil {
			t.Fatal(err)
		}
		if fired, _ := s.ClaimedRows("auto_1"); len(fired) != 2 {
			t.Fatal(fired)
		}
		if err := s.DeleteTable(tbl.ID); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetAutomation("auto_1"); got != nil {
			t.Fatal(got)
		}
		if log, _ := s.AutomationLog("auto_1"); len(log) != 0 {
			t.Fatal(log)
		}
		_ = s.DeleteAutomation("auto_2")
		if got, _ := s.ListAutomations(other.ID); len(got) != 0 {
			t.Fatal(got)
		}
	})
}

// A table's per-table settings go with it, the Databricks export's included.
func TestDeleteTableForgetsDatabricksExport(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	tbl, _ := s.CreateTable("Leads")
	_ = s.SetSetting("dbx_export:"+tbl.ID, `{"schema":"dust"}`)
	if err := s.DeleteTable(tbl.ID); err != nil {
		t.Fatal(err)
	}
	if v := s.GetSetting("dbx_export:" + tbl.ID); v != "" {
		t.Fatal(v)
	}
}
