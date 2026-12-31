package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// fakeOutreach is Outreach's token endpoint and the parts of its API a push uses.
type fakeOutreach struct {
	mu        sync.Mutex
	tokens    []url.Values // every token request's form
	access    string       // the access token the API accepts
	refreshOK string       // the refresh token the token endpoint accepts
	issued    int
	prospects map[string]int // email -> id
	states    []string       // "prospect:sequence:mailbox"
}

func newFakeOutreach() *fakeOutreach {
	return &fakeOutreach{prospects: map[string]int{}}
}

func (f *fakeOutreach) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/oauth/token" {
		// Like a real client, a cancelled request gets no answer, but Outreach may still have rotated the token.
		if r.Context().Err() != nil {
			f.refreshOK = "rotated-unseen"
			w.WriteHeader(599)
			return
		}
		_ = r.ParseForm()
		f.tokens = append(f.tokens, r.PostForm)
		ok := r.PostForm.Get("client_id") == "cid" && r.PostForm.Get("client_secret") == "csecret"
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			ok = ok && r.PostForm.Get("code") == "good-code"
		case "refresh_token":
			ok = ok && r.PostForm.Get("refresh_token") == f.refreshOK
		default:
			ok = false
		}
		if !ok {
			writeFake(w, 400, map[string]any{"error": "invalid_grant", "error_description": "The provided authorization grant is invalid"})
			return
		}
		f.issued++
		f.access = "access-" + string(rune('0'+f.issued))
		f.refreshOK = "refresh-" + string(rune('0'+f.issued))
		writeFake(w, 200, map[string]any{"access_token": f.access, "token_type": "bearer", "expires_in": 7200, "refresh_token": f.refreshOK, "scope": "prospects.all", "created_at": 0})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.access {
		writeFake(w, 401, map[string]any{"errors": []any{map[string]any{"id": "unauthorized", "title": "Unauthorized"}}})
		return
	}
	switch {
	case r.URL.Path == "/api/v2/sequences":
		writeFake(w, 200, map[string]any{"data": []any{map[string]any{"type": "sequence", "id": 5, "attributes": map[string]any{"name": "Q1 VPs", "enabled": true}}}, "links": map[string]any{}})
	case r.URL.Path == "/api/v2/mailboxes":
		writeFake(w, 200, map[string]any{"data": []any{map[string]any{"type": "mailbox", "id": 7, "attributes": map[string]any{"email": "ada@acme.example", "sendDisabled": false}}}, "links": map[string]any{}})
	case r.URL.Path == "/api/v2/prospects" && r.Method == "GET":
		if id, ok := f.prospects[r.URL.Query().Get("filter[emails]")]; ok {
			writeFake(w, 200, map[string]any{"data": []any{map[string]any{"type": "prospect", "id": id}}})
			return
		}
		writeFake(w, 200, map[string]any{"data": []any{}})
	case r.URL.Path == "/api/v2/prospects":
		var body struct {
			Data struct {
				Attributes struct {
					Emails []string `json:"emails"`
				} `json:"attributes"`
			} `json:"data"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		id := 100 + len(f.prospects)
		f.prospects[body.Data.Attributes.Emails[0]] = id
		writeFake(w, 201, map[string]any{"data": map[string]any{"type": "prospect", "id": id}})
	case r.URL.Path == "/api/v2/sequenceStates":
		var body struct {
			Data struct {
				Relationships map[string]struct {
					Data struct {
						ID int `json:"id"`
					} `json:"data"`
				} `json:"relationships"`
			} `json:"data"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		rel := body.Data.Relationships
		f.states = append(f.states, strings.Join([]string{strconv.Itoa(rel["prospect"].Data.ID), strconv.Itoa(rel["sequence"].Data.ID), strconv.Itoa(rel["mailbox"].Data.ID)}, ":"))
		writeFake(w, 201, map[string]any{"data": map[string]any{"type": "sequenceState", "id": len(f.states)}})
	default:
		writeFake(w, 404, map[string]any{"errors": []any{map[string]any{"title": "no route " + r.URL.Path}}})
	}
}

type outreachEnv struct {
	sendEnv
	fake  *fakeOutreach
	clock *time.Time
}

func newOutreachEnv(t *testing.T, appToken string) outreachEnv {
	t.Helper()
	fake := newFakeOutreach()
	e := newSendEnv(t, map[string]string{}, http.NotFoundHandler())
	e.sender.Runner.o.Fetch = fakeFetch(map[string]http.Handler{"https://api.outreach.io/": fake})
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	e.sender.Now = func() time.Time { return now }
	e.caller = caller{t, NewApp(AppDeps{Store: e.sender.Store, Settings: e.sender.Settings, Runner: e.sender.Runner, Bus: e.sender.Bus, Sender: e.sender, Token: appToken,
		// Reached at dust.example (its OAuth redirect address), which a Dust with no sign-in must allow.
		AllowedHosts: []string{"dust.example"}})}
	return outreachEnv{e, fake, &now}
}

func (e outreachEnv) auth() []string { return []string{"Authorization", "Bearer app-token"} }

// connect sets up the Outreach app and goes through the sign-in, as the browser would.
func (e outreachEnv) connect(t *testing.T) {
	t.Helper()
	if res := e.call("PUT", "/settings", map[string]any{"outreach": map[string]any{"clientId": "cid"}, "keys": map[string]any{"outreach": "csecret"}}, e.auth()...); res.status != 200 {
		t.Fatal(res.status, res.text)
	}
	start := e.call("POST", "/oauth/outreach/start", nil, append(e.auth(), "Host", "dust.example:8787")...)
	if start.status != 200 {
		t.Fatal(start.status, start.text)
	}
	u, _ := url.Parse(start.obj()["url"].(string))
	back := e.call("GET", "/oauth/outreach/callback?code=good-code&state="+url.QueryEscape(u.Query().Get("state")), nil, "Host", "dust.example:8787")
	if back.status != 303 || back.header.Get("Location") != "/#outreach=connected" {
		t.Fatal(back.status, back.header, back.text)
	}
}

func (e outreachEnv) outreachSetting() map[string]any {
	for _, s := range path(e.call("GET", "/settings", nil, e.auth()...).json, "sending").([]any) {
		if m := s.(map[string]any); m["id"] == "outreach" {
			return m
		}
	}
	return nil
}

func TestOutreachConnection(t *testing.T) {
	t.Run("connect: the sign-in link, the callback (no app token: the state proves it), and the tokens", func(t *testing.T) {
		e := newOutreachEnv(t, "app-token")
		// No app yet: says what to set up.
		if res := e.call("POST", "/oauth/outreach/start", nil, e.auth()...); res.status != 400 || !strings.Contains(res.text, "client ID and secret") {
			t.Fatal(res.status, res.text)
		}
		e.call("PUT", "/settings", map[string]any{"outreach": map[string]any{"clientId": "cid"}, "keys": map[string]any{"outreach": "csecret"}}, e.auth()...)
		expectMatch(t, "set up", e.outreachSetting(), map[string]any{"oauth": true, "clientId": "cid", "secretSource": "settings", "connected": false})

		started := time.Now()
		start := e.call("POST", "/oauth/outreach/start", nil, append(e.auth(), "Host", "dust.example:8787")...)
		testutil.Within(t, "the sign-in link", time.Since(started), testutil.ColdCall)
		u, _ := url.Parse(start.obj()["url"].(string))
		q := u.Query()
		if u.Host != "api.outreach.io" || u.Path != "/oauth/authorize" || q.Get("client_id") != "cid" || q.Get("response_type") != "code" ||
			q.Get("redirect_uri") != "http://dust.example:8787/api/oauth/outreach/callback" || q.Get("state") == "" ||
			q.Get("scope") != "prospects.all sequences.read sequenceStates.all mailboxes.read" {
			t.Fatal(u)
		}
		// A made-up state is refused, and nothing is asked of Outreach.
		bad := e.call("GET", "/oauth/outreach/callback?code=good-code&state=forged", nil)
		if bad.status != 303 || !strings.HasPrefix(bad.header.Get("Location"), "/#outreach=") || len(e.fake.tokens) != 0 {
			t.Fatal(bad.status, bad.header, e.fake.tokens)
		}
		started = time.Now()
		back := e.call("GET", "/oauth/outreach/callback?code=good-code&state="+url.QueryEscape(q.Get("state")), nil, "Host", "dust.example:8787")
		testutil.Within(t, "the callback (one token exchange)", time.Since(started), testutil.ColdCall)
		if back.status != 303 || back.header.Get("Location") != "/#outreach=connected" {
			t.Fatal(back.status, back.header, back.text)
		}
		form := e.fake.tokens[0]
		if form.Get("grant_type") != "authorization_code" || form.Get("redirect_uri") != "http://dust.example:8787/api/oauth/outreach/callback" {
			t.Fatal(form)
		}
		expectMatch(t, "connected", e.outreachSetting(), map[string]any{"connected": true, "connectedAt": "2026-12-30T09:00:00Z"})
		// The state works once.
		again := e.call("GET", "/oauth/outreach/callback?code=good-code&state="+url.QueryEscape(q.Get("state")), nil)
		if !strings.Contains(again.header.Get("Location"), "expired") || len(e.fake.tokens) != 1 {
			t.Fatal(again.header, e.fake.tokens)
		}
		// The settings never show a token.
		if s := e.call("GET", "/settings", nil, e.auth()...).text; strings.Contains(s, "access-1") || strings.Contains(s, "refresh-1") || strings.Contains(s, "csecret") {
			t.Fatal(s)
		}
	})

	t.Run("an expired access token is refreshed once, and the new refresh token kept", func(t *testing.T) {
		e := newOutreachEnv(t, "app-token")
		e.connect(t)
		*e.clock = e.clock.Add(2 * time.Hour)
		var wg sync.WaitGroup
		var ok atomic.Int32
		started := time.Now()
		for range 5 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if res := e.call("GET", "/sending/outreach/campaigns", nil, e.auth()...); res.status == 200 {
					ok.Add(1)
				}
			}()
		}
		wg.Wait()
		testutil.Within(t, "5 campaign lists needing a refresh", time.Since(started), 2*testutil.ColdCall)
		if ok.Load() != 5 || len(e.fake.tokens) != 2 || e.fake.tokens[1].Get("refresh_token") != "refresh-1" {
			t.Fatal(ok.Load(), e.fake.tokens)
		}
		*e.clock = e.clock.Add(2 * time.Hour)
		e.call("GET", "/sending/outreach/campaigns", nil, e.auth()...)
		if len(e.fake.tokens) != 3 || e.fake.tokens[2].Get("refresh_token") != "refresh-2" {
			t.Fatal(e.fake.tokens)
		}
	})

	t.Run("a refresh finishes even when the request that needed it is cancelled (the old refresh token is spent)", func(t *testing.T) {
		e := newOutreachEnv(t, "")
		e.connect(t)
		*e.clock = e.clock.Add(3 * time.Hour)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		started := time.Now()
		_, err := e.sender.Outreach().Token(ctx)
		testutil.Within(t, "a refresh", time.Since(started), testutil.ColdCall)
		if err != nil || len(e.fake.tokens) != 2 {
			t.Fatal(err, e.fake.tokens)
		}
		// The rotated refresh token was kept: the next refresh uses it.
		*e.clock = e.clock.Add(3 * time.Hour)
		if _, err := e.sender.Outreach().Token(context.Background()); err != nil || e.fake.tokens[2].Get("refresh_token") != "refresh-2" {
			t.Fatal(err, e.fake.tokens)
		}
	})

	t.Run("a refresh Outreach refuses disconnects, and says to connect again", func(t *testing.T) {
		e := newOutreachEnv(t, "")
		e.connect(t)
		e.fake.mu.Lock()
		e.fake.refreshOK = "revoked"
		e.fake.mu.Unlock()
		*e.clock = e.clock.Add(3 * time.Hour)
		res := e.call("GET", "/sending/outreach/campaigns", nil)
		if res.status != 502 || !strings.Contains(res.text, "Connect Outreach again in Settings") {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "disconnected", e.outreachSetting(), map[string]any{"connected": false})
	})

	t.Run("disconnect", func(t *testing.T) {
		e := newOutreachEnv(t, "")
		e.connect(t)
		if res := e.call("DELETE", "/oauth/outreach", nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "disconnected", e.outreachSetting(), map[string]any{"connected": false})
		if res := e.call("GET", "/sending/outreach/campaigns", nil); res.status != 400 || !strings.Contains(res.text, "Connect Outreach in Settings first.") {
			t.Fatal(res.status, res.text)
		}
	})
}

func TestSendToOutreach(t *testing.T) {
	e := newOutreachEnv(t, "")
	e.connect(t)
	var outreach any
	for _, tool := range e.call("GET", "/sending/tools", nil).json.([]any) {
		if tool.(map[string]any)["id"] == "outreach" {
			outreach = tool
		}
	}
	expectMatch(t, "tools", outreach, map[string]any{"id": "outreach", "name": "Outreach", "configured": true, "oauth": true})
	expectMatch(t, "mailboxes", e.call("GET", "/sending/outreach/mailboxes", nil).json, []any{map[string]any{"id": "7", "email": "ada@acme.example"}})

	if res := e.call("POST", "/tables/"+e.table+"/send", e.body(map[string]any{"tool": "outreach", "campaign": "5", "custom": map[string]any{}})); res.status != 400 || !strings.Contains(res.text, "pick a mailbox to send from") {
		t.Fatal(res.status, res.text)
	}
	// Outreach templates read only its own custom fields.
	if res := e.call("POST", "/tables/"+e.table+"/send", e.body(map[string]any{"tool": "outreach", "campaign": "5", "from": "7"})); res.status != 400 ||
		!strings.Contains(res.text, "Outreach fills its own custom fields: name the variable custom1 to custom150, not opener") {
		t.Fatal(res.status, res.text)
	}
	started := time.Now()
	res := e.call("POST", "/tables/"+e.table+"/send", e.body(map[string]any{"tool": "outreach", "campaign": "5", "from": "7", "custom": map[string]any{"custom3": e.cols["Opener"]}}))
	if res.status != 202 {
		t.Fatal(res.status, res.text)
	}
	e.sender.WaitTable(t.Context(), e.table)
	testutil.Within(t, "pushing 2 leads to Outreach", time.Since(started), 2*time.Second)
	expectMatch(t, "done", e.call("GET", "/tables/"+e.table+"/send", nil).obj(), map[string]any{"status": "done", "tool": "outreach", "from": "7", "added": 2})
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	sameJSON(t, "states", e.fake.states, []string{"100:5:7", "101:5:7"})
}
