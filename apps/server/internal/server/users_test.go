package server

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Signing in hashes a password on purpose slowly (PBKDF2, 600,000 rounds), so it has its own budget.
const signInBudget = 1500 * time.Millisecond

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func bearer(token string) []string { return []string{"Authorization", "Bearer " + token} }

// signIn signs in and returns the session token.
func signIn(t *testing.T, e *appEnv, email, password string) string {
	t.Helper()
	start := time.Now()
	r := e.call("POST", "/auth/login", map[string]string{"email": email, "password": password})
	testutil.Within(t, "signing in", time.Since(start), signInBudget)
	if r.status != 200 {
		t.Fatalf("sign-in: %d %s", r.status, r.text)
	}
	return r.obj()["token"].(string)
}

// teamEnv is a Dust with three people: an admin, an editor and a viewer.
func teamEnv(t *testing.T, token string) (e *appEnv, admin, editor, viewer string) {
	t.Helper()
	e = newAppEnv(t, token, nil)
	var auth []string
	if token != "" {
		auth = bearer(token)
	}
	first := e.call("POST", "/users", map[string]string{"email": "ada@acme.example", "name": "Ada", "password": "correct horse battery"}, auth...)
	if first.status != 201 {
		t.Fatalf("first admin: %d %s", first.status, first.text)
	}
	admin = signIn(t, e, "ada@acme.example", "correct horse battery")
	for _, u := range [][2]string{{"grace@acme.example", "editor"}, {"alan@acme.example", "viewer"}} {
		r := e.call("POST", "/users", map[string]string{"email": u[0], "name": u[1], "role": u[1], "password": "a long enough password"}, bearer(admin)...)
		if r.status != 201 {
			t.Fatalf("add %s: %d %s", u[1], r.status, r.text)
		}
	}
	return e, admin, signIn(t, e, "grace@acme.example", "a long enough password"), signIn(t, e, "alan@acme.example", "a long enough password")
}

func TestTeamAccounts(t *testing.T) {
	t.Run("with no users, Dust works as before, and says nobody needs to sign in", func(t *testing.T) {
		t.Parallel()
		e := newAppEnv(t, "", nil)
		equal(t, e.call("GET", "/auth/status", nil).obj(), map[string]any{"users": false, "token": false})
		equal(t, e.call("POST", "/tables", map[string]string{"name": "Open"}).status, 201)
	})

	t.Run("the first user is an admin whatever role was asked for, and then everyone signs in", func(t *testing.T) {
		t.Parallel()
		e := newAppEnv(t, "", nil)
		r := e.call("POST", "/users", map[string]string{"email": "Ada@Acme.example", "name": "Ada", "role": "viewer", "password": "correct horse battery"})
		equal(t, r.status, 201)
		equal(t, r.obj()["role"], "admin")
		equal(t, r.obj()["email"], "ada@acme.example")
		if _, leaked := r.obj()["password"]; leaked {
			t.Fatal("a user's password hash must never be sent")
		}
		equal(t, e.call("GET", "/auth/status", nil).obj(), map[string]any{"users": true, "token": false})
		equal(t, e.call("GET", "/tables", nil).status, 401)
		// Status and sign-in stay open, so the app can show the sign-in screen.
		equal(t, e.call("POST", "/auth/login", map[string]string{"email": "ada@acme.example", "password": "nope"}).status, 401)
	})

	t.Run("signing in gives a session token that is stored only as a hash", func(t *testing.T) {
		t.Parallel()
		e, admin, _, _ := teamEnv(t, "")
		if !strings.HasPrefix(admin, "dus_") || len(admin) < 40 {
			t.Fatalf("token %q", admin)
		}
		me := e.call("GET", "/auth/me", nil, bearer(admin)...)
		equal(t, me.status, 200)
		equal(t, me.obj()["user"].(map[string]any)["email"], "ada@acme.example")
		equal(t, me.obj()["user"].(map[string]any)["role"], "admin")
		equal(t, e.store.Count("SELECT COUNT(*) FROM sessions WHERE token_hash = ?", admin), 0)
		equal(t, e.store.Count("SELECT COUNT(*) FROM users WHERE password LIKE 'pbkdf2-sha256$600000$%'"), 3)
	})

	t.Run("a wrong email and a wrong password get the same answer", func(t *testing.T) {
		t.Parallel()
		e, _, _, _ := teamEnv(t, "")
		wrongPass := e.call("POST", "/auth/login", map[string]string{"email": "ada@acme.example", "password": "wrong password"})
		start := time.Now()
		noUser := e.call("POST", "/auth/login", map[string]string{"email": "nobody@acme.example", "password": "wrong password"})
		// An unknown email still hashes, so timing doesn't say who has an account.
		if d := time.Since(start); d < 20*time.Millisecond {
			t.Fatalf("an unknown email answered in %v: it should cost a hash like a real one", d)
		}
		equal(t, wrongPass.status, 401)
		equal(t, noUser.status, 401)
		equal(t, noUser.obj()["error"], wrongPass.obj()["error"])
		equal(t, wrongPass.obj()["error"], "Wrong email or password.")
	})

	t.Run("viewers only read, editors change tables, admins also manage settings and people", func(t *testing.T) {
		t.Parallel()
		e, admin, editor, viewer := teamEnv(t, "")
		equal(t, e.call("GET", "/tables", nil, bearer(viewer)...).status, 200)
		v := e.call("POST", "/tables", map[string]string{"name": "Nope"}, bearer(viewer)...)
		equal(t, v.status, 403)
		equal(t, v.obj()["error"], "You can view this Dust but not change it: ask an admin to make you an editor.")
		equal(t, e.call("POST", "/tables", map[string]string{"name": "Mine"}, bearer(editor)...).status, 201)
		ed := e.call("PUT", "/settings", map[string]any{"keys": map[string]string{"hunter": "k"}}, bearer(editor)...)
		equal(t, ed.status, 403)
		equal(t, ed.obj()["error"], "Only an admin can do that.")
		equal(t, e.call("GET", "/users", nil, bearer(editor)...).status, 403)
		equal(t, e.call("PUT", "/settings", map[string]any{"keys": map[string]string{"hunter": "k"}}, bearer(admin)...).status, 200)
		users := e.call("GET", "/users", nil, bearer(admin)...)
		equal(t, users.status, 200)
		equal(t, len(users.list()), 3)
		// Anyone signed in can see who they are and sign out.
		equal(t, e.call("GET", "/auth/me", nil, bearer(viewer)...).obj()["user"].(map[string]any)["role"], "viewer")
	})

	t.Run("the server token still works, as an admin, for the CLI and MCP", func(t *testing.T) {
		t.Parallel()
		e, _, _, _ := teamEnv(t, "server-token")
		equal(t, e.call("GET", "/auth/status", nil).obj(), map[string]any{"users": true, "token": true})
		equal(t, e.call("GET", "/users", nil, bearer("server-token")...).status, 200)
		equal(t, e.call("GET", "/tables", nil, bearer("not-it")...).status, 401)
	})

	t.Run("the last admin can't be removed or made something else", func(t *testing.T) {
		t.Parallel()
		e, admin, _, _ := teamEnv(t, "")
		id := e.call("GET", "/auth/me", nil, bearer(admin)...).obj()["user"].(map[string]any)["id"].(string)
		del := e.call("DELETE", "/users/"+id, nil, bearer(admin)...)
		equal(t, del.status, 409)
		equal(t, del.obj()["error"], "Dust needs at least one admin: make someone else an admin first.")
		equal(t, e.call("PATCH", "/users/"+id, map[string]string{"role": "editor"}, bearer(admin)...).status, 409)
	})

	t.Run("a new password or a removal signs that person out everywhere", func(t *testing.T) {
		t.Parallel()
		e, admin, editor, viewer := teamEnv(t, "")
		users := e.call("GET", "/users", nil, bearer(admin)...).list()
		ids := map[string]string{}
		for _, u := range users {
			m := u.(map[string]any)
			ids[m["role"].(string)] = m["id"].(string)
		}
		equal(t, e.call("PATCH", "/users/"+ids["editor"], map[string]string{"password": "a brand new password"}, bearer(admin)...).status, 200)
		equal(t, e.call("GET", "/tables", nil, bearer(editor)...).status, 401)
		signIn(t, e, "grace@acme.example", "a brand new password")
		equal(t, e.call("DELETE", "/users/"+ids["viewer"], nil, bearer(admin)...).status, 200)
		equal(t, e.call("GET", "/tables", nil, bearer(viewer)...).status, 401)
	})

	t.Run("anyone can change their own password with the current one", func(t *testing.T) {
		t.Parallel()
		e, _, _, viewer := teamEnv(t, "")
		bad := e.call("POST", "/auth/password", map[string]string{"current": "wrong", "next": "another long password"}, bearer(viewer)...)
		equal(t, bad.status, 400)
		equal(t, bad.obj()["error"], "Your current password is wrong.")
		short := e.call("POST", "/auth/password", map[string]string{"current": "a long enough password", "next": "short"}, bearer(viewer)...)
		equal(t, short.obj()["error"], "A password needs at least 10 characters.")
		equal(t, e.call("POST", "/auth/password", map[string]string{"current": "a long enough password", "next": "another long password"}, bearer(viewer)...).status, 200)
		// This browser stays signed in; others are signed out.
		equal(t, e.call("GET", "/tables", nil, bearer(viewer)...).status, 200)
		signIn(t, e, "alan@acme.example", "another long password")
	})

	t.Run("signing out ends the session, and a session ends after 14 days", func(t *testing.T) {
		t.Parallel()
		e, admin, editor, _ := teamEnv(t, "")
		equal(t, e.call("POST", "/auth/logout", nil, bearer(admin)...).status, 200)
		equal(t, e.call("GET", "/tables", nil, bearer(admin)...).status, 401)
		e.advance(14*24*time.Hour + time.Minute)
		equal(t, e.call("GET", "/tables", nil, bearer(editor)...).status, 401)
	})

	t.Run("five wrong passwords lock that email out for 15 minutes", func(t *testing.T) {
		t.Parallel()
		e, _, _, _ := teamEnv(t, "")
		for range 5 {
			equal(t, e.call("POST", "/auth/login", map[string]string{"email": "ada@acme.example", "password": "guess"}).status, 401)
		}
		locked := e.call("POST", "/auth/login", map[string]string{"email": "ADA@acme.example", "password": "correct horse battery"})
		equal(t, locked.status, 429)
		equal(t, locked.obj()["error"], "Too many wrong passwords: try again in 15 minutes.")
		e.advance(16 * time.Minute)
		signIn(t, e, "ada@acme.example", "correct horse battery")
	})

	t.Run("bad user details are refused in words", func(t *testing.T) {
		t.Parallel()
		e, admin, _, _ := teamEnv(t, "")
		for body, want := range map[[3]string]string{
			{"not-an-email", "editor", "a long enough password"}:       "That isn't an email address.",
			{"grace@acme.example", "editor", "a long enough password"}: "grace@acme.example already has an account.",
			{"new@acme.example", "owner", "a long enough password"}:    "A role is admin, editor or viewer.",
			{"new@acme.example", "editor", "short"}:                    "A password needs at least 10 characters.",
		} {
			r := e.call("POST", "/users", map[string]string{"email": body[0], "name": "X", "role": body[1], "password": body[2]}, bearer(admin)...)
			equal(t, r.status, 400)
			equal(t, r.obj()["error"], want)
		}
	})
}
