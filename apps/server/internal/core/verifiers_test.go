package core

import (
	"net/url"
	"slices"
	"testing"
)

func TestVerifiers(t *testing.T) {
	const validate = "https://api.zerobounce.net/v2/validate"
	zk := map[string]string{"zerobounce": "zb-key"}
	email := map[string]string{"email": "ada@acme.example"}
	verify := func(t *testing.T, r reply) (ProviderResult, *pfake, error) {
		t.Helper()
		f := newFake(zk, map[string][]reply{validate: one(r)})
		var err error
		res := timedRun(t, "zerobounce against a local fake", func() ProviderResult {
			out, e := f.run("zerobounce", "verify_email", email)
			err = e
			return out
		})
		return res, f, err
	}

	t.Run("zerobounce > verifies an email, key and address in the query, one credit", func(t *testing.T) {
		res, f, err := verify(t, reply{body: `{"address":"ada@acme.example","status":"valid","sub_status":""}`})
		if err != nil {
			t.Fatal(err)
		}
		equal(t, res, result(map[string]string{"status": "valid"}, fp(95), 1))
		u, _ := url.Parse(f.calls[0].url)
		q := u.Query()
		equal(t, []string{q.Get("api_key"), q.Get("email"), q.Get("ip_address")}, []string{"zb-key", "ada@acme.example", ""})
	})
	t.Run("zerobounce > maps its statuses onto the ones the other verifiers use", func(t *testing.T) {
		for _, c := range []struct {
			status, sub, want string
			confidence        float64
		}{
			{"invalid", "mailbox_not_found", "invalid", 95},
			{"catch-all", "", "accept_all", 45},
			{"do_not_mail", "disposable", "disposable", 90},
			{"do_not_mail", "role_based", "do_not_contact", 90},
			{"spamtrap", "", "do_not_contact", 90},
			{"abuse", "", "do_not_contact", 90},
		} {
			res, _, err := verify(t, reply{body: `{"status":"` + c.status + `","sub_status":"` + c.sub + `"}`})
			if err != nil {
				t.Fatal(err)
			}
			equal(t, res, result(map[string]string{"status": c.want}, fp(c.confidence), 1))
		}
	})
	t.Run("zerobounce > an unknown result is no answer, and free, so the waterfall moves on", func(t *testing.T) {
		res, _, err := verify(t, reply{body: `{"status":"unknown","sub_status":"greylisted"}`})
		if err != nil {
			t.Fatal(err)
		}
		equal(t, res, result(map[string]string{}, nil, 0))
	})
	t.Run("zerobounce > explains errors: one in the body, a rejected key, throttling", func(t *testing.T) {
		_, _, err := verify(t, reply{body: `{"error":"Invalid API key or your account ran out of credits"}`})
		wantErr(t, err, "ZeroBounce: Invalid API key or your account ran out of credits")
		_, _, err = verify(t, reply{status: 401, body: `{}`})
		wantErr(t, err, "API key rejected")
		_, _, err = verify(t, reply{status: 429, body: `{}`})
		if pe := wantErr(t, err, "rate limited"); !pe.Retryable {
			t.Fatal("a throttled check should be retried")
		}
	})
	t.Run("zerobounce > is the first paid verifier tried, after the free MX check", func(t *testing.T) {
		p := Providers["zerobounce"]
		if p == nil {
			t.Fatal("no zerobounce provider")
		}
		equal(t, p.Info().Recipes, []string{"verify_email"})
		if d := Recipes["verify_email"].DefaultProviders; !slices.Equal(d[:2], []string{"mx", "zerobounce"}) {
			t.Fatal(d)
		}
	})
}
