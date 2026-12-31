package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCLIAutomations(t *testing.T) {
	var posts atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/hooks.example/") {
			posts.Add(1)
		}
	}))
	defer fake.Close()
	env, url := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL})
	imported := dust(env, "Email,Score\nada@acme.example,90\n", "import", "-", "--name", "Leads")
	if imported.code != 0 {
		t.Fatal(imported.err)
	}
	table := strings.TrimSpace(imported.out)
	score := ""
	for _, c := range apiJSON(t, "GET", url+"/api/tables/"+table, nil)["columns"].([]any) {
		if col := c.(map[string]any); col["name"] == "Score" {
			score = col["id"].(string)
		}
	}

	r := dust(env, "", "automations", "Leads")
	if r.code != 0 || strings.TrimSpace(r.out) != "Leads has no automations." {
		t.Fatal(r.code, r.out, r.err)
	}
	apiJSON(t, "POST", url+"/api/tables/"+table+"/automations", map[string]any{"name": "Hot to Slack", "existing": true,
		"when":   map[string]any{"rules": []any{map[string]any{"columnId": score, "op": "greater_than", "value": "70"}}},
		"action": map[string]any{"kind": "webhook", "url": "https://hooks.example/x"}})
	deadline := time.Now().Add(2 * time.Second)
	for posts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	r = dust(env, "", "automations", "Leads")
	testutil.Within(t, "dust automations", r.took, time.Second)
	if r.code != 0 || !strings.HasPrefix(r.out, "Hot to Slack (on): when Score > \"70\" → Post to hooks.example. Acted on 1 row. Last: Posted 1 row to hooks.example.") {
		t.Fatal(r.code, r.out, r.err)
	}
	r = dust(env, "", "automations", "Leads", "--off", "hot to slack")
	testutil.Within(t, "dust automations --off", r.took, time.Second)
	if r.code != 0 || strings.TrimSpace(r.out) != "Hot to Slack is off." {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "automations", "Leads", "--on", "Hot to Slack"); r.code != 0 || strings.TrimSpace(r.out) != "Hot to Slack is on." {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "automations", "Leads", "--off", "Nope"); r.code != 1 || !strings.Contains(r.err, `Leads has no automation called "Nope"`) {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "automations", "Leads", "--delete", "Hot to Slack"); r.code != 0 || strings.TrimSpace(r.out) != "Deleted Hot to Slack." {
		t.Fatal(r.code, r.out, r.err)
	}
	if r := dust(env, "", "automations"); r.code != 2 || !strings.Contains(r.err, "usage: dust automations <table>") {
		t.Fatal(r.code, r.out, r.err)
	}
}
