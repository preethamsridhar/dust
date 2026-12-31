package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// activity reads the audit log as an admin, within a cold-call budget.
func activity(t *testing.T, e *appEnv, admin, query string) (entries []map[string]any, next any) {
	t.Helper()
	start := time.Now()
	r := e.call("GET", "/audit"+query, nil, bearer(admin)...)
	testutil.Within(t, "reading the audit log", time.Since(start), testutil.ColdCall)
	if r.status != 200 {
		t.Fatalf("audit: %d %s", r.status, r.text)
	}
	for _, x := range r.obj()["entries"].([]any) {
		entries = append(entries, x.(map[string]any))
	}
	return entries, r.obj()["next"]
}

func actions(entries []map[string]any) []string {
	out := make([]string, len(entries))
	for i, x := range entries {
		out[i] = fmt.Sprintf("%s: %s", x["actor"], x["action"])
	}
	return out
}

func TestAuditLog(t *testing.T) {
	t.Run("records who changed, ran or exported what, newest first", func(t *testing.T) {
		t.Parallel()
		e, admin, editor, viewer := teamEnv(t, "")
		start := time.Now()
		tbl := e.call("POST", "/tables", map[string]any{"name": "Q1 VPs"}, bearer(editor)...)
		testutil.Within(t, "a change that is also logged", time.Since(start), testutil.ColdCall)
		id := tbl.obj()["id"].(string)
		e.call("PATCH", "/tables/"+id, map[string]any{"name": "Q1 VPs (final)"}, bearer(editor)...)
		equal(t, e.call("GET", "/tables/"+id+"/export.csv", nil, bearer(viewer)...).status, 200)
		// A refused change isn't something that happened.
		equal(t, e.call("DELETE", "/tables/"+id, nil, bearer(viewer)...).status, 403)
		// Reading isn't logged.
		e.call("GET", "/tables", nil, bearer(viewer)...)
		e.call("DELETE", "/tables/"+id, nil, bearer(admin)...)

		entries, next := activity(t, e, admin, "")
		got := actions(entries)
		equal(t, got[:4], []string{
			"ada@acme.example: Deleted a table",
			"alan@acme.example: Exported a table as CSV",
			"grace@acme.example: Renamed or changed a table",
			"grace@acme.example: Created a table",
		})
		equal(t, entries[0]["target"], id)
		equal(t, entries[0]["at"], e.clock().UTC().Format(time.RFC3339))
		equal(t, next, nil)
	})

	t.Run("records sign-ins, wrong passwords, people changes and the server token", func(t *testing.T) {
		t.Parallel()
		e, admin, _, _ := teamEnv(t, "server-token")
		equal(t, e.call("POST", "/auth/login", map[string]string{"email": "alan@acme.example", "password": "nope nope nope"}).status, 401)
		e.call("PUT", "/settings", map[string]any{"env": map[string]string{}}, bearer("server-token")...)
		entries, _ := activity(t, e, admin, "")
		got := actions(entries)
		equal(t, got[:2], []string{
			"server token: Changed settings",
			"alan@acme.example: Wrong password",
		})
		joined := fmt.Sprint(got)
		for _, want := range []string{"ada@acme.example: Signed in", "ada@acme.example: Added a person"} {
			if !strings.Contains(joined, want) {
				t.Errorf("missing %q in %v", want, got)
			}
		}
	})

	t.Run("records what the identity provider does over SCIM", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		id := scim(t, e, "POST", "/Users", graceSCIM).obj()["id"].(string)
		scim(t, e, "PATCH", "/Users/"+id, map[string]any{"Operations": []any{map[string]any{"op": "Replace", "path": "active", "value": false}}})
		scim(t, e, "DELETE", "/Users/"+id, nil)
		admin := signIn(t, e, "ada@acme.example", "correct horse battery")
		entries, _ := activity(t, e, admin, "")
		equal(t, actions(entries)[1:4], []string{"SCIM: Removed grace@acme.example", "SCIM: Turned off grace@acme.example", "SCIM: Added grace@acme.example"})
	})

	t.Run("caps what a stranger can write into it", func(t *testing.T) {
		t.Parallel()
		e, admin, _, _ := teamEnv(t, "")
		long := strings.Repeat("x", 60_000) + "@acme.example"
		e.call("POST", "/auth/login", map[string]string{"email": long, "password": "whatever it is"})
		entries, _ := activity(t, e, admin, "?limit=1")
		if n := len(entries[0]["actor"].(string)); n > 200 {
			t.Fatalf("actor is %d bytes", n)
		}
	})

	t.Run("only admins read it", func(t *testing.T) {
		t.Parallel()
		e, _, editor, viewer := teamEnv(t, "")
		equal(t, e.call("GET", "/audit", nil, bearer(editor)...).status, 403)
		equal(t, e.call("GET", "/audit", nil, bearer(viewer)...).status, 403)
	})

	t.Run("pages back through older entries, and keeps a bounded history", func(t *testing.T) {
		t.Parallel()
		e, admin, _, _ := teamEnv(t, "")
		for i := 0; i < 5; i++ {
			e.call("POST", "/tables", map[string]any{"name": fmt.Sprint("T", i)}, bearer(admin)...)
		}
		first, next := activity(t, e, admin, "?limit=3")
		equal(t, len(first), 3)
		older, _ := activity(t, e, admin, fmt.Sprintf("?limit=3&before=%v", next))
		if older[0]["id"].(float64) >= first[2]["id"].(float64) {
			t.Fatalf("not older: %v then %v", first, older)
		}

		s := e.store
		for i := 0; i < store.AuditKept+10; i++ {
			s.AddAudit(store.AuditEntry{At: int64(i), Actor: "x", Action: "Created a table"})
		}
		if n := s.Count("SELECT COUNT(*) FROM audit_log"); n > store.AuditKept {
			t.Fatalf("kept %d entries, want at most %d", n, store.AuditKept)
		}
	})
}
