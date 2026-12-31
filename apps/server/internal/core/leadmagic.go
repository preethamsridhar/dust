package core

import (
	"context"
	"strings"
)

// ---------------------------------------------------------------- LeadMagic
//
// From LeadMagic's API docs (https://leadmagic.io/docs): POST JSON to https://api.leadmagic.io with
// X-API-Key. The email finder charges 1 credit for a found email and nothing for a miss; the mobile
// finder 5 for a number and nothing for a miss; validation 0.25 for a valid or invalid answer and
// nothing for unknown (which is also what catch-all domains get). Errors are 401 (key), 402 (credits)
// and 429 (with Retry-After), which GetJSON already maps.

type leadmagicProvider struct{}

func (leadmagicProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "leadmagic", Name: "LeadMagic", Description: "Verified work emails, mobile numbers from LinkedIn, and email validation; misses are free.",
		KeyEnv: "LEADMAGIC_API_KEY", SignupURL: "https://app.leadmagic.io/settings/api", Recipes: []string{"work_email", "phone_number", "verify_email"}}
}

const leadmagicURL = "https://api.leadmagic.io/v1/people/"

func (leadmagicProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "leadmagic")
	if err != nil {
		return ProviderResult{}, err
	}
	post := func(path string, body any) (JSONResponse, error) {
		return GetJSON(ctx, pc, Request{Method: "POST", URL: leadmagicURL + path,
			Header: map[string]string{"X-API-Key": key, "Content-Type": "application/json"}, Body: body})
	}
	credits := func(r JSONResponse) float64 {
		if c := jfloat(r.Body.Get("credits_consumed")); c != nil {
			return *c
		}
		return 0
	}
	switch recipe {
	case "phone_number":
		r, err := post("mobile-finder", struct {
			ProfileURL string `json:"profile_url"`
		}{in["linkedin_url"]})
		if err != nil {
			return ProviderResult{}, err
		}
		number := firstNonEmpty(jstr(r.Body.Get("mobile_number")), jstr(r.Body.Get("phone_number")))
		if number == "" {
			return missResult(), nil
		}
		// LeadMagic doesn't say what kind of line it is.
		return ProviderResult{Fields: fields("phone", number), Credits: credits(r)}, nil
	case "verify_email":
		r, err := post("email-validation", struct {
			Email string `json:"email"`
		}{in["email"]})
		if err != nil {
			return ProviderResult{}, err
		}
		st := strings.ToLower(jstr(r.Body.Get("email_status")))
		if st != "valid" && st != "invalid" {
			// unknown (catch-all domains too) is free: the next verifier gets a go.
			return missResult(), nil
		}
		c := 90.0
		return ProviderResult{Fields: fields("status", st), Confidence: &c, Credits: credits(r)}, nil
	}
	r, err := post("email-finder", struct {
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Domain    string `json:"domain"`
	}{in["first_name"], in["last_name"], in["domain"]})
	if err != nil {
		return ProviderResult{}, err
	}
	email := jstr(r.Body.Get("email"))
	if email == "" {
		return missResult(), nil
	}
	st, c := strings.ToLower(jstr(r.Body.Get("status"))), 50.0
	if st == "valid" {
		c = 90
	}
	return ProviderResult{Fields: fields("email", email, "email_status", firstNonEmpty(st, "unknown")), Confidence: &c, Credits: credits(r)}, nil
}
