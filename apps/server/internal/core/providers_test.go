package core

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// reply is one fake answer: a status (200 when 0), a body (JSON unless ctype says otherwise) and headers.
type reply struct {
	status int
	body   string
	ctype  string
	header map[string]string
}

type pcall struct {
	url, method string
	header      http.Header
	body        *JNode
}

// pfake is a fake provider API. Each route (a URL prefix; the longest wins) serves its replies in
// turn, repeating the last. Waits are recorded, not slept.
type pfake struct {
	routes map[string][]reply
	served map[string]int
	calls  []pcall
	sleeps []time.Duration
	keys   map[string]string
	ctx    context.Context
	cancel context.CancelFunc
}

func newFake(keys map[string]string, routes map[string][]reply) *pfake {
	ctx, cancel := context.WithCancel(context.Background())
	return &pfake{routes: routes, served: map[string]int{}, keys: keys, ctx: ctx, cancel: cancel}
}

func one(r reply) []reply    { return []reply{r} }
func ok(body string) []reply { return one(reply{body: body}) }

func (f *pfake) pc() *ProviderContext {
	return &ProviderContext{
		Keys: f.keys,
		ResolveMx: func(_ context.Context, d string) ([]MX, error) {
			if d == "acme.io" {
				return []MX{{Exchange: "mx.acme.io", Priority: 10}}, nil
			}
			return nil, nil
		},
		ResolveHost: func(context.Context, string) ([]string, error) { return []string{"93.184.215.14"}, nil },
		Sleep:       func(_ context.Context, d time.Duration) error { f.sleeps = append(f.sleeps, d); return nil },
		Fetch: func(req *http.Request) (*http.Response, error) {
			u := req.URL.String()
			c := pcall{url: u, method: req.Method, header: req.Header}
			if req.Body != nil {
				raw, _ := io.ReadAll(req.Body)
				c.body, _ = ParseJSON(raw)
			}
			f.calls = append(f.calls, c)
			match := ""
			for p := range f.routes {
				if strings.HasPrefix(u, p) && len(p) > len(match) {
					match = p
				}
			}
			if match == "" {
				return resp(404, "not found", nil), nil
			}
			rs := f.routes[match]
			r := rs[min(f.served[match], len(rs)-1)]
			f.served[match]++
			h := map[string]string{"content-type": "application/json"}
			if r.ctype != "" {
				h["content-type"] = r.ctype
			}
			for k, v := range r.header {
				h[k] = v
			}
			st := r.status
			if st == 0 {
				st = 200
			}
			return resp(st, r.body, h), nil
		},
	}
}

func (f *pfake) run(id, recipe string, in map[string]string) (ProviderResult, error) {
	return Providers[id].Run(f.ctx, recipe, in, f.pc())
}

func (f *pfake) posts() int {
	n := 0
	for _, c := range f.calls {
		if c.method == "POST" {
			n++
		}
	}
	return n
}

func mustRun(t *testing.T, f *pfake, id, recipe string, in map[string]string) ProviderResult {
	t.Helper()
	res, err := f.run(id, recipe, in)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func wantErr(t *testing.T, err error, text string) *ProviderError {
	t.Helper()
	var pe *ProviderError
	if !errors.As(err, &pe) || !strings.Contains(pe.Message, text) {
		t.Fatalf("want an error containing %q, got %v", text, err)
	}
	return pe
}

func result(f map[string]string, confidence *float64, credits float64) ProviderResult {
	return ProviderResult{Fields: f, Confidence: confidence, Credits: credits}
}

var noFields = map[string]string{}

// timedRun runs fn and fails when it takes longer than the cold-call budget.
func timedRun[T any](t *testing.T, what string, fn func() T) T {
	t.Helper()
	start := time.Now()
	v := fn()
	testutil.Within(t, what, time.Since(start), testutil.ColdCall)
	return v
}

func TestProviders(t *testing.T) {
	person := map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "acme.io"}

	t.Run("hunter > finds an email with the key in a header, never in the URL", func(t *testing.T) {
		f := newFake(map[string]string{"hunter": "secret"}, map[string][]reply{
			"https://api.hunter.io/v2/email-finder": ok(`{"data":{"email":"ada@acme.io","score":94,"verification":{"status":"valid"}}}`)})
		res := timedRun(t, "hunter", func() ProviderResult { return mustRun(t, f, "hunter", "work_email", person) })
		equal(t, res, result(map[string]string{"email": "ada@acme.io", "email_status": "valid"}, fp(94), 1))
		if strings.Contains(f.calls[0].url, "secret") {
			t.Fatal(f.calls[0].url)
		}
		equal(t, f.calls[0].header.Get("X-API-KEY"), "secret")
	})
	t.Run("hunter > treats a null email as a miss and a 401 as an error", func(t *testing.T) {
		f := newFake(map[string]string{"hunter": "k"}, map[string][]reply{"https://api.hunter.io": ok(`{"data":{"email":null}}`)})
		equal(t, mustRun(t, f, "hunter", "work_email", person).Fields, noFields)
		bad := newFake(map[string]string{"hunter": "k"}, map[string][]reply{"https://api.hunter.io": one(reply{status: 401, body: `{}`})})
		_, err := bad.run("hunter", "work_email", person)
		wantErr(t, err, "API key rejected")
	})
	t.Run("apollo > maps a match and drops the locked-email placeholder", func(t *testing.T) {
		f := newFake(map[string]string{"apollo": "k"}, map[string][]reply{"https://api.apollo.io/api/v1/people/match": ok(
			`{"person":{"email":"email_not_unlocked@domain.com","email_status":"verified","title":"CTO","linkedin_url":"http://www.linkedin.com/in/ada","organization":{"name":"Acme","primary_domain":"acme.io"}}}`)})
		res := mustRun(t, f, "apollo", "person_profile", person)
		// The company's domain comes too: champion tracking adds a person at their new company with it.
		equal(t, res.Fields, map[string]string{"title": "CTO", "linkedin_url": "http://www.linkedin.com/in/ada", "company_name": "Acme", "company_domain": "acme.io"})
		equal(t, f.calls[0].method, "POST")
	})
	t.Run("pdl > treats 404 as no match and ignores boolean placeholders", func(t *testing.T) {
		none := newFake(map[string]string{"pdl": "k"}, map[string][]reply{"https://api.peopledatalabs.com": one(reply{status: 404, body: `{"status":404}`})})
		equal(t, mustRun(t, none, "pdl", "work_email", person).Fields, noFields)
		gated := newFake(map[string]string{"pdl": "k"}, map[string][]reply{"https://api.peopledatalabs.com/v5/person/enrich": ok(
			`{"likelihood":8,"data":{"work_email":true,"job_title":"cto","linkedin_url":"linkedin.com/in/ada","job_company_website":"https://www.initech.io/"}}`)})
		res := mustRun(t, gated, "pdl", "person_profile", person)
		equal(t, res.Fields, map[string]string{"title": "cto", "linkedin_url": "https://linkedin.com/in/ada", "company_domain": "initech.io"})
		equal(t, res.Confidence, fp(80))
	})

	html := `<html><head><title>Acme | Rockets for everyone</title>
    <meta name="description" content="We build rockets &amp; more.">
    </head><body>
    <a href="https://www.linkedin.com/company/acme">LinkedIn</a>
    <a href="https://twitter.com/share?u=1">share</a>
    <a href="https://x.com/acmeHQ">X</a>
    <a href="mailto:hello@acme.io?subject=hi">Email</a>
    <img src="logo@2x.png"> contact: sales@other.com
    </body></html>`
	t.Run("website > parses name, description, socials and prefers an on-domain email", func(t *testing.T) {
		got, d := testutil.Fastest(3, func() map[string]string { return ParseHomepage(html, "acme.io") })
		testutil.Within(t, "parse a homepage", d, 2*time.Millisecond)
		equal(t, got, map[string]string{"name": "Acme", "description": "We build rockets & more.", "linkedin_url": "https://www.linkedin.com/company/acme",
			"twitter_url": "https://x.com/acmeHQ", "contact_email": "hello@acme.io"})
	})
	t.Run("website > refuses private and IP targets", func(t *testing.T) {
		equal(t, []bool{IsPublicDomain("acme.io"), IsPublicDomain("localhost"), IsPublicDomain("10.0.0.1"), IsPublicDomain("db.internal")},
			[]bool{true, false, false, false})
		f := newFake(nil, nil)
		if _, err := f.run("website", "company_profile", map[string]string{"domain": "127.0.0.1"}); err == nil {
			t.Fatal("want an error")
		}
		equal(t, len(f.calls), 0)
	})
	t.Run("website > fetches the homepage over https", func(t *testing.T) {
		f := newFake(nil, map[string][]reply{"https://acme.io": one(reply{body: html, ctype: "text/html; charset=utf-8"})})
		res := timedRun(t, "website", func() ProviderResult {
			return mustRun(t, f, "website", "company_profile", map[string]string{"domain": "acme.io"})
		})
		equal(t, f.calls[0].url, "https://acme.io/")
		equal(t, res.Fields["name"], "Acme")
		equal(t, res.Credits, 0.0)
	})
	t.Run("pattern and mx > builds normalised candidates", func(t *testing.T) {
		equal(t, EmailCandidates("Zoë", "O'Brien", "acme.io")[:3], []string{"zoe.obrien@acme.io", "zoe@acme.io", "zobrien@acme.io"})
	})
	t.Run("pattern and mx > only guesses for domains with mail servers", func(t *testing.T) {
		f := newFake(nil, nil)
		equal(t, mustRun(t, f, "pattern", "work_email", person).Fields["email"], "ada.lovelace@acme.io")
		other := map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "nomail.io"}
		equal(t, mustRun(t, f, "pattern", "work_email", other).Fields, noFields)
	})
	t.Run("pattern and mx > flags malformed addresses and dead domains", func(t *testing.T) {
		f := newFake(nil, nil)
		for email, want := range map[string]string{"nope": "invalid", "a@dead.io": "no_mail_server", "a@acme.io": "domain_ok"} {
			equal(t, mustRun(t, f, "mx", "verify_email", map[string]string{"email": email}).Fields["status"], want)
		}
	})
}
