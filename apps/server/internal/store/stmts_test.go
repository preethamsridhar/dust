package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Statements are prepared once and reused, and preparing one never blocks a transaction that is
// using the store's only connection.
func TestPreparedStatements(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	t.Run("a statement first used while a transaction holds the connection doesn't deadlock", func(t *testing.T) {
		const q = "UPDATE rows SET position = position WHERE id = 'none'"
		inTx := make(chan struct{})
		done := make(chan error, 2)
		start := time.Now()
		go func() {
			done <- s.Tx(func(tx *Store) error {
				close(inTx)
				time.Sleep(50 * time.Millisecond) // the other goroutine is now waiting to prepare q
				return tx.Exec(q)
			})
		}()
		go func() {
			<-inTx
			done <- s.Exec(q)
		}()
		for range 2 {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("deadlocked")
			}
		}
		testutil.Within(t, "a transaction and a new statement at once", time.Since(start), 500*time.Millisecond)
	})

	t.Run("saving a cell reuses its prepared statement, in a transaction too", func(t *testing.T) {
		before := len(s.stmts.m)
		if err := s.Tx(func(tx *Store) error { return tx.Exec(setCellSQL, `$."x"`, `{}`, "none") }); err != nil {
			t.Fatal(err)
		}
		if err := s.Exec(setCellSQL, `$."x"`, `{}`, "none"); err != nil {
			t.Fatal(err)
		}
		if len(s.stmts.m) != before {
			t.Fatalf("prepared again: %d statements, was %d", len(s.stmts.m), before)
		}
		_, ms := testutil.Fastest(5, func() int {
			for range 1000 {
				_ = s.Exec(setCellSQL, `$."x"`, `{}`, "none")
			}
			return 0
		})
		if ms > 300*time.Millisecond {
			t.Fatalf("1,000 cell saves took %s", ms)
		}
	})
}
