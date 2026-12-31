package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func sp(s string) *string { return &s }

func TestStore(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	tbl, _ := s.CreateTable("Leads")
	name, _ := s.AddColumn(tbl.ID, "Name", core.ColumnConfig{Type: "text"})
	email, _ := s.AddColumn(tbl.ID, "Email", core.ColumnConfig{Type: "text"})
	cells := make([]map[string]core.Cell, 1000)
	for i := range cells {
		cells[i] = map[string]core.Cell{name.ID: {Value: sp("Ada"), Status: "done"}}
	}
	start := time.Now()
	rows, err := s.AddRows(tbl.ID, cells)
	testutil.Within(t, "insert 1,000 rows", time.Since(start), 500*time.Millisecond)
	if err != nil || len(rows) != 1000 || rows[999].Position != 999 {
		t.Fatal(err, len(rows))
	}

	// One cell is changed in place, leaving the row's other cells alone.
	if err := s.SetCell(rows[0].ID, email.ID, core.Cell{Value: sp("ada@acme.example"), Status: "done"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRow(rows[0].ID)
	if *got.Cells[email.ID].Value != "ada@acme.example" || *got.Cells[name.ID].Value != "Ada" {
		t.Fatal(got.Cells)
	}

	start = time.Now()
	all, _ := s.ListRows(tbl.ID)
	testutil.Within(t, "read 1,000 rows", time.Since(start), 200*time.Millisecond)
	if len(all) != 1000 {
		t.Fatal(len(all))
	}

	// Deleting a column removes its cells; deleting the table removes everything (foreign keys are on).
	if err := s.DeleteColumn(tbl.ID, email.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetRow(rows[0].ID)
	if _, ok := got.Cells[email.ID]; ok {
		t.Fatal("cell kept")
	}
	// Its per-table settings go too; another table's stay.
	perTable := []string{"pg_export:", "bq_export:", "sf_export:", "audience:", "sheets_export:", "crm_sync:", "send:", "crm_fields:", "crm_mapping:", "wh_refresh:"}
	for _, k := range perTable {
		_ = s.SetSetting(k+tbl.ID+map[bool]string{true: ":contacts"}[k == "crm_mapping:"], "x")
		_ = s.SetSetting(k+"tbl_other", "kept")
	}
	if err := s.DeleteTable(tbl.ID); err != nil {
		t.Fatal(err)
	}
	if n := s.Count("SELECT COUNT(*) FROM rows"); n != 0 {
		t.Fatalf("%d rows left", n)
	}
	if n := s.Count("SELECT COUNT(*) FROM settings WHERE value = 'x'"); n != 0 {
		t.Fatalf("%d per-table settings left", n)
	}
	if n := s.Count("SELECT COUNT(*) FROM settings WHERE value = 'kept'"); n != len(perTable) {
		t.Fatalf("another table's settings went: %d left", n)
	}

	// A nested transaction joins the outer one, and an error rolls both back.
	_ = s.Tx(func(tx *Store) error {
		_, _ = tx.CreateTable("kept?")
		return tx.Tx(func(inner *Store) error { return errTest })
	})
	if ts, _ := s.ListTables(); len(ts) != 0 {
		t.Fatal(ts)
	}
}

type testErr struct{}

func (testErr) Error() string { return "rolled back" }

var errTest = testErr{}

func TestOpenTunesWrites(t *testing.T) {
	// The fastest of three fresh databases: one slow open on a busy machine isn't a slow open.
	dir := t.TempDir()
	n := 0
	var prev *Store
	s, took := testutil.Fastest(3, func() *Store {
		if prev != nil {
			prev.Close() // only the last one is kept
		}
		n++
		s, err := Open(filepath.Join(dir, fmt.Sprintf("dust%d.db", n)))
		if err != nil {
			t.Fatal(err)
		}
		prev = s
		return s
	})
	defer s.Close()
	testutil.Within(t, "opening a database", took, testutil.ColdCall)
	var journal string
	var syncMode int
	if err := s.q.QueryRowContext(bg, "PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if err := s.q.QueryRowContext(bg, "PRAGMA synchronous").Scan(&syncMode); err != nil {
		t.Fatal(err)
	}
	// WAL with synchronous=NORMAL: a commit doesn't wait on the disk, and the database still can't
	// be corrupted; a power cut (not a crash) can lose the last commits.
	if journal != "wal" || syncMode != 1 {
		t.Fatalf("journal_mode=%s synchronous=%d", journal, syncMode)
	}
	tbl, _ := s.CreateTable("Leads")
	col, _ := s.AddColumn(tbl.ID, "Email", core.ColumnConfig{Type: "text"})
	_, took = testutil.Fastest(3, func() error {
		_, err := s.AddRows(tbl.ID, []map[string]core.Cell{{col.ID: core.Text("a@acme.example")}})
		return err
	})
	testutil.Within(t, "one committed row", took, 5*time.Millisecond)
}
