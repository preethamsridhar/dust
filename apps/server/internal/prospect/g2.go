package prospect

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// G2 buyer intent: the companies researching your product, its category or its competitors on G2
// (and Capterra, GetApp, Software Advice), each with an intent score from 0 to 100 over the last 7
// days and its activity. Part of a G2 Buyer Intent subscription: no credits per company. Needs an
// API token with the buyer_intent.read scope, from my.g2.com/developers.
// https://data.g2.com/api/v2/docs/index.html (openapi/v2.yaml: getBuyerIntentInteractions)

type g2 struct{}

// g2Now is the clock recent activity is counted back from (tests set it).
var g2Now = time.Now

// g2DefaultDays is how far back activity counts when no window is given.
const g2DefaultDays = 30

var g2Header = []string{"Company", "Domain", "Intent score", "Activity", "Last seen", "Country", "Industry", "Employees"}

func (g2) params(q Query) (url.Values, error) {
	f := q.Filters
	if q.Kind == People {
		return nil, inputErr("G2 finds companies, not people")
	}
	if f.IntentProduct == "" {
		return nil, inputErr("G2: name your product on G2 (its slug, as in g2.com/products/<slug>)")
	}
	if len(f.Keywords)+len(f.Locations)+len(f.Titles)+len(f.Technologies)+len(f.Hiring) > 0 || f.FundedSince != "" || f.MinEmployees > 0 || f.MaxEmployees > 0 {
		return nil, inputErr("G2: use your product, a minimum intent score, recent activity or domains")
	}
	days := f.ActiveDays
	if days == 0 {
		days = g2DefaultDays
	}
	v := url.Values{}
	v.Set("dimensions", "company_name,company_domain,company_country,company_industry,company_employees,company_intent_score")
	v.Set("measures", "total_activity,last_seen_at")
	v.Set("sort", "-company_intent_score")
	v.Set("dimension_filters[day_gteq]", g2Now().UTC().AddDate(0, 0, -days).Format("2006-01-02"))
	if f.MinIntent > 0 {
		v.Set("dimension_filters[company_intent_score_gteq]", strconv.Itoa(f.MinIntent))
	}
	if len(f.Domains) > 0 {
		v.Set("dimension_filters[company_domain_in]", strings.Join(f.Domains, ","))
	}
	return v, nil
}

// g2Refusal turns G2's error answer ({"errors": [{"status", "title"}]}) into words.
func g2Refusal(r core.JSONResponse, product string) error {
	var msgs []string
	if errs := r.Body.Get("errors"); errs != nil && errs.Kind == 'a' {
		for _, e := range errs.Vals {
			if t := e.Get("title"); t != nil && t.Kind == 's' && t.Str != "" {
				msgs = append(msgs, t.Str)
			}
		}
	}
	switch r.Status {
	case 401, 403:
		return &core.ProviderError{Message: "API key rejected", Status: r.Status}
	case 404:
		return &core.ProviderError{Message: "no product " + product + " on your G2 account: use its id or the slug in g2.com/products/<slug>", Status: r.Status}
	}
	msg := strings.Join(msgs, "; ")
	if msg == "" {
		msg = "refused the search"
	}
	return &core.ProviderError{Message: msg, Status: r.Status}
}

func (g g2) search(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	params, err := g.params(q)
	if err != nil {
		return Result{}, err
	}
	res := Result{Header: g2Header}
	seen := map[string]bool{}
	endpoint := "https://data.g2.com/api/v2/products/" + url.PathEscape(q.Filters.IntentProduct) + "/buyer_intent"
	for page := 0; len(res.Rows) < q.Limit && page < 100; page++ {
		params.Set("page[size]", strconv.Itoa(min(250, q.Limit-len(res.Rows))))
		r, err := fetch(ctx, pc, core.Request{Method: "GET", URL: endpoint + "?" + params.Encode(),
			Header: map[string]string{"Authorization": "Bearer " + key}}, false, 400, 401, 403, 404, 422)
		if err != nil {
			return res, err
		}
		if r.Status >= 400 {
			return res, g2Refusal(r, q.Filters.IntentProduct)
		}
		var ans struct {
			Data []struct {
				Attributes map[string]any `json:"attributes"`
			} `json:"data"`
			Links struct {
				Next *string `json:"next"`
			} `json:"links"`
		}
		if err := r.Decode(&ans); err != nil {
			return res, &core.ProviderError{Message: "unreadable search answer"}
		}
		for _, it := range ans.Data {
			if len(res.Rows) == q.Limit {
				break
			}
			row, k := g.row(it.Attributes)
			if k == "" {
				// No domain: nothing to enrich it by, so it is left out, and counted.
				res.Skipped++
				continue
			}
			if seen[k] {
				continue
			}
			seen[k] = true
			res.Rows = append(res.Rows, row)
		}
		after := g2Cursor(ans.Links.Next)
		if after == "" || len(ans.Data) == 0 {
			break
		}
		params.Set("page[after]", after)
	}
	// G2 gives no count of all matches.
	res.Total = len(res.Rows) + res.Skipped
	return res, nil
}

// g2Cursor is the page[after] cursor of a next link; "" when there is none, or the link points
// anywhere but G2's API (the token is never sent elsewhere).
func g2Cursor(next *string) string {
	if next == nil || *next == "" {
		return ""
	}
	u, err := url.Parse(*next)
	if err != nil || u.Scheme != "https" || u.Host != "data.g2.com" {
		return ""
	}
	return u.Query().Get("page[after]")
}

func (g2) row(a map[string]any) ([]string, string) {
	domain := core.ExtractDomain(text(a, "company_domain"))
	seen := text(a, "last_seen_at")
	if len(seen) > 10 {
		seen = seen[:10]
	}
	employees := text(a, "company_employees")
	if employees == "" {
		employees = numText(a["company_employees"])
	}
	return []string{text(a, "company_name"), domain, numText(a["company_intent_score"]), numText(a["total_activity"]), seen,
		text(a, "company_country"), text(a, "company_industry"), employees}, strings.ToLower(domain)
}
