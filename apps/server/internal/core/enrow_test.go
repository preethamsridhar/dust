package core

import (
	"testing"
	"time"
)

// Enrow, from its API docs (docs.enrow.io): POST email/find/single starts a search, and
// GET email/find/single?id= is polled (202 "ongoing") until it is done.
func TestEnrow(t *testing.T) {
	const find = "https://api.enrow.io/email/find/single"
	const poll = find + "?id="
	ek := map[string]string{"enrow": "en-key"}
	person := map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "acme.example"}
	started := reply{body: `{"message":"Single search operating","id":"srch_1","credits_used":1}`}
	ongoing := reply{status: 202, body: `{"qualification":"ongoing"}`}
	enrow := func(launch reply, results ...reply) *pfake {
		return newFake(ek, map[string][]reply{find: one(launch), poll: results})
	}

	t.Run("enrow > starts a search, polls until it is done, and returns the verified email", func(t *testing.T) {
		f := enrow(started, ongoing, ongoing, reply{body: `{"email":"ada.lovelace@acme.example","qualification":"valid","credits_used":1,"info":{"company_domain":"acme.example","fullname":"Ada Lovelace"}}`})
		res := timedRun(t, "enrow with recorded waits", func() ProviderResult { return mustRun(t, f, "enrow", "work_email", person) })
		equal(t, res, result(map[string]string{"email": "ada.lovelace@acme.example", "email_status": "valid"}, fp(90), 1))
		equal(t, [2]string{f.calls[0].url, f.calls[0].method}, [2]string{find, "POST"})
		equal(t, f.calls[0].header.Get("x-api-key"), "en-key")
		equal(t, f.calls[0].body.Text(), `{"fullname":"Ada Lovelace","company_domain":"acme.example"}`)
		for _, c := range f.calls[1:] {
			equal(t, [2]string{c.url, c.method}, [2]string{poll + "srch_1", "GET"})
		}
		equal(t, len(f.calls), 4)
		// It waits before each poll, without hammering the API.
		equal(t, len(f.sleeps), 3)
		if f.sleeps[0] < time.Second || f.sleeps[2] < f.sleeps[0] {
			t.Fatal(f.sleeps)
		}
	})
	t.Run("enrow > a miss costs what Enrow says it cost, usually nothing", func(t *testing.T) {
		f := enrow(started, reply{body: `{"qualification":"invalid","credits_used":0}`})
		equal(t, mustRun(t, f, "enrow", "work_email", person), result(noFields, nil, 0))
		f = enrow(started, reply{body: `{"qualification":"invalid","credits_used":0.25}`})
		equal(t, mustRun(t, f, "enrow", "work_email", person), result(noFields, nil, 0.25))
	})
	t.Run("enrow > a blip while polling polls again instead of starting a second, paid search", func(t *testing.T) {
		f := enrow(started, reply{status: 503, body: `{}`}, reply{body: `{"email":"ada.lovelace@acme.example","qualification":"valid","credits_used":1}`})
		equal(t, mustRun(t, f, "enrow", "work_email", person).Fields["email"], "ada.lovelace@acme.example")
		equal(t, f.posts(), 1)
	})
	t.Run("enrow > gives up after about two minutes, without searching again", func(t *testing.T) {
		f := enrow(started, ongoing)
		_, err := f.run("enrow", "work_email", person)
		wantErr(t, err, "Enrow is still working on it after 2 minutes")
		var total time.Duration
		for _, s := range f.sleeps {
			total += s
		}
		if total < 100*time.Second || total > 150*time.Second {
			t.Fatal(total)
		}
		equal(t, f.posts(), 1)
	})
	t.Run("enrow > says why it refused", func(t *testing.T) {
		for _, c := range []struct {
			launch reply
			want   string
		}{
			{reply{status: 401, body: `{"message":"This apikey is not valid"}`}, "API key rejected"},
			{reply{status: 402, body: `{"reason":"insufficient_credits","success":false}`}, "out of credits"},
			{reply{status: 402, body: `{"reason":"quota_exceeded","success":false}`}, "out of credits"},
			{reply{status: 402, body: `{"reason":"subscription_paused","success":false}`}, "Enrow: your subscription is paused"},
			{reply{status: 403, body: `{"message":"This apikey has limited access and cannot use the Email Finder. Change its access at https://app.enrow.io/api"}`}, "this API key can't use the Email Finder"},
			{reply{status: 400, body: `{"message":"missing fullname"}`}, "Enrow: missing fullname"},
		} {
			_, err := enrow(c.launch).run("enrow", "work_email", person)
			wantErr(t, err, c.want)
		}
		// A failed payment on Enrow's side is worth another try.
		_, err := enrow(reply{status: 402, body: `{"reason":"transaction_failed","success":false}`}).run("enrow", "work_email", person)
		if pe := wantErr(t, err, "Enrow: the payment failed"); !pe.Retryable {
			t.Fatal("not retryable")
		}
	})
	t.Run("enrow > needs a name and a domain", func(t *testing.T) {
		f := enrow(started)
		res := mustRun(t, f, "enrow", "work_email", map[string]string{"first_name": "Ada", "last_name": "", "domain": "acme.example"})
		equal(t, res, result(noFields, nil, 0))
		equal(t, len(f.calls), 0)
	})
}
