package core

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------- RocketReach

// RocketReach finds phone numbers from a LinkedIn profile. Docs: docs.rocketreach.co (People
// Lookup API, Check person lookup status, Responses and errors, Rate limits). A lookup may come
// back before it is complete; it is then polled through person/checkStatus?ids=. Its docs don't
// give the cost of a lookup, so Dust counts 1 credit for each person it returns a phone for.
const rocketreachAPI = "https://api.rocketreach.co/api/v2/person/"

// RocketReachWaits are the waits before each status check: quick at first, then every 5 s. About
// 2 minutes in all, well inside its per-minute lookup limits.
var RocketReachWaits = func() []time.Duration {
	w := []time.Duration{2 * time.Second, 3 * time.Second}
	for i := 0; i < 23; i++ {
		w = append(w, 5*time.Second)
	}
	return w
}()

type rocketreachProvider struct{}

func (rocketreachProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "rocketreach", Name: "RocketReach", Description: "Mobile and direct-dial numbers from a LinkedIn profile, graded by how likely they are to be right.",
		KeyEnv: "ROCKETREACH_API_KEY", SignupURL: "https://rocketreach.co/api", Recipes: []string{"phone_number"}}
}

var outOfCredits = regexp.MustCompile(`(?i)credit`)

func rocketreachFailure(status int, body *JNode) *ProviderError {
	msg := firstNonEmpty(jstr(body.Get("detail")), jstr(body.Get("message")))
	switch {
	case status == 401:
		return &ProviderError{Message: "API key rejected", Status: status}
	// Its docs give both 402 and 403 for running out of lookup credits.
	case status == 402 || (status == 403 && outOfCredits.MatchString(msg)):
		return &ProviderError{Message: "out of credits", Status: status}
	case msg == "":
		msg = "HTTP " + strconv.Itoa(status)
	}
	return &ProviderError{Message: "RocketReach: " + truncUTF16(msg, 200), Status: status}
}

// rocketreachPhone picks the person's best number: a mobile before a direct dial before anything
// else, then RocketReach's grade (A, A-, B), then its own recommendation.
func rocketreachPhone(profile *JNode) (string, string, float64) {
	kind := map[string]int{"mobile": 0, "direct dial": 1}
	grade := map[string]float64{"A": 90, "A-": 75, "B": 55}
	var best *JNode
	rank := func(p *JNode) [3]float64 {
		k, ok := kind[strings.ToLower(jstr(p.Get("type")))]
		if !ok {
			k = 2
		}
		rec, _ := jbool(p.Get("recommended"))
		r := 0.0
		if rec {
			r = 1
		}
		return [3]float64{float64(-k), grade[jstr(p.Get("grade"))], r}
	}
	each(profile.Get("phones"), func(p *JNode) {
		if firstNonEmpty(jstr(p.Get("e164")), jstr(p.Get("number"))) == "" {
			return
		}
		if best == nil {
			best = p
			return
		}
		a, b := rank(p), rank(best)
		for i := range a {
			if a[i] != b[i] {
				if a[i] > b[i] {
					best = p
				}
				return
			}
		}
	})
	if best == nil {
		return "", "", 0
	}
	confidence := grade[jstr(best.Get("grade"))]
	if confidence == 0 {
		confidence = 50
	}
	return firstNonEmpty(jstr(best.Get("e164")), jstr(best.Get("number"))), capFirst(firstNonEmpty(jstr(best.Get("type")), "other")), confidence
}

func (rocketreachProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	li := strings.TrimSpace(in["linkedin_url"])
	if li == "" {
		return missResult(), nil
	}
	key, err := RequireKey(pc, "rocketreach")
	if err != nil {
		return ProviderResult{}, err
	}
	header := map[string]string{"Api-Key": key}
	r, err := GetJSON(ctx, pc, Request{URL: rocketreachAPI + "lookup?" + url.Values{"linkedin_url": {li}}.Encode(), Header: header}, 400, 401, 402, 403, 404)
	if err != nil {
		return ProviderResult{}, err
	}
	if r.Status == 404 {
		return missResult(), nil
	}
	if r.Status >= 400 {
		return ProviderResult{}, rocketreachFailure(r.Status, r.Body)
	}
	profile := r.Body
	for i := 0; ; i++ {
		switch strings.ToLower(jstr(profile.Get("status"))) {
		case "complete":
			phone, kind, confidence := rocketreachPhone(profile)
			if phone == "" {
				return missResult(), nil
			}
			return ProviderResult{Fields: fields("phone", phone, "phone_type", kind), Confidence: fp64(confidence), Credits: 1}, nil
		case "failed":
			return missResult(), nil
		}
		id := firstNonEmpty(jnum(profile.Get("id")), jstr(profile.Get("id")))
		if i >= len(RocketReachWaits) || id == "" {
			// Not looked up again: a second lookup could be charged again.
			return ProviderResult{}, &ProviderError{Message: "RocketReach is still working on it after 2 minutes; run the cell again later"}
		}
		Pause(ctx, pc, RocketReachWaits[i])
		if ctx.Err() != nil {
			return ProviderResult{}, &ProviderError{Message: "cancelled"}
		}
		got, err := GetJSON(ctx, pc, Request{URL: rocketreachAPI + "checkStatus?" + url.Values{"ids": {id}}.Encode(), Header: header}, 400, 401, 402, 403)
		if err != nil {
			// A blip while polling: poll again rather than let the waterfall look up again.
			var pe *ProviderError
			if errors.As(err, &pe) && pe.Retryable && ctx.Err() == nil {
				continue
			}
			return ProviderResult{}, err
		}
		if got.Status >= 400 {
			return ProviderResult{}, rocketreachFailure(got.Status, got.Body)
		}
		if got.Body != nil && got.Body.Kind == 'a' && len(got.Body.Vals) > 0 {
			profile = got.Body.Vals[0]
		}
	}
}
