package core

import (
	"net/url"
	"testing"
)

// NeverBounce, from its API docs: GET v4.2/single/check with the key in the query; errors come back
// as HTTP 200 with a status other than "success".
func TestNeverBounce(t *testing.T) {
	const check = "https://api.neverbounce.com/v4.2/single/check"
	nk := map[string]string{"neverbounce": "nb-key"}
	email := map[string]string{"email": "ada+news@acme.example"}
	ans := func(result string, paid int) string {
		return `{"status":"success","result":"` + result + `","flags":["has_dns","has_dns_mx"],"suggested_correction":"","execution_time":499,
"credits_info":{"paid_credits_used":` + string(rune('0'+paid)) + `,"free_credits_used":0,"paid_credits_remaining":9950,"free_credits_remaining":0}}`
	}

	t.Run("neverbounce > verifies an email with the key in the query, and counts the credits it says it used", func(t *testing.T) {
		f := newFake(nk, map[string][]reply{check: ok(ans("valid", 1))})
		res := timedRun(t, "neverbounce", func() ProviderResult { return mustRun(t, f, "neverbounce", "verify_email", email) })
		equal(t, res, result(map[string]string{"status": "valid"}, fp(95), 1))
		u, _ := url.Parse(f.calls[0].url)
		equal(t, f.calls[0].method, "GET")
		equal(t, []string{u.Query().Get("key"), u.Query().Get("email"), u.Query().Get("credits_info"), u.Query().Get("timeout")},
			[]string{"nb-key", "ada+news@acme.example", "1", "10"})
	})
	t.Run("neverbounce > maps its results onto the ones the other verifiers use", func(t *testing.T) {
		for _, c := range []struct {
			result, want string
			confidence   float64
		}{{"invalid", "invalid", 95}, {"disposable", "disposable", 90}, {"catchall", "accept_all", 45}} {
			f := newFake(nk, map[string][]reply{check: ok(ans(c.result, 1))})
			equal(t, mustRun(t, f, "neverbounce", "verify_email", email), result(map[string]string{"status": c.want}, fp(c.confidence), 1))
		}
	})
	t.Run("neverbounce > unknown is no answer, so the next verifier gets a go", func(t *testing.T) {
		f := newFake(nk, map[string][]reply{check: ok(ans("unknown", 0))})
		equal(t, mustRun(t, f, "neverbounce", "verify_email", email), result(noFields, nil, 0))
	})
	t.Run("neverbounce > failures arrive as HTTP 200 with a status", func(t *testing.T) {
		run := func(body string) error {
			_, err := newFake(nk, map[string][]reply{check: ok(body)}).run("neverbounce", "verify_email", email)
			return err
		}
		wantErr(t, run(`{"status":"auth_failure","message":"Invalid API key","execution_time":3}`), "API key rejected")
		if pe := wantErr(t, run(`{"status":"throttle_triggered","message":"Slow down","execution_time":3}`), "rate limited"); !pe.Retryable {
			t.Fatal("a throttle is retried")
		}
		if pe := wantErr(t, run(`{"status":"temp_unavail","message":"Partial outage","execution_time":3}`), "NeverBounce: Partial outage"); !pe.Retryable {
			t.Fatal("a temporary outage is retried")
		}
		wantErr(t, run(`{"status":"general_failure","message":"Missing required parameter 'email'","execution_time":5}`), "NeverBounce: Missing required parameter 'email'")
	})
}
