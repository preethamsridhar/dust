package server

// Automations: when a row comes to match a condition, the table acts on it once: adds it to a
// campaign, pushes it to a CRM, or posts it to a webhook.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// hookRecorder keeps what a webhook was sent.
type hookRecorder struct {
	mu     sync.Mutex
	bodies []map[string]any
	status int
}

func (h *hookRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var b map[string]any
	_ = json.Unmarshal(raw, &b)
	h.mu.Lock()
	h.bodies = append(h.bodies, b)
	status := h.status
	h.mu.Unlock()
	if status == 0 {
		status = 200
	}
	w.WriteHeader(status)
}

func (h *hookRecorder) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.bodies)
}

type autoEnv struct {
	caller
	t         *testing.T
	smartlead *fakeSmartlead
	hubspot   *fakeHubspot
	hook      *hookRecorder
	auto      *Automations
	table     string
	cols      map[string]string
	rows      []string
}

func newAutoEnv(t *testing.T) *autoEnv {
	t.Helper()
	s := memStore(t)
	settings := NewSettings(s, map[string]string{"SMARTLEAD_API_KEY": "sl-key", "HUBSPOT_ACCESS_TOKEN": hubspotToken})
	bus := NewEventBus()
	e := &autoEnv{t: t, smartlead: &fakeSmartlead{}, hubspot: newFakeHubspot(hubspotToken), hook: &hookRecorder{}}
	fetch := fakeFetch(map[string]http.Handler{"https://server.smartlead.ai/": e.smartlead, "https://api.hubapi.com/": e.hubspot, "https://hooks.example/": e.hook})
	resolve := func(context.Context, string) ([]string, error) { return []string{"203.0.113.10"}, nil }
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fetch, ResolveHost: resolve})
	sender := &SendPusher{Store: s, Settings: settings, Bus: bus, Runner: runner}
	crmp := &CrmPusher{Store: s, Settings: settings, Bus: bus, Fetch: fetch, Sleep: func(context.Context, time.Duration) error { return nil }}
	e.auto = &Automations{Store: s, Bus: bus, Sender: sender, CRM: crmp, Fetch: fetch, ResolveHost: resolve, Debounce: 20 * time.Millisecond}
	t.Cleanup(func() { e.auto.Stop(); sender.Wait(); crmp.Wait() })
	e.caller = caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus, Sender: sender, CRM: crmp, Automations: e.auto})}
	ops := &Ops{Store: s, Runner: runner, Bus: bus}
	table, err := ops.TableFromRows("Leads", []string{"Email", "First name", "Last name", "Score"}, [][]string{
		{"ada@acme.example", "Ada", "Lovelace", "90"},
		{"grace@globex.example", "Grace", "Hopper", "40"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.table = table.ID
	e.cols = map[string]string{}
	columns, _ := s.ListColumns(table.ID)
	for _, c := range columns {
		e.cols[c.Name] = c.ID
	}
	rows, _ := s.ListRows(table.ID)
	for _, r := range rows {
		e.rows = append(e.rows, r.ID)
	}
	e.auto.Start()
	return e
}

func (e *autoEnv) hot() map[string]any {
	return map[string]any{"match": "all", "rules": []any{map[string]any{"columnId": e.cols["Score"], "op": "greater_than", "value": "70"}}}
}

func (e *autoEnv) smartleadAction() map[string]any {
	return map[string]any{"kind": "send", "send": map[string]any{"tool": "smartlead", "campaign": "42", "campaignName": "Q1 VPs",
		"fields": map[string]any{"email": e.cols["Email"], "firstName": e.cols["First name"]}}}
}

// uploaded are the emails Smartlead received, in order.
func (e *autoEnv) uploaded() []string {
	e.smartlead.mu.Lock()
	defer e.smartlead.mu.Unlock()
	var out []string
	for _, u := range e.smartlead.uploads {
		for _, l := range u {
			out = append(out, l["email"].(string))
		}
	}
	return out
}

func TestAutomations(t *testing.T) {
	t.Run("a row that comes to match is added to the campaign once; rows that matched before are left alone", func(t *testing.T) {
		e := newAutoEnv(t)
		start := time.Now()
		res := e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Hot leads to Smartlead", "when": e.hot(), "action": e.smartleadAction()})
		testutil.Within(t, "creating an automation", time.Since(start), 50*time.Millisecond)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		id := res.obj()["id"].(string)
		expectMatch(t, "made", res.obj(), map[string]any{"name": "Hot leads to Smartlead", "enabled": true, "fired": 0.0})

		// Grace's score rises past 70: she goes to Smartlead, Ada (already hot) doesn't.
		e.call("PATCH", "/tables/"+e.table+"/rows/"+e.rows[1], map[string]any{"columnId": e.cols["Score"], "value": "80"})
		took := eventually(t, "Grace added", time.Second, func() bool { return len(e.uploaded()) == 1 })
		testutil.Within(t, "a matching edit -> the lead sent", took, 500*time.Millisecond)
		if got := e.uploaded(); !slices.Equal(got, []string{"grace@globex.example"}) {
			t.Fatal(got)
		}

		// A new hot row goes too; Grace changing again doesn't send her twice.
		e.call("POST", "/tables/"+e.table+"/rows", map[string]any{"values": map[string]any{"Email": "alan@bletchley.example", "First name": "Alan", "Score": "75"}})
		eventually(t, "Alan added", time.Second, func() bool { return len(e.uploaded()) == 2 })
		e.call("PATCH", "/tables/"+e.table+"/rows/"+e.rows[1], map[string]any{"columnId": e.cols["Score"], "value": "95"})
		time.Sleep(100 * time.Millisecond)
		e.auto.Wait()
		if got := e.uploaded(); !slices.Equal(got, []string{"grace@globex.example", "alan@bletchley.example"}) {
			t.Fatal(got)
		}

		list := e.call("GET", "/tables/"+e.table+"/automations", nil)
		expectMatch(t, "list", list.json, []any{map[string]any{"id": id, "fired": 2.0}})
		log := e.call("GET", "/tables/"+e.table+"/automations/"+id+"/log", nil)
		expectMatch(t, "log", log.json, []any{
			map[string]any{"rows": 1.0, "status": "started", "detail": "Adding 1 lead to Smartlead's Q1 VPs campaign."},
			map[string]any{"rows": 1.0, "status": "started", "detail": "Adding 1 lead to Smartlead's Q1 VPs campaign."},
		})

		// Off: nothing fires.
		e.call("PATCH", "/tables/"+e.table+"/automations/"+id, map[string]any{"enabled": false})
		e.call("POST", "/tables/"+e.table+"/rows", map[string]any{"values": map[string]any{"Email": "kat@umbrella.example", "Score": "99"}})
		time.Sleep(100 * time.Millisecond)
		e.auto.Wait()
		if len(e.uploaded()) != 2 {
			t.Fatal(e.uploaded())
		}
	})

	t.Run("with existing rows included, the rows that match now fire straight away", func(t *testing.T) {
		e := newAutoEnv(t)
		e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Hot", "when": e.hot(), "action": e.smartleadAction(), "existing": true})
		eventually(t, "Ada added", time.Second, func() bool { return len(e.uploaded()) == 1 })
	})

	t.Run("a webhook gets the rows as JSON, with a line Slack can show", func(t *testing.T) {
		e := newAutoEnv(t)
		res := e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Tell the team", "when": e.hot(),
			"action": map[string]any{"kind": "webhook", "url": "https://hooks.example/dust"}, "existing": true})
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		eventually(t, "webhook", time.Second, func() bool { return e.hook.count() == 1 })
		e.hook.mu.Lock()
		got := e.hook.bodies[0]
		e.hook.mu.Unlock()
		expectMatch(t, "payload", got, map[string]any{
			"text":       "Tell the team: 1 row of Leads (ada@acme.example Ada)",
			"automation": map[string]any{"name": "Tell the team"},
			"table":      map[string]any{"id": e.table, "name": "Leads"},
			"rows":       []any{map[string]any{"id": e.rows[0], "label": "ada@acme.example Ada", "values": map[string]any{"Email": "ada@acme.example", "Score": "90"}}},
		})
	})

	t.Run("a webhook that fails is tried again; one that refuses is logged", func(t *testing.T) {
		e := newAutoEnv(t)
		e.hook.status = 503
		e.auto.RetryAfter = 30 * time.Millisecond
		res := e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Hook", "when": e.hot(),
			"action": map[string]any{"kind": "webhook", "url": "https://hooks.example/dust"}, "existing": true})
		id := res.obj()["id"].(string)
		eventually(t, "first try", time.Second, func() bool { return e.hook.count() >= 1 })
		e.hook.mu.Lock()
		e.hook.status = 200
		e.hook.mu.Unlock()
		eventually(t, "retried", time.Second, func() bool { return e.hook.count() >= 2 })
		e.auto.Wait()
		log := e.call("GET", "/tables/"+e.table+"/automations/"+id+"/log", nil).json.([]any)
		if path(log[0], "status") != "done" || path(log[len(log)-1], "status") != "failed" {
			t.Fatal(log)
		}
	})

	t.Run("a webhook that stays down turns the automation off; stopping doesn't wait for retries", func(t *testing.T) {
		e := newAutoEnv(t)
		e.hook.status = 503
		e.auto.RetryAfter = 2 * time.Millisecond
		res := e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Hook", "when": e.hot(),
			"action": map[string]any{"kind": "webhook", "url": "https://hooks.example/dust"}, "existing": true})
		id := res.obj()["id"].(string)
		eventually(t, "turned off", 2*time.Second, func() bool {
			au, _ := e.auto.Store.GetAutomation(id)
			return !au.Enabled
		})
		if n := e.hook.count(); n != maxWebhookTries {
			t.Fatal(n)
		}
		log := e.call("GET", "/tables/"+e.table+"/automations/"+id+"/log", nil).json.([]any)
		if !strings.Contains(path(log[0], "detail").(string), "The automation is off until you turn it back on") {
			t.Fatal(log[0])
		}

		// A retry an hour away doesn't hold up shutdown.
		e.auto.RetryAfter = time.Hour
		e.call("PATCH", "/tables/"+e.table+"/automations/"+id, map[string]any{"enabled": true})
		eventually(t, "tried again", time.Second, func() bool { return e.hook.count() == maxWebhookTries+1 })
		start := time.Now()
		e.auto.Stop()
		testutil.Within(t, "stopping with a retry pending", time.Since(start), 100*time.Millisecond)
	})

	t.Run("refuses what it can't do, before anything fires", func(t *testing.T) {
		e := newAutoEnv(t)
		for _, c := range []struct {
			body map[string]any
			want string
		}{
			{map[string]any{"name": "x", "when": e.hot(), "action": map[string]any{"kind": "crm", "crm": "hubspot", "object": "contacts"}},
				"Push this table to HubSpot contacts once first"},
			{map[string]any{"name": "x", "when": e.hot(), "action": map[string]any{"kind": "webhook", "url": "http://127.0.0.1:8080/x"}}, "private or local address"},
			{map[string]any{"name": "x", "when": e.hot(), "action": map[string]any{"kind": "webhook", "url": "ftp://hooks.example/x"}}, "http or https"},
			{map[string]any{"name": "x", "when": map[string]any{"match": "all", "rules": []any{map[string]any{"columnId": "nope", "op": "equals", "value": "1"}}}, "action": e.smartleadAction()},
				"pick a column"},
			{map[string]any{"name": "", "when": e.hot(), "action": e.smartleadAction()}, "Name the automation"},
			{map[string]any{"name": "x", "when": e.hot(), "action": map[string]any{"kind": "send", "send": map[string]any{"tool": "instantly", "campaign": "c1", "fields": map[string]any{"email": e.cols["Email"]}}}},
				"Add an Instantly API key in Settings first"},
			{map[string]any{"name": "x", "when": e.hot(), "action": map[string]any{"kind": "sms"}}, "an automation adds rows to a campaign, pushes them to a CRM or posts them to a webhook"},
		} {
			res := e.call("POST", "/tables/"+e.table+"/automations", c.body)
			if res.status != 400 || !strings.Contains(res.text, c.want) {
				t.Fatal(c.want, res.status, res.text)
			}
		}
		if got := e.call("GET", "/tables/"+e.table+"/automations", nil).json.([]any); len(got) != 0 {
			t.Fatal(got)
		}
	})

	t.Run("pushes rows to the CRM with the mapping the table's last push saved", func(t *testing.T) {
		e := newAutoEnv(t)
		mapping := map[string]any{e.cols["Email"]: "email", e.cols["First name"]: "firstname"}
		first := e.call("POST", "/tables/"+e.table+"/crm/hubspot/contacts/push", map[string]any{"mapping": mapping, "writeBack": true, "rowIds": []any{e.rows[0]}})
		if first.status != 202 {
			t.Fatal(first.status, first.text)
		}
		e.auto.CRM.Wait()
		res := e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Hot to HubSpot", "when": e.hot(), "action": map[string]any{"kind": "crm", "crm": "hubspot", "object": "contacts"}})
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		e.call("PATCH", "/tables/"+e.table+"/rows/"+e.rows[1], map[string]any{"columnId": e.cols["Score"], "value": "80"})
		eventually(t, "Grace pushed", time.Second, func() bool { return e.hubspot.contact("grace@globex.example") != nil })
	})
}

func TestTableFlow(t *testing.T) {
	e := newAutoEnv(t)
	start := time.Now()
	empty := e.call("GET", "/tables/"+e.table+"/flow", nil)
	testutil.Within(t, "a table's flow", time.Since(start), 50*time.Millisecond)
	expectMatch(t, "nothing set up", empty.obj(), map[string]any{"in": []any{}, "steps": []any{}, "out": []any{}})

	// Rows arrive by webhook; an AI column auto-runs on hot rows and re-runs weekly; a formula follows; an automation sends.
	if err := e.auto.Store.SaveHook(store.TableHook{TableID: e.table, HookID: "hk_1", Secret: "s", CreatedAt: store.NowISO()}); err != nil {
		t.Fatal(err)
	}
	if r := e.call("POST", "/tables/"+e.table+"/columns", map[string]any{"name": "Opener", "config": map[string]any{"type": "ai", "prompt": "An opener for {{First name}}", "autoRun": true, "refresh": "weekly",
		"when": map[string]any{"match": "all", "rules": []any{map[string]any{"columnId": e.cols["Score"], "op": "greater_than", "value": "70"}}}}}); r.status != 201 {
		t.Fatal(r.status, r.text)
	}
	if r := e.call("POST", "/tables/"+e.table+"/columns", map[string]any{"name": "Full name", "config": map[string]any{"type": "formula", "op": "template", "template": "{{First name}} {{Last name}}"}}); r.status != 201 {
		t.Fatal(r.status, r.text)
	}
	if r := e.call("POST", "/tables/"+e.table+"/columns", map[string]any{"name": "Notes", "config": map[string]any{"type": "ai", "prompt": "Notes on {{First name}}"}}); r.status != 201 {
		t.Fatal(r.status, r.text)
	}
	e.call("POST", "/tables/"+e.table+"/automations", map[string]any{"name": "Hot leads to Smartlead", "when": e.hot(), "action": e.smartleadAction()})

	flow := e.call("GET", "/tables/"+e.table+"/flow", nil)
	expectMatch(t, "flow", flow.obj(), map[string]any{
		"in": []any{map[string]any{"kind": "webhook", "text": "Rows POSTed to the table's webhook"}},
		"steps": []any{
			map[string]any{"column": "Opener", "kind": "ai", "text": `AI, runs on new rows where Score > "70", again weekly`},
			map[string]any{"column": "Full name", "kind": "formula", "text": "Formula, kept up to date"},
		},
		"out": []any{map[string]any{"kind": "automation", "text": `Hot leads to Smartlead: when Score > "70" → Add to Smartlead's Q1 VPs campaign`}},
	})
}
