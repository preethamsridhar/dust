package core

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const (
	sha = "97817c0c49994eb500ad0a5e7e2d8aed51977b26424d508f66e4e8887746a152"
	md5 = "8d935115b9ff4489f2d1f9249503cadf"
)

func TestEmailHash(t *testing.T) {
	t.Run("person from hashed email > accepts MD5 and SHA-256 hashes, in any case, with or without a prefix", func(t *testing.T) {
		got, d := testutil.Fastest(3, func() []string {
			var out []string
			for _, s := range []string{sha, " " + md5 + "\n", "97817C0C49994EB500AD0A5E7E2D8AED51977B26424D508F66E4E8887746A152", "sha256:" + sha, "ada@acme.example", "abc", md5 + "zz"} {
				h, ok := EmailHash(s)
				if !ok {
					h = "-"
				}
				out = append(out, h)
			}
			return out
		})
		testutil.Within(t, "checking 7 hashes", d, time.Millisecond)
		equal(t, got, []string{sha, md5, sha, sha, "-", "-", "-"})
	})
}

func TestHashedEmailRecipe(t *testing.T) {
	in := map[string]string{"email_hash": sha}
	r, found := Recipes["hashed_email"]
	if !found || r.DefaultProviders[0] != "pdl" || r.Inputs[0].Name != "email_hash" {
		t.Fatalf("%+v", r)
	}

	t.Run("person from hashed email > asks PDL by email_hash, and names the person", func(t *testing.T) {
		f := newFake(map[string]string{"pdl": "k"}, map[string][]reply{"https://api.peopledatalabs.com/v5/person/enrich": ok(
			`{"likelihood":9,"data":{"first_name":"ada","last_name":"lovelace","full_name":"ada lovelace","work_email":"ada@acme.example","job_title":"cto","job_company_name":"acme","job_company_website":"acme.example","linkedin_url":"linkedin.com/in/ada"}}`)})
		res := timedRun(t, "pdl hashed email", func() ProviderResult { return mustRun(t, f, "pdl", "hashed_email", in) })
		equal(t, res.Fields, map[string]string{"first_name": "Ada", "last_name": "Lovelace", "email": "ada@acme.example", "title": "cto",
			"company_name": "acme", "company_domain": "acme.example", "linkedin_url": "https://linkedin.com/in/ada"})
		equal(t, res.Confidence, fp(90))
		equal(t, f.calls[0].url, "https://api.peopledatalabs.com/v5/person/enrich?email_hash="+sha+"&min_likelihood=2")
	})
	t.Run("person from hashed email > asks Apollo by hashed_email", func(t *testing.T) {
		f := newFake(map[string]string{"apollo": "k"}, map[string][]reply{"https://api.apollo.io/api/v1/people/match": ok(
			`{"person":{"first_name":"Ada","last_name":"Lovelace","email":"ada@acme.example","email_status":"verified","title":"CTO","organization":{"name":"Acme","primary_domain":"acme.example"}}}`)})
		res := timedRun(t, "apollo hashed email", func() ProviderResult {
			return mustRun(t, f, "apollo", "hashed_email", map[string]string{"email_hash": md5})
		})
		equal(t, res.Fields, map[string]string{"first_name": "Ada", "last_name": "Lovelace", "email": "ada@acme.example", "email_status": "verified", "title": "CTO", "company_name": "Acme", "company_domain": "acme.example"})
		equal(t, f.calls[0].url, "https://api.apollo.io/api/v1/people/match?hashed_email="+md5)
	})
	t.Run("person from hashed email > refuses anything that isn't a hash before sending a request", func(t *testing.T) {
		f := newFake(map[string]string{"pdl": "k", "apollo": "k"}, nil)
		for _, p := range []string{"pdl", "apollo"} {
			_, err := f.run(p, "hashed_email", map[string]string{"email_hash": "ada@acme.example"})
			wantErr(t, err, "isn't an MD5 or SHA-256 email hash")
		}
		equal(t, len(f.calls), 0)
	})
}

func TestWaterfallSaysWhyEveryProviderFailed(t *testing.T) {
	t.Run("a waterfall where every provider fails > says the reason when they all give the same one", func(t *testing.T) {
		f := newFake(map[string]string{"pdl": "k", "apollo": "k"}, nil)
		start := time.Now()
		res := RunWaterfall(f.ctx, WaterfallOptions{Recipe: "hashed_email", Output: "email", Input: map[string]string{"email_hash": "ada@acme.example"}, Providers: []string{"pdl", "apollo"}, PC: f.pc()})
		testutil.Within(t, "a waterfall that fails on its input", time.Since(start), testutil.ColdCall)
		equal(t, res.Error, "every provider failed: that isn't an MD5 or SHA-256 email hash (32 or 64 hex characters)")
		equal(t, res.Credits, 0.0)

		// Different reasons (a rejected key, no credits left): the cell panel lists each.
		bad := newFake(map[string]string{"pdl": "k", "apollo": "k"}, map[string][]reply{
			"https://api.peopledatalabs.com": one(reply{status: 401, body: `{}`}), "https://api.apollo.io": one(reply{status: 402, body: `{}`})})
		res = RunWaterfall(bad.ctx, WaterfallOptions{Recipe: "hashed_email", Output: "email", Input: map[string]string{"email_hash": md5}, Providers: []string{"pdl", "apollo"}, PC: bad.pc()})
		equal(t, res.Error, "every provider failed")
	})
}
