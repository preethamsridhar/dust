package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// fakeSmartlead serves campaigns and lead uploads, and records what was uploaded.
type fakeSmartlead struct {
	mu      sync.Mutex
	uploads [][]map[string]any
	// hold, when set, keeps an upload waiting until it is closed.
	hold chan struct{}
}

func (f *fakeSmartlead) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("api_key") != "sl-key" {
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/api/v1/campaigns":
		fmt.Fprint(w, `[{"id":42,"name":"Q1 VPs","status":"ACTIVE"}]`)
	case "/api/v1/campaigns/42/leads":
		if f.hold != nil {
			select {
			case <-f.hold:
			case <-r.Context().Done():
				w.WriteHeader(503)
				return
			}
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Leads []map[string]any `json:"lead_list"`
		}
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.uploads = append(f.uploads, body.Leads)
		f.mu.Unlock()
		fmt.Fprintf(w, `{"ok":true,"upload_count":%d,"total_leads":%d,"already_added_to_campaign":0}`, len(body.Leads), len(body.Leads))
	default:
		w.WriteHeader(404)
	}
}

type sendEnv struct {
	caller
	sender *SendPusher
	table  string
	cols   map[string]string
}

func newSendEnv(t *testing.T, env map[string]string, smartlead http.Handler) sendEnv {
	t.Helper()
	return newSendEnvWith(t, env, map[string]http.Handler{"https://server.smartlead.ai/": smartlead})
}

// newSendEnvWith is newSendEnv with stand-ins for any tools, by URL prefix.
func newSendEnvWith(t *testing.T, env map[string]string, tools map[string]http.Handler) sendEnv {
	t.Helper()
	s := memStore(t)
	settings := NewSettings(s, env)
	bus := NewEventBus()
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fakeFetch(tools)})
	sender := &SendPusher{Store: s, Settings: settings, Bus: bus, Runner: runner}
	ops := &Ops{Store: s, Runner: runner, Bus: bus}
	table, err := ops.TableFromRows("Leads", []string{"Email", "First name", "Company", "Opener"}, [][]string{
		{"ada@acme.example", "Ada", "Acme", "Loved the launch"},
		{"grace@globex.example", "Grace", "Globex", ""},
		{"ADA@acme.example", "Ada", "Acme", ""},
		{"", "Nobody", "", ""},
		{"not an email", "Typo", "", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	columns, _ := s.ListColumns(table.ID)
	cols := map[string]string{}
	for _, c := range columns {
		cols[c.Name] = c.ID
	}
	return sendEnv{caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus, Sender: sender})}, sender, table.ID, cols}
}

func (e sendEnv) body(over map[string]any) map[string]any {
	b := map[string]any{"tool": "smartlead", "campaign": "42", "campaignName": "Q1 VPs",
		"fields": map[string]any{"email": e.cols["Email"], "firstName": e.cols["First name"], "company": e.cols["Company"]},
		"custom": map[string]any{"opener": e.cols["Opener"]}}
	for k, v := range over {
		b[k] = v
	}
	return b
}

func TestSendToSendingTools(t *testing.T) {
	key := map[string]string{"SMARTLEAD_API_KEY": "sl-key"}

	t.Run("lists the tools, which have a key, and a tool's campaigns", func(t *testing.T) {
		e := newSendEnv(t, key, &fakeSmartlead{})
		tools := e.call("GET", "/sending/tools", nil)
		expectMatch(t, "tools", tools.json, []any{
			map[string]any{"id": "smartlead", "name": "Smartlead", "configured": true},
			map[string]any{"id": "instantly", "name": "Instantly", "configured": false},
			map[string]any{"id": "lemlist", "name": "Lemlist", "configured": false},
			map[string]any{"id": "replyio", "name": "Reply.io", "configured": false},
			map[string]any{"id": "mailshake", "name": "Mailshake", "configured": false},
			map[string]any{"id": "heyreach", "name": "HeyReach", "configured": false},
			map[string]any{"id": "apollo", "name": "Apollo", "configured": false},
			map[string]any{"id": "outreach", "name": "Outreach", "configured": false, "oauth": true},
			map[string]any{"id": "salesloft", "name": "Salesloft", "configured": false},
			map[string]any{"id": "meta", "name": "Meta", "configured": false},
			map[string]any{"id": "linkedinads", "name": "LinkedIn Ads", "configured": false},
			map[string]any{"id": "googleads", "name": "Google Ads", "configured": false},
		})
		start := time.Now()
		cs := e.call("GET", "/sending/smartlead/campaigns", nil)
		testutil.Within(t, "listing campaigns", time.Since(start), testutil.ColdCall)
		expectMatch(t, "campaigns", cs.json, []any{map[string]any{"id": "42", "name": "Q1 VPs", "status": "active"}})
	})

	t.Run("adds each email once, in the background, and reports what happened", func(t *testing.T) {
		sl := &fakeSmartlead{}
		e := newSendEnv(t, key, sl)
		var events []Event
		var mu sync.Mutex
		stop := e.sender.Bus.Subscribe(e.table, func(ev Event) { mu.Lock(); events = append(events, ev); mu.Unlock() })
		defer stop()
		start := time.Now()
		res := e.call("POST", "/tables/"+e.table+"/send", e.body(nil))
		if res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		e.sender.Wait()
		testutil.Within(t, "sending 2 leads", time.Since(start), testutil.ColdCall)
		state := e.call("GET", "/tables/"+e.table+"/send", nil)
		// Two people: Ada's second row is the same email; two rows have no usable email.
		expectMatch(t, "state", state.obj(), map[string]any{"tool": "smartlead", "toolName": "Smartlead", "campaign": "42", "campaignName": "Q1 VPs",
			"status": "done", "rows": 5, "leads": 2, "noEmail": 2, "duplicates": 1, "sent": 2, "added": 2, "already": 0, "refused": 0})
		got, _ := json.Marshal(sl.uploads)
		want, _ := json.Marshal([][]map[string]any{{
			{"email": "ada@acme.example", "first_name": "Ada", "company_name": "Acme", "custom_fields": map[string]any{"opener": "Loved the launch"}},
			{"email": "grace@globex.example", "first_name": "Grace", "company_name": "Globex"},
		}})
		if string(got) != string(want) {
			t.Fatalf("uploaded %s, want %s", got, want)
		}
		mu.Lock()
		last := events[len(events)-1]
		mu.Unlock()
		if last.Type != "send" || last.Send == nil || last.Send.Status != "done" {
			t.Fatalf("%+v", last)
		}
	})

	t.Run("only the rows picked", func(t *testing.T) {
		sl := &fakeSmartlead{}
		e := newSendEnv(t, key, sl)
		rows := e.call("GET", "/tables/"+e.table, nil).obj()["rows"].([]any)
		second := path(rows[1], "id").(string)
		if res := e.call("POST", "/tables/"+e.table+"/send", e.body(map[string]any{"rowIds": []string{second}})); res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		e.sender.Wait()
		expectMatch(t, "uploaded", len(sl.uploads[0]), 1)
		expectMatch(t, "email", sl.uploads[0][0]["email"], "grace@globex.example")
	})

	t.Run("a tool's refusal ends the push as failed, saying why", func(t *testing.T) {
		e := newSendEnv(t, map[string]string{"SMARTLEAD_API_KEY": "wrong"}, &fakeSmartlead{})
		if res := e.call("POST", "/tables/"+e.table+"/send", e.body(nil)); res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		e.sender.Wait()
		expectMatch(t, "state", e.call("GET", "/tables/"+e.table+"/send", nil).obj(), map[string]any{"status": "failed", "error": "Smartlead: API key rejected", "added": 0})
	})

	t.Run("one push per table at a time", func(t *testing.T) {
		sl := &fakeSmartlead{hold: make(chan struct{})}
		e := newSendEnv(t, key, sl)
		if res := e.call("POST", "/tables/"+e.table+"/send", e.body(nil)); res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		again := e.call("POST", "/tables/"+e.table+"/send", e.body(nil))
		close(sl.hold)
		e.sender.Wait()
		if again.status != 409 {
			t.Fatal(again.status, again.text)
		}
	})

	t.Run("refuses a push it can't send, before calling the tool", func(t *testing.T) {
		sl := &fakeSmartlead{}
		e := newSendEnv(t, key, sl)
		for _, c := range []struct {
			over   map[string]any
			status int
			msg    string
		}{
			{map[string]any{"fields": map[string]any{"firstName": e.cols["First name"]}}, 400, "Map a column to Email: Smartlead matches leads by it."},
			{map[string]any{"fields": map[string]any{"email": "col_nope"}}, 400, "Unknown column: col_nope"},
			{map[string]any{"fields": map[string]any{"email": e.cols["Email"], "fax": e.cols["Company"]}}, 400, "Unknown lead field: fax"},
			{map[string]any{"custom": map[string]any{"bad name!": e.cols["Opener"]}}, 400, "Custom variable names are letters, digits and underscores: bad name!"},
			{map[string]any{"tool": "mailchimp"}, 400, "unknown sending tool mailchimp (smartlead, instantly, lemlist, replyio, mailshake, heyreach, apollo, outreach, salesloft, meta, linkedinads or googleads)"},
			{map[string]any{"tool": "outreach"}, 400, "Connect Outreach in Settings first."},
			{map[string]any{"campaign": ""}, 400, "pick a campaign"},
			{map[string]any{"tool": "lemlist", "campaign": "cam_1"}, 400, "Add a Lemlist API key in Settings first."},
			{map[string]any{"tool": "replyio", "campaign": "12345"}, 400, "Add a Reply.io API key in Settings first."},
		} {
			res := e.call("POST", "/tables/"+e.table+"/send", e.body(c.over))
			if res.status != c.status || path(res.json, "error") != c.msg {
				t.Fatalf("%v: %d %s", c.over, res.status, res.text)
			}
		}
		// Apollo sends from one of your mailboxes and fills no custom variables: refused before sending.
		ap := newSendEnv(t, map[string]string{"APOLLO_API_KEY": "ap-key"}, sl)
		for over, want := range map[string]map[string]any{
			"pick a mailbox to send from": {"tool": "apollo", "campaign": "seq_a1"},
			"Apollo sequences read Apollo's own contact fields, so Dust can't fill opener: remove the variable": {"tool": "apollo", "campaign": "seq_a1", "from": "ea_1"},
		} {
			res := ap.call("POST", "/tables/"+ap.table+"/send", ap.body(want))
			if res.status != 400 || path(res.json, "error") != over {
				t.Fatalf("%v: %d %s", want, res.status, res.text)
			}
		}
		// Reply.io makes no contact without a first name: say so before sending anything.
		rp := newSendEnv(t, map[string]string{"REPLYIO_API_KEY": "rp-key"}, sl)
		res := rp.call("POST", "/tables/"+rp.table+"/send", rp.body(map[string]any{"tool": "replyio", "campaign": "12345", "fields": map[string]any{"email": rp.cols["Email"]}}))
		if res.status != 400 || path(res.json, "error") != "Map a column to First name: Reply.io needs one for every lead." {
			t.Fatalf("%d %s", res.status, res.text)
		}
		if len(sl.uploads) != 0 {
			t.Fatal("called the tool")
		}
		if res := e.call("GET", "/tables/nope/send", nil); res.status != 404 {
			t.Fatal(res.status, res.text)
		}
	})
}

func TestSendSummary(t *testing.T) {
	base := SendState{ToolName: "Lemlist", Campaign: "cam_1", CampaignName: "Agencies"}
	for _, c := range []struct {
		change func(*SendState)
		want   string
	}{
		{func(s *SendState) { s.Status, s.Added = "done", 1 }, "Added 1 lead to Lemlist's Agencies campaign."},
		{func(s *SendState) { s.Status, s.Added, s.Already, s.Refused, s.Duplicates = "done", 5, 2, 1, 1 },
			"Added 5 leads to Lemlist's Agencies campaign. 2 were already in a campaign and left alone. 1 was refused (an invalid email, or on a block or unsubscribe list). 1 row repeated an email and was sent once."},
		{func(s *SendState) { s.Status, s.Added, s.Error = "failed", 3, "Lemlist: API key rejected" },
			"The push to Lemlist's Agencies campaign failed: Lemlist: API key rejected. 3 leads were added before it stopped."},
		{func(s *SendState) { s.Status, s.Sent, s.Leads, s.CampaignName = "running", 40, 100, "" },
			"Still adding leads to Lemlist's cam_1 campaign: 40 of 100 sent so far."},
		// HeyReach refuses LinkedIn profiles, not emails.
		{func(s *SendState) {
			s.Status, s.Tool, s.ToolName, s.Added, s.Refused = "done", "heyreach", "HeyReach", 2, 1
		},
			"Added 2 leads to HeyReach's Agencies campaign. 1 was refused by HeyReach."},
	} {
		s := base
		c.change(&s)
		got, took := testutil.Fastest(100, func() string { return SendSummary(s) })
		testutil.Within(t, "a push summary", took, time.Millisecond)
		if got != c.want {
			t.Fatalf("got  %q\nwant %q", got, c.want)
		}
	}
}

// fakeLemlist adds every lead.
type fakeLemlist struct{ calls atomic.Int32 }

func (f *fakeLemlist) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/campaigns/cam_1/leads/"):
		f.calls.Add(1)
		fmt.Fprint(w, `{"_id":"lea_1"}`)
	default:
		w.WriteHeader(404)
	}
}

func TestSendPusherReviewed(t *testing.T) {
	t.Run("a campaign id that can't be one is refused before the push starts", func(t *testing.T) {
		e := newSendEnv(t, map[string]string{"SMARTLEAD_API_KEY": "sl-key"}, &fakeSmartlead{})
		start := time.Now()
		res := e.call("POST", "/tables/"+e.table+"/send", map[string]any{"tool": "smartlead", "campaign": "Q1 VPs", "fields": map[string]any{"email": e.cols["Email"]}})
		testutil.Within(t, "refusing a campaign name", time.Since(start), testutil.ColdCall)
		if res.status != 400 || path(res.json, "error") != "pick a campaign" {
			t.Fatal(res.status, res.text)
		}
		if e.sender.Last(e.table) != nil {
			t.Fatal("a push was recorded")
		}
	})

	t.Run("shutting down stops a running push and says so", func(t *testing.T) {
		sl := &fakeSmartlead{hold: make(chan struct{})}
		e := newSendEnv(t, map[string]string{"SMARTLEAD_API_KEY": "sl-key"}, sl)
		if res := e.call("POST", "/tables/"+e.table+"/send", map[string]any{"tool": "smartlead", "campaign": "42", "fields": map[string]any{"email": e.cols["Email"]}}); res.status != 202 {
			t.Fatal(res.status, res.text)
		}
		start := time.Now()
		e.sender.Stop()
		testutil.Within(t, "stopping a running push", time.Since(start), testutil.ColdCall)
		last := e.sender.Last(e.table)
		if last == nil || last.Status != "failed" || last.Error != "Stopped: the server shut down part way through. Push again to add the rest; leads already added are skipped." {
			t.Fatalf("%+v", last)
		}
		// After a stop, new pushes are refused rather than left running.
		if res := e.call("POST", "/tables/"+e.table+"/send", map[string]any{"tool": "smartlead", "campaign": "42", "fields": map[string]any{"email": e.cols["Email"]}}); res.status != 503 {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("a long one-by-one push sends progress at most a few times a second", func(t *testing.T) {
		s := memStore(t)
		settings := NewSettings(s, map[string]string{"LEMLIST_API_KEY": "lm-key"})
		bus := NewEventBus()
		ll := &fakeLemlist{}
		runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fakeFetch(map[string]http.Handler{"https://api.lemlist.com/": ll})})
		sender := &SendPusher{Store: s, Settings: settings, Bus: bus, Runner: runner}
		ops := &Ops{Store: s, Runner: runner, Bus: bus}
		rows := make([][]string, 15)
		for i := range rows {
			rows[i] = []string{fmt.Sprintf("p%d@acme.example", i)}
		}
		table, err := ops.TableFromRows("Leads", []string{"Email"}, rows)
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		events := 0
		defer bus.Subscribe(table.ID, func(ev Event) {
			if ev.Type == "send" {
				mu.Lock()
				events++
				mu.Unlock()
			}
		})()
		cols, _ := s.ListColumns(table.ID)
		if _, err := sender.Start(table.ID, SendRequest{Tool: "lemlist", Campaign: "cam_1", Fields: map[string]string{"email": cols[0].ID}}); err != nil {
			t.Fatal(err)
		}
		sender.Wait()
		last := sender.Last(table.ID)
		if last.Status != "done" || last.Added != 15 || ll.calls.Load() != 15 {
			t.Fatalf("%+v", last)
		}
		mu.Lock()
		defer mu.Unlock()
		// 15 leads 110 ms apart take ~1.6 s: an event per 500 ms plus the start and the end, not one per lead.
		if events > 7 {
			t.Fatalf("%d progress events for 15 leads", events)
		}
	})
}
