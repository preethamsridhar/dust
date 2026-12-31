package sending

import (
	"context"
	"fmt"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestHeyReach(t *testing.T) {
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.heyreach.io/api/public/campaign/GetAll": func(c call) (int, string) {
			if c.method != "POST" {
				return 405, `{}`
			}
			if c.body.(map[string]any)["offset"] == float64(0) {
				return 200, `{"totalCount":"101","items":[` + heyCampaigns(100) + `]}`
			}
			return 200, `{"totalCount":"101","items":[{"id":900,"name":"Draft one","status":"DRAFT"}]}`
		},
		"api.heyreach.io/api/public/li_account/GetAll": func(c call) (int, string) {
			return 200, `{"totalCount":"3","items":[{"id":11,"emailAddress":"sam@dust-demo.example","isActive":true,"authIsValid":true},{"id":"12","emailAddress":"old@dust-demo.example","isActive":true,"authIsValid":false},{"id":13,"emailAddress":"off@dust-demo.example","isActive":false,"authIsValid":true}]}`
		},
		"api.heyreach.io/api/public/campaign/AddLeadsToCampaignV2": func(c call) (int, string) {
			n := len(c.body.(map[string]any)["accountLeadPairs"].([]any))
			return 200, fmt.Sprintf(`{"addedLeadsCount":%d,"updatedLeadsCount":1,"failedLeadsCount":1}`, n-2)
		},
	}}
	cs := timed(t, "listing HeyReach campaigns", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "heyreach", "hr-key") })
	equal(t, len(cs), 101)
	equal(t, cs[0], Campaign{ID: "100", Name: "Campaign 0", Status: "active"})
	equal(t, cs[100], Campaign{ID: "900", Name: "Draft one", Status: "draft"})
	equal(t, f.calls[0].header.Get("X-API-KEY"), "hr-key")
	equal[any](t, f.calls[0].body, map[string]any{"offset": float64(0), "limit": float64(100), "keyword": "", "statuses": []any{}, "accountIds": []any{}})

	boxes := timed(t, "listing HeyReach LinkedIn accounts", testutil.ColdCall, func() ([]Mailbox, error) { return Mailboxes(context.Background(), f.pc(), "heyreach", "hr-key") })
	equal(t, boxes, []Mailbox{{ID: "11", Email: "sam@dust-demo.example"}, {ID: "12", Email: "old@dust-demo.example", Disabled: true}, {ID: "13", Email: "off@dust-demo.example", Disabled: true}})

	if err := CheckFrom("heyreach", ""); err == nil || err.Error() != "pick a LinkedIn account to send from" {
		t.Fatal(err)
	}
	equal(t, []string{KeyField("heyreach"), KeyField("smartlead")}, []string{"linkedin", "email"})

	var progress []int
	res := timed(t, "pushing 150 leads to HeyReach", testutil.ColdCall, func() (Result, error) {
		return PushFrom(context.Background(), f.pc(), "heyreach", "hr-key", "100", "11", leads(150), func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 150, Added: 146, Already: 2, Refused: 2, Problems: []Problem{
		{Email: "leads 1–100", Reason: "HeyReach refused 1"}, {Email: "leads 101–150", Reason: "HeyReach refused 1"},
	}})
	equal(t, progress, []int{100, 150})
	body := f.calls[len(f.calls)-2].body.(map[string]any)
	equal[any](t, body["campaignId"], float64(100))
	// Never waking a paused or finished campaign on its own.
	equal[any](t, body["resumePausedCampaign"], false)
	equal[any](t, body["resumeFinishedCampaign"], false)
	equal[any](t, body["accountLeadPairs"].([]any)[0], map[string]any{"linkedInAccountId": float64(11), "lead": map[string]any{
		"firstName": "Person0", "lastName": "Example", "profileUrl": "https://www.linkedin.com/in/p0", "companyName": "Acme", "position": "VP Sales",
		"emailAddress": "person0@acme.example", "location": "", "summary": "", "about": "",
		"customUserFields": []any{map[string]any{"name": "opener", "value": "Loved your talk, Person0"}}}})
}

func heyCampaigns(n int) string {
	out := ""
	for i := range n {
		if i > 0 {
			out += ","
		}
		out += fmt.Sprintf(`{"id":"%d","name":"Campaign %d","status":"IN_PROGRESS"}`, 100+i, i)
	}
	return out
}
