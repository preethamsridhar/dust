package core

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

var hexHash = regexp.MustCompile(`^(?:[0-9a-f]{32}|[0-9a-f]{64})$`)

// EmailHash is s as an MD5 or SHA-256 email hash (lower-case hex, an optional "md5:" or
// "sha256:" prefix dropped), and whether it is one.
func EmailHash(s string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(s))
	for _, p := range []string{"sha256:", "sha-256:", "md5:"} {
		h = strings.TrimPrefix(h, p)
	}
	return h, hexHash.MatchString(h)
}

// hashInput is the hashed_email recipe's hash, or an error before any request is sent.
func hashInput(in map[string]string) (string, error) {
	h, ok := EmailHash(in["email_hash"])
	if !ok {
		return "", &ProviderError{Message: "that isn't an MD5 or SHA-256 email hash (32 or 64 hex characters)"}
	}
	return h, nil
}

// nameCase capitalizes a name a provider sent in lower case ("ada lovelace" -> "Ada Lovelace").
func nameCase(s string) string {
	if s != strings.ToLower(s) {
		return s
	}
	r := []rune(s)
	for i := range r {
		if i == 0 || r[i-1] == ' ' || r[i-1] == '-' || r[i-1] == '\'' {
			r[i] = unicode.ToUpper(r[i])
		}
	}
	return string(r)
}

func pdlHashed(ctx context.Context, pc *ProviderContext, key string, in map[string]string) (ProviderResult, error) {
	h, err := hashInput(in)
	if err != nil {
		return ProviderResult{}, err
	}
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.peopledatalabs.com/v5/person/enrich?" + Query("email_hash", h, "min_likelihood", "2"), Header: map[string]string{"X-Api-Key": key}})
	if err != nil {
		return ProviderResult{}, err
	}
	d := r.Body.Get("data")
	if r.Status == 404 || d == nil || d.Kind == 'z' {
		return missResult(), nil
	}
	return ProviderResult{Fields: fields("first_name", nameCase(jstr(d.Get("first_name"))), "last_name", nameCase(jstr(d.Get("last_name"))),
		"email", jstr(d.Get("work_email")), "title", jstr(d.Get("job_title")), "company_name", jstr(d.Get("job_company_name")),
		"company_domain", ExtractDomain(jstr(d.Get("job_company_website"))), "linkedin_url", NormalizeURL(d.Get("linkedin_url"))),
		Confidence: times10(jfloat(r.Body.Get("likelihood"))), Credits: 1}, nil
}
