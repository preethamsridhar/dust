package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// GET /backup downloads a consistent copy of the database while Dust runs. It holds every key and
// table, so only admins may.
func TestBackupRoute(t *testing.T) {
	e, admin, editor, viewer := teamEnv(t, "")
	start := time.Now()
	r := e.call("GET", "/backup", nil, bearer(admin)...)
	testutil.Within(t, "downloading a backup", time.Since(start), testutil.ColdCall)
	if r.status != 200 || !strings.HasPrefix(r.text, "SQLite format 3\x00") {
		t.Fatalf("%d %.80q", r.status, r.text)
	}
	if cd := r.header.Get("Content-Disposition"); !strings.Contains(cd, `attachment; filename="dust-backup-`) || !strings.HasSuffix(cd, `.db"`) {
		t.Fatal(cd)
	}
	for _, who := range []string{editor, viewer} {
		if r := e.call("GET", "/backup", nil, bearer(who)...); r.status != 403 {
			t.Fatal(r.status, r.text)
		}
	}
	if a := e.call("GET", "/audit", nil, bearer(admin)...); !strings.Contains(a.text, "Downloaded a backup") {
		t.Fatal(a.text)
	}
}
