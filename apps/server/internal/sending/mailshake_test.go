package sending

import (
	"context"
	"strings"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestMailshake(t *testing.T) {
	var adds, polls int
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.mailshake.com/2017-04-01/campaigns/list": func(c call) (int, string) {
			if c.url.Query().Get("nextToken") == "" {
				return 200, `{"nextToken":"p2","results":[{"object":"campaign","id":42,"title":"Q1 founders","isArchived":false,"isPaused":false},
{"object":"campaign","id":7,"title":"Old one","isArchived":true,"isPaused":false}]}`
			}
			return 200, `{"nextToken":null,"results":[{"object":"campaign","id":8,"title":"On hold","isArchived":false,"isPaused":true}]}`
		},
		"api.mailshake.com/2017-04-01/recipients/add-status": func(c call) (int, string) {
			polls++
			switch c.url.Query().Get("statusID") {
			case "1":
				if polls == 1 { // still importing the first time it's asked
					return 200, `{"isFinished":false,"problems":null}`
				}
				return 200, `{"isFinished":true,"problems":{"unsubscribedEmails":["person2@acme.example"],"alreadyInCampaignEmails":["person1@acme.example"],"passedAccountLimitEmails":[],"hasProblems":true}}`
			}
			return 200, `{"isFinished":true,"problems":{"unsubscribedEmails":[],"alreadyInCampaignEmails":[],"passedAccountLimitEmails":["person149@acme.example"],"hasProblems":true}}`
		},
		"api.mailshake.com/2017-04-01/recipients/add": func(c call) (int, string) {
			adds++
			if adds == 1 {
				return 200, `{"invalidEmails":["person3@acme.example"],"isEmpty":false,"checkStatusID":1}`
			}
			return 200, `{"invalidEmails":[],"isEmpty":false,"checkStatusID":2}`
		},
	}}
	cs := timed(t, "listing Mailshake campaigns", testutil.ColdCall, func() ([]Campaign, error) {
		return Campaigns(context.Background(), f.pc(), "mailshake", "ms-key")
	})
	// Archived campaigns can't take recipients, so they aren't offered.
	equal(t, cs, []Campaign{{ID: "42", Name: "Q1 founders", Status: "active"}, {ID: "8", Name: "On hold", Status: "paused"}})
	equal(t, f.calls[0].header.Get("Authorization"), "Bearer ms-key")
	equal(t, f.calls[0].url.Query().Get("perPage"), "100")
	equal(t, f.calls[1].url.Query().Get("nextToken"), "p2")

	f.calls = nil
	var progress []int
	res := timed(t, "pushing 150 leads to Mailshake", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "mailshake", "ms-key", "42", leads(150), func(done int) { progress = append(progress, done) })
	})
	equal(t, res, Result{Sent: 150, Added: 146, Already: 1, Refused: 3, Problems: []Problem{
		{Email: "person3@acme.example", Reason: "Mailshake: invalid email"},
		{Email: "person2@acme.example", Reason: "Mailshake: unsubscribed"},
		{Email: "person149@acme.example", Reason: "Mailshake: over the account's recipient limit"},
	}})
	equal(t, adds, 2)
	equal(t, progress, []int{100, 150})
	add := f.calls[0]
	equal(t, add.method, "POST")
	if !strings.HasPrefix(add.header.Get("Idempotency-Key"), "dust-") {
		t.Fatalf("an add carries an Idempotency-Key, so a retry after a rate limit can't add twice: %q", add.header.Get("Idempotency-Key"))
	}
	body := add.body.(map[string]any)
	equal[any](t, body["campaignID"], float64(42))
	equal[any](t, body["truncateExtraFields"], false)
	equal[any](t, body["addresses"].([]any)[0], map[string]any{"emailAddress": "person0@acme.example", "fullName": "Person0 Example",
		"linkedInUrl": "https://www.linkedin.com/in/p0", "account": "Acme",
		"fields": map[string]any{"title": "VP Sales", "website": "https://www.acme.example", "opener": "Loved your talk, Person0"}})
	equal(t, len(body["addresses"].([]any)), 100)

	if err := CheckCampaign("mailshake", "cam_1"); err == nil {
		t.Fatal("a Mailshake campaign id is a number")
	}
	equal(t, CampaignWord("mailshake"), "campaign")
}

func TestMailshakeErrors(t *testing.T) {
	refuse := func(status int, body string) error {
		f := &fake{routes: map[string]func(c call) (int, string){
			"api.mailshake.com/2017-04-01/recipients/add": func(call) (int, string) { return status, body },
		}}
		_, err := Push(context.Background(), f.pc(), "mailshake", "ms-key", "42", leads(2), func(int) {})
		return err
	}
	for _, c := range []struct {
		status     int
		body, want string
	}{
		{401, `{"code":"invalid_api_key","error":"Invalid api key"}`, "Mailshake: API key rejected"},
		{400, `{"code":"exceeds_monthly_recipients","error":"You've added the maximum number of recipients this month"}`, "Mailshake: You've added the maximum number of recipients this month"},
		{400, `{"code":"not_found","error":"Campaign not found"}`, "Mailshake: Campaign not found"},
	} {
		err := refuse(c.status, c.body)
		if err == nil || err.Error() != c.want {
			t.Fatalf("HTTP %d: want %q, got %v", c.status, c.want, err)
		}
	}

	// An import that never finishes is reported, not counted as added.
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.mailshake.com/2017-04-01/recipients/add-status": func(call) (int, string) { return 200, `{"isFinished":false}` },
		"api.mailshake.com/2017-04-01/recipients/add":        func(call) (int, string) { return 200, `{"invalidEmails":[],"checkStatusID":5}` },
	}}
	res, err := Push(context.Background(), f.pc(), "mailshake", "ms-key", "42", leads(2), func(int) {})
	if err == nil || !strings.Contains(err.Error(), "still adding") {
		t.Fatalf("want a still-adding error, got %v", err)
	}
	equal(t, res.Added, 0)
}

func TestMailshakeNothingToImport(t *testing.T) {
	// Every address was invalid: Mailshake has nothing to import and no status to ask about.
	f := &fake{routes: map[string]func(c call) (int, string){
		"api.mailshake.com/2017-04-01/recipients/add": func(call) (int, string) {
			return 200, `{"invalidEmails":["person0@acme.example","person1@acme.example"],"isEmpty":true,"checkStatusID":null}`
		},
	}}
	res := timed(t, "an empty Mailshake import", testutil.ColdCall, func() (Result, error) {
		return Push(context.Background(), f.pc(), "mailshake", "ms-key", "42", leads(2), func(int) {})
	})
	equal(t, res, Result{Sent: 2, Refused: 2, Problems: []Problem{
		{Email: "person0@acme.example", Reason: "Mailshake: invalid email"},
		{Email: "person1@acme.example", Reason: "Mailshake: invalid email"},
	}})
	equal(t, len(f.calls), 1)
}
