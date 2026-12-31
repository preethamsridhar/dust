package sending

import (
	"context"
	"strings"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestLinkedInAudiences(t *testing.T) {
	equal(t, liEmail(" Ada.Lovelace @Acme.Example "), "ada.lovelace@acme.example")

	var batches [][]any
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.linkedin.com/rest/adAccounts": func(c call) (int, string) {
			if c.url.Query().Get("q") != "search" {
				return 400, `{}`
			}
			if c.url.Query().Get("pageToken") == "" {
				return 200, `{"elements":[{"id":516848833,"name":"Acme US"}],"metadata":{"nextPageToken":"t2"}}`
			}
			return 200, `{"elements":[{"id":516848834,"name":"Acme EU"}],"metadata":{}}`
		},
		"api.linkedin.com/rest/dmpSegments/7001/users": func(c call) (int, string) {
			if c.header.Get("X-RestLi-Method") != "BATCH_CREATE" {
				return 400, `{"status":400,"message":"not a batch"}`
			}
			els := c.body.(map[string]any)["elements"].([]any)
			batches = append(batches, els)
			out := []string{}
			for i := range els {
				if i == 0 {
					out = append(out, `{"error":{"message":"Invalid idValue, batchIndex=0","status":400},"status":400}`)
				} else {
					out = append(out, `{"status":201}`)
				}
			}
			return 200, `{"elements":[` + strings.Join(out, ",") + `]}`
		},
		"api.linkedin.com/rest/dmpSegments/7009/users": func(c call) (int, string) {
			return 403, `{"serviceErrorCode":100,"message":"No WRITE access to urn:li:sponsoredAccount:516848833","status":403}`
		},
		"api.linkedin.com/rest/dmpSegments": func(c call) (int, string) {
			switch c.url.Query().Get("account") {
			case "urn:li:sponsoredAccount:516848833":
				return 200, `{"elements":[{"id":7001,"name":"Q1 VPs","type":"USER"},{"id":7002,"name":"Uploaded CSV","type":"USER_LIST_UPLOAD"},{"id":7003,"name":"Target firms","type":"COMPANY"}]}`
			}
			return 200, `{"elements":[]}`
		},
	}}

	cs := timed(t, "listing LinkedIn audiences", testutil.ColdCall, func() ([]Campaign, error) {
		return Campaigns(context.Background(), f.pc(), "linkedinads", "li-token")
	})
	// Only contact lists Dust can stream to: list uploads and company lists aren't offered.
	equal(t, cs, []Campaign{{ID: "7001", Name: "Q1 VPs (Acme US)"}})
	h := f.calls[0].header
	equal(t, []string{h.Get("Authorization"), h.Get("X-Restli-Protocol-Version"), h.Get("LinkedIn-Version")}, []string{"Bearer li-token", "2.0.0", liVersion})
	equal(t, CampaignWord("linkedinads"), "audience")

	saved := liBatch
	liBatch = 100
	defer func() { liBatch = saved }()
	var progress []int
	res := timed(t, "pushing 150 people to a LinkedIn audience", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "linkedinads", "li-token", "7001", leads(150), func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 150, Added: 148, Refused: 2, Problems: []Problem{
		{Email: "person0@acme.example", Reason: "LinkedIn refused it: Invalid idValue, batchIndex=0"},
		{Email: "person100@acme.example", Reason: "LinkedIn refused it: Invalid idValue, batchIndex=0"},
	}})
	equal(t, progress, []int{100, 150})
	equal[any](t, batches[0][0], map[string]any{"action": "ADD", "userIds": []any{map[string]any{"idType": "SHA256_EMAIL", "idValue": metaHash("person0@acme.example")}},
		"firstName": "Person0", "lastName": "Example", "title": "VP Sales", "company": "Acme"})

	_, err := Push(context.Background(), f.pc(), "linkedinads", "li-token", "7009", leads(1), nil)
	if err == nil || err.Error() != "LinkedIn Ads: the token can't change this ad account's audiences (it needs the rw_dmp_segments scope and a role above viewer): No WRITE access to urn:li:sponsoredAccount:516848833" {
		t.Fatal(err)
	}
	if err := CheckCampaign("linkedinads", "urn:li:x"); err == nil {
		t.Fatal("a segment id is numeric")
	}
}
