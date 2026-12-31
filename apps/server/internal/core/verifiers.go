package core

import (
	"context"
	"net/url"
	"strings"
)

// ---------------------------------------------------------------- ZeroBounce

// ZeroBounce verifies emails. Docs: zerobounce.net/docs (v2 validate, status codes, error codes).
// It never charges for an "unknown" result, so that is no answer and the waterfall moves on.
type zerobounceProvider struct{}

func (zerobounceProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "zerobounce", Name: "ZeroBounce", Description: "Email verification: valid, invalid, catch-all, disposable and do-not-mail. Unknown results are free.",
		KeyEnv: "ZEROBOUNCE_API_KEY", SignupURL: "https://www.zerobounce.net/", Recipes: []string{"verify_email"}}
}

// zerobounceStatus is ZeroBounce's status in the words the other verifiers use, with how sure it is;
// "" for unknown.
func zerobounceStatus(status, sub string) (string, float64) {
	switch status {
	case "valid":
		return "valid", 95
	case "invalid":
		return "invalid", 95
	case "catch-all":
		return "accept_all", 45
	case "do_not_mail":
		if sub == "disposable" {
			return "disposable", 90
		}
		return "do_not_contact", 90
	case "spamtrap", "abuse":
		return "do_not_contact", 90
	}
	return "", 0
}

func (zerobounceProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "zerobounce")
	if err != nil {
		return ProviderResult{}, err
	}
	q := url.Values{"api_key": {key}, "email": {in["email"]}, "ip_address": {""}}
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.zerobounce.net/v2/validate?" + q.Encode()})
	if err != nil {
		return ProviderResult{}, err
	}
	if msg := strings.TrimSpace(jstr(r.Body.Get("error"))); msg != "" {
		return ProviderResult{}, &ProviderError{Message: "ZeroBounce: " + msg}
	}
	st, confidence := zerobounceStatus(strings.ToLower(jstr(r.Body.Get("status"))), strings.ToLower(jstr(r.Body.Get("sub_status"))))
	if st == "" {
		return ProviderResult{Fields: map[string]string{}}, nil
	}
	return ProviderResult{Fields: fields("status", st), Confidence: fp64(confidence), Credits: 1}, nil
}

// ---------------------------------------------------------------- NeverBounce

// NeverBounce verifies emails. Docs: developers.neverbounce.com (single check, error handling).
// Errors come back as HTTP 200 with a status other than "success". Its docs don't say which
// results are charged, so Dust asks (credits_info) and reports what it says it used.
type neverbounceProvider struct{}

func (neverbounceProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "neverbounce", Name: "NeverBounce", Description: "Email verification: valid, invalid, catch-all and disposable. Unknown results are left for the next verifier.",
		KeyEnv: "NEVERBOUNCE_API_KEY", SignupURL: "https://app.neverbounce.com/apps", Recipes: []string{"verify_email"}}
}

func neverbounceResult(result string) (string, float64) {
	switch result {
	case "valid":
		return "valid", 95
	case "invalid":
		return "invalid", 95
	case "catchall":
		return "accept_all", 45
	case "disposable":
		return "disposable", 90
	}
	return "", 0
}

func (neverbounceProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "neverbounce")
	if err != nil {
		return ProviderResult{}, err
	}
	// timeout: how long NeverBounce keeps trying the mail server, in seconds; slower is unknown.
	q := url.Values{"key": {key}, "email": {in["email"]}, "credits_info": {"1"}, "timeout": {"10"}}
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.neverbounce.com/v4.2/single/check?" + q.Encode()})
	if err != nil {
		return ProviderResult{}, err
	}
	msg := strings.TrimSpace(jstr(r.Body.Get("message")))
	switch st := jstr(r.Body.Get("status")); st {
	case "success":
	case "auth_failure":
		return ProviderResult{}, &ProviderError{Message: "API key rejected"}
	case "throttle_triggered":
		return ProviderResult{}, &ProviderError{Message: "rate limited", Retryable: true}
	case "temp_unavail":
		return ProviderResult{}, &ProviderError{Message: "NeverBounce: " + firstNonEmpty(msg, "temporarily unavailable"), Retryable: true}
	default:
		return ProviderResult{}, &ProviderError{Message: "NeverBounce: " + firstNonEmpty(msg, st, "unexpected answer")}
	}
	credits := 0.0
	if c := jfloat(jget(r.Body, "credits_info", "paid_credits_used")); c != nil {
		credits = *c
	}
	st, confidence := neverbounceResult(strings.ToLower(jstr(r.Body.Get("result"))))
	if st == "" {
		return ProviderResult{Fields: map[string]string{}, Credits: credits}, nil
	}
	return ProviderResult{Fields: fields("status", st), Confidence: fp64(confidence), Credits: credits}, nil
}
