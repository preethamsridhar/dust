package server

import (
	"net/http"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestSendOverMCP(t *testing.T) {
	sl := &fakeSmartlead{}
	e := newMCPEnv(t, mcpOpts{env: map[string]string{"SMARTLEAD_API_KEY": "sl-key"}, fetch: fakeFetch(map[string]http.Handler{"https://server.smartlead.ai/": sl})})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	if _, err := ops.TableFromRows("Leads", []string{"Work email", "First name", "Last name", "Company", "Job title", "Opener"}, [][]string{
		{"ada@acme.example", "Ada", "Lovelace", "Acme", "CTO", "Loved the launch"},
		{"grace@globex.example", "Grace", "Hopper", "Globex", "VP Engineering", ""},
		{"", "Nobody", "", "", "", ""},
	}); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")

	expectMatch(t, "campaigns", e.call(c, "list_campaigns", map[string]any{}), map[string]any{
		"campaigns": []any{map[string]any{"tool": "smartlead", "id": "42", "name": "Q1 VPs", "status": "active"}},
	})

	start := time.Now()
	// Columns are found by their names; the campaign by its name.
	got := e.call(c, "send_to_campaign", map[string]any{"table": "Leads", "tool": "smartlead", "campaign": "Q1 VPs", "custom": map[string]any{"opener": "Opener"}})
	testutil.Within(t, "send_to_campaign against a local fake", time.Since(start), 2*testutil.ColdCall)
	expectMatch(t, "sent", got, map[string]any{
		"status": "done", "campaign": "42", "campaignName": "Q1 VPs", "leads": 2, "noEmail": 1, "added": 2,
		"fields":  map[string]any{"email": "Work email", "firstName": "First name", "lastName": "Last name", "company": "Company", "title": "Job title"},
		"summary": "Added 2 leads to Smartlead's Q1 VPs campaign. 1 row without an email was left out.",
	})
	expectMatch(t, "uploaded", sl.uploads[0][0], map[string]any{"email": "ada@acme.example", "last_name": "Lovelace",
		"custom_fields": map[string]any{"job_title": "CTO", "opener": "Loved the launch"}})

	mustMatch(t, "no campaign", e.fail(c, "send_to_campaign", map[string]any{"table": "Leads", "tool": "smartlead", "campaign": "Nope"}), `no Smartlead campaign "Nope". Campaigns: Q1 VPs`)
	mustMatch(t, "no column", e.fail(c, "send_to_campaign", map[string]any{"table": "Leads", "tool": "smartlead", "campaign": "42", "fields": map[string]any{"email": "Mail"}}), `no column "Mail"`)
	// Without a tool, the one with a key is used.
	start = time.Now()
	again := e.call(c, "send_to_campaign", map[string]any{"table": "Leads", "campaign": "42"})
	testutil.Within(t, "send_to_campaign without a tool", time.Since(start), 2*testutil.ColdCall)
	expectMatch(t, "default tool", again, map[string]any{"tool": "smartlead", "status": "done"})
	mustMatch(t, "no key", e.fail(c, "send_to_campaign", map[string]any{"table": "Leads", "tool": "instantly", "campaign": "x"}), `Add an Instantly API key`)
}

func TestSendToOutreachOverMCP(t *testing.T) {
	or := newFakeOutreach()
	or.access = "access-9"
	e := newMCPEnv(t, mcpOpts{fetch: fakeFetch(map[string]http.Handler{"https://api.outreach.io/": or})})
	if err := e.store.SetSetting(outreachTokensKey, `{"access":"access-9","refresh":"r","expiresAt":"2999-01-01T00:00:00Z"}`); err != nil {
		t.Fatal(err)
	}
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	if _, err := ops.TableFromRows("Leads", []string{"Email", "First name"}, [][]string{{"ada@acme.example", "Ada"}}); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")
	// Connected Outreach is the tool with a key; its one mailbox is used, by id or by address.
	start := time.Now()
	got := e.call(c, "send_to_campaign", map[string]any{"table": "Leads", "campaign": "Q1 VPs"})
	testutil.Within(t, "send_to_campaign to Outreach", time.Since(start), 2*testutil.ColdCall)
	expectMatch(t, "sent", got, map[string]any{"status": "done", "tool": "outreach", "campaign": "5", "from": "ada@acme.example", "added": 1})
	expectMatch(t, "by address", e.call(c, "send_to_campaign", map[string]any{"table": "Leads", "campaign": "5", "from": "ADA@acme.example"}), map[string]any{"status": "done", "already": 0})
	mustMatch(t, "no such mailbox", e.fail(c, "send_to_campaign", map[string]any{"table": "Leads", "campaign": "5", "from": "bob@acme.example"}), `no Outreach mailbox "bob@acme.example". Mailboxes: ada@acme.example`)
}

func TestSendToHeyReachOverMCP(t *testing.T) {
	hr := &fakeHeyReach{}
	e := newMCPEnv(t, mcpOpts{env: map[string]string{"HEYREACH_API_KEY": "hr-key"}, fetch: fakeFetch(map[string]http.Handler{"https://api.heyreach.io/": hr})})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	if _, err := ops.TableFromRows("Leads", []string{"First name", "LinkedIn URL"}, [][]string{{"Ada", "https://www.linkedin.com/in/ada-example"}}); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")
	mustMatch(t, "unknown account", e.fail(c, "send_to_campaign", map[string]any{"table": "Leads", "tool": "heyreach", "campaign": "LinkedIn VPs", "from": "nobody@dust-demo.example"}),
		`no HeyReach LinkedIn account "nobody@dust-demo.example". LinkedIn accounts: sam@dust-demo.example`)
	start := time.Now()
	// The only LinkedIn account is used, and leads are matched on the profile column, found by its name.
	got := e.call(c, "send_to_campaign", map[string]any{"table": "Leads", "tool": "heyreach", "campaign": "LinkedIn VPs"})
	testutil.Within(t, "send_to_campaign to HeyReach against a local fake", time.Since(start), 2*testutil.ColdCall)
	expectMatch(t, "sent", got, map[string]any{"status": "done", "from": "sam@dust-demo.example", "added": 1,
		"fields": map[string]any{"linkedin": "LinkedIn URL", "firstName": "First name"}})
}
