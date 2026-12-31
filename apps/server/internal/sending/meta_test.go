package sending

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestMetaAudiences(t *testing.T) {
	// Meta's own worked example: sha256("mary@example.com").
	equal(t, metaHash(metaEmail("  Mary@Example.com ")), "f1904cf1a9d73a55fa5de0ac823c4403ded71afd4c3248d00bdcd0866552bb79")
	equal(t, []string{metaName(" Zoë-Anne O'Neil "), metaName("")}, []string{"zoëanneoneil", ""})

	var payloads []map[string]any
	var sessions []map[string]any
	f := &fake{routes: map[string]func(c call) (int, string){
		"graph.facebook.com/v25.0/me/adaccounts": func(c call) (int, string) {
			return 200, `{"data":[{"id":"act_111","name":"Acme US"},{"id":"act_222","name":"Acme EU"}]}`
		},
		"graph.facebook.com/v25.0/act_111/customaudiences": func(c call) (int, string) {
			if c.url.Query().Get("after") == "" {
				return 200, `{"data":[{"id":"901","name":"Q1 VPs","subtype":"CUSTOM"},{"id":"902","name":"Lookalike US","subtype":"LOOKALIKE"}],"paging":{"cursors":{"after":"p2"},"next":"https://graph.facebook.com/next"}}`
			}
			return 200, `{"data":[{"id":"903","name":"Churned","subtype":"CUSTOM"}]}`
		},
		"graph.facebook.com/v25.0/act_222/customaudiences": func(c call) (int, string) {
			return 200, `{"data":[]}`
		},
		"graph.facebook.com/v25.0/901/users": func(c call) (int, string) {
			body := c.body.(map[string]any)
			var p, s map[string]any
			json.Unmarshal([]byte(body["payload"].(string)), &p)
			json.Unmarshal([]byte(body["session"].(string)), &s)
			payloads, sessions = append(payloads, p), append(sessions, s)
			n := len(p["data"].([]any))
			return 200, fmt.Sprintf(`{"audience_id":"901","session_id":%v,"num_received":%d,"num_invalid_entries":1,"invalid_entry_samples":{}}`, s["session_id"], n)
		},
		"graph.facebook.com/v25.0/904/users": func(c call) (int, string) {
			return 400, `{"error":{"message":"Custom Audience Terms Not Accepted","type":"OAuthException","code":200,"error_subcode":1870090}}`
		},
		"graph.facebook.com/v25.0/905/users": func(c call) (int, string) {
			return 401, `{"error":{"message":"Error validating access token: Session has expired","type":"OAuthException","code":190}}`
		},
	}}

	cs := timed(t, "listing Meta audiences", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "meta", "meta-token") })
	// Only customer-list audiences take uploads; each is named with its ad account.
	equal(t, cs, []Campaign{{ID: "901", Name: "Q1 VPs (Acme US)"}, {ID: "903", Name: "Churned (Acme US)"}})
	equal(t, f.calls[0].header.Get("Authorization"), "Bearer meta-token")
	for _, c := range f.calls {
		if strings.Contains(c.url.RawQuery, "meta-token") {
			t.Fatalf("token in a URL: %s", c.url)
		}
	}
	equal(t, CampaignWord("meta"), "audience")

	saved := metaBatch
	metaBatch = 100
	defer func() { metaBatch = saved }()
	var progress []int
	res := timed(t, "pushing 150 people to a Meta audience", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "meta", "meta-token", "901", leads(150), func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 150, Added: 148, Refused: 2, Problems: []Problem{
		{Email: "leads 1–100", Reason: "Meta couldn't use 1: no email it could match"},
		{Email: "leads 101–150", Reason: "Meta couldn't use 1: no email it could match"},
	}})
	equal(t, progress, []int{100, 150})
	equal[any](t, payloads[0]["schema"], []any{"EMAIL", "FN", "LN"})
	equal[any](t, payloads[0]["data"].([]any)[0], []any{metaHash("person0@acme.example"), metaHash("person0"), metaHash("example")})
	// One upload session, batches in order, the last one marked.
	equal(t, sessions[0]["session_id"], sessions[1]["session_id"])
	equal(t, []any{sessions[0]["batch_seq"], sessions[0]["last_batch_flag"], sessions[1]["batch_seq"], sessions[1]["last_batch_flag"]}, []any{1.0, false, 2.0, true})
	equal(t, sessions[0]["estimated_num_total"], 150.0)

	_, err := Push(context.Background(), f.pc(), "meta", "meta-token", "904", leads(1), nil)
	if err == nil || err.Error() != "Meta: accept Meta's Custom Audience terms for this ad account first, in Ads Manager under Audiences" {
		t.Fatal(err)
	}
	_, err = Push(context.Background(), f.pc(), "meta", "meta-token", "905", leads(1), nil)
	if err == nil || err.Error() != "Meta: the access token was turned away: Error validating access token: Session has expired" {
		t.Fatal(err)
	}
	if err := CheckCampaign("meta", "act_1"); err == nil {
		t.Fatal("an audience id is numeric")
	}
}
