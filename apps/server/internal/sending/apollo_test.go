package sending

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestApolloSequences(t *testing.T) {
	var enrolled []string
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.apollo.io/api/v1/emailer_campaigns/search": func(c call) (int, string) {
			if c.url.Query().Get("page") == "1" {
				return 200, `{"pagination":{"page":1,"total_pages":2},"emailer_campaigns":[{"id":"seq_a1","name":"Founders","active":true,"archived":false},{"id":"seq_old","name":"Old","active":false,"archived":true}]}`
			}
			return 200, `{"pagination":{"page":2,"total_pages":2},"emailer_campaigns":[{"id":"seq_b2","name":"Paused one","active":false,"archived":false}]}`
		},
		"api.apollo.io/api/v1/email_accounts": func(call) (int, string) {
			return 200, `{"email_accounts":[{"id":"ea_1","email":"sam@dust-demo.example","active":true},{"id":"ea_2","email":"off@dust-demo.example","active":false}]}`
		},
		"api.apollo.io/api/v1/contacts/bulk_create": func(c call) (int, string) {
			var created, existing []string
			for _, it := range c.body.(map[string]any)["contacts"].([]any) {
				email := it.(map[string]any)["email"].(string)
				id := "c_" + strings.TrimSuffix(email, "@acme.example")
				row := fmt.Sprintf(`{"id":%q,"email":%q}`, id, strings.ToUpper(email)) // Apollo may change the case
				switch email {
				case "person3@acme.example": // Apollo didn't take it
					continue
				case "person1@acme.example", "person2@acme.example":
					existing = append(existing, row)
				default:
					created = append(created, row)
				}
			}
			return 200, `{"created_contacts":[` + strings.Join(created, ",") + `],"existing_contacts":[` + strings.Join(existing, ",") + `]}`
		},
		"api.apollo.io/api/v1/emailer_campaigns/seq_a1/add_contact_ids": func(c call) (int, string) {
			ids := c.url.Query()["contact_ids[]"]
			enrolled = append(enrolled, ids...)
			var added []string
			for _, id := range ids {
				if id != "c_person1" && id != "c_person2" && id != "c_person4" {
					added = append(added, fmt.Sprintf(`{"id":%q}`, id))
				}
			}
			return 200, `{"contacts":[` + strings.Join(added, ",") + `],"skipped_contact_ids":{"c_person1":"contacts_already_exists_in_current_campaign","c_person2":"contacts_active_in_other_campaigns","c_person4":"contacts_unverified_email"}}`
		},
	}}
	cs := timed(t, "listing Apollo sequences", testutil.ColdCall, func() ([]Campaign, error) { return Campaigns(context.Background(), f.pc(), "apollo", "ap-key") })
	// Archived sequences can't take leads: left out.
	equal(t, cs, []Campaign{{ID: "seq_a1", Name: "Founders", Status: "active"}, {ID: "seq_b2", Name: "Paused one", Status: "paused"}})
	equal(t, f.calls[0].header.Get("X-Api-Key"), "ap-key")
	equal(t, f.calls[0].method, "POST")

	boxes := timed(t, "listing Apollo mailboxes", testutil.ColdCall, func() ([]Mailbox, error) { return Mailboxes(context.Background(), f.pc(), "apollo", "ap-key") })
	equal(t, boxes, []Mailbox{{ID: "ea_1", Email: "sam@dust-demo.example"}, {ID: "ea_2", Email: "off@dust-demo.example", Disabled: true}})
	if err := CheckFrom("apollo", ""); err == nil || err.Error() != "pick a mailbox to send from" {
		t.Fatal(err)
	}
	if err := CheckCustom("apollo", "opener"); err == nil || err.Error() != "Apollo sequences read Apollo's own contact fields, so Dust can't fill opener: remove the variable" {
		t.Fatal(err)
	}
	equal(t, CampaignWord("apollo"), "sequence")

	ls := leads(5)
	for i := range ls {
		ls[i].Custom = nil
	}
	res := timed(t, "pushing 5 leads to Apollo", testutil.ColdCall, func() (Result, error) {
		return PushFrom(context.Background(), f.pc(), "apollo", "ap-key", "seq_a1", "ea_1", ls, func(int) {})
	})
	equal(t, res, Result{Sent: 5, Added: 1, Already: 2, Refused: 2, Problems: []Problem{
		{Email: "person3@acme.example", Reason: "Apollo didn't create the contact"},
		{Email: "person4@acme.example", Reason: "Apollo: not added to the sequence: its email isn't verified"},
	}})
	// Existing contacts are found by email, never overwritten, and each contact is enrolled once.
	create := f.calls[len(f.calls)-2]
	equal[any](t, create.body.(map[string]any)["run_dedupe"], true)
	equal[any](t, create.body.(map[string]any)["contacts"].([]any)[0], map[string]any{"email": "person0@acme.example", "first_name": "Person0", "last_name": "Example",
		"organization_name": "Acme", "title": "VP Sales", "linkedin_url": "https://www.linkedin.com/in/p0"})
	equal(t, enrolled, []string{"c_person0", "c_person1", "c_person2", "c_person4"})
	q := f.calls[len(f.calls)-1].url.Query()
	equal(t, []string{q.Get("emailer_campaign_id"), q.Get("send_email_from_email_account_id"), q.Get("sequence_active_in_other_campaigns")}, []string{"seq_a1", "ea_1", ""})
}
