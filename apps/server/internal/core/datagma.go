package core

import (
	"context"
	"net/url"
	"strings"
)

// ---------------------------------------------------------------- Datagma

// Datagma finds phone numbers from a LinkedIn profile. From its API reference
// (datagmaapi.readme.io, Search Phone Numbers): GET api/ingress/v1/search?apiId=<key>&username=<profile>.
type datagmaProvider struct{}

func (datagmaProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "datagma", Name: "Datagma", Description: "Mobile and direct numbers from a LinkedIn profile, mobiles first, with the line type.",
		KeyEnv: "DATAGMA_API_KEY", SignupURL: "https://app.datagma.com/user-api", Recipes: []string{"phone_number"}}
}

// datagmaNumber is a phone as Datagma gives it: its international display, else +<country><number>.
func datagmaNumber(p *JNode) string {
	if s := strings.TrimSpace(jstr(p.Get("display_international"))); s != "" {
		return s
	}
	num, cc := p.Get("number"), p.Get("country_code")
	if num == nil || num.Kind != 'n' {
		return strings.TrimSpace(jstr(num))
	}
	out := string(num.Raw)
	if cc != nil && cc.Kind == 'n' {
		out = "+" + string(cc.Raw) + out
	}
	return out
}

func (datagmaProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "datagma")
	if err != nil {
		return ProviderResult{}, err
	}
	q := url.Values{"apiId": {key}, "username": {in["linkedin_url"]}, "minimumMatch": {"1"}}
	r, err := GetJSON(ctx, pc, Request{URL: "https://gateway.datagma.net/api/ingress/v1/search?" + q.Encode()})
	if err != nil {
		return ProviderResult{}, err
	}
	phones := jget(r.Body, "person", "phones")
	if phones == nil || len(phones.Vals) == 0 {
		return missResult(), nil
	}
	// A mobile first: it's what a cold call wants.
	pick := phones.Vals[0]
	for _, p := range phones.Vals {
		if t := strings.ToLower(jstr(p.Get("type"))); t == "mobile" || t == "cell" {
			pick = p
			break
		}
	}
	number := datagmaNumber(pick)
	if number == "" {
		return missResult(), nil
	}
	credits := 1.0
	if c := jfloat(r.Body.Get("creditBurn")); c != nil {
		credits = *c
	}
	out := fields("phone", number)
	if t := strings.TrimSpace(jstr(pick.Get("type"))); t != "" {
		out["phone_type"] = t
	}
	return ProviderResult{Fields: out, Credits: credits}, nil
}
