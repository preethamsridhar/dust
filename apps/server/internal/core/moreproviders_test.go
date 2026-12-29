package core

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestMoreProviders(t *testing.T) {
	person := map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "acme.example"}
	const prospeoURL = "https://api.prospeo.io/enrich-person"
	pk := map[string]string{"prospeo": "pk"}

	t.Run("prospeo > finds a work email from name and domain, key in the X-KEY header", func(t *testing.T) {
		f := newFake(pk, map[string][]reply{prospeoURL: ok(`{"error":false,"person":{"email":{"status":"VERIFIED","email":"ada@acme.example","revealed":true}}}`)})
		res := timedRun(t, "prospeo", func() ProviderResult { return mustRun(t, f, "prospeo", "work_email", person) })
		equal(t, res, result(map[string]string{"email": "ada@acme.example", "email_status": "valid"}, fp(90), 1))
		c := f.calls[0]
		equal(t, c.method, "POST")
		equal(t, c.header.Get("X-KEY"), "pk")
		d := c.body.Get("data")
		equal(t, []string{d.Get("first_name").Str, d.Get("last_name").Str, d.Get("company_website").Str}, []string{"Ada", "Lovelace", "acme.example"})
		if strings.Contains(c.url, "pk") {
			t.Fatal(c.url)
		}
	})
	t.Run("prospeo > treats NO_MATCH as a miss and explains other errors", func(t *testing.T) {
		run := func(code string) (ProviderResult, error) {
			return newFake(pk, map[string][]reply{prospeoURL: one(reply{status: 400, body: `{"error":true,"error_code":"` + code + `"}`})}).
				run("prospeo", "work_email", person)
		}
		res, err := run("NO_MATCH")
		if err != nil {
			t.Fatal(err)
		}
		equal(t, res, result(noFields, nil, 0))
		_, err = run("INSUFFICIENT_CREDITS")
		wantErr(t, err, "out of credits")
		_, err = run("INVALID_API_KEY")
		wantErr(t, err, "API key rejected")
		_, err = run("INVALID_DATAPOINTS")
		wantErr(t, err, "INVALID_DATAPOINTS")
	})
	t.Run("prospeo > finds a mobile from a LinkedIn URL, and ignores masked numbers", func(t *testing.T) {
		li := map[string]string{"linkedin_url": "https://www.linkedin.com/in/ada"}
		f := newFake(pk, map[string][]reply{prospeoURL: ok(`{"error":false,"person":{"mobile":{"status":"VERIFIED","mobile":"+1 415-555-0134","mobile_international":"+14155550134","revealed":true}}}`)})
		res := mustRun(t, f, "prospeo", "phone_number", li)
		equal(t, res.Fields["phone"], "+14155550134")
		equal(t, res.Credits, 10.0)
		b := f.calls[0].body
		equal(t, b.Get("enrich_mobile").Kind, byte('t'))
		equal(t, jget(b, "data", "linkedin_url").Str, li["linkedin_url"])
		masked := newFake(pk, map[string][]reply{prospeoURL: ok(`{"error":false,"person":{"mobile":{"status":"VERIFIED","mobile":"+1 415-5**-****","revealed":false}}}`)})
		equal(t, mustRun(t, masked, "prospeo", "phone_number", li).Fields, noFields)
	})

	fk := map[string]string{"findymail": "fk"}
	t.Run("findymail > finds an email by full name and domain with a Bearer key", func(t *testing.T) {
		f := newFake(fk, map[string][]reply{"https://app.findymail.com/api/search/name": ok(`{"contact":{"name":"Ada Lovelace","domain":"acme.example","email":"ada@acme.example"}}`)})
		res := timedRun(t, "findymail", func() ProviderResult { return mustRun(t, f, "findymail", "work_email", person) })
		equal(t, res, result(map[string]string{"email": "ada@acme.example", "email_status": "valid"}, fp(85), 1))
		equal(t, f.calls[0].header.Get("Authorization"), "Bearer fk")
		equal(t, f.calls[0].body.Text(), `{"name":"Ada Lovelace","domain":"acme.example"}`)
	})
	t.Run("findymail > treats a missing contact as a free miss", func(t *testing.T) {
		f := newFake(fk, map[string][]reply{"https://app.findymail.com/api/search/name": ok(`{"contact":null}`)})
		equal(t, mustRun(t, f, "findymail", "work_email", person), result(noFields, nil, 0))
	})
	t.Run("findymail > finds a phone from LinkedIn, and a null phone is a miss", func(t *testing.T) {
		li := map[string]string{"linkedin_url": "linkedin.com/in/ada"}
		hit := newFake(fk, map[string][]reply{"https://app.findymail.com/api/search/phone": ok(`{"phone":"+14155550134","line_type":"Mobile"}`)})
		equal(t, mustRun(t, hit, "findymail", "phone_number", li), result(map[string]string{"phone": "+14155550134", "phone_type": "Mobile"}, nil, 10))
		miss := newFake(fk, map[string][]reply{"https://app.findymail.com/api/search/phone": ok(`{"phone":null,"line_type":null}`)})
		equal(t, mustRun(t, miss, "findymail", "phone_number", li).Fields, noFields)
	})
	t.Run("findymail > verifies an email (a paid check either way)", func(t *testing.T) {
		yes := newFake(fk, map[string][]reply{"https://app.findymail.com/api/verify": ok(`{"email":"ada@acme.example","verified":true,"provider":"Google"}`)})
		equal(t, mustRun(t, yes, "findymail", "verify_email", map[string]string{"email": "ada@acme.example"}),
			result(map[string]string{"status": "valid"}, fp(90), 1))
		no := newFake(fk, map[string][]reply{"https://app.findymail.com/api/verify": ok(`{"email":"x@acme.example","verified":false}`)})
		equal(t, mustRun(t, no, "findymail", "verify_email", map[string]string{"email": "x@acme.example"}).Fields, map[string]string{"status": "invalid"})
	})
	t.Run("findymail > reports running out of credits", func(t *testing.T) {
		_, err := newFake(fk, map[string][]reply{"https://app.findymail.com": one(reply{status: 402, body: `{"error":"Not enough credits"}`})}).
			run("findymail", "work_email", person)
		wantErr(t, err, "out of credits")
	})

	org := `{"organization":{"name":"Acme Rockets","short_description":"Reusable rockets.","industry":"aviation & aerospace","estimated_num_employees":240,
"annual_revenue":52000000,"annual_revenue_printed":"52M","founded_year":2019,"total_funding":251200000,"total_funding_printed":"251.2M",
"latest_funding_stage":"Series C","latest_funding_round_date":"2026-10-01T00:00:00.000+00:00","city":"Austin","state":"Texas","country":"United States",
"linkedin_url":"http://www.linkedin.com/company/acme-rockets","twitter_url":"https://twitter.com/acme","technology_names":["Stripe","HubSpot","Next.js"]}}`
	const orgURL = "https://api.apollo.io/api/v1/organizations/enrich"
	ak := map[string]string{"apollo": "ak"}
	t.Run("apollo company enrichment > maps firmographics and funding from a domain", func(t *testing.T) {
		f := newFake(ak, map[string][]reply{orgURL: ok(org)})
		res := timedRun(t, "apollo company", func() ProviderResult {
			return mustRun(t, f, "apollo", "company_profile", map[string]string{"domain": "acme.example"})
		})
		equal(t, res.Fields, map[string]string{"name": "Acme Rockets", "description": "Reusable rockets.", "industry": "aviation & aerospace",
			"employee_count": "240", "revenue": "52M", "founded_year": "2019", "total_funding": "251.2M", "latest_funding_stage": "Series C",
			"latest_funding_date": "2026-10-01", "location": "Austin, Texas, United States", "linkedin_url": "http://www.linkedin.com/company/acme-rockets",
			"twitter_url": "https://twitter.com/acme", "technologies": "HubSpot, Next.js, Stripe"})
		equal(t, res.Credits, 1.0)
		equal(t, f.calls[0].method, "GET")
		equal(t, f.calls[0].url, "https://api.apollo.io/api/v1/organizations/enrich?domain=acme.example")
		equal(t, f.calls[0].header.Get("x-api-key"), "ak")
	})
	t.Run("apollo company enrichment > answers the tech-stack enrichment too", func(t *testing.T) {
		f := newFake(ak, map[string][]reply{orgURL: ok(org)})
		equal(t, mustRun(t, f, "apollo", "tech_stack", map[string]string{"domain": "acme.example"}).Fields["technologies"], "HubSpot, Next.js, Stripe")
	})
	t.Run("apollo company enrichment > treats an unknown domain as a miss", func(t *testing.T) {
		for _, body := range []string{`{"organization":null}`, `{"organization":{}}`, `{}`} {
			f := newFake(ak, map[string][]reply{orgURL: ok(body)})
			equal(t, mustRun(t, f, "apollo", "company_profile", map[string]string{"domain": "nope.example"}), result(noFields, nil, 0))
		}
	})

	page := `<html><head>
    <meta name="generator" content="WordPress 6.9">
    <script src="https://js.stripe.com/v3/"></script>
    <script src="//js.hs-scripts.com/123.js"></script>
    <script async src="https://www.googletagmanager.com/gtag/js?id=G-1"></script>
    <script src="https://widget.intercom.io/widget/abc"></script>
    <link rel="stylesheet" href="/wp-content/themes/x/style.css">
  </head><body>Hello</body></html>`
	hdr := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i+1 < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return h
	}
	t.Run("tech-stack detection > finds tools from scripts, links, meta tags and headers", func(t *testing.T) {
		equal(t, DetectTech(page, hdr("server", "cloudflare")), []string{"Cloudflare", "Google Analytics", "HubSpot", "Intercom", "Stripe", "WordPress"})
		equal(t, DetectTech(`<script id="__NEXT_DATA__">{}</script><script src="/_next/static/a.js"></script>`, hdr("x-vercel-id", "1")),
			[]string{"Next.js", "Vercel"})
	})
	t.Run("tech-stack detection > doesn't guess from ordinary words on the page", func(t *testing.T) {
		equal(t, DetectTech("<p>We love Stripe, HubSpot and WordPress. Pay with stripe.</p>", http.Header{}), []string{})
	})
	t.Run("tech-stack detection > the free website provider answers it without a key", func(t *testing.T) {
		f := newFake(nil, map[string][]reply{"https://acme.example/": one(reply{body: page, ctype: "text/html", header: map[string]string{"server": "cloudflare"}})})
		res := mustRun(t, f, "website", "tech_stack", map[string]string{"domain": "acme.example"})
		equal(t, res.Fields["technologies"], "Cloudflare, Google Analytics, HubSpot, Intercom, Stripe, WordPress")
		equal(t, res.Credits, 0.0)
	})
	t.Run("tech-stack detection > scans a 1 MB page in under 50 ms", func(t *testing.T) {
		big := page + strings.Repeat("<div>filler text</div>", 45_000)
		_, d := testutil.Fastest(3, func() []string { return DetectTech(big, http.Header{}) })
		testutil.Within(t, "scan a 1 MB page", d, 50*time.Millisecond)
	})

	names := func(r Recipe, outputs bool) []string {
		var out []string
		if outputs {
			for _, o := range r.Outputs {
				out = append(out, o.Name)
			}
		} else {
			for _, i := range r.Inputs {
				out = append(out, i.Name)
			}
		}
		return out
	}
	t.Run("recipes and providers fit together > has phone and tech-stack enrichments", func(t *testing.T) {
		equal(t, names(Recipes["phone_number"], false), []string{"linkedin_url"})
		equal(t, names(Recipes["tech_stack"], true), []string{"technologies"})
		have := "," + strings.Join(names(Recipes["company_profile"], true), ",") + ","
		for _, n := range []string{"revenue", "founded_year", "total_funding", "latest_funding_stage", "latest_funding_date", "location"} {
			if !strings.Contains(have, ","+n+",") {
				t.Fatalf("company_profile has no %s", n)
			}
		}
	})
	t.Run("recipes and providers fit together > every default waterfall only names providers that support it, free ones first", func(t *testing.T) {
		for _, r := range RecipeList {
			firstPaid, lastFree := -1, -1
			for i, id := range r.DefaultProviders {
				p, ok := Providers[id]
				if !ok || !p.Info().Supports(r.ID) {
					t.Fatalf("%s: %s", r.ID, id)
				}
				if p.Info().KeyEnv != "" && firstPaid < 0 {
					firstPaid = i
				}
				if p.Info().KeyEnv == "" {
					lastFree = i
				}
			}
			// Two deliberate exceptions: pattern guessing is a last resort, and BuiltWith is far deeper than the free scan.
			if r.ID != "work_email" && r.ID != "tech_stack" && !(lastFree < firstPaid || firstPaid == -1) {
				t.Fatalf("%s: a free provider comes after a paid one", r.ID)
			}
			answered := false
			for _, p := range ProviderList {
				answered = answered || p.Info().Supports(r.ID)
			}
			if !answered {
				t.Fatalf("nothing answers %s", r.ID)
			}
		}
	})
}
