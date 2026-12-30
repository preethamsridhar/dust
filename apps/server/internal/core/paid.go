package core

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Adapters for paid data providers. Each takes the user's own API key.

// Query builds a query string like URLSearchParams: pairs in order, spaces as "+".
func Query(kv ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(formEncode(kv[i]))
		b.WriteByte('=')
		b.WriteString(formEncode(kv[i+1]))
	}
	return b.String()
}

func formEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte("*-._", c) >= 0:
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// ---------------------------------------------------------------- Hunter

type hunterProvider struct{}

func (hunterProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "hunter", Name: "Hunter", Description: "Email finder and verifier.", KeyEnv: "HUNTER_API_KEY",
		SignupURL: "https://hunter.io/api", Recipes: []string{"work_email", "verify_email"}}
}

func (hunterProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "hunter")
	if err != nil {
		return ProviderResult{}, err
	}
	h := map[string]string{"X-API-KEY": key}
	if recipe == "work_email" {
		r, err := GetJSON(ctx, pc, Request{URL: "https://api.hunter.io/v2/email-finder?" + Query("domain", in["domain"], "first_name", in["first_name"], "last_name", in["last_name"]), Header: h})
		if err != nil {
			return ProviderResult{}, err
		}
		d := r.Body.Get("data")
		email := jstr(d.Get("email"))
		if email == "" {
			return missResult(), nil
		}
		return ProviderResult{Fields: fields("email", email, "email_status", firstNonEmpty(jstr(jget(d, "verification", "status")), "unverified")),
			Confidence: jfloat(d.Get("score")), Credits: 1}, nil
	}
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.hunter.io/v2/email-verifier?" + Query("email", in["email"]), Header: h})
	if err != nil {
		return ProviderResult{}, err
	}
	// 202 means Hunter is still checking; treat as no answer yet.
	s := jstr(jget(r.Body, "data", "status"))
	if r.Status == 202 || s == "" {
		return missResult(), nil
	}
	score := jget(r.Body, "data", "score")
	return ProviderResult{Fields: fields("status", s, "score", jnum(score)), Confidence: jfloat(score), Credits: 1}, nil
}

// ---------------------------------------------------------------- Apollo

var apolloConfidence = map[string]float64{"verified": 90, "likely_to_engage": 70, "guessed": 40}
var notUnlocked = regexp.MustCompile(`(?i)email_not_unlocked`)

func sortedUnique(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range items {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

func apolloCompany(ctx context.Context, pc *ProviderContext, key, domain string) (ProviderResult, error) {
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.apollo.io/api/v1/organizations/enrich?" + Query("domain", domain),
		Header: map[string]string{"x-api-key": key, "Cache-Control": "no-cache"}})
	if err != nil {
		return ProviderResult{}, err
	}
	o := r.Body.Get("organization")
	if jstr(o.Get("name")) == "" {
		return missResult(), nil
	}
	var tech []string
	if t := o.Get("technology_names"); t != nil && t.Kind == 'a' {
		for _, v := range t.Vals {
			if v.Kind == 's' && strings.TrimSpace(v.Str) != "" {
				tech = append(tech, v.Str)
			}
		}
	}
	date := jstr(o.Get("latest_funding_round_date"))
	if len(date) > 10 {
		date = date[:10]
	}
	var loc []string
	for _, k := range []string{"city", "state", "country"} {
		if s := jstr(o.Get(k)); s != "" {
			loc = append(loc, s)
		}
	}
	return ProviderResult{Fields: fields(
		"name", jstr(o.Get("name")),
		"description", jstr(o.Get("short_description")),
		"industry", jstr(o.Get("industry")),
		"employee_count", jnum(o.Get("estimated_num_employees")),
		"revenue", firstNonEmpty(jstr(o.Get("annual_revenue_printed")), jnum(o.Get("annual_revenue"))),
		"founded_year", jnum(o.Get("founded_year")),
		"total_funding", firstNonEmpty(jstr(o.Get("total_funding_printed")), jnum(o.Get("total_funding"))),
		"latest_funding_stage", jstr(o.Get("latest_funding_stage")),
		"latest_funding_date", date,
		"location", strings.Join(loc, ", "),
		"linkedin_url", NormalizeURL(o.Get("linkedin_url")),
		"twitter_url", NormalizeURL(o.Get("twitter_url")),
		"technologies", strings.Join(sortedUnique(tech), ", "),
	), Credits: 1}, nil
}

type apolloProvider struct{}

func (apolloProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "apollo", Name: "Apollo", Description: "People match (email, title, LinkedIn) and company data: size, revenue, funding, tech stack.",
		KeyEnv: "APOLLO_API_KEY", SignupURL: "https://www.apollo.io/", Recipes: []string{"work_email", "person_profile", "company_profile", "tech_stack", "hashed_email"}}
}

func (apolloProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "apollo")
	if err != nil {
		return ProviderResult{}, err
	}
	if recipe == "company_profile" || recipe == "tech_stack" {
		return apolloCompany(ctx, pc, key, in["domain"])
	}
	q := []string{"first_name", in["first_name"], "last_name", in["last_name"], "domain", in["domain"]}
	if in["linkedin_url"] != "" {
		q = append(q, "linkedin_url", in["linkedin_url"])
	}
	if recipe == "hashed_email" {
		h, err := hashInput(in)
		if err != nil {
			return ProviderResult{}, err
		}
		q = []string{"hashed_email", h}
	}
	r, err := GetJSON(ctx, pc, Request{Method: "POST", URL: "https://api.apollo.io/api/v1/people/match?" + Query(q...),
		Header: map[string]string{"x-api-key": key, "Content-Type": "application/json", "Cache-Control": "no-cache"}})
	if err != nil {
		return ProviderResult{}, err
	}
	p := r.Body.Get("person")
	if p == nil || p.Kind != 'o' {
		return missResult(), nil
	}
	email := jstr(p.Get("email"))
	// Apollo returns a placeholder address when the email isn't unlocked.
	if notUnlocked.MatchString(email) {
		email = ""
	}
	status := jstr(p.Get("email_status"))
	emailStatus := ""
	var confidence *float64
	if email != "" {
		emailStatus = firstNonEmpty(status, "unknown")
		if status != "" {
			c, ok := apolloConfidence[status]
			if !ok {
				c = 50
			}
			confidence = &c
		}
	}
	f := fields("email", email, "email_status", emailStatus, "title", jstr(p.Get("title")),
		"linkedin_url", NormalizeURL(p.Get("linkedin_url")), "company_name", jstr(jget(p, "organization", "name")),
		"company_domain", ExtractDomain(jstr(jget(p, "organization", "primary_domain"))))
	if recipe == "hashed_email" {
		// Nothing else identifies the person: their name is part of the answer.
		for k, v := range fields("first_name", jstr(p.Get("first_name")), "last_name", jstr(p.Get("last_name"))) {
			f[k] = v
		}
	}
	return ProviderResult{Fields: f, Confidence: confidence, Credits: 1}, nil
}

// ---------------------------------------------------------------- People Data Labs

func times10(f *float64) *float64 {
	if f == nil {
		return nil
	}
	v := *f * 10
	return &v
}

type pdlProvider struct{}

func (pdlProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "pdl", Name: "People Data Labs", Description: "Person and company enrichment.", KeyEnv: "PDL_API_KEY",
		SignupURL: "https://www.peopledatalabs.com/", Recipes: []string{"work_email", "person_profile", "company_profile", "hashed_email"}}
}

func (pdlProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "pdl")
	if err != nil {
		return ProviderResult{}, err
	}
	if recipe == "hashed_email" {
		return pdlHashed(ctx, pc, key, in)
	}
	h := map[string]string{"X-Api-Key": key}
	if recipe == "company_profile" {
		r, err := GetJSON(ctx, pc, Request{URL: "https://api.peopledatalabs.com/v5/company/enrich?" + Query("website", in["domain"]), Header: h})
		if err != nil {
			return ProviderResult{}, err
		}
		b := r.Body
		if r.Status == 404 || b == nil || b.Kind == 'z' {
			return missResult(), nil
		}
		return ProviderResult{Fields: fields("name", jstr(b.Get("name")), "description", jstr(b.Get("summary")), "industry", jstr(b.Get("industry")),
			"employee_count", jnum(b.Get("employee_count")), "linkedin_url", NormalizeURL(b.Get("linkedin_url")), "twitter_url", NormalizeURL(b.Get("twitter_url"))),
			Confidence: times10(jfloat(b.Get("likelihood"))), Credits: 1}, nil
	}
	q := []string{"first_name", in["first_name"], "last_name", in["last_name"], "company", in["domain"], "min_likelihood", "2"}
	if in["linkedin_url"] != "" {
		q = append(q, "profile", in["linkedin_url"])
	}
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.peopledatalabs.com/v5/person/enrich?" + Query(q...), Header: h})
	if err != nil {
		return ProviderResult{}, err
	}
	d := r.Body.Get("data")
	if r.Status == 404 || d == nil || d.Kind == 'z' {
		return missResult(), nil
	}
	// On some plans PDL returns `true` instead of the value for gated fields.
	email := jstr(d.Get("work_email"))
	st := ""
	if email != "" {
		st = "unverified"
	}
	return ProviderResult{Fields: fields("email", email, "email_status", st, "title", jstr(d.Get("job_title")),
		"linkedin_url", NormalizeURL(d.Get("linkedin_url")), "company_name", jstr(d.Get("job_company_name")),
		"company_domain", ExtractDomain(jstr(d.Get("job_company_website")))),
		Confidence: times10(jfloat(r.Body.Get("likelihood"))), Credits: 1}, nil
}

// ---------------------------------------------------------------- Prospeo

type prospeoProvider struct{}

func (prospeoProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "prospeo", Name: "Prospeo", Description: "Work emails, and mobile numbers from a LinkedIn profile.",
		KeyEnv: "PROSPEO_API_KEY", SignupURL: "https://prospeo.io/api", Recipes: []string{"work_email", "phone_number"}}
}

type prospeoBody struct {
	OnlyVerifiedEmail  bool `json:"only_verified_email"`
	EnrichMobile       bool `json:"enrich_mobile"`
	OnlyVerifiedMobile bool `json:"only_verified_mobile"`
	Data               any  `json:"data"`
}

func (prospeoProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "prospeo")
	if err != nil {
		return ProviderResult{}, err
	}
	phone := recipe == "phone_number"
	var data any = struct {
		FirstName      string `json:"first_name"`
		LastName       string `json:"last_name"`
		CompanyWebsite string `json:"company_website"`
	}{in["first_name"], in["last_name"], in["domain"]}
	if phone {
		data = struct {
			LinkedinURL string `json:"linkedin_url"`
		}{in["linkedin_url"]}
	}
	// Prospeo answers "no match" and its other errors as HTTP 400 with an error_code.
	r, err := GetJSON(ctx, pc, Request{Method: "POST", URL: "https://api.prospeo.io/enrich-person",
		Header: map[string]string{"X-KEY": key, "Content-Type": "application/json"},
		Body:   prospeoBody{EnrichMobile: phone, Data: data}}, 400, 404)
	if err != nil {
		return ProviderResult{}, err
	}
	if isErr, _ := jbool(r.Body.Get("error")); r.Status == 400 || isErr {
		code := firstNonEmpty(jstr(r.Body.Get("error_code")), "unknown error")
		switch code {
		case "NO_MATCH":
			return missResult(), nil
		case "INSUFFICIENT_CREDITS":
			return ProviderResult{}, &ProviderError{Message: "out of credits", Status: r.Status}
		case "INVALID_API_KEY":
			return ProviderResult{}, &ProviderError{Message: "API key rejected", Status: r.Status}
		}
		return ProviderResult{}, &ProviderError{Message: "Prospeo: " + code, Status: r.Status, Retryable: code == "INTERNAL_ERROR"}
	}
	if phone {
		m := jget(r.Body, "person", "mobile")
		number := firstNonEmpty(jstr(m.Get("mobile_international")), jstr(m.Get("mobile")))
		// Without a reveal Prospeo sends a masked number like +1 415-5**-****: useless as a value.
		if revealed, ok := jbool(m.Get("revealed")); number == "" || (ok && !revealed) || strings.Contains(number, "*") {
			return missResult(), nil
		}
		return ProviderResult{Fields: fields("phone", number, "phone_type", "Mobile"), Credits: 10}, nil
	}
	e := jget(r.Body, "person", "email")
	email := jstr(e.Get("email"))
	if revealed, ok := jbool(e.Get("revealed")); email == "" || strings.Contains(email, "*") || (ok && !revealed) {
		return missResult(), nil
	}
	status := jstr(e.Get("status"))
	verified := strings.ToUpper(status) == "VERIFIED"
	st, c := firstNonEmpty(strings.ToLower(status), "unverified"), 50.0
	if verified {
		st, c = "valid", 90
	}
	return ProviderResult{Fields: fields("email", email, "email_status", st), Confidence: &c, Credits: 1}, nil
}

// ---------------------------------------------------------------- Findymail

type findymailProvider struct{}

func (findymailProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "findymail", Name: "Findymail", Description: "Verified work emails, US phone numbers from LinkedIn, and email verification.",
		KeyEnv: "FINDYMAIL_API_KEY", SignupURL: "https://www.findymail.com/", Recipes: []string{"work_email", "phone_number", "verify_email"}}
}

func (findymailProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "findymail")
	if err != nil {
		return ProviderResult{}, err
	}
	post := func(path string, payload any) (JSONResponse, error) {
		return GetJSON(ctx, pc, Request{Method: "POST", URL: "https://app.findymail.com/api/" + path,
			Header: map[string]string{"Authorization": "Bearer " + key, "Content-Type": "application/json"}, Body: payload})
	}
	switch recipe {
	case "phone_number":
		r, err := post("search/phone", map[string]string{"linkedin_url": in["linkedin_url"]})
		if err != nil {
			return ProviderResult{}, err
		}
		phone := jstr(r.Body.Get("phone"))
		if phone == "" {
			return missResult(), nil // only US numbers are returned; nothing found is free
		}
		return ProviderResult{Fields: fields("phone", phone, "phone_type", jstr(r.Body.Get("line_type"))), Credits: 10}, nil
	case "verify_email":
		r, err := post("verify", map[string]string{"email": in["email"]})
		if err != nil {
			return ProviderResult{}, err
		}
		v, ok := jbool(r.Body.Get("verified"))
		if !ok {
			return ProviderResult{Fields: map[string]string{}, Credits: 1}, nil
		}
		st := "invalid"
		if v {
			st = "valid"
		}
		return ProviderResult{Fields: fields("status", st), Confidence: fp64(90), Credits: 1}, nil
	}
	r, err := post("search/name", struct {
		Name   string `json:"name"`
		Domain string `json:"domain"`
	}{in["first_name"] + " " + in["last_name"], in["domain"]})
	if err != nil {
		return ProviderResult{}, err
	}
	email := jstr(jget(r.Body, "contact", "email"))
	if email == "" {
		return missResult(), nil
	}
	// Findymail only returns emails it has verified.
	return ProviderResult{Fields: fields("email", email, "email_status", "valid"), Confidence: fp64(85), Credits: 1}, nil
}
