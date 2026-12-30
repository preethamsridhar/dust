package store

import (
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCredits(t *testing.T) {
	open := func(t *testing.T) *Store {
		s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}

	t.Run("a run keeps what it spent per provider, and the column keeps a running total", func(t *testing.T) {
		s := open(t)
		tbl, _ := s.CreateTable("Leads")
		email, _ := s.AddColumn(tbl.ID, "Work email", core.ColumnConfig{Type: "enrich"})
		phone, _ := s.AddColumn(tbl.ID, "Phone", core.ColumnConfig{Type: "enrich"})

		run := ColumnRun{ID: "run_1", TableID: tbl.ID, ColumnID: email.ID, Kind: "run", Rows: 3, StartedAt: "2026-12-30T10:00:00.000Z"}
		if err := s.StartColumnRun(run); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		for _, spend := range []map[string]float64{{"hunter": 1}, {"hunter": 1, "apollo": 1}, {"pdl": 0.5}} {
			if err := s.AddRunCredits("run_1", tbl.ID, email.ID, spend); err != nil {
				t.Fatal(err)
			}
		}
		testutil.Within(t, "recording three cells' credits", time.Since(start), 50*time.Millisecond)
		if err := s.FinishColumnRun("run_1", "done", 3, "2026-12-30T10:00:02.000Z"); err != nil {
			t.Fatal(err)
		}
		// A second run of the same column adds to the total.
		_ = s.StartColumnRun(ColumnRun{ID: "run_2", TableID: tbl.ID, ColumnID: email.ID, Kind: "refresh", Rows: 1, StartedAt: "2026-12-30T11:00:00.000Z"})
		_ = s.AddRunCredits("run_2", tbl.ID, email.ID, map[string]float64{"hunter": 2})
		_ = s.FinishColumnRun("run_2", "done", 1, "2026-12-30T11:00:01.000Z")
		// A run that spent nothing is still listed, at 0.
		_ = s.StartColumnRun(ColumnRun{ID: "run_3", TableID: tbl.ID, ColumnID: phone.ID, Kind: "run", Rows: 2, StartedAt: "2026-12-30T12:00:00.000Z"})
		_ = s.FinishColumnRun("run_3", "done", 2, "2026-12-30T12:00:01.000Z")

		start = time.Now()
		totals, err := s.CreditTotals(tbl.ID)
		runs, err2 := s.ListColumnRuns(tbl.ID, 50)
		testutil.Within(t, "reading totals and runs", time.Since(start), 50*time.Millisecond)
		if err != nil || err2 != nil {
			t.Fatal(err, err2)
		}
		if got := totals[email.ID]; got.Credits != 5.5 || !maps.Equal(got.ByProvider, map[string]float64{"hunter": 4, "apollo": 1, "pdl": 0.5}) {
			t.Fatalf("email totals %+v", got)
		}
		if _, ok := totals[phone.ID]; ok {
			t.Fatalf("a column that spent nothing has no total: %+v", totals)
		}
		if len(runs) != 3 || runs[0].ID != "run_3" || runs[2].ID != "run_1" {
			t.Fatalf("runs newest first: %+v", runs)
		}
		first := runs[2]
		if first.Credits != 3.5 || !maps.Equal(first.ByProvider, map[string]float64{"hunter": 2, "apollo": 1, "pdl": 0.5}) ||
			first.Status != "done" || first.Done != 3 || first.Rows != 3 || first.ColumnName != "Work email" ||
			first.FinishedAt != "2026-12-30T10:00:02.000Z" || first.Kind != "run" {
			t.Fatalf("first run %+v", first)
		}
		if runs[1].Kind != "refresh" || runs[0].Credits != 0 || len(runs[0].ByProvider) != 0 {
			t.Fatalf("%+v", runs)
		}
	})

	t.Run("old runs are pruned, but the column's total keeps what they spent", func(t *testing.T) {
		s := open(t)
		tbl, _ := s.CreateTable("Leads")
		col, _ := s.AddColumn(tbl.ID, "Work email", core.ColumnConfig{Type: "enrich"})
		start := time.Now()
		for i := range ColumnRunsKept + 5 {
			id := NewID("run")
			_ = s.StartColumnRun(ColumnRun{ID: id, TableID: tbl.ID, ColumnID: col.ID, Kind: "run", Rows: 1, StartedAt: NowISO()})
			_ = s.AddRunCredits(id, tbl.ID, col.ID, map[string]float64{"hunter": 1})
			if err := s.FinishColumnRun(id, "done", 1, NowISO()); err != nil {
				t.Fatal(i, err)
			}
		}
		testutil.Within(t, "recording 205 runs", time.Since(start), 2*time.Second)
		runs, _ := s.ListColumnRuns(tbl.ID, 1000)
		totals, _ := s.CreditTotals(tbl.ID)
		if len(runs) != ColumnRunsKept || totals[col.ID].Credits != float64(ColumnRunsKept+5) {
			t.Fatalf("%d runs, total %v", len(runs), totals[col.ID])
		}
		if n := s.Count("SELECT COUNT(*) FROM run_credits"); n != ColumnRunsKept {
			t.Fatalf("pruned runs leave their per-provider rows behind: %d", n)
		}
	})

	t.Run("runs cut off by a restart are marked stopped; deleting a column drops its runs and total", func(t *testing.T) {
		s := open(t)
		tbl, _ := s.CreateTable("Leads")
		col, _ := s.AddColumn(tbl.ID, "Work email", core.ColumnConfig{Type: "enrich"})
		_ = s.StartColumnRun(ColumnRun{ID: "run_1", TableID: tbl.ID, ColumnID: col.ID, Kind: "run", Rows: 10, StartedAt: NowISO()})
		_ = s.AddRunCredits("run_1", tbl.ID, col.ID, map[string]float64{"hunter": 4})
		n, err := s.StopUnfinishedRuns()
		if err != nil || n != 1 {
			t.Fatal(n, err)
		}
		runs, _ := s.ListColumnRuns(tbl.ID, 10)
		if runs[0].Status != "stopped" || runs[0].FinishedAt == "" || runs[0].Credits != 4 {
			t.Fatalf("%+v", runs[0])
		}
		if err := s.DeleteColumn(tbl.ID, col.ID); err != nil {
			t.Fatal(err)
		}
		runs, _ = s.ListColumnRuns(tbl.ID, 10)
		totals, _ := s.CreditTotals(tbl.ID)
		if len(runs) != 0 || len(totals) != 0 || s.Count("SELECT COUNT(*) FROM run_credits") != 0 {
			t.Fatal(runs, totals)
		}
	})
}
