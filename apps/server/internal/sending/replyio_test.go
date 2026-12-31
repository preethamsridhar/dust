package sending

import (
	"context"
	"fmt"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestReplyio(t *testing.T) {
	var imports int
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.reply.io/v3/contacts/import": func(c call) (int, string) {
			imports++
			items := c.body.(map[string]any)["items"].([]any)
			out := ""
			for i, it := range items {
				email := it.(map[string]any)["email"].(string)
				item := fmt.Sprintf(`{"id":%d,"status":"created","error":null,"enrollment":{"status":"enrolled","error":null,"reason":null}}`, 1000+i)
				switch email {
				case "person1@acme.example": // in Reply already: left alone
					item = `{"id":11,"status":"skipped","error":null,"enrollment":{"status":"notEnrolled","error":null,"reason":"contactAlreadyInSequence"}}`
				case "person2@acme.example": // opted out
					item = `{"id":12,"status":"created","error":null,"enrollment":{"status":"notEnrolled","error":null,"reason":"contactOptedOut"}}`
				case "person3@acme.example":
					item = `{"id":null,"status":"failed","error":"Wrong field format","enrollment":null}`
				case "person4@acme.example": // known contact, its sequences unknown: left alone
					item = `{"id":14,"status":"skipped","error":null,"enrollment":null}`
				}
				if i > 0 {
					out += ","
				}
				out += item
			}
			return 200, `{"items":[` + out + `]}`
		},
		"api.reply.io/v3/sequences": func(c call) (int, string) {
			if c.url.Query().Get("skip") == "0" {
				return 200, `{"items":[{"id":12345,"name":"Founders","status":"active","isArchived":false}],"hasMore":true}`
			}
			return 200, `{"items":[{"id":678,"name":"Draft one","status":"new","isArchived":false}],"hasMore":false}`
		},
	}}
	cs := timed(t, "listing Reply.io sequences", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "replyio", "rp-key") })
	equal(t, cs, []Campaign{{ID: "12345", Name: "Founders", Status: "active"}, {ID: "678", Name: "Draft one", Status: "draft"}})
	equal(t, f.calls[0].header.Get("Authorization"), "Bearer rp-key")
	equal(t, f.calls[0].url.Query().Get("isArchived"), "false")

	ls := leads(150)
	ls[5].FirstName = "" // Reply.io needs a first name: refused here, never sent
	var progress []int
	res := timed(t, "pushing 150 leads to Reply.io", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "replyio", "rp-key", "12345", ls, func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 150, Added: 145, Already: 2, Refused: 3, Problems: []Problem{
		{Email: "person5@acme.example", Reason: "Reply.io needs a first name"},
		{Email: "person2@acme.example", Reason: "Reply.io: not added to the sequence: the contact opted out"},
		{Email: "person3@acme.example", Reason: "Reply.io: Wrong field format"},
	}})
	equal(t, imports, 2)
	equal(t, progress, []int{100, 150})
	body := f.calls[2].body.(map[string]any)
	// Never overwriting or re-enrolling someone Reply.io already has.
	equal[any](t, body["options"], map[string]any{"sequenceId": float64(12345), "skipExisting": true})
	equal[any](t, body["items"].([]any)[0], map[string]any{"email": "person0@acme.example", "firstName": "Person0", "lastName": "Example",
		"company": "Acme", "title": "VP Sales", "linkedInUrl": "https://www.linkedin.com/in/p0",
		"customFields": []any{map[string]any{"name": "opener", "value": "Loved your talk, Person0"}}})

	equal(t, []string{CampaignWord("replyio"), CampaignWord("outreach"), CampaignWord("smartlead")}, []string{"sequence", "sequence", "campaign"})
	if err := CheckCampaign("replyio", "seq-1"); err == nil {
		t.Fatal("a Reply.io sequence id is a number")
	}
}
