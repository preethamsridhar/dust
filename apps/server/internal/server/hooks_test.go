package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// request sends a request to any path (not only /api) with a raw body.
func (c caller) request(method, p string, body io.Reader, headers ...string) response {
	c.t.Helper()
	req := httptest.NewRequest(method, p, body)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := response{status: rec.Code, text: rec.Body.String(), header: rec.Header()}
	if res.text != "" {
		_ = json.Unmarshal([]byte(res.text), &res.json)
	}
	return res
}

type hookEnv struct {
	caller
	t     *testing.T
	store *store.Store
	token string
	mu    sync.Mutex
	clock time.Time
	// tableID is the Inbound table, made on first use.
	tableID string
}

func newHookEnv(t *testing.T, token string) *hookEnv {
	s := memStore(t)
	settings := NewSettings(s, map[string]string{})
	bus := NewEventBus()
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus})
	e := &hookEnv{t: t, store: s, token: token, clock: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)}
	hooks := &InboundHooks{Ops: &Ops{Store: s, Runner: runner, Bus: bus}, Now: e.now}
	e.caller = caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus, Hooks: hooks, Token: token})}
	return e
}

func (e *hookEnv) now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.clock
}

func (e *hookEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.clock = e.clock.Add(d)
	e.mu.Unlock()
}

// api calls /api with the Dust token, when there is one.
func (e *hookEnv) api(method, p string, body any) response {
	e.t.Helper()
	if e.token != "" {
		return e.call(method, p, body, "Authorization", "Bearer "+e.token)
	}
	return e.call(method, p, body)
}

// sign signs like a sender would: HMAC-SHA256 of "<unix seconds>.<raw body>".
func sign(secret, raw string, at time.Time) string {
	t := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "." + raw))
	return "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

type hookInfo struct {
	path, secret string
	json         map[string]any
}

func (e *hookEnv) enable() hookInfo {
	on := e.api("POST", "/tables/"+e.table()+"/hook", map[string]any{})
	return hookInfo{path(on.json, "path").(string), path(on.json, "secret").(string), on.obj()}
}

// deliver POSTs to the hook with no Dust token at all, the way an outside tool would.
func (e *hookEnv) deliver(h hookInfo, payload any, secret string, at time.Time, headers ...string) response {
	raw, ok := payload.(string)
	if !ok {
		b, _ := json.Marshal(payload)
		raw = string(b)
	}
	if secret == "" {
		secret = h.secret
	}
	if at.IsZero() {
		at = e.now()
	}
	hs := append([]string{"Content-Type", "application/json", "X-Dust-Signature", sign(secret, raw, at)}, headers...)
	return e.request("POST", h.path, strings.NewReader(raw), hs...)
}

// table imports the Inbound table once per env and returns its id.
func (e *hookEnv) table() string {
	if e.tableID != "" {
		return e.tableID
	}
	created := e.api("POST", "/tables/import?name=Inbound", "Email,First name\nada@acme.example,Ada\n")
	id := created.obj()["id"].(string)
	e.tableID = id
	return id
}

func (e *hookEnv) values(name string) []any {
	snap := e.api("GET", "/tables/"+e.table(), nil).obj()
	colID := ""
	for _, c := range snap["columns"].([]any) {
		if path(c, "name") == name {
			colID = path(c, "id").(string)
		}
	}
	var out []any
	for _, r := range snap["rows"].([]any) {
		out = append(out, path(r, "cells", colID, "value"))
	}
	return out
}

func (e *hookEnv) rowCount() int {
	return len(path(e.api("GET", "/tables/"+e.table(), nil).json, "rows").([]any))
}

func TestHooks(t *testing.T) {
	t.Run("inbound webhook setup > is off until turned on, then shows the secret once", func(t *testing.T) {
		e := newHookEnv(t, "")
		id := e.table()
		expectMatch(t, "off", e.api("GET", "/tables/"+id+"/hook", nil).json, map[string]any{"enabled": false})
		start := time.Now()
		on := e.api("POST", "/tables/"+id+"/hook", map[string]any{})
		testutil.Within(t, "turn on", time.Since(start), testutil.ColdCall)
		if on.status != 201 {
			t.Fatal(on.status, on.text)
		}
		p, secret := on.obj()["path"].(string), on.obj()["secret"].(string)
		if !regexp.MustCompile(`^/hooks/hk_[A-Za-z0-9]{24,}$`).MatchString(p) || !regexp.MustCompile(`^whsec_[A-Za-z0-9_-]{40,}$`).MatchString(secret) {
			t.Fatal(on.text)
		}
		if on.obj()["secretHint"] != "whsec_…"+secret[len(secret)-4:] {
			t.Fatal(on.obj()["secretHint"])
		}
		later := e.api("GET", "/tables/"+id+"/hook", nil)
		expectMatch(t, "later", later.json, map[string]any{"enabled": true, "path": p, "addColumns": true, "matchColumnId": nil})
		if strings.Contains(later.text, secret) {
			t.Fatal("secret shown again")
		}
		// Turning it on again keeps the same URL and secret.
		if again := e.api("POST", "/tables/"+id+"/hook", map[string]any{}); again.obj()["path"] != p {
			t.Fatal(again.text)
		}
	})

	t.Run("inbound webhook setup > rejects a match column from another table", func(t *testing.T) {
		e := newHookEnv(t, "")
		if s := e.api("POST", "/tables/"+e.table()+"/hook", map[string]any{"matchColumnId": "col_nope"}).status; s != 400 {
			t.Fatal(s)
		}
	})

	t.Run("inbound webhook setup > rejects matching on a formula column, whose values can't be written", func(t *testing.T) {
		e := newHookEnv(t, "")
		id := e.table()
		cols := path(e.api("GET", "/tables/"+id, nil).json, "columns").([]any)
		f := e.api("POST", "/tables/"+id+"/columns", map[string]any{"name": "Lower", "config": map[string]any{"type": "formula", "op": "lower", "source": path(cols, 0, "id")}})
		start := time.Now()
		res := e.api("POST", "/tables/"+id+"/hook", map[string]any{"matchColumnId": f.obj()["id"]})
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if res.status != 400 || !strings.Contains(res.obj()["error"].(string), "formula") {
			t.Fatal(res.status, res.text)
		}
		e.api("POST", "/tables/"+id+"/hook", map[string]any{})
		if s := e.api("PATCH", "/tables/"+id+"/hook", map[string]any{"matchColumnId": f.obj()["id"]}).status; s != 400 {
			t.Fatal(s)
		}
	})

	deliveries := func(t *testing.T) (*hookEnv, hookInfo) {
		e := newHookEnv(t, "dust-token")
		return e, e.enable()
	}
	never := time.Time{}

	t.Run("inbound webhook deliveries > adds signed rows without the Dust token, and makes columns for new fields", func(t *testing.T) {
		e, hook := deliveries(t)
		start := time.Now()
		// Literal JSON: field order matters (it is the order new columns are made in), and Go maps have none.
		res := e.deliver(hook, `[{"email":"grace@navy.example","First name":"Grace","company":{"name":"Navy","domain":"navy.example"}},`+
			`{"email":"alan@bletchley.example","First name":"Alan","score":91}]`, "", never)
		testutil.Within(t, "delivery -> rows stored", time.Since(start), 100*time.Millisecond)
		if res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "result", res.json, map[string]any{"added": 2, "updated": 0, "columnsAdded": []string{"company.name", "company.domain", "score"}, "ignored": []string{}})
		if n := e.rowCount(); n != 3 {
			t.Fatal(n)
		}
		expectMatch(t, "emails", e.values("Email"), []any{"ada@acme.example", "grace@navy.example", "alan@bletchley.example"})
		expectMatch(t, "domains", e.values("company.domain"), []any{nil, "navy.example", nil})
		expectMatch(t, "scores", e.values("score"), []any{nil, nil, "91"})
		// The rest of the API still needs the token.
		if s := e.request("GET", "/api/tables/"+e.table(), nil).status; s != 401 {
			t.Fatal(s)
		}
	})

	t.Run("inbound webhook deliveries > refuses unsigned, wrongly signed and stale requests, and logs why", func(t *testing.T) {
		e, hook := deliveries(t)
		raw := `{"email":"eve@evil.example"}`
		post := func(headers ...string) response {
			return e.request("POST", hook.path, strings.NewReader(raw), append([]string{"Content-Type", "application/json"}, headers...)...)
		}
		start := time.Now()
		if s := post().status; s != 401 {
			t.Fatal(s)
		}
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if s := post("X-Dust-Signature", sign("whsec_wrong", raw, e.now())).status; s != 401 {
			t.Fatal(s)
		}
		// Signed for a different body.
		if s := post("X-Dust-Signature", sign(hook.secret, raw+" ", e.now())).status; s != 401 {
			t.Fatal(s)
		}
		// Six minutes old: a replay.
		stale := post("X-Dust-Signature", sign(hook.secret, raw, e.now().Add(-6*time.Minute)))
		if stale.status != 401 || !strings.Contains(stale.obj()["error"].(string), "too old") {
			t.Fatal(stale.status, stale.text)
		}
		if n := e.rowCount(); n != 1 {
			t.Fatal(n)
		}
		log := path(e.api("GET", "/tables/"+e.table()+"/hook", nil).json, "deliveries")
		expectMatch(t, "log", log, []any{
			map[string]any{"status": 401, "error": re("too old")},
			map[string]any{"status": 401, "error": re("doesn't match")},
			map[string]any{"status": 401, "error": re("doesn't match")},
			map[string]any{"status": 401, "error": re("(?i)no signature")},
		})
	})

	t.Run("inbound webhook deliveries > accepts the secret itself in X-Dust-Secret, for tools that can't sign", func(t *testing.T) {
		e, hook := deliveries(t)
		res := e.request("POST", hook.path, strings.NewReader(`{"email":"lin@acme.example"}`), "Content-Type", "application/json", "X-Dust-Secret", hook.secret)
		if res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		if s := e.request("POST", hook.path, strings.NewReader("{}"), "X-Dust-Secret", "whsec_nope").status; s != 401 {
			t.Fatal(s)
		}
	})

	t.Run("inbound webhook deliveries > updates the matching row instead of adding a duplicate, and never clears with blanks", func(t *testing.T) {
		e, hook := deliveries(t)
		cols := path(e.api("GET", "/tables/"+e.table(), nil).json, "columns").([]any)
		email := ""
		for _, c := range cols {
			if path(c, "name") == "Email" {
				email = path(c, "id").(string)
			}
		}
		e.api("PATCH", "/tables/"+e.table()+"/hook", map[string]any{"matchColumnId": email})
		res := e.deliver(hook, []any{
			map[string]any{"Email": " ADA@acme.example ", "First name": "Augusta", "title": "Countess"},
			map[string]any{"Email": "new@acme.example", "First name": ""},
			map[string]any{"Email": "new@acme.example", "First name": "Newt"},
		}, "", never)
		expectMatch(t, "result", res.json, map[string]any{"added": 1, "updated": 2})
		expectMatch(t, "emails", e.values("Email"), []any{"ada@acme.example", "new@acme.example"})
		expectMatch(t, "names", e.values("First name"), []any{"Augusta", "Newt"})
		expectMatch(t, "titles", e.values("title"), []any{"Countess", nil})
	})

	t.Run("inbound webhook deliveries > with new columns off, unknown fields are ignored and reported", func(t *testing.T) {
		e, hook := deliveries(t)
		e.api("PATCH", "/tables/"+e.table()+"/hook", map[string]any{"addColumns": false})
		res := e.deliver(hook, map[string]any{"email": "x@acme.example", "utm_source": "ads"}, "", never)
		expectMatch(t, "result", res.json, map[string]any{"added": 1, "updated": 0, "columnsAdded": []string{}, "ignored": []string{"utm_source"}})
	})

	t.Run("inbound webhook deliveries > drops a repeated delivery with the same X-Dust-Delivery id", func(t *testing.T) {
		e, hook := deliveries(t)
		send := func() response {
			return e.deliver(hook, map[string]any{"email": "once@acme.example"}, "", never, "X-Dust-Delivery", "evt_123")
		}
		if s := send().status; s != 202 {
			t.Fatal(s)
		}
		again := send()
		if again.status != 200 || again.text != `{"duplicate":true}` {
			t.Fatal(again.status, again.text)
		}
		if n := e.rowCount(); n != 2 {
			t.Fatal(n)
		}
	})

	t.Run("inbound webhook deliveries > a rotated secret works at once; the old one keeps working for 24 hours", func(t *testing.T) {
		e, hook := deliveries(t)
		rotated := e.api("POST", "/tables/"+e.table()+"/hook/rotate", nil).obj()["secret"].(string)
		if rotated == hook.secret {
			t.Fatal("same secret")
		}
		if s := e.deliver(hook, map[string]any{"email": "a@acme.example"}, rotated, never).status; s != 202 {
			t.Fatal(s)
		}
		if s := e.deliver(hook, map[string]any{"email": "b@acme.example"}, "", never).status; s != 202 {
			t.Fatal(s)
		}
		e.advance(25 * time.Hour)
		if s := e.deliver(hook, map[string]any{"email": "c@acme.example"}, "", never).status; s != 401 {
			t.Fatal(s)
		}
		if s := e.deliver(hook, map[string]any{"email": "d@acme.example"}, rotated, never).status; s != 202 {
			t.Fatal(s)
		}
	})

	t.Run("inbound webhook deliveries > turning it off kills the URL; bad payloads get clear errors", func(t *testing.T) {
		e, hook := deliveries(t)
		if s := e.deliver(hook, "not json", "", never).status; s != 400 {
			t.Fatal(s)
		}
		if s := e.deliver(hook, []any{1}, "", never).status; s != 400 {
			t.Fatal(s)
		}
		if s := e.deliver(hook, map[string]any{"blob": strings.Repeat("x", 1_100_000)}, "", never).status; s != 413 {
			t.Fatal(s)
		}
		if s := e.request("POST", "/hooks/hk_doesnotexist000000000000", strings.NewReader("{}")).status; s != 404 {
			t.Fatal(s)
		}
		if s := e.api("DELETE", "/tables/"+e.table()+"/hook", nil).status; s != 204 {
			t.Fatal(s)
		}
		if s := e.deliver(hook, map[string]any{"email": "z@acme.example"}, "", never).status; s != 404 {
			t.Fatal(s)
		}
	})

	t.Run("inbound webhook deliveries > deleting the table removes its hook and log", func(t *testing.T) {
		e, hook := deliveries(t)
		e.deliver(hook, map[string]any{"email": "q@acme.example"}, "", never)
		e.api("DELETE", "/tables/"+e.table(), nil)
		if e.store.Count("SELECT COUNT(*) FROM table_hooks") != 0 || e.store.Count("SELECT COUNT(*) FROM hook_deliveries") != 0 {
			t.Fatal("left behind")
		}
	})

	t.Run("inbound webhook deliveries > takes 1,000 rows in one delivery in under half a second", func(t *testing.T) {
		e, hook := deliveries(t)
		rows := make([]any, 1000)
		for i := range rows {
			plan := "free"
			if i%2 == 1 {
				plan = "pro"
			}
			rows[i] = map[string]any{"email": fmt.Sprintf("p%d@acme.example", i), "First name": fmt.Sprintf("P%d", i), "plan": plan}
		}
		start := time.Now()
		res := e.deliver(hook, map[string]any{"rows": rows}, "", never)
		testutil.Within(t, "1,000-row delivery", time.Since(start), 500*time.Millisecond)
		expectMatch(t, "result", res.json, map[string]any{"added": 1000})
	})

	t.Run("inbound webhook body limit > stops a chunked body with no Content-Length at 1 MB", func(t *testing.T) {
		e := newHookEnv(t, "")
		hook := e.enable()
		body := &chunks{chunk: strings.Repeat("x", 64*1024), left: 40}
		start := time.Now()
		res := e.request("POST", hook.path, body, "X-Dust-Secret", hook.secret)
		testutil.Within(t, "refusing a 2.5 MB stream", time.Since(start), 200*time.Millisecond)
		if res.status != 413 {
			t.Fatal(res.status, res.text)
		}
		if body.sent >= 40 {
			t.Fatal("read the whole body")
		}
		expectMatch(t, "log", path(e.api("GET", "/tables/"+e.table()+"/hook", nil).json, "deliveries", 0), map[string]any{"status": 413})
	})
}

// chunks is a streamed body of unknown length, counting how much was read.
type chunks struct {
	chunk      string
	left, sent int
	rest       string
}

func (c *chunks) Read(p []byte) (int, error) {
	if c.rest == "" {
		if c.left == 0 {
			return 0, io.EOF
		}
		c.left--
		c.sent++
		c.rest = c.chunk
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}
