package prospect

import (
	"context"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// People Data Labs: person and company search with an Elasticsearch query, 1 credit per record
// returned, paged with a scroll token. https://docs.peopledatalabs.com/docs/reference-person-search-api

type pdl struct{}

// anyOf matches when any value matches the field.
func anyOf(field string, values []string) map[string]any {
	should := make([]any, len(values))
	for i, v := range values {
		should[i] = map[string]any{"match": map[string]any{field: v}}
	}
	return map[string]any{"bool": map[string]any{"should": should}}
}

func (pdl) query(q Query) map[string]any {
	f := q.Filters
	people := q.Kind == People
	var must []any
	if len(f.Titles) > 0 {
		must = append(must, anyOf("job_title", f.Titles))
	}
	if len(f.Keywords) > 0 {
		must = append(must, anyOf(map[bool]string{true: "job_company_industry", false: "industry"}[people], f.Keywords))
	}
	if len(f.Locations) > 0 {
		must = append(must, anyOf(map[bool]string{true: "location_name", false: "location.name"}[people], f.Locations))
	}
	if len(f.Domains) > 0 {
		must = append(must, map[string]any{"terms": map[string]any{map[bool]string{true: "job_company_website", false: "website"}[people]: f.Domains}})
	}
	if f.MinEmployees > 0 || f.MaxEmployees > 0 {
		r := map[string]any{}
		if f.MinEmployees > 0 {
			r["gte"] = f.MinEmployees
		}
		if f.MaxEmployees > 0 {
			r["lte"] = f.MaxEmployees
		}
		must = append(must, map[string]any{"range": map[string]any{map[bool]string{true: "job_company_employee_count", false: "employee_count"}[people]: r}})
	}
	return map[string]any{"bool": map[string]any{"must": must}}
}

func (p pdl) search(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	path := "company/search"
	if q.Kind == People {
		path = "person/search"
	}
	var res Result
	seen := map[string]bool{}
	scroll := ""
	got := 0
	for got < q.Limit {
		body := map[string]any{"query": p.query(q), "size": min(100, q.Limit-got)}
		if scroll != "" {
			body["scroll_token"] = scroll
		}
		r, err := fetch(ctx, pc, core.Request{Method: "POST", URL: "https://api.peopledatalabs.com/v5/" + path,
			Header: map[string]string{"X-Api-Key": key, "accept": "application/json"}, Body: body}, true)
		if err != nil {
			return res, err
		}
		if r.Status == 404 {
			break
		}
		var page struct {
			Total  int              `json:"total"`
			Scroll *string          `json:"scroll_token"`
			Data   []map[string]any `json:"data"`
		}
		if err := r.Decode(&page); err != nil {
			return res, &core.ProviderError{Message: "unreadable search answer"}
		}
		res.Total = page.Total
		got += len(page.Data)
		res.Credits += float64(len(page.Data))
		for _, d := range page.Data {
			row, k := p.row(q.Kind, d)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			res.Rows = append(res.Rows, row)
		}
		if len(page.Data) == 0 || page.Scroll == nil || *page.Scroll == "" {
			break
		}
		scroll = *page.Scroll
	}
	return res, nil
}

// text reads a string field; "" for anything else (PDL sends `true` for a field the plan can't see).
func text(d map[string]any, key string) string {
	s, _ := d[key].(string)
	return strings.TrimSpace(s)
}

func (pdl) row(kind Kind, d map[string]any) ([]string, string) {
	if kind == People {
		domain := core.ExtractDomain(text(d, "job_company_website"))
		li := linkedIn(text(d, "linkedin_url"))
		first, last := titleCase(text(d, "first_name")), titleCase(text(d, "last_name"))
		key := strings.ToLower(firstNonEmpty(li, text(d, "id"), first+" "+last+"@"+domain))
		if first == "" && last == "" {
			key = ""
		}
		return []string{first, last, titleCase(text(d, "job_title")), titleCase(text(d, "job_company_name")), domain,
			strings.ToLower(text(d, "work_email")), li, titleCase(text(d, "location_name"))}, key
	}
	domain := core.ExtractDomain(text(d, "website"))
	loc, _ := d["location"].(map[string]any)
	name := titleCase(text(d, "name"))
	return []string{name, domain, titleCase(text(d, "industry")), numText(d["employee_count"]), titleCase(text(loc, "name")),
		numText(d["founded"]), linkedIn(text(d, "linkedin_url"))}, strings.ToLower(firstNonEmpty(domain, name))
}
