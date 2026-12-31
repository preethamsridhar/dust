package sending

// Salesloft: add a table's leads to a cadence with an API key (it acts as the user who made it).
// Each lead is found by email or created as a person (an existing person is never overwritten),
// then added to the cadence; someone already on it counts as already there. Finding takes one
// request per 100 leads; creating and adding take one each, within Salesloft's 600 a minute per
// team (a 429 is waited out).
//
// Person fields and cadence paging (metadata.paging.next_page) match Salesloft's v2 schemas. Not yet
// confirmed against a live account: the email_addresses[] filter, whether cadence_memberships takes
// its ids as query parameters or a body (Dust sends both), and the wording of the 422 for someone
// already on the cadence (read as "already" when it says so).

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// SalesloftURL is Salesloft's API; replaced by tests and the e2e stand-in.
var SalesloftURL = "https://api.salesloft.com/v2"

const salesloftPage = 100

func salesloftAuth(key string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + key}
}

// salesloftErrors is a 422's errors object as one line: "email_address is invalid".
func salesloftErrors(res core.JSONResponse) string {
	var out struct {
		Error  string              `json:"error"`
		Errors map[string][]string `json:"errors"`
	}
	_ = res.Decode(&out)
	if out.Error != "" {
		return out.Error
	}
	var parts []string
	for field, msgs := range out.Errors {
		for _, m := range msgs {
			if field == "base" {
				parts = append(parts, m)
			} else {
				parts = append(parts, field+" "+m)
			}
		}
	}
	sort.Strings(parts)
	if len(parts) == 0 {
		return fmt.Sprintf("HTTP %d", res.Status)
	}
	return strings.Join(parts, "; ")
}

func salesloftCampaigns(ctx context.Context, pc *core.ProviderContext, key string) ([]Campaign, error) {
	var out []Campaign
	for page := 1; page <= 50; page++ {
		q := url.Values{"per_page": {strconv.Itoa(salesloftPage)}, "page": {strconv.Itoa(page)}}
		res, err := fetch(ctx, pc, core.Request{URL: SalesloftURL + "/cadences?" + q.Encode(), Header: salesloftAuth(key)}, 401, 403)
		if err != nil {
			return nil, err
		}
		if res.Status >= 400 {
			return nil, &core.ProviderError{Message: "the API key was turned away: " + salesloftErrors(res), Status: res.Status}
		}
		var body struct {
			Data []struct {
				ID       any     `json:"id"`
				Name     string  `json:"name"`
				Archived *string `json:"archived_at"`
				Team     bool    `json:"team_cadence"`
			} `json:"data"`
			Meta struct {
				Paging struct {
					Next *int `json:"next_page"`
				} `json:"paging"`
			} `json:"metadata"`
		}
		if err := res.Decode(&body); err != nil {
			return nil, errors.New("unexpected answer listing cadences")
		}
		for _, c := range body.Data {
			if c.Archived != nil && *c.Archived != "" {
				continue
			}
			status := "personal"
			if c.Team {
				status = "team"
			}
			out = append(out, Campaign{ID: idText(c.ID), Name: c.Name, Status: status})
		}
		if body.Meta.Paging.Next == nil || len(body.Data) == 0 {
			break
		}
	}
	return out, nil
}

func salesloftPush(ctx context.Context, pc *core.ProviderContext, key, cadence string, leads []Lead, r *Result, onProgress func(int)) error {
	h := salesloftAuth(key)
	for start := 0; start < len(leads); start += salesloftPage {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := leads[start:min(start+salesloftPage, len(leads))]

		// Who Salesloft already has, by email.
		q := url.Values{"per_page": {strconv.Itoa(salesloftPage)}}
		for _, l := range batch {
			q.Add("email_addresses[]", strings.ToLower(l.Email))
		}
		res, err := fetch(ctx, pc, core.Request{URL: SalesloftURL + "/people?" + q.Encode(), Header: h}, 401, 403)
		if err != nil {
			return err
		}
		if res.Status >= 400 {
			return &core.ProviderError{Message: "the API key was turned away: " + salesloftErrors(res), Status: res.Status}
		}
		var found struct {
			Data []struct {
				ID    any    `json:"id"`
				Email string `json:"email_address"`
			} `json:"data"`
		}
		if err := res.Decode(&found); err != nil {
			return errors.New("unexpected answer looking people up")
		}
		ids := map[string]string{}
		for _, p := range found.Data {
			ids[strings.ToLower(p.Email)] = idText(p.ID)
		}

		seen := map[string]bool{}
		for _, l := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			email := strings.ToLower(l.Email)
			id := ids[email]
			if id == "" {
				person := fields(map[string]any{"email_address": email, "first_name": l.FirstName, "last_name": l.LastName, "title": l.Title,
					"person_company_name": l.Company, "person_company_website": l.Website, "linkedin_url": l.LinkedIn, "custom_fields": custom(l, nil)})
				res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: SalesloftURL + "/people", Header: h, Body: person}, 422)
				if err != nil {
					return err
				}
				if res.Status == 422 {
					r.Sent++
					r.problem(l.Email, "Salesloft didn't create the person: "+salesloftErrors(res))
					continue
				}
				var made struct {
					Data struct {
						ID any `json:"id"`
					} `json:"data"`
				}
				if err := res.Decode(&made); err != nil || idText(made.Data.ID) == "" {
					return errors.New("unexpected answer creating a person")
				}
				id = idText(made.Data.ID)
				ids[email] = id
			}
			r.Sent++
			if seen[id] {
				r.Already++
				continue
			}
			seen[id] = true
			mq := url.Values{"person_id": {id}, "cadence_id": {cadence}}
			res, err := fetch(ctx, pc, core.Request{Method: "POST", URL: SalesloftURL + "/cadence_memberships?" + mq.Encode(), Header: h, Body: map[string]any{"person_id": id, "cadence_id": cadence}}, 422, 403, 404)
			if err != nil {
				return err
			}
			switch {
			case res.Status < 300:
				r.Added++
			case res.Status == 422 && strings.Contains(strings.ToLower(salesloftErrors(res)), "already"):
				r.Already++
			case res.Status == 404:
				return &core.ProviderError{Message: "the cadence wasn't found, or isn't visible to the API key's user", Status: 404}
			default:
				r.problem(l.Email, "Salesloft didn't add the person to the cadence: "+salesloftErrors(res))
			}
		}
		if onProgress != nil {
			onProgress(r.Sent)
		}
	}
	return nil
}
