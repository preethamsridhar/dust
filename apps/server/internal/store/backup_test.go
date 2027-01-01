package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Backup writes a consistent copy while Dust runs: copying dust.db alone can miss what's still in
// dust.db-wal.
func TestBackup(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	tb, err := s.CreateTable("Leads")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "copy.db")
	start := time.Now()
	if err := s.Backup(out); err != nil {
		t.Fatal(err)
	}
	testutil.Within(t, "backing up a small database", time.Since(start), testutil.ColdCall)
	if err := s.Backup(out); err == nil {
		t.Fatal("overwrote an existing file")
	}
	c, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer c.DB.Close()
	got, err := c.GetTable(tb.ID)
	if err != nil || got == nil || got.Name != "Leads" {
		t.Fatal(got, err)
	}
}
