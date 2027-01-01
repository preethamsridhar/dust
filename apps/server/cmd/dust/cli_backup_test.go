package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// dust backup saves a consistent copy of the running server's database, and never overwrites a file.
func TestCLIBackup(t *testing.T) {
	env, _ := serveDust(t, map[string]string{})
	if r := dust(env, "name\nAda\n", "import", "-", "--name", "Leads"); r.code != 0 {
		t.Fatal(r.err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "copy.db")
	start := time.Now()
	r := dust(env, "", "backup", file)
	testutil.Within(t, "dust backup", time.Since(start), 2*time.Second)
	if r.code != 0 {
		t.Fatal(r.err)
	}
	b, err := os.ReadFile(file)
	if err != nil || !bytes.HasPrefix(b, []byte("SQLite format 3\x00")) || !bytes.Contains(b, []byte("Leads")) {
		t.Fatalf("%v %d bytes", err, len(b))
	}
	if !strings.Contains(r.out, "Saved a backup of Dust to "+file) {
		t.Fatal(r.out)
	}
	if again := dust(env, "", "backup", file); again.code == 0 || !strings.Contains(again.err, "already exists") {
		t.Fatal(again.code, again.err)
	}
	// With no file, it's named by the time, in the current folder.
	if r := dust(env, "", "backup", "--dir", dir); r.code != 0 || !strings.Contains(r.out, filepath.Join(dir, "dust-backup-")) {
		t.Fatal(r.code, r.out, r.err)
	}
}
