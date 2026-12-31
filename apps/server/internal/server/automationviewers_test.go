package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A webhook URL such as a Slack incoming webhook is a secret: whoever has it can post to the channel.
// Viewers see only its host, as settings shows the signal webhook; editors, who can change it, see it.
func TestAutomationWebhookViewers(t *testing.T) {
	e, admin, editor, viewer := teamEnv(t, "")
	created := e.call("POST", "/tables", map[string]any{"name": "Leads"}, bearer(admin)...)
	tb := struct{ id string }{created.obj()["id"].(string)}
	col := path(e.call("GET", "/tables/"+tb.id, nil, bearer(admin)...).json, "columns", 0, "id")
	const hook = "https://hooks.slack.example/services/T000/B000/s3cretpath"
	if r := e.call("POST", "/tables/"+tb.id+"/automations", map[string]any{"name": "Tell the team",
		"when": map[string]any{"match": "all", "rules": []any{map[string]any{"columnId": col, "op": "greater_than", "value": "70"}}}, "action": map[string]any{"kind": "webhook", "url": hook}}, bearer(admin)...); r.status != 201 {
		t.Fatal(r.status, r.text)
	}
	start := time.Now()
	asViewer := e.call("GET", "/tables/"+tb.id+"/automations", nil, bearer(viewer)...)
	testutil.Within(t, "listing automations", time.Since(start), 50*time.Millisecond)
	if asViewer.status != 200 || strings.Contains(asViewer.text, "s3cretpath") || !strings.Contains(asViewer.text, "hooks.slack.example") {
		t.Fatal(asViewer.status, asViewer.text)
	}
	if asEditor := e.call("GET", "/tables/"+tb.id+"/automations", nil, bearer(editor)...); !strings.Contains(asEditor.text, hook) {
		t.Fatal(asEditor.text)
	}
}
