package core

import (
	"net/url"
	"testing"
	"time"
)

// RocketReach, from its API docs (docs.rocketreach.co): GET person/lookup with the key in
// Api-Key; a lookup that isn't complete is polled through person/checkStatus?ids=.
func TestRocketReach(t *testing.T) {
	const lookup = "https://api.rocketreach.co/api/v2/person/lookup"
	const status = "https://api.rocketreach.co/api/v2/person/checkStatus"
	rk := map[string]string{"rocketreach": "rr-key"}
	in := map[string]string{"linkedin_url": "https://www.linkedin.com/in/ada-example"}
	phones := `"phones":[{"number":"+1 415-555-0100","e164":"+14155550100","type":"other","grade":"B","recommended":false},` +
		`{"number":"+1 415-555-0142","e164":"+14155550142","type":"mobile","grade":"A","recommended":true},` +
		`{"number":"+1 415-555-0177","e164":"+14155550177","type":"direct dial","grade":"A-","recommended":false}]`
	complete := `{"id":5244,"status":"complete","name":"Ada Lovelace",` + phones + `}`
	searching := `{"id":5244,"status":"searching","name":"Ada Lovelace"}`

	t.Run("rocketreach > looks a person up by LinkedIn URL and returns their best mobile", func(t *testing.T) {
		f := newFake(rk, map[string][]reply{lookup: ok(complete)})
		res := timedRun(t, "rocketreach", func() ProviderResult { return mustRun(t, f, "rocketreach", "phone_number", in) })
		equal(t, res, result(map[string]string{"phone": "+14155550142", "phone_type": "Mobile"}, fp(90), 1))
		equal(t, f.calls[0].header.Get("Api-Key"), "rr-key")
		u, _ := url.Parse(f.calls[0].url)
		equal(t, u.Query().Get("linkedin_url"), "https://www.linkedin.com/in/ada-example")
		equal(t, u.Query().Get("api_key"), "")
	})
	t.Run("rocketreach > polls checkStatus until the lookup is complete", func(t *testing.T) {
		f := newFake(rk, map[string][]reply{lookup: ok(searching), status: {{body: `[` + searching + `]`}, {body: `[` + complete + `]`}}})
		res := mustRun(t, f, "rocketreach", "phone_number", in)
		equal(t, res.Fields["phone"], "+14155550142")
		equal(t, len(f.calls), 3)
		u, _ := url.Parse(f.calls[1].url)
		equal(t, u.Path, "/api/v2/person/checkStatus")
		equal(t, u.Query().Get("ids"), "5244")
		equal(t, len(f.sleeps), 2)
		if f.sleeps[0] < time.Second {
			t.Fatal(f.sleeps)
		}
	})
	t.Run("rocketreach > a direct dial when there's no mobile, and the grade sets the confidence", func(t *testing.T) {
		body := `{"id":1,"status":"complete","phones":[{"e164":"+14155550177","type":"direct dial","grade":"A-"},{"e164":"+14155550100","type":"other","grade":"A"}]}`
		res := mustRun(t, newFake(rk, map[string][]reply{lookup: ok(body)}), "rocketreach", "phone_number", in)
		equal(t, res, result(map[string]string{"phone": "+14155550177", "phone_type": "Direct dial"}, fp(75), 1))
	})
	t.Run("rocketreach > no phones, a failed lookup or an unknown person is a free miss", func(t *testing.T) {
		for _, r := range []reply{
			{body: `{"id":1,"status":"complete","phones":[]}`},
			{body: `{"id":1,"status":"failed"}`},
			{status: 404, body: `{"detail":"Not found."}`},
		} {
			equal(t, mustRun(t, newFake(rk, map[string][]reply{lookup: one(r)}), "rocketreach", "phone_number", in), result(noFields, nil, 0))
		}
	})
	t.Run("rocketreach > gives up after about two minutes without looking up again", func(t *testing.T) {
		f := newFake(rk, map[string][]reply{lookup: ok(searching), status: ok(`[` + searching + `]`)})
		_, err := f.run("rocketreach", "phone_number", in)
		wantErr(t, err, "RocketReach is still working on it after 2 minutes")
		var total time.Duration
		for _, s := range f.sleeps {
			total += s
		}
		if total < 100*time.Second || total > 150*time.Second {
			t.Fatal(total)
		}
		n := 0
		for _, c := range f.calls {
			if u, _ := url.Parse(c.url); u.Path == "/api/v2/person/lookup" {
				n++
			}
		}
		equal(t, n, 1)
	})
	t.Run("rocketreach > says why it refused", func(t *testing.T) {
		for _, c := range []struct {
			r    reply
			want string
		}{
			{reply{status: 401, body: `{"status":401,"message":"Invalid API Key"}`}, "API key rejected"},
			{reply{status: 402, body: `{"detail":"You have no lookup credits remaining."}`}, "out of credits"},
			// Its docs also say running out of lookup credits can come back as 403.
			{reply{status: 403, body: `{"detail":"You are out of lookup credits."}`}, "out of credits"},
			{reply{status: 403, body: `{"detail":"Your plan does not include API access."}`}, "RocketReach: Your plan does not include API access."},
			{reply{status: 400, body: `{"detail":"Invalid linkedin_url."}`}, "RocketReach: Invalid linkedin_url."},
		} {
			_, err := newFake(rk, map[string][]reply{lookup: one(c.r)}).run("rocketreach", "phone_number", in)
			wantErr(t, err, c.want)
		}
	})
}
