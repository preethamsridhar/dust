package core

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestEUProviders(t *testing.T) {
	person := map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "acme.example"}
	linkedin := map[string]string{"linkedin_url": "https://www.linkedin.com/in/ada-lovelace-example"}

	const submit = "https://api.dropcontact.com/v1/enrich/all"
	const poll = submit + "/req_1"
	dk := map[string]string{"dropcontact": "dk"}
	accepted := reply{body: `{"credits_left":100,"request_id":"req_1","error":false,"success":true}`}
	notReady := reply{body: `{"error":false,"reason":"Request not ready yet, try again in 30 seconds","success":false}`}
	ready := func(record string) reply {
		return reply{body: `{"error":false,"success":true,"credits_left":99,"data":[` + record + `]}`}
	}
	nominative := `{"email":[{"email":"ada@acme.example","qualification":"nominative@pro"}]}`
	drop := func(pollReplies ...reply) *pfake {
		return newFake(dk, map[string][]reply{submit: one(accepted), poll: pollReplies})
	}

	t.Run("dropcontact > submits, polls until ready and returns a nominative email, key in X-Access-Token", func(t *testing.T) {
		f := drop(notReady, notReady, ready(nominative))
		res := timedRun(t, "dropcontact with recorded waits", func() ProviderResult { return mustRun(t, f, "dropcontact", "work_email", person) })
		equal(t, res, result(map[string]string{"email": "ada@acme.example", "email_status": "valid"}, fp(90), 1))
		equal(t, [2]string{f.calls[0].url, f.calls[0].method}, [2]string{submit, "POST"})
		equal(t, f.calls[0].header.Get("X-Access-Token"), "dk")
		equal(t, f.calls[0].body.Text(), `{"data":[{"first_name":"Ada","last_name":"Lovelace","website":"acme.example"}],"language":"en"}`)
		var polls []string
		for _, c := range f.calls[1:] {
			polls = append(polls, c.url)
		}
		equal(t, polls, []string{poll, poll, poll})
		equal(t, f.calls[1].header.Get("X-Access-Token"), "dk")
		for _, c := range f.calls {
			if strings.Contains(c.url, "dk") {
				t.Fatal(c.url)
			}
		}
		// It waits before each poll and backs off, without hammering the API.
		equal(t, len(f.sleeps), 3)
		if f.sleeps[0] < 2*time.Second || f.sleeps[2] <= f.sleeps[0] {
			t.Fatal(f.sleeps)
		}
	})
	t.Run("dropcontact > a miss is free, and non-personal emails don't count as a work email", func(t *testing.T) {
		run := func(record string) ProviderResult {
			return mustRun(t, drop(ready(record)), "dropcontact", "work_email", person)
		}
		for _, rec := range []string{
			`{"first_name":"Ada"}`,
			`{"email":[{"email":"hello@acme.example","qualification":"generic@pro"}]}`,
			`{"email":[{"email":"ada@gmail.example","qualification":"nominative@perso"}]}`,
			`{"email":[{"email":"ada@acme.example","qualification":"Do_Not_Contact@pro"}]}`,
		} {
			equal(t, run(rec), result(noFields, nil, 0))
		}
		// A catch-all domain can't be checked: kept, but below the bar, so a better answer wins.
		c := run(`{"email":[{"email":"ada@acme.example","qualification":"catch-all@pro"}]}`)
		equal(t, c.Fields, map[string]string{"email": "ada@acme.example", "email_status": "accept_all"})
		if *c.Confidence >= Recipes["work_email"].MinConfidence {
			t.Fatal(*c.Confidence)
		}
	})
	t.Run("dropcontact > finds a mobile number from a LinkedIn URL", func(t *testing.T) {
		f := drop(ready(`{"mobile_phone":"+33 6 12 34 56 78","phone":"+33 1 23 45 67 89"}`))
		// `phone` is the company switchboard, so only `mobile_phone` answers this.
		equal(t, mustRun(t, f, "dropcontact", "phone_number", linkedin), result(map[string]string{"phone": "+33 6 12 34 56 78", "phone_type": "Mobile"}, nil, 0))
		equal(t, f.calls[0].body.Get("data").Vals[0].Get("linkedin").Str, linkedin["linkedin_url"])
		equal(t, mustRun(t, drop(ready(`{"phone":"+33 1 23 45 67 89"}`)), "dropcontact", "phone_number", linkedin).Fields, noFields)
	})
	t.Run("dropcontact > enriches a person: title, LinkedIn, email and company", func(t *testing.T) {
		f := drop(ready(`{"job":"Head of Engineering","linkedin":"www.linkedin.com/in/ada-lovelace-example","company":"Acme","email":[{"email":"ada@acme.example","qualification":"nominative@pro"}]}`))
		res := mustRun(t, f, "dropcontact", "person_profile", person)
		equal(t, res.Fields, map[string]string{"title": "Head of Engineering", "linkedin_url": "https://www.linkedin.com/in/ada-lovelace-example",
			"email": "ada@acme.example", "company_name": "Acme"})
		equal(t, res.Credits, 1.0)
	})
	t.Run("dropcontact > verifies an email from its qualification (always one credit)", func(t *testing.T) {
		run := func(q string) ProviderResult {
			return mustRun(t, drop(ready(`{"email":[{"email":"ada@acme.example","qualification":"`+q+`"}]}`)),
				"dropcontact", "verify_email", map[string]string{"email": "ada@acme.example"})
		}
		equal(t, run("nominative@pro"), result(map[string]string{"status": "valid"}, fp(90), 1))
		for q, want := range map[string]string{"catch-all@pro": "accept_all", "invalid@pro": "invalid", "nominative@disposable": "disposable", "nominative@invalid domain": "invalid"} {
			equal(t, run(q).Fields, map[string]string{"status": want})
		}
	})
	t.Run("dropcontact > gives up after about two minutes without charging again", func(t *testing.T) {
		f := drop(notReady)
		_, err := f.run("dropcontact", "work_email", person)
		if pe := wantErr(t, err, "still working"); pe.Retryable {
			t.Fatal("must not be retried")
		}
		equal(t, f.posts(), 1)
		var waited time.Duration
		for _, s := range f.sleeps {
			waited += s
		}
		if waited < 110*time.Second || waited > 130*time.Second {
			t.Fatal(waited)
		}
	})
	t.Run("dropcontact > rides out a failed poll without submitting (and paying) again", func(t *testing.T) {
		f := drop(reply{status: 503, body: ""}, ready(nominative))
		equal(t, mustRun(t, f, "dropcontact", "work_email", person).Fields["email"], "ada@acme.example")
		equal(t, f.posts(), 1)
	})
	t.Run("dropcontact > explains errors: bad key, no credits, bad request", func(t *testing.T) {
		run := func(r reply) error {
			_, err := newFake(dk, map[string][]reply{submit: one(r)}).run("dropcontact", "work_email", person)
			return err
		}
		wantErr(t, run(reply{status: 401, body: `{"error":true,"reason":"invalid-api-key"}`}), "API key rejected")
		wantErr(t, run(reply{status: 403, body: `{"error":true,"detail":"You submitted 1 valid items but only have 0 credits left"}`}), "out of credits")
		wantErr(t, run(reply{status: 403, body: `{"error":true,"reason":"Sorry, you must contact the support to enable your API access!"}`}), "API access")
		wantErr(t, run(reply{status: 200, body: `{"error":true,"success":false,"reason":"Missing data in JSON"}`}), "Missing data")
	})
	t.Run("dropcontact > stops waiting as soon as the run is cancelled", func(t *testing.T) {
		f := drop(notReady)
		pc := f.pc()
		pc.Sleep = func(context.Context, time.Duration) error { f.cancel(); return nil }
		start := time.Now()
		_, err := Providers["dropcontact"].Run(f.ctx, "work_email", person, pc)
		testutil.Within(t, "stop", time.Since(start), testutil.ColdCall)
		if err == nil {
			t.Fatal("want an error")
		}
	})

	const lushaURL = "https://api.lusha.com/v3/contacts/search-and-enrich"
	lk := map[string]string{"lusha": "lk"}
	// lres wraps a result's members (without braces) and the billing object.
	lres := func(members, billing string) []reply {
		if billing == "" {
			billing = `{"creditsCharged":6}`
		}
		return ok(`{"requestId":"r1","results":[{"clientReferenceId":"1",` + members + `}],"billing":` + billing + `}`)
	}
	t.Run("lusha > finds a phone from a LinkedIn URL, preferring mobile, key in the api_key header", func(t *testing.T) {
		f := newFake(lk, map[string][]reply{lushaURL: lres(`"phones":[{"number":"+33123456789","type":"work"},{"number":"+33612345678","type":"mobile"},{"number":"+33698765432","type":"direct"}]`, "")})
		res := timedRun(t, "lusha", func() ProviderResult { return mustRun(t, f, "lusha", "phone_number", linkedin) })
		equal(t, res, result(map[string]string{"phone": "+33612345678", "phone_type": "Mobile"}, nil, 6))
		equal(t, [2]string{f.calls[0].url, f.calls[0].method}, [2]string{lushaURL, "POST"})
		equal(t, f.calls[0].header.Get("api_key"), "lk")
		equal(t, f.calls[0].body.Text(), `{"contacts":[{"clientReferenceId":"1","linkedinUrl":"https://www.linkedin.com/in/ada-lovelace-example"}],"reveal":["phones"]}`)
	})
	t.Run("lusha > skips numbers marked do-not-call", func(t *testing.T) {
		f := newFake(lk, map[string][]reply{lushaURL: lres(`"phones":[{"number":"+33612345678","type":"mobile","doNotCall":true},{"number":"+33698765432","type":"direct"}]`, "")})
		equal(t, mustRun(t, f, "lusha", "phone_number", linkedin).Fields, map[string]string{"phone": "+33698765432", "phone_type": "Direct"})
		dnc := newFake(lk, map[string][]reply{lushaURL: lres(`"phones":[{"number":"+33612345678","type":"mobile","doNotCall":true}]`, "{}")})
		equal(t, mustRun(t, dnc, "lusha", "phone_number", linkedin).Fields, noFields)
	})
	t.Run("lusha > finds a work email by name and company domain", func(t *testing.T) {
		f := newFake(lk, map[string][]reply{lushaURL: lres(`"emails":[{"email":"ada@home.example","type":"private"},{"email":"ada@acme.example","type":"work"}]`, `{"creditsCharged":2}`)})
		equal(t, mustRun(t, f, "lusha", "work_email", person), result(map[string]string{"email": "ada@acme.example", "email_status": "unverified"}, nil, 2))
		equal(t, f.calls[0].body.Text(), `{"contacts":[{"clientReferenceId":"1","firstName":"Ada","lastName":"Lovelace","companyDomain":"acme.example"}],"reveal":["emails"]}`)
	})
	t.Run("lusha > treats not found and compliance blocks as free misses; other failures as errors", func(t *testing.T) {
		run := func(members string) (ProviderResult, error) {
			return newFake(lk, map[string][]reply{lushaURL: lres(members, `{"creditsCharged":0}`)}).run("lusha", "phone_number", linkedin)
		}
		for _, m := range []string{`"error":{"code":"NOT_FOUND"}`, `"error":{"code":"COMPLIANCE_RESTRICTED"}`, `"phones":[]`} {
			res, err := run(m)
			if err != nil {
				t.Fatal(err)
			}
			equal(t, res, result(noFields, nil, 0))
		}
		_, err := run(`"error":{"code":"ENRICH_FAILED"}`)
		if pe := wantErr(t, err, "ENRICH_FAILED"); !pe.Retryable {
			t.Fatal("want retryable")
		}
		run2 := func(r reply) error {
			_, err := newFake(lk, map[string][]reply{lushaURL: one(r)}).run("lusha", "phone_number", linkedin)
			return err
		}
		wantErr(t, run2(reply{status: 401, body: `{"statusCode":401,"message":"Unauthorized","errors":[]}`}), "API key rejected")
		wantErr(t, run2(reply{status: 402, body: `{"statusCode":402,"message":"Payment required","errors":[]}`}), "out of credits")
		wantErr(t, run2(reply{status: 429, body: `{"statusCode":429,"message":"Too Many Requests","errors":[]}`}), "rate limited")
	})

	const bwURL = "https://api.builtwith.com/v27/api.json"
	bk := map[string]string{"builtwith": "bk"}
	tech := func(name string, confidence int) string {
		return `{"Name":"` + name + `","Tag":"x","Categories":[],"FirstDetected":1,"LastDetected":2,"IsPremium":"No","confidence":` + strconv.Itoa(confidence) + `}`
	}
	t.Run("builtwith > lists live technologies across every path, deduplicated and sorted; key in a header", func(t *testing.T) {
		body := `{"Results":[{"Lookup":"acme.example","Result":{"Paths":[` +
			`{"Domain":"acme.example","Technologies":[` + tech("Stripe", 1) + "," + tech("HubSpot", 1) + "," + tech("Google Tag Manager", 1) + `]},` +
			`{"Domain":"acme.example","SubDomain":"docs","Technologies":[` + tech("HubSpot", 1) + "," + tech("Algolia", 1) + "," + tech("Unsure", 0) + `]}` +
			`]}}],"Errors":[]}`
		f := newFake(bk, map[string][]reply{bwURL: ok(body)})
		res := timedRun(t, "builtwith", func() ProviderResult {
			return mustRun(t, f, "builtwith", "tech_stack", map[string]string{"domain": "https://www.acme.example/pricing"})
		})
		equal(t, res, result(map[string]string{"technologies": "Algolia, Google Tag Manager, HubSpot, Stripe"}, fp(90), 1))
		u, _ := url.Parse(f.calls[0].url)
		q := u.Query()
		equal(t, [3]any{q.Get("LOOKUP"), q.Get("LIVEONLY"), q.Has("KEY")}, [3]any{"acme.example", "yes", false})
		equal(t, f.calls[0].header.Get("Authorization"), "API bk")
	})
	t.Run("builtwith > maps BuiltWith's error codes", func(t *testing.T) {
		run := func(code string) (ProviderResult, error) {
			return newFake(bk, map[string][]reply{bwURL: ok(`{"Results":[],"Errors":[{"Lookup":null,"Code":` + code + `,"Message":"msg"}]}`)}).
				run("builtwith", "tech_stack", map[string]string{"domain": "acme.example"})
		}
		_, err := run("-2")
		wantErr(t, err, "API key rejected")
		_, err = run("-3")
		wantErr(t, err, "out of credits")
		res, err := run("-8")
		if err != nil {
			t.Fatal(err)
		}
		equal(t, res, result(noFields, nil, 0))
		_, err = run("-99")
		if pe := wantErr(t, err, "internal"); !pe.Retryable {
			t.Fatal("want retryable")
		}
	})
	t.Run("builtwith > an empty result is a miss that still used the lookup", func(t *testing.T) {
		f := newFake(bk, map[string][]reply{bwURL: ok(`{"Results":[{"Lookup":"acme.example","Result":{"Paths":[]}}],"Errors":[]}`)})
		equal(t, mustRun(t, f, "builtwith", "tech_stack", map[string]string{"domain": "acme.example"}), result(noFields, nil, 1))
	})

	t.Run("default waterfalls with the new providers > phone numbers try Lusha and Dropcontact for European coverage", func(t *testing.T) {
		equal(t, Recipes["phone_number"].DefaultProviders, []string{"findymail", "prospeo", "leadmagic", "lusha", "rocketreach", "datagma", "dropcontact"})
		w := Recipes["work_email"].DefaultProviders
		if !slices.Contains(w, "dropcontact") || !slices.Contains(w, "lusha") {
			t.Fatal(w)
		}
		equal(t, w[len(w)-1], "pattern")
	})
	t.Run("default waterfalls with the new providers > tech stack asks BuiltWith first when it has a key, and the free scan otherwise", func(t *testing.T) {
		equal(t, Recipes["tech_stack"].DefaultProviders, []string{"builtwith", "website", "apollo"})
		f := newFake(map[string]string{}, map[string][]reply{"https://": one(reply{body: `<html><script src="https://js.stripe.com/v3"></script></html>`, ctype: "text/html"})})
		start := time.Now()
		res := RunWaterfall(context.Background(), WaterfallOptions{Recipe: "tech_stack", Output: "technologies", Input: map[string]string{"domain": "acme.example"},
			Providers: Recipes["tech_stack"].DefaultProviders, PC: f.pc()})
		testutil.Within(t, "waterfall", time.Since(start), 200*time.Millisecond)
		equal(t, res.Provider, "website")
		a := res.Attempts[0]
		equal(t, [3]string{a.Provider, a.Outcome, a.Note}, [3]string{"builtwith", "skipped", "no API key"})
	})
}
