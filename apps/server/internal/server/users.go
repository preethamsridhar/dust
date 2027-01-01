package server

// Team accounts: people sign in with an email and password and get a role.
//   - viewer: reads everything, changes nothing
//   - editor: also edits and runs tables (and so spends provider credits)
//   - admin:  also changes settings and API keys, and manages people
// With no users, Dust runs as before: open, or behind DUST_TOKEN. Once the first user (always an
// admin) exists, every /api call needs a session or DUST_TOKEN, which acts as an admin for the CLI
// and MCP.

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

const (
	pbkdf2Rounds   = 600_000 // OWASP's figure for PBKDF2-HMAC-SHA256
	sessionTTL     = 14 * 24 * time.Hour
	maxWrongTries  = 5
	lockout        = 15 * time.Minute
	minPasswordLen = 10
	sessionPrefix  = "dus_"
)

var roles = map[string]bool{"admin": true, "editor": true, "viewer": true}

// principal is who a request is from: a signed-in user, or (User nil) the server token or an open
// Dust, both of which act as an admin.
type principal struct {
	User      *store.User
	Role      string
	TokenHash string // the session's, when signed in
	Via       string // without a user: "server token", or "no sign-in" before there are accounts
}

type principalKey struct{}

func principalOf(r *http.Request) *principal {
	p, _ := r.Context().Value(principalKey{}).(*principal)
	return p
}

// ------------------------------------------------------------ passwords

// hashPassword is "pbkdf2-sha256$rounds$salt$hash", salt and hash in base64.
func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Rounds, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Rounds, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// dummyHash is checked against when the email is unknown, so a wrong email costs as much as a wrong
// password and timing doesn't tell who has an account.
var dummyHash = sync.OnceValue(func() string { h, _ := hashPassword("dust: not a real password"); return h })

func checkPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	rounds, err := strconv.Atoi(parts[1])
	if err != nil || rounds < 1 {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err1 := enc.DecodeString(parts[2])
	want, err2 := enc.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, rounds, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

func passwordProblem(p string) string {
	if len([]rune(p)) < minPasswordLen {
		return fmt.Sprintf("A password needs at least %d characters.", minPasswordLen)
	}
	return ""
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ------------------------------------------------------------ sign-in throttling

// throttle locks an email out after maxWrongTries wrong passwords within the lockout window.
// maxThrottled is how many emails it remembers before it drops those whose window has passed (an
// email tried once is otherwise never looked at again).
const maxThrottled = 10000

type throttle struct {
	mu    sync.Mutex
	fails map[string][]time.Time
	// swept is when expired emails were last dropped: at most once a minute, so a flood stays cheap.
	swept time.Time
}

func (t *throttle) locked(email string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.recent(email, now)) >= maxWrongTries
}

func (t *throttle) recent(email string, now time.Time) []time.Time {
	var keep []time.Time
	for _, at := range t.fails[email] {
		if now.Sub(at) < lockout {
			keep = append(keep, at)
		}
	}
	if len(keep) == 0 {
		delete(t.fails, email)
	} else {
		t.fails[email] = keep
	}
	return keep
}

func (t *throttle) fail(email string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fails == nil {
		t.fails = map[string][]time.Time{}
	}
	if len(t.fails) >= maxThrottled && now.Sub(t.swept) >= time.Minute {
		t.swept = now
		for e := range t.fails {
			t.recent(e, now)
		}
	}
	t.fails[email] = append(t.recent(email, now), now)
}

func (t *throttle) clear(email string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, email)
}

// ------------------------------------------------------------ who is asking, and may they

func (a *app) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// identify works out who a request is from, or returns false when it must be refused (401).
func (a *app) identify(r *http.Request) (*principal, bool) {
	header := r.Header.Get("Authorization")
	if a.Token != "" && SafeEqual(header, "Bearer "+a.Token) {
		return &principal{Role: "admin", Via: "server token"}, true
	}
	if token, ok := strings.CutPrefix(header, "Bearer "); ok && strings.HasPrefix(token, sessionPrefix) {
		h := hashToken(token)
		if u, err := a.Store.SessionUser(h, a.now().UnixMilli()); err == nil && u != nil {
			return &principal{User: u, Role: u.Role, TokenHash: h}, true
		}
		return nil, false
	}
	if a.Token == "" && a.Store.CountUsers() == 0 {
		return &principal{Role: "admin", Via: "no sign-in"}, true
	}
	return nil, false
}

var (
	errViewer    = &HTTPError{403, "You can view this Dust but not change it: ask an admin to make you an editor."}
	errAdminOnly = &HTTPError{403, "Only an admin can do that."}
)

// adminOnly is whether a call changes settings or keys, or manages people.
func adminOnly(method, path string) bool {
	switch {
	case strings.HasPrefix(path, "/api/users"):
		return true
	case path == "/api/audit":
		return true
	// A backup holds every table and key.
	case path == "/api/backup":
		return true
	// Scheduled agent tasks run with access to every table.
	case strings.HasPrefix(path, "/api/agent-tasks"):
		return true
	case strings.HasPrefix(path, "/api/oauth/"):
		return true
	case path == "/api/settings" && method != http.MethodGet:
		return true
	}
	return false
}

// allowed is whether role may make this call, or the reason it may not.
func allowed(role, method, path string) *HTTPError {
	if role == "admin" {
		return nil
	}
	if adminOnly(method, path) {
		return errAdminOnly
	}
	if role == "viewer" && method != http.MethodGet && method != http.MethodHead && path != "/api/auth/logout" && path != "/api/auth/password" {
		return errViewer
	}
	// A Fivetran webhook URL lets whoever has it write to the warehouse.
	if role == "viewer" && strings.HasSuffix(path, "/export/fivetran") {
		return errViewer
	}
	return nil
}

// auth lets a call through when whoever sent it may make it.
func (a *app) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := a.identify(r)
		if !ok {
			_ = WriteJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		if p.Via == "no sign-in" && !a.addressedHere(r) {
			_ = WriteJSON(w, 403, map[string]string{"error": errNotHere})
			return
		}
		if e := allowed(p.Role, r.Method, r.URL.Path); e != nil {
			_ = WriteJSON(w, e.Status, map[string]string{"error": e.Message})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

// ------------------------------------------------------------ routes

type userView struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
	// Active is false for an account an identity provider turned off (SCIM).
	Active bool `json:"active"`
}

func viewOf(u store.User) userView {
	return userView{u.ID, u.Email, u.Name, u.Role, u.CreatedAt, true}
}

func readBody(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v); err != nil {
		return errNotJSON
	}
	return nil
}

func (a *app) userRoutes(mux *http.ServeMux, api func(string, Handler)) {
	public := func(pattern string, h Handler) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /api"+path, serve(h))
	}

	// What the app needs before anyone signs in: whether to show the sign-in screen or the token one.
	public("GET /auth/status", func(w http.ResponseWriter, r *http.Request) error {
		out := map[string]any{"users": a.Store.CountUsers() > 0, "token": a.Token != ""}
		if c := a.oidcSettings(); c != nil {
			out["oidc"] = map[string]string{"name": c.name}
		}
		return WriteJSON(w, 200, out)
	})

	a.oidcRoutes(mux)

	var tries throttle
	public("POST /auth/login", func(w http.ResponseWriter, r *http.Request) error {
		var body struct{ Email, Password string }
		if err := readBody(r, &body); err != nil {
			return err
		}
		email := strings.ToLower(strings.TrimSpace(body.Email))
		now := a.now()
		if tries.locked(email, now) {
			return &HTTPError{429, "Too many wrong passwords: try again in 15 minutes."}
		}
		u, err := a.Store.FindUserByEmail(email)
		if err != nil {
			return err
		}
		stored := dummyHash()
		if u != nil {
			stored = u.Password
		}
		ok := checkPassword(stored, body.Password) && u != nil
		if ok {
			// An account turned off by the identity provider gets the same answer as a wrong password.
			sc, err := a.Store.UserSCIM(u.ID)
			ok = err == nil && sc.Active
		}
		if !ok {
			tries.fail(email, now)
			a.audit(email, "Wrong password", "")
			return &HTTPError{401, "Wrong email or password."}
		}
		tries.clear(email)
		token, err := a.startSession(u, now)
		if err != nil {
			return err
		}
		a.audit(u.Email, "Signed in", "")
		return WriteJSON(w, 200, map[string]any{"token": token, "user": viewOf(*u)})
	})

	api("GET /auth/me", func(w http.ResponseWriter, r *http.Request) error {
		p := principalOf(r)
		var user any
		if p.User != nil {
			user = viewOf(*p.User)
		}
		hidden, err := a.hiddenTables(p)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]any{"user": user, "role": p.Role, "askDust": len(hidden) == 0})
	})

	api("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) error {
		if p := principalOf(r); p.TokenHash != "" {
			if err := a.Store.DeleteSession(p.TokenHash); err != nil {
				return err
			}
		}
		return WriteJSON(w, 200, map[string]bool{"ok": true})
	})

	api("POST /auth/password", func(w http.ResponseWriter, r *http.Request) error {
		p := principalOf(r)
		if p.User == nil {
			return &HTTPError{400, "Sign in to change your password."}
		}
		var body struct{ Current, Next string }
		if err := readBody(r, &body); err != nil {
			return err
		}
		if !checkPassword(p.User.Password, body.Current) {
			return &HTTPError{400, "Your current password is wrong."}
		}
		if msg := passwordProblem(body.Next); msg != "" {
			return &HTTPError{400, msg}
		}
		h, err := hashPassword(body.Next)
		if err != nil {
			return err
		}
		u := *p.User
		u.Password = h
		if err := a.Store.UpdateUser(u); err != nil {
			return err
		}
		// Signed out everywhere else, in case the old password got out.
		if err := a.Store.DeleteUserSessions(u.ID, p.TokenHash); err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]bool{"ok": true})
	})

	api("GET /users", func(w http.ResponseWriter, r *http.Request) error {
		users, err := a.Store.ListUsers()
		if err != nil {
			return err
		}
		off, err := a.Store.InactiveUsers()
		if err != nil {
			return err
		}
		out := make([]userView, len(users))
		for i, u := range users {
			out[i] = viewOf(u)
			out[i].Active = !off[u.ID]
		}
		return WriteJSON(w, 200, out)
	})

	api("POST /users", func(w http.ResponseWriter, r *http.Request) error {
		var body struct{ Email, Name, Role, Password string }
		if err := readBody(r, &body); err != nil {
			return err
		}
		email := strings.ToLower(strings.TrimSpace(body.Email))
		if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email {
			return &HTTPError{400, "That isn't an email address."}
		}
		role := body.Role
		first := a.Store.CountUsers() == 0
		if first || role == "" {
			// The first person runs this Dust; later ones start as editors unless told otherwise.
			role = map[bool]string{true: "admin", false: "editor"}[first]
		}
		if !roles[role] {
			return &HTTPError{400, "A role is admin, editor or viewer."}
		}
		if msg := passwordProblem(body.Password); msg != "" {
			return &HTTPError{400, msg}
		}
		h, err := hashPassword(body.Password)
		if err != nil {
			return err
		}
		name := strings.TrimSpace(body.Name)
		if name == "" {
			name, _, _ = strings.Cut(email, "@")
		}
		u, err := a.Store.CreateUser(email, name, role, h)
		if errors.Is(err, store.ErrEmailTaken) {
			return &HTTPError{400, email + " already has an account."}
		}
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, viewOf(u))
	})

	api("PATCH /users/{id}", func(w http.ResponseWriter, r *http.Request) error {
		u, err := a.Store.GetUser(r.PathValue("id"))
		if err != nil {
			return err
		}
		if u == nil {
			return &HTTPError{404, "No such user."}
		}
		var body struct {
			Name, Role, Password *string
		}
		if err := readBody(r, &body); err != nil {
			return err
		}
		if body.Role != nil && *body.Role != u.Role {
			if !roles[*body.Role] {
				return &HTTPError{400, "A role is admin, editor or viewer."}
			}
			if a.soleAdmin(u) {
				return errLastAdmin
			}
			u.Role = *body.Role
		}
		if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
			u.Name = strings.TrimSpace(*body.Name)
		}
		newPassword := body.Password != nil
		if newPassword {
			if msg := passwordProblem(*body.Password); msg != "" {
				return &HTTPError{400, msg}
			}
			if u.Password, err = hashPassword(*body.Password); err != nil {
				return err
			}
		}
		if err := a.Store.UpdateUser(*u); err != nil {
			return err
		}
		if newPassword {
			if err := a.Store.DeleteUserSessions(u.ID, ""); err != nil {
				return err
			}
		}
		return WriteJSON(w, 200, viewOf(*u))
	})

	api("DELETE /users/{id}", func(w http.ResponseWriter, r *http.Request) error {
		u, err := a.Store.GetUser(r.PathValue("id"))
		if err != nil {
			return err
		}
		if u == nil {
			return &HTTPError{404, "No such user."}
		}
		if a.soleAdmin(u) {
			return errLastAdmin
		}
		if err := a.Store.DeleteUser(u.ID); err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]bool{"deleted": true})
	})
}

// soleAdmin says whether u is the only admin who can sign in; an admin SCIM turned off doesn't count.
func (a *app) soleAdmin(u *store.User) bool {
	if u.Role != "admin" {
		return false
	}
	if sc, err := a.Store.UserSCIM(u.ID); err == nil && !sc.Active {
		return false
	}
	return a.Store.CountAdmins() <= 1
}

var errLastAdmin = &HTTPError{409, "Dust needs at least one admin: make someone else an admin first."}

const errNotHere = "With no sign-in, Dust only answers its own pages on this machine. Set up a user (or DUST_TOKEN) to reach it from elsewhere, or add the host name to DUST_ALLOWED_HOSTS."

// addressedHere is whether a request is addressed to this machine (or a DUST_ALLOWED_HOSTS name) and,
// if a browser sent it, from a page there. With no sign-in, anyone who reaches Dust is an admin:
// another site's page could POST to it (text/plain needs no preflight), or rebind its own name to
// 127.0.0.1 and read the answers.
func (a *app) addressedHere(r *http.Request) bool {
	ok := func(h string) bool {
		h = mcpHostname(h)
		if h == "" {
			return false
		}
		if slices.Contains(localHosts, h) {
			return true
		}
		for _, x := range a.AllowedHosts {
			if strings.EqualFold(strings.TrimSpace(x), h) {
				return true
			}
		}
		return false
	}
	origin := r.Header.Get("Origin")
	return ok(r.Host) && (origin == "" || ok(origin))
}
