package server

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// fakeHeyReach answers for HeyReach: one campaign, one LinkedIn account, and every lead added.
type fakeHeyReach struct {
	mu    sync.Mutex
	pairs []any
}

func (f *fakeHeyReach) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("X-API-KEY") != "hr-key" {
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/api/public/campaign/GetAll":
		_, _ = io.WriteString(w, `{"totalCount":"1","items":[{"id":77,"name":"LinkedIn VPs","status":"IN_PROGRESS"}]}`)
	case "/api/public/li_account/GetAll":
		_, _ = io.WriteString(w, `{"totalCount":"1","items":[{"id":5,"emailAddress":"sam@dust-demo.example","isActive":true,"authIsValid":true}]}`)
	case "/api/public/campaign/AddLeadsToCampaignV2":
		var body struct {
			Pairs []any `json:"accountLeadPairs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.pairs = append(f.pairs, body.Pairs...)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"addedLeadsCount": len(body.Pairs), "updatedLeadsCount": 0, "failedLeadsCount": 0})
	default:
		w.WriteHeader(404)
	}
}

func TestSendToHeyReach(t *testing.T) {
	hr := &fakeHeyReach{}
	s := memStore(t)
	settings := NewSettings(s, map[string]string{"HEYREACH_API_KEY": "hr-key"})
	bus := NewEventBus()
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fakeFetch(map[string]http.Handler{"https://api.heyreach.io/": hr})})
	sender := &SendPusher{Store: s, Settings: settings, Bus: bus, Runner: runner}
	ops := &Ops{Store: s, Runner: runner, Bus: bus}
	table, err := ops.TableFromRows("LinkedIn leads", []string{"Name", "LinkedIn", "Email"}, [][]string{
		{"Ada", "https://www.linkedin.com/in/ada-example", ""}, // no email needed
		{"Ada again", "https://linkedin.com/in/Ada-Example/", "ada@acme.example"},
		{"Grace", "https://www.linkedin.com/in/grace-example", "grace@globex.example"},
		{"Nobody", "", "nobody@acme.example"},
		{"Typo", "linkedin.com/company/acme", ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	columns, _ := s.ListColumns(table.ID)
	cols := map[string]string{}
	for _, c := range columns {
		cols[c.Name] = c.ID
	}
	e := sendEnv{caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus, Sender: sender})}, sender, table.ID, cols}
	body := func(over map[string]any) map[string]any {
		b := map[string]any{"tool": "heyreach", "campaign": "77", "campaignName": "LinkedIn VPs", "from": "5",
			"fields": map[string]any{"linkedin": cols["LinkedIn"], "firstName": cols["Name"], "email": cols["Email"]}}
		for k, v := range over {
			b[k] = v
		}
		return b
	}

	for _, c := range []struct {
		over map[string]any
		msg  string
	}{
		{map[string]any{"fields": map[string]any{"email": cols["Email"]}}, "Map a column to LinkedIn URL: HeyReach matches leads by it."},
		{map[string]any{"from": ""}, "pick a LinkedIn account to send from"},
	} {
		res := e.call("POST", "/tables/"+table.ID+"/send", body(c.over))
		if res.status != 400 || path(res.json, "error") != c.msg {
			t.Fatalf("%v: %d %s", c.over, res.status, res.text)
		}
	}
	expectMatch(t, "accounts", e.call("GET", "/sending/heyreach/mailboxes", nil).json, []any{map[string]any{"id": "5", "email": "sam@dust-demo.example"}})

	start := time.Now()
	if res := e.call("POST", "/tables/"+table.ID+"/send", body(nil)); res.status != 202 {
		t.Fatal(res.status, res.text)
	}
	sender.Wait()
	testutil.Within(t, "sending 2 leads to HeyReach", time.Since(start), testutil.ColdCall)
	state := e.call("GET", "/tables/"+table.ID+"/send", nil).obj()
	// Matched on the LinkedIn profile: Ada's two rows are one person; two rows have no profile URL.
	expectMatch(t, "state", state, map[string]any{"status": "done", "rows": 5, "leads": 2, "noEmail": 2, "duplicates": 1, "added": 2,
		"summary": "Added 2 leads to HeyReach's LinkedIn VPs campaign. 2 rows without a LinkedIn profile URL were left out. 1 row repeated a LinkedIn profile and was sent once."})
	if len(hr.pairs) != 2 {
		t.Fatalf("sent %d leads", len(hr.pairs))
	}
}

// Apollo finds people and runs sequences with one key: Settings shows it once, with the providers.
func TestSettingsApolloKeyServesBoth(t *testing.T) {
	s := memStore(t)
	settings := NewSettings(s, map[string]string{"APOLLO_API_KEY": "ap-key"})
	e := caller{t, NewApp(AppDeps{Store: s, Settings: settings})}
	var apollo map[string]any
	for _, tool := range path(e.call("GET", "/settings", nil).json, "sending").([]any) {
		if tool.(map[string]any)["id"] == "apollo" {
			apollo = tool.(map[string]any)
		}
	}
	expectMatch(t, "apollo", apollo, map[string]any{"name": "Apollo", "sharedKey": true, "keySource": "env",
		"description": "Add rows to an Apollo sequence, sent from one of your mailboxes."})
	if !settings.SendingReady("apollo") {
		t.Fatal("the provider's key should let rows go to Apollo sequences")
	}
}
