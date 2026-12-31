package core

import (
	"net/url"
	"testing"
)

// Bouncer, from its API docs: GET v1.1/email/verify with the key in x-api-key.
func TestBouncer(t *testing.T) {
	const verify = "https://api.usebouncer.com/v1.1/email/verify"
	bk := map[string]string{"bouncer": "bn-key"}
	email := map[string]string{"email": "ada+news@acme.example"}
	ans := func(status, reason, acceptAll, disposable string, toxicity int) string {
		return `{"email":"ada@acme.example","status":"` + status + `","reason":"` + reason + `","domain":{"name":"acme.example","acceptAll":"` + acceptAll +
			`","disposable":"` + disposable + `","free":"no"},"account":{"role":"no","disabled":"no","fullMailbox":"no"},"score":88,"toxic":"unknown","toxicity":` + string(rune('0'+toxicity)) + `}`
	}

	t.Run("bouncer > verifies an email with x-api-key, its score as the confidence", func(t *testing.T) {
		f := newFake(bk, map[string][]reply{verify: ok(ans("deliverable", "accepted_email", "no", "no", 0))})
		res := timedRun(t, "bouncer", func() ProviderResult { return mustRun(t, f, "bouncer", "verify_email", email) })
		equal(t, res, result(map[string]string{"status": "valid"}, fp(88), 1))
		equal(t, f.calls[0].header.Get("x-api-key"), "bn-key")
		u, _ := url.Parse(f.calls[0].url)
		equal(t, []string{u.Query().Get("email"), u.Query().Get("timeout")}, []string{"ada+news@acme.example", "10"})
	})
	t.Run("bouncer > maps its statuses onto the ones the other verifiers use", func(t *testing.T) {
		for _, c := range []struct {
			body, want string
			confidence float64
		}{
			{ans("undeliverable", "rejected_email", "no", "no", 0), "invalid", 95},
			{ans("risky", "low_deliverability", "yes", "no", 0), "accept_all", 45},
			{ans("risky", "low_quality", "no", "yes", 0), "disposable", 90},
			{ans("risky", "low_deliverability", "no", "no", 0), "risky", 50},
			// Bouncer's guidance: don't send to toxicity 4 or 5, however deliverable.
			{ans("deliverable", "accepted_email", "no", "no", 5), "do_not_contact", 90},
			// An address that doesn't exist is invalid, toxic or not: that's the more useful answer.
			{ans("undeliverable", "rejected_email", "no", "no", 5), "invalid", 95},
		} {
			f := newFake(bk, map[string][]reply{verify: ok(c.body)})
			equal(t, mustRun(t, f, "bouncer", "verify_email", email), result(map[string]string{"status": c.want}, fp(c.confidence), 1))
		}
	})
	t.Run("bouncer > unknown is no answer, so the next verifier gets a go", func(t *testing.T) {
		f := newFake(bk, map[string][]reply{verify: ok(`{"email":"ada@acme.example","status":"unknown","reason":"timeout","domain":{"acceptAll":"unknown"}}`)})
		equal(t, mustRun(t, f, "bouncer", "verify_email", email), result(noFields, nil, 0))
	})
	t.Run("bouncer > says when the key is rejected or the credits ran out", func(t *testing.T) {
		_, err := newFake(bk, map[string][]reply{verify: one(reply{status: 401, body: `{"status":401,"error":"Unauthorized","message":"user not found"}`})}).run("bouncer", "verify_email", email)
		wantErr(t, err, "API key rejected")
		_, err = newFake(bk, map[string][]reply{verify: one(reply{status: 402, body: `{"status":"402","error":"Payment Required","message":"0 credits left"}`})}).run("bouncer", "verify_email", email)
		wantErr(t, err, "out of credits")
	})
}
