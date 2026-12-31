package core

import (
	"net/url"
	"testing"
)

// Kickbox, from its official client libraries (kickboxio/kickbox-node): GET v2/verify with the key
// as "Authorization: token <key>".
func TestKickbox(t *testing.T) {
	const verify = "https://api.kickbox.com/v2/verify"
	kk := map[string]string{"kickbox": "kb-key"}
	email := map[string]string{"email": "ada+news@acme.example"}
	ans := func(result, reason string, acceptAll, disposable bool, sendex string) string {
		b := func(v bool) string {
			if v {
				return "true"
			}
			return "false"
		}
		return `{"result":"` + result + `","reason":"` + reason + `","role":false,"free":false,"disposable":` + b(disposable) + `,"accept_all":` + b(acceptAll) +
			`,"did_you_mean":null,"sendex":` + sendex + `,"email":"ada@acme.example","user":"ada","domain":"acme.example","success":true,"message":null}`
	}

	t.Run("kickbox > verifies an email with its token, the Sendex score as the confidence", func(t *testing.T) {
		f := newFake(kk, map[string][]reply{verify: ok(ans("deliverable", "accepted_email", false, false, "0.86"))})
		res := timedRun(t, "kickbox", func() ProviderResult { return mustRun(t, f, "kickbox", "verify_email", email) })
		equal(t, res, result(map[string]string{"status": "valid"}, fp(86), 1))
		equal(t, f.calls[0].header.Get("Authorization"), "token kb-key")
		u, _ := url.Parse(f.calls[0].url)
		equal(t, []string{u.Query().Get("email"), u.Query().Get("timeout")}, []string{"ada+news@acme.example", "10000"})
	})
	t.Run("kickbox > maps its results onto the ones the other verifiers use", func(t *testing.T) {
		for _, c := range []struct {
			body, want string
			confidence float64
		}{
			{ans("deliverable", "accepted_email", false, false, "0"), "valid", 95},
			{ans("undeliverable", "rejected_email", false, false, "0"), "invalid", 95},
			{ans("undeliverable", "invalid_domain", false, false, "0"), "invalid", 95},
			{ans("risky", "low_deliverability", true, false, "0.5"), "accept_all", 45},
			{ans("risky", "low_quality", false, true, "0.1"), "disposable", 90},
			{ans("risky", "low_quality", false, false, "0.3"), "risky", 50},
		} {
			f := newFake(kk, map[string][]reply{verify: ok(c.body)})
			equal(t, mustRun(t, f, "kickbox", "verify_email", email), result(map[string]string{"status": c.want}, fp(c.confidence), 1))
		}
	})
	t.Run("kickbox > unknown is no answer, so the next verifier gets a go", func(t *testing.T) {
		f := newFake(kk, map[string][]reply{verify: ok(ans("unknown", "no_connect", false, false, "0"))})
		equal(t, mustRun(t, f, "kickbox", "verify_email", email), result(noFields, nil, 0))
		f = newFake(kk, map[string][]reply{verify: ok(`{"success":false,"message":"Unexpected error"}`)})
		equal(t, mustRun(t, f, "kickbox", "verify_email", email), result(noFields, nil, 0))
	})
	t.Run("kickbox > says when the key is rejected", func(t *testing.T) {
		_, err := newFake(kk, map[string][]reply{verify: one(reply{status: 403, body: `{"success":false,"message":"Invalid API key"}`})}).run("kickbox", "verify_email", email)
		wantErr(t, err, "API key rejected")
	})
}
