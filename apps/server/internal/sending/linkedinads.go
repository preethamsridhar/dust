package sending

// LinkedIn Ads: add a table's people to a Matched Audience contact list (a DMP segment of type
// USER), with an access token carrying the rw_dmp_segments and r_ads scopes. LinkedIn grants
// rw_dmp_segments only to apps it has approved for Matched Audiences. Dust lists the contact-list
// segments of every ad account the token reaches; people go up as SHA-256 email hashes (never the
// address) with their first and last name, title and company, up to 5,000 to a request, and LinkedIn
// answers for each one. Re-adding someone already there succeeds, so it counts as added.
//
// From LinkedIn's Matched Audiences pages. Unconfirmed there: the exact LinkedIn-Version value
// (Dust sends the newest it lists) and the field names firstName, lastName, title and company,
// which the schema gives and one sample spells differently.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// LinkedInAdsURL is LinkedIn's Marketing API; replaced by tests and the e2e stand-in.
var LinkedInAdsURL = "https://api.linkedin.com/rest"

const liVersion = "202611"

// liBatch is how many people go in one request: LinkedIn takes up to 5,000.
var liBatch = 5000

const liPages = 50

func liHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token, "LinkedIn-Version": liVersion, "X-Restli-Protocol-Version": "2.0.0"}
}

// liEmail is an email as LinkedIn hashes it: lower case, with no whitespace anywhere.
func liEmail(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// liClip trims s and cuts it to n characters, LinkedIn's limit for the field.
func liClip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	return strings.TrimSpace(string(r[:min(n, len(r))]))
}

func liError(res core.JSONResponse) error {
	var out struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	_ = json.Unmarshal(res.Raw, &out)
	msg := out.Message
	if msg == "" {
		msg = fmt.Sprintf("HTTP %d", res.Status)
	}
	switch res.Status {
	case 401:
		return &core.ProviderError{Message: "the access token was turned away: " + msg, Status: 401}
	case 403:
		return &core.ProviderError{Message: "the token can't change this ad account's audiences (it needs the rw_dmp_segments scope and a role above viewer): " + msg, Status: 403}
	}
	return &core.ProviderError{Message: msg, Status: res.Status}
}

func liGet(ctx context.Context, pc *core.ProviderContext, token, path string, q url.Values) (map[string]any, error) {
	res, err := fetch(ctx, pc, core.Request{URL: LinkedInAdsURL + path + "?" + q.Encode(), Header: liHeaders(token)}, 400, 401, 403, 404)
	if err != nil {
		return nil, err
	}
	if res.Status >= 400 {
		return nil, liError(res)
	}
	var out map[string]any
	if err := res.Decode(&out); err != nil {
		return nil, errors.New("unexpected answer listing " + path)
	}
	return out, nil
}

func liElements(out map[string]any) []map[string]any {
	var els []map[string]any
	list, _ := out["elements"].([]any)
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			els = append(els, m)
		}
	}
	return els
}

func linkedinCampaigns(ctx context.Context, pc *core.ProviderContext, token string) ([]Campaign, error) {
	type account struct{ id, name string }
	var accounts []account
	q := url.Values{"q": {"search"}, "pageSize": {"1000"}}
	for range liPages {
		out, err := liGet(ctx, pc, token, "/adAccounts", q)
		if err != nil {
			return nil, err
		}
		for _, a := range liElements(out) {
			name, _ := a["name"].(string)
			accounts = append(accounts, account{idText(a["id"]), name})
		}
		meta, _ := out["metadata"].(map[string]any)
		next, _ := meta["nextPageToken"].(string)
		if next == "" {
			break
		}
		q.Set("pageToken", next)
	}
	var out []Campaign
	for _, a := range accounts {
		if !numericID.MatchString(a.id) {
			continue
		}
		q := url.Values{"q": {"account"}, "account": {"urn:li:sponsoredAccount:" + a.id}, "count": {"100"}}
		for start := 0; start < liPages*100; start += 100 {
			q.Set("start", fmt.Sprint(start))
			page, err := liGet(ctx, pc, token, "/dmpSegments", q)
			if err != nil {
				return nil, err
			}
			els := liElements(page)
			for _, s := range els {
				// Only contact lists Dust can add people to: list uploads and company lists can't be.
				if typ, _ := s["type"].(string); typ != "USER" {
					continue
				}
				name, _ := s["name"].(string)
				out = append(out, Campaign{ID: idText(s["id"]), Name: fmt.Sprintf("%s (%s)", name, a.name)})
			}
			if len(els) < 100 {
				break
			}
		}
	}
	return out, nil
}

func linkedinPush(ctx context.Context, pc *core.ProviderContext, token, segment string, leads []Lead, r *Result, onProgress func(int)) error {
	h := liHeaders(token)
	h["X-RestLi-Method"] = "BATCH_CREATE"
	for start := 0; start < len(leads); start += liBatch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+liBatch, len(leads))]
		els := make([]map[string]any, len(batch))
		for i, l := range batch {
			el := map[string]any{"action": "ADD", "userIds": []map[string]string{{"idType": "SHA256_EMAIL", "idValue": metaHash(liEmail(l.Email))}}}
			for k, v := range map[string]string{"firstName": liClip(l.FirstName, 35), "lastName": liClip(l.LastName, 35), "title": liClip(l.Title, 100), "company": liClip(l.Company, 50)} {
				if v != "" {
					el[k] = v
				}
			}
			els[i] = el
		}
		res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: LinkedInAdsURL + "/dmpSegments/" + segment + "/users", Header: h, Body: map[string]any{"elements": els}}, 400, 401, 403, 404)
		if err != nil {
			return err
		}
		if res.Status >= 400 {
			return liError(res)
		}
		var out struct {
			Elements []struct {
				Status int `json:"status"`
				Error  struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"elements"`
		}
		if err := res.Decode(&out); err != nil || len(out.Elements) != len(batch) {
			return errors.New("unexpected answer adding people")
		}
		r.Sent += len(batch)
		for i, e := range out.Elements {
			if e.Status >= 200 && e.Status < 300 {
				r.Added++
			} else {
				r.problem(batch[i].Email, "LinkedIn refused it: "+e.Error.Message)
			}
		}
		if onProgress != nil {
			onProgress(start + len(batch))
		}
	}
	return nil
}
