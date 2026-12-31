package server

import (
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// sharingEnv is teamEnv plus a second editor, Kat, and a table Grace (an editor) kept to herself.
type sharing struct {
	e                       *appEnv
	admin, grace, alan, kat string
	graceID, alanID, katID  string
	secret                  string
}

func sharingEnv(t *testing.T) *sharing {
	t.Helper()
	e, admin, grace, alan := teamEnv(t, "")
	r := e.call("POST", "/users", map[string]string{"email": "kat@acme.example", "name": "Kat", "role": "editor", "password": "a long enough password"}, bearer(admin)...)
	if r.status != 201 {
		t.Fatalf("kat: %d %s", r.status, r.text)
	}
	s := &sharing{e: e, admin: admin, grace: grace, alan: alan, kat: signIn(t, e, "kat@acme.example", "a long enough password")}
	for _, u := range e.call("GET", "/users", nil, bearer(admin)...).list() {
		m := u.(map[string]any)
		switch m["email"] {
		case "grace@acme.example":
			s.graceID = m["id"].(string)
		case "alan@acme.example":
			s.alanID = m["id"].(string)
		case "kat@acme.example":
			s.katID = m["id"].(string)
		}
	}
	s.secret = e.call("POST", "/tables", map[string]any{"name": "Board shortlist"}, bearer(grace)...).obj()["id"].(string)
	s.share(t, grace, map[string]any{"restricted": true, "people": []any{}}, 200)
	return s
}

func (s *sharing) share(t *testing.T, who string, body map[string]any, want int) response {
	t.Helper()
	start := time.Now()
	r := s.e.call("PUT", "/tables/"+s.secret+"/access", body, bearer(who)...)
	testutil.Within(t, "changing who can see a table", time.Since(start), testutil.ColdCall)
	if r.status != want {
		t.Fatalf("share: %d %s", r.status, r.text)
	}
	return r
}

func tableNames(r response) []string {
	var out []string
	for _, x := range r.list() {
		out = append(out, x.(map[string]any)["name"].(string))
	}
	return out
}

func TestTableSharing(t *testing.T) {
	t.Run("a table kept to some people is, for everyone else, as if it didn't exist", func(t *testing.T) {
		t.Parallel()
		s := sharingEnv(t)
		start := time.Now()
		list := s.e.call("GET", "/tables", nil, bearer(s.kat)...)
		testutil.Within(t, "listing tables with sharing", time.Since(start), testutil.ColdCall)
		equal(t, tableNames(list), []string(nil))
		for _, path := range []string{"", "/columns", "/events", "/export.csv", "/views", "/credits"} {
			r := s.e.call("GET", "/tables/"+s.secret+path, nil, bearer(s.kat)...)
			equal(t, []any{path, r.status}, []any{path, 404})
		}
		equal(t, s.e.call("PATCH", "/tables/"+s.secret, map[string]any{"name": "mine now"}, bearer(s.kat)...).status, 404)
		equal(t, s.e.call("DELETE", "/tables/"+s.secret, nil, bearer(s.kat)...).status, 404)
		// Its owner and every admin still see it.
		equal(t, tableNames(s.e.call("GET", "/tables", nil, bearer(s.grace)...)), []string{"Board shortlist"})
		equal(t, tableNames(s.e.call("GET", "/tables", nil, bearer(s.admin)...)), []string{"Board shortlist"})
		equal(t, s.e.call("GET", "/tables/"+s.secret, nil, bearer(s.admin)...).status, 200)
	})

	t.Run("people it is shared with get what they're given, never more than their own role", func(t *testing.T) {
		t.Parallel()
		s := sharingEnv(t)
		s.share(t, s.grace, map[string]any{"restricted": true, "people": []any{
			map[string]any{"id": s.katID, "level": "viewer"},
			map[string]any{"id": s.alanID, "level": "editor"},
		}}, 200)
		equal(t, s.e.call("GET", "/tables/"+s.secret, nil, bearer(s.kat)...).status, 200)
		r := s.e.call("POST", "/tables/"+s.secret+"/rows", map[string]any{"rows": []any{map[string]any{}}}, bearer(s.kat)...)
		equal(t, []any{r.status, r.obj()["error"]}, []any{403, "You can view this table but not change it: ask its owner or an admin."})
		// Alan is a viewer of this Dust, so editing access to one table doesn't let him change it.
		equal(t, s.e.call("GET", "/tables/"+s.secret, nil, bearer(s.alan)...).status, 200)
		equal(t, s.e.call("PATCH", "/tables/"+s.secret, map[string]any{"name": "x"}, bearer(s.alan)...).status, 403)
		// Back to everyone.
		s.share(t, s.grace, map[string]any{"restricted": false}, 200)
		equal(t, s.e.call("PATCH", "/tables/"+s.secret, map[string]any{"name": "Board shortlist v2"}, bearer(s.kat)...).status, 200)
	})

	t.Run("only its owner or an admin changes who can see it", func(t *testing.T) {
		t.Parallel()
		s := sharingEnv(t)
		s.share(t, s.grace, map[string]any{"restricted": true, "people": []any{map[string]any{"id": s.katID, "level": "editor"}}}, 200)
		s.share(t, s.kat, map[string]any{"restricted": false}, 403)
		s.share(t, s.admin, map[string]any{"restricted": true, "people": []any{}}, 200)
		got := s.e.call("GET", "/tables/"+s.secret+"/access", nil, bearer(s.grace)...).obj()
		equal(t, []any{got["restricted"], got["owner"].(map[string]any)["email"], got["people"], got["canChange"]}, []any{true, "grace@acme.example", []any{}, true})
		// Whoever can change it picks from everyone in the Dust; anyone else just sees who has it.
		equal(t, len(got["everyone"].([]any)), 4)
		s.share(t, s.grace, map[string]any{"restricted": true, "people": []any{map[string]any{"id": s.katID, "level": "viewer"}}}, 200)
		kat := s.e.call("GET", "/tables/"+s.secret+"/access", nil, bearer(s.kat)...).obj()
		equal(t, []any{kat["canChange"], kat["everyone"]}, []any{false, nil})
		s.share(t, s.grace, map[string]any{"restricted": true, "people": []any{map[string]any{"id": "usr_nobody", "level": "viewer"}}}, 400)
		s.share(t, s.grace, map[string]any{"restricted": true, "people": []any{map[string]any{"id": s.katID, "level": "owner"}}}, 400)
		// Anyone who can edit an open table can keep it to themselves, and becomes its owner.
		open := s.e.call("POST", "/tables", map[string]any{"name": "Open"}, bearer(s.admin)...).obj()["id"].(string)
		r := s.e.call("PUT", "/tables/"+open+"/access", map[string]any{"restricted": true}, bearer(s.kat)...)
		equal(t, r.status, 200)
		equal(t, r.obj()["owner"].(map[string]any)["email"], "kat@acme.example")
		equal(t, s.e.call("PUT", "/tables/"+open+"/access", map[string]any{"restricted": true}, bearer(s.alan)...).status, 403)
	})

	t.Run("lookups and audiences can't read a table kept from you", func(t *testing.T) {
		t.Parallel()
		s := sharingEnv(t)
		mine := s.e.call("POST", "/tables", map[string]any{"name": "Mine"}, bearer(s.kat)...).obj()["id"].(string)
		r := s.e.call("POST", "/tables/"+mine+"/columns", map[string]any{"name": "Peek", "config": map[string]any{"type": "lookup", "table": s.secret}}, bearer(s.kat)...)
		equal(t, r.status, 400)
		if !strings.Contains(r.text, "pick a table to look up in") {
			t.Fatalf("lookup: %s", r.text)
		}
		r = s.e.call("POST", "/audiences", map[string]any{"name": "Peek", "sources": []any{map[string]any{"tableId": s.secret}}}, bearer(s.kat)...)
		equal(t, r.status, 404)
	})

	t.Run("signals from a table kept from you aren't listed", func(t *testing.T) {
		t.Parallel()
		s := sharingEnv(t)
		open := s.e.call("POST", "/tables", map[string]any{"name": "Open"}, bearer(s.admin)...).obj()["id"].(string)
		for _, id := range []string{s.secret, open} {
			col, _ := s.e.store.AddColumn(id, "Status", core.ColumnConfig{Type: "text"})
			rows, _ := s.e.store.AddRows(id, []map[string]core.Cell{{}})
			s.e.store.AddSignal(store.NewSignal{TableID: id, ColumnID: col.ID, RowID: rows[0].ID, Value: "new", At: "2026-12-31T00:00:00Z"})
		}
		equal(t, len(s.e.call("GET", "/signals", nil, bearer(s.kat)...).list()), 1)
		equal(t, len(s.e.call("GET", "/signals", nil, bearer(s.grace)...).list()), 2)
	})

	t.Run("Ask Dust is off for someone some tables are kept from", func(t *testing.T) {
		t.Parallel()
		s := sharingEnv(t)
		r := s.e.call("POST", "/agent", map[string]any{"text": "What's in the board shortlist?"}, bearer(s.kat)...)
		equal(t, []any{r.status, r.obj()["error"]}, []any{403, "Ask Dust works across every table, so it's off for you while some tables are kept from you: ask an admin."})
		me := s.e.call("GET", "/auth/me", nil, bearer(s.kat)...).obj()
		equal(t, me["askDust"], false)
		equal(t, s.e.call("GET", "/auth/me", nil, bearer(s.grace)...).obj()["askDust"], true)
	})
}
