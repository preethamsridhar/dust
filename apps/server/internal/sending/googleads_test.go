package sending

import (
	"context"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestGoogleAdsAudiences(t *testing.T) {
	// Google's own formatting example: dots and the +tag go in Gmail addresses only.
	equal(t, gadsEmail(" Cloudy.SanFrancisco+shopping@gmail.com "), "cloudysanfrancisco@gmail.com")
	equal(t, gadsEmail("ada.lovelace+x@acme.example"), "ada.lovelace+x@acme.example")
	equal(t, GoogleAdsAccounts(" 123-456-7890, 2223334444 ,x"), []string{"1234567890", "2223334444"})

	var bodies []map[string]any
	f := &fake{routes: map[string]func(c call) (int, string){
		"datamanager.googleapis.com/v1/accountTypes/GOOGLE_ADS/accounts/1234567890/userLists": func(c call) (int, string) {
			if c.url.Query().Get("pageToken") == "" {
				return 200, `{"userLists":[{"id":"555","displayName":"Q1 VPs","membershipStatus":"OPEN","ingestedUserListInfo":{"uploadKeyTypes":["CONTACT_ID"]}},
					{"id":"556","displayName":"Website visitors","membershipStatus":"OPEN"}],"nextPageToken":"p2"}`
			}
			return 200, `{"userLists":[{"id":"557","displayName":"Old list","membershipStatus":"CLOSED","ingestedUserListInfo":{"uploadKeyTypes":["CONTACT_ID"]}},
				{"id":"558","displayName":"App users","membershipStatus":"OPEN","ingestedUserListInfo":{"uploadKeyTypes":["MOBILE_ID"]}}]}`
		},
		"datamanager.googleapis.com/v1/accountTypes/GOOGLE_ADS/accounts/2223334444/userLists": func(c call) (int, string) {
			return 200, `{"userLists":[{"id":"777","displayName":"Churned","membershipStatus":"OPEN","ingestedUserListInfo":{"uploadKeyTypes":["CONTACT_ID","MOBILE_ID"]}}]}`
		},
		"datamanager.googleapis.com/v1/audienceMembers:ingest": func(c call) (int, string) {
			b := c.body.(map[string]any)
			if d := b["destinations"].([]any)[0].(map[string]any); d["productDestinationId"] == "999" {
				return 403, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`
			}
			bodies = append(bodies, b)
			return 200, `{"requestId":"r1"}`
		},
	}}
	key := GoogleAdsKey("123-456-7890,2223334444", "ya29.tok")

	cs := timed(t, "listing Google Ads audiences", testutil.ColdCall, func() ([]Campaign, error) {
		return Campaigns(context.Background(), f.pc(), "googleads", key)
	})
	// Only open customer lists that take contact information.
	equal(t, cs, []Campaign{{ID: "1234567890/555", Name: "Q1 VPs (123-456-7890)"}, {ID: "2223334444/777", Name: "Churned (222-333-4444)"}})
	equal(t, f.calls[0].header.Get("Authorization"), "Bearer ya29.tok")
	equal(t, CampaignWord("googleads"), "audience")
	equal(t, IsAds("googleads"), true)

	saved := gadsBatch
	gadsBatch = 100
	defer func() { gadsBatch = saved }()
	var progress []int
	people := leads(150)
	people[3].Email = "Ada.Lovelace+ads@GMAIL.com"
	res := timed(t, "pushing 150 people to a Google Ads audience", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "googleads", key, "1234567890/555", people, func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 150, Added: 150, Problems: []Problem{}})
	equal(t, progress, []int{100, 150})
	equal(t, len(bodies), 2)
	equal[any](t, bodies[0]["destinations"], []any{map[string]any{"operatingAccount": map[string]any{"accountType": "GOOGLE_ADS", "accountId": "1234567890"}, "productDestinationId": "555"}})
	equal[any](t, bodies[0]["encoding"], "HEX")
	equal[any](t, bodies[0]["termsOfService"], map[string]any{"customerMatchTermsOfServiceStatus": "ACCEPTED"})
	members := bodies[0]["audienceMembers"].([]any)
	equal(t, len(members), 100)
	equal[any](t, members[3], map[string]any{"userData": map[string]any{"userIdentifiers": []any{map[string]any{"emailAddress": metaHash("adalovelace@gmail.com")}}}})
	equal(t, len(bodies[1]["audienceMembers"].([]any)), 50)

	_, err := Push(context.Background(), f.pc(), "googleads", key, "1234567890/999", leads(1), nil)
	if err == nil || err.Error() != "Google Ads: Google turned the upload away (add the service account as a user of the Google Ads account, and turn on the Data Manager API in its Google Cloud project): The caller does not have permission" {
		t.Fatal(err)
	}
	for _, bad := range []string{"555", "1234567890/", "x/555"} {
		if err := CheckCampaign("googleads", bad); err == nil {
			t.Fatalf("%q isn't an account and audience", bad)
		}
	}
}
