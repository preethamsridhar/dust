package prospect

import (
	"context"
	"regexp"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Ocean.io: company search, and the only source here that finds lookalikes: companies like the
// seed domains given. 0.2 credits per company returned; pages follow a searchAfter cursor.
// https://app.ocean.io/docs/searchCompaniesV3, /docs/credits, /docs/errors, /docs/rate-limiting

type ocean struct{}

// oceanCreditsPerCompany is Ocean.io's price for each company a search returns.
const oceanCreditsPerCompany = 0.2

var countryCode = regexp.MustCompile(`^[A-Za-z]{2}$`)

func (ocean) filters(q Query) (map[string]any, error) {
	f := q.Filters
	if q.Kind == People {
		return nil, inputErr("Ocean.io finds companies, not people")
	}
	if len(f.Keywords) > 0 {
		return nil, inputErr("Ocean.io: use Similar to, Domains, Locations or a headcount")
	}
	out := map[string]any{}
	if len(f.SimilarTo) > 0 {
		out["lookalikeDomains"] = f.SimilarTo
	}
	if len(f.Domains) > 0 {
		out["includeDomains"] = f.Domains
	}
	if len(f.Locations) > 0 {
		var codes []string
		for _, l := range f.Locations {
			if !countryCode.MatchString(l) {
				return nil, inputErr("Ocean.io takes countries as two-letter codes (us, de, gb): %s", l)
			}
			codes = append(codes, strings.ToLower(l))
		}
		out["primaryLocations"] = map[string]any{"includeCountries": codes}
	}
	if f.MinEmployees > 0 || f.MaxEmployees > 0 {
		r := map[string]any{}
		if f.MinEmployees > 0 {
			r["from"] = f.MinEmployees
		}
		if f.MaxEmployees > 0 {
			r["to"] = f.MaxEmployees
		}
		out["employeeCountLinkedin"] = r
	}
	return out, nil
}

// oceanRefusal turns Ocean.io's error answer ({"detail": text, or a list of problems}) into words.
func oceanRefusal(r core.JSONResponse) error {
	var msgs []string
	if d := r.Body.Get("detail"); d != nil {
		if d.Kind == 'a' {
			for _, p := range d.Vals {
				if m := p.Get("msg"); m != nil && m.Kind == 's' {
					msgs = append(msgs, m.Str)
				}
			}
		} else if d.Kind == 's' {
			msgs = append(msgs, d.Str)
		}
	}
	msg := strings.Join(msgs, "; ")
	switch {
	// Its docs give both 401 and 403 for a missing or unknown token.
	case r.Status == 401 || (r.Status == 403 && (strings.Contains(msg, "Invalid API token") || strings.Contains(msg, "should be provided"))):
		return &core.ProviderError{Message: "API key rejected", Status: r.Status}
	case r.Status == 402:
		return &core.ProviderError{Message: "out of credits", Status: r.Status}
	case msg == "":
		msg = "refused the search"
	}
	return &core.ProviderError{Message: msg, Status: r.Status}
}

func (o ocean) search(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	filters, err := o.filters(q)
	if err != nil {
		return Result{}, err
	}
	var res Result
	seen := map[string]bool{}
	after := ""
	for page := 0; len(res.Rows) < q.Limit && page < 100; page++ {
		body := map[string]any{"size": q.Limit - len(res.Rows), "companiesFilters": filters}
		if after != "" {
			body["searchAfter"] = after
		}
		// The token goes in the header only: Ocean.io refuses a token sent twice.
		r, err := fetch(ctx, pc, core.Request{Method: "POST", URL: "https://api.ocean.io/v3/search/companies",
			Header: map[string]string{"X-Api-Token": key}, Body: body}, true, 400, 401, 402, 403, 404, 422)
		if err != nil {
			return res, err
		}
		if r.Status >= 400 {
			return res, oceanRefusal(r)
		}
		var page struct {
			Companies []struct {
				Company map[string]any `json:"company"`
			} `json:"companies"`
			Total       int    `json:"total"`
			SearchAfter string `json:"searchAfter"`
		}
		if err := r.Decode(&page); err != nil {
			return res, &core.ProviderError{Message: "unreadable search answer"}
		}
		res.Total = page.Total
		// Every company returned is charged, kept or not.
		res.Credits = roundCredits(res.Credits + oceanCreditsPerCompany*float64(len(page.Companies)))
		for _, it := range page.Companies {
			if len(res.Rows) == q.Limit {
				break
			}
			row, k := o.row(it.Company)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			res.Rows = append(res.Rows, row)
		}
		if after = page.SearchAfter; after == "" || len(page.Companies) == 0 {
			break
		}
	}
	return res, nil
}

// roundCredits keeps sums of 0.2 from drifting (0.6000000000000001).
func roundCredits(c float64) float64 {
	return float64(int64(c*1000+0.5)) / 1000
}

func (ocean) row(c map[string]any) ([]string, string) {
	domain := core.ExtractDomain(text(c, "domain"))
	industry := ""
	if l, ok := c["industries"].([]any); ok && len(l) > 0 {
		industry, _ = l[0].(string)
	}
	employees := numText(c["employeeCountLinkedin"])
	if employees == "" {
		employees = firstNonEmpty(numText(c["employeeCountOcean"]), text(c, "companySize"))
	}
	li := ""
	if m, ok := c["medias"].(map[string]any); ok {
		if l, ok := m["linkedin"].(map[string]any); ok {
			li = linkedIn(text(l, "url"))
		}
	}
	return []string{text(c, "name"), domain, industry, employees, strings.ToUpper(text(c, "primaryCountry")), numText(c["yearFounded"]), li}, strings.ToLower(domain)
}
