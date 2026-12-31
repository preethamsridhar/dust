package core

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- Enrow

// Enrow finds work emails. Docs: docs.enrow.io (Find single, Get single result, Credits &
// billing, Rate limits, Error handling). The API is asynchronous: POST email/find/single
// returns an id, then GET email/find/single?id= answers 202 "ongoing" until it is done.
// A found email is verified and costs 1 credit; a search that finds nothing is usually free,
// and the result's credits_used says what was charged.
const enrowFind = "https://api.enrow.io/email/find/single"

// EnrowWaits are the waits before each poll: quick at first, then every 5 s. About 2 minutes in
// all. Enrow's docs give no typical duration, and its GET endpoints aren't rate limited.
var EnrowWaits = func() []time.Duration {
	w := []time.Duration{2 * time.Second, 3 * time.Second}
	for i := 0; i < 23; i++ {
		w = append(w, 5*time.Second)
	}
	return w
}()

type enrowProvider struct{}

func (enrowProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "enrow", Name: "Enrow", Description: "Verified work emails from a name and a company domain. A search that finds nothing is usually free.",
		KeyEnv: "ENROW_API_KEY", SignupURL: "https://app.enrow.io/", Recipes: []string{"work_email"}}
}

// enrowFailure turns Enrow's refusals into the messages every provider uses.
func enrowFailure(status int, body *JNode) *ProviderError {
	reason := jstr(body.Get("reason"))
	msg := firstNonEmpty(jstr(body.Get("message")), reason)
	switch {
	case status == 401:
		return &ProviderError{Message: "API key rejected", Status: status}
	case reason == "insufficient_credits" || reason == "insufficient_team_credits" || reason == "quota_exceeded" || msg == "insufficient_credits":
		return &ProviderError{Message: "out of credits", Status: status}
	case reason == "subscription_paused":
		return &ProviderError{Message: "Enrow: your subscription is paused", Status: status}
	case reason == "transaction_failed":
		return &ProviderError{Message: "Enrow: the payment failed; trying again", Status: status, Retryable: true}
	case status == 403:
		return &ProviderError{Message: "this API key can't use the Email Finder: change its access at app.enrow.io/api", Status: status}
	case msg == "":
		msg = "HTTP " + strconv.Itoa(status)
	}
	return &ProviderError{Message: "Enrow: " + truncUTF16(msg, 200), Status: status}
}

func (enrowProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	first, last, domain := strings.TrimSpace(in["first_name"]), strings.TrimSpace(in["last_name"]), strings.TrimSpace(in["domain"])
	if first == "" || last == "" || domain == "" {
		return missResult(), nil
	}
	key, err := RequireKey(pc, "enrow")
	if err != nil {
		return ProviderResult{}, err
	}
	header := map[string]string{"x-api-key": key}
	sent, err := GetJSON(ctx, pc, Request{Method: "POST", URL: enrowFind, Header: header,
		Body: struct {
			Fullname      string `json:"fullname"`
			CompanyDomain string `json:"company_domain"`
		}{first + " " + last, domain}}, 400, 401, 402, 403)
	if err != nil {
		return ProviderResult{}, err
	}
	id := jstr(sent.Body.Get("id"))
	if sent.Status >= 400 || id == "" {
		return ProviderResult{}, enrowFailure(sent.Status, sent.Body)
	}
	for _, wait := range EnrowWaits {
		Pause(ctx, pc, wait)
		if ctx.Err() != nil {
			return ProviderResult{}, &ProviderError{Message: "cancelled"}
		}
		got, err := GetJSON(ctx, pc, Request{URL: enrowFind + "?" + url.Values{"id": {id}}.Encode(), Header: header}, 400, 401, 403)
		if err != nil {
			// A blip while polling: poll again rather than let the waterfall search again (and pay twice).
			var pe *ProviderError
			if errors.As(err, &pe) && pe.Retryable && ctx.Err() == nil {
				continue
			}
			return ProviderResult{}, err
		}
		if got.Status >= 400 {
			return ProviderResult{}, enrowFailure(got.Status, got.Body)
		}
		q := strings.ToLower(jstr(got.Body.Get("qualification")))
		if got.Status == 202 || q == "ongoing" {
			continue
		}
		var credits float64
		if c := jfloat(got.Body.Get("credits_used")); c != nil {
			credits = *c
		}
		email := jstr(got.Body.Get("email"))
		if q != "valid" || email == "" {
			return ProviderResult{Fields: map[string]string{}, Credits: credits}, nil
		}
		return ProviderResult{Fields: fields("email", email, "email_status", "valid"), Confidence: fp64(90), Credits: credits}, nil
	}
	// Not retried: a second search could be charged again.
	return ProviderResult{}, &ProviderError{Message: "Enrow is still working on it after 2 minutes; run the cell again later"}
}
