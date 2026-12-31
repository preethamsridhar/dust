package prospect

import (
	"context"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Prospeo: person and company search, 25 results a page, 1 credit per page that finds anyone (a
// page served again within 30 days is free). Search results carry no email: the waterfalls find
// it. https://prospeo.io/api-docs/search-person, /search-company, /filters-documentation

type prospeo struct{}

const prospeoPerPage = 25

func (prospeo) filters(q Query) (map[string]any, error) {
	f := q.Filters
	out := map[string]any{}
	if len(f.Titles) > 0 {
		out["person_job_title"] = map[string]any{"include": f.Titles, "match_mode": "CONTAINS"}
	}
	if len(f.Keywords) > 0 {
		if len(f.Keywords) > 20 {
			return nil, inputErr("Prospeo takes up to 20 keywords")
		}
		for _, k := range f.Keywords {
			if n := len([]rune(k)); n < 3 || n > 100 {
				return nil, inputErr("Prospeo keywords need at least 3 characters: %s", k)
			}
		}
		out["company_keywords"] = map[string]any{"include": f.Keywords}
	}
	if len(f.Locations) > 0 {
		// Prospeo's own place names ("Texas, United States"): it says which one it doesn't know.
		key := "company_location_search"
		if q.Kind == People {
			key = "person_location_search"
		}
		out[key] = map[string]any{"include": f.Locations}
	}
	if len(f.Domains) > 0 {
		if len(f.Domains) > 500 {
			return nil, inputErr("Prospeo takes up to 500 domains")
		}
		out["company"] = map[string]any{"websites": map[string]any{"include": f.Domains}}
	}
	if f.MinEmployees > 0 || f.MaxEmployees > 0 {
		lo, hi := max(f.MinEmployees, 1), f.MaxEmployees
		if hi == 0 || hi > 999999 {
			hi = 999999
		}
		out["company_headcount_custom"] = map[string]any{"min": min(lo, 999998), "max": hi}
	}
	return out, nil
}

// prospeoRefusal turns Prospeo's error answer (HTTP 400 with an error_code) into words.
func prospeoRefusal(r core.JSONResponse) error {
	code, detail := prospeoField(r, "error_code"), prospeoField(r, "filter_error")
	switch code {
	case "INVALID_API_KEY":
		return &core.ProviderError{Message: "API key rejected", Status: r.Status}
	case "INSUFFICIENT_CREDITS":
		return &core.ProviderError{Message: "out of credits", Status: r.Status}
	case "PLAN_REQUIRED":
		return &core.ProviderError{Message: "your plan can't use " + detail, Status: r.Status}
	case "SERVICE_TEMPORARILY_UNAVAILABLE":
		return &core.ProviderError{Message: "temporarily unavailable, try again shortly", Status: r.Status, Retryable: true}
	}
	if detail != "" {
		return &core.ProviderError{Message: detail, Status: r.Status}
	}
	if code == "" {
		code = "unreadable error"
	}
	return &core.ProviderError{Message: strings.ToLower(strings.ReplaceAll(code, "_", " ")), Status: r.Status}
}

func (p prospeo) search(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	filters, err := p.filters(q)
	if err != nil {
		return Result{}, err
	}
	path := "search-company"
	if q.Kind == People {
		path = "search-person"
	}
	var res Result
	seen := map[string]bool{}
	for page := 1; len(res.Rows) < q.Limit && page <= 1000; page++ {
		r, err := fetch(ctx, pc, core.Request{Method: "POST", URL: "https://api.prospeo.io/" + path,
			Header: map[string]string{"X-KEY": key}, Body: map[string]any{"page": page, "filters": filters}}, true, 400)
		if err != nil {
			return res, err
		}
		if r.Status == 400 {
			if prospeoField(r, "error_code") == "NO_RESULTS" {
				break
			}
			return res, prospeoRefusal(r)
		}
		var body struct {
			Free    bool `json:"free"`
			Results []struct {
				Person  map[string]any `json:"person"`
				Company map[string]any `json:"company"`
			} `json:"results"`
			Pagination struct {
				TotalPage  int `json:"total_page"`
				TotalCount int `json:"total_count"`
			} `json:"pagination"`
		}
		if err := r.Decode(&body); err != nil {
			return res, &core.ProviderError{Message: "unreadable search answer"}
		}
		res.Total = body.Pagination.TotalCount
		if len(body.Results) > 0 && !body.Free {
			res.Credits++
		}
		for _, it := range body.Results {
			if len(res.Rows) == q.Limit {
				break
			}
			row, k := p.row(q.Kind, it.Person, it.Company)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			res.Rows = append(res.Rows, row)
		}
		if len(body.Results) < prospeoPerPage || page >= body.Pagination.TotalPage {
			break
		}
	}
	return res, nil
}

// prospeoField reads a top-level text field of an answer; "" when it isn't there.
func prospeoField(r core.JSONResponse, key string) string {
	if r.Body == nil {
		return ""
	}
	if n := r.Body.Get(key); n != nil {
		return strings.TrimSpace(n.Text())
	}
	return ""
}

func prospeoPlace(loc map[string]any) string {
	return joinNonEmpty(text(loc, "city"), text(loc, "state"), text(loc, "country"))
}

func (prospeo) row(kind Kind, person, company map[string]any) ([]string, string) {
	domain := firstNonEmpty(core.ExtractDomain(text(company, "domain")), core.ExtractDomain(text(company, "website")))
	cloc, _ := company["location"].(map[string]any)
	if kind == People {
		loc, _ := person["location"].(map[string]any)
		li := linkedIn(text(person, "linkedin_url"))
		first, last := text(person, "first_name"), text(person, "last_name")
		key := strings.ToLower(firstNonEmpty(text(person, "person_id"), li))
		if first == "" && last == "" {
			key = ""
		}
		// Search never reveals an email: the email column is left for the waterfall.
		return []string{first, last, titleCase(text(person, "current_job_title")), text(company, "name"), domain, "", li, prospeoPlace(loc)}, key
	}
	name := text(company, "name")
	return []string{name, domain, text(company, "industry"), numText(company["employee_count"]), prospeoPlace(cloc),
		numText(company["founded"]), linkedIn(text(company, "linkedin_url"))}, strings.ToLower(firstNonEmpty(text(company, "company_id"), domain, name))
}
