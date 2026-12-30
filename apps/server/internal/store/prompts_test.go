package store

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Runs that start together on a column without saved prompt versions all get version 1: none
// fails on the second insert of it.
func TestRecordPromptConcurrently(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tb, err := s.CreateTable("T")
	if err != nil {
		t.Fatal(err)
	}
	col, err := s.AddColumn(tb.ID, "Notes", core.ColumnConfig{Type: "text"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.ColumnConfig{Type: "ai", Prompt: "Summarise {{Notes}}"}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	versions := make(chan int, 20)
	start := time.Now()
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := s.RecordPrompt(col.ID, cfg, 0)
			errs <- err
			versions <- v
		}()
	}
	wg.Wait()
	testutil.Within(t, "20 runs recording their prompt at once", time.Since(start), 500*time.Millisecond)
	close(errs)
	close(versions)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for v := range versions {
		if v != 1 {
			t.Fatal("version", v)
		}
	}
}
