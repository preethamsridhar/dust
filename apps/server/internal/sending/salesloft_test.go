package sending

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestSalesloftCadences(t *testing.T) {
	var created []map[string]any
	var memberships []string
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.salesloft.com/v2/cadences": func(c call) (int, string) {
			if c.header.Get("Authorization") != "Bearer sl-key" {
				return 401, `{"error":"Unauthorized"}`
			}
			if c.url.Query().Get("page") == "1" {
				return 200, `{"data":[{"id":11,"name":"Q1 VPs","archived_at":null,"team_cadence":true},{"id":12,"name":"Old","archived_at":"2026-01-01T00:00:00Z","team_cadence":true}],"metadata":{"paging":{"per_page":100,"current_page":1,"next_page":2}}}`
			}
			return 200, `{"data":[{"id":13,"name":"Drafted","archived_at":null,"team_cadence":false}],"metadata":{"paging":{"per_page":100,"current_page":2,"next_page":null}}}`
		},
		"api.salesloft.com/v2/people": func(c call) (int, string) {
			if c.method == "POST" {
				b := c.body.(map[string]any)
				created = append(created, b)
				email := b["email_address"].(string)
				if email == "person4@acme.example" {
					return 422, `{"errors":{"email_address":["is invalid"]}}`
				}
				return 200, fmt.Sprintf(`{"data":{"id":%d,"email_address":%q}}`, 1000+len(created), email)
			}
			// Person1 and Person2 are already in Salesloft (in another case).
			var found []string
			for _, e := range c.url.Query()["email_addresses[]"] {
				if e == "person1@acme.example" || e == "person2@acme.example" {
					found = append(found, fmt.Sprintf(`{"id":%d,"email_address":%q}`, 500+len(found), strings.ToUpper(e)))
				}
			}
			return 200, `{"data":[` + strings.Join(found, ",") + `],"metadata":{"paging":{"next_page":null}}}`
		},
		"api.salesloft.com/v2/cadence_memberships": func(c call) (int, string) {
			p := c.url.Query().Get("person_id")
			memberships = append(memberships, p+"@"+c.url.Query().Get("cadence_id"))
			if p == "501" { // Person2 is already on it
				return 422, `{"errors":{"base":["Person is already in this cadence"]}}`
			}
			return 200, `{"data":{"id":9,"added_at":"2026-12-31T00:00:00Z"}}`
		},
	}}

	cs := timed(t, "listing Salesloft cadences", testutil.ColdCall, func() ([]Campaign, error) {
		return Campaigns(context.Background(), f.pc(), "salesloft", "sl-key")
	})
	equal(t, cs, []Campaign{{ID: "11", Name: "Q1 VPs", Status: "team"}, {ID: "13", Name: "Drafted", Status: "personal"}})
	equal(t, CampaignWord("salesloft"), "cadence")

	people := leads(6)
	var progress []int
	res := timed(t, "pushing 6 leads to a Salesloft cadence", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "salesloft", "sl-key", "11", people, func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 6, Added: 4, Already: 1, Refused: 1, Problems: []Problem{
		{Email: "person4@acme.example", Reason: "Salesloft didn't create the person: email_address is invalid"},
	}})
	// Only people Salesloft didn't have are created, with their fields and template variables.
	equal(t, len(created), 4)
	equal[any](t, created[0], map[string]any{"email_address": "person0@acme.example", "first_name": "Person0", "last_name": "Example",
		"title": "VP Sales", "person_company_name": "Acme", "person_company_website": "https://www.acme.example", "linkedin_url": "https://www.linkedin.com/in/p0",
		"custom_fields": map[string]any{"opener": "Loved your talk, Person0"}})
	equal(t, len(memberships), 5)
	equal(t, progress[len(progress)-1], 6)

	if _, err := Campaigns(context.Background(), f.pc(), "salesloft", "wrong"); err == nil || !strings.Contains(err.Error(), "Salesloft") {
		t.Fatal(err)
	}
	if err := CheckCampaign("salesloft", "abc"); err == nil {
		t.Fatal("a cadence id is numeric")
	}
}
