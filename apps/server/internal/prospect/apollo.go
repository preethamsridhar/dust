package prospect

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Apollo: people search (free, masked last names, no emails), then bulk people enrichment by
// Apollo ID to reveal who they are (1 credit per person matched); company search costs 1 credit
// per page. https://docs.apollo.io/reference/people-api-search

const apolloBase = "https://api.apollo.io/api/v1/"

type apollo struct{}

// Apollo's placeholder for an email the account hasn't unlocked.
var apolloLocked = regexp.MustCompile(`(?i)email_not_unlocked`)

func apolloHeaders(key string) map[string]string {
	return map[string]string{"x-api-key": key, "Cache-Control": "no-cache", "accept": "application/json"}
}

// params are the search's filters. keyword is one of the people keywords: Apollo reads several
// words in q_keywords as all of them, so each keyword is a search of its own.
func (apollo) params(q Query, keyword string, page, per int) url.Values {
	v := url.Values{}
	f := q.Filters
	if q.Kind == People {
		v["person_titles[]"] = f.Titles
		v["person_locations[]"] = f.Locations
		if keyword != "" {
			v.Set("q_keywords", keyword)
		}
	} else {
		v["organization_locations[]"] = f.Locations
		v["q_organization_keyword_tags[]"] = f.Keywords
	}
	v["q_organization_domains_list[]"] = f.Domains
	for _, t := range f.Technologies {
		v.Add("currently_using_any_of_technology_uids[]", apolloTech(t))
	}
	if q.Kind == Companies {
		v["q_organization_job_titles[]"] = f.Hiring
		if f.FundedSince != "" {
			v.Set("latest_funding_date_range[min]", f.FundedSince)
		}
	}
	if f.MinEmployees > 0 || f.MaxEmployees > 0 {
		hi := f.MaxEmployees
		if hi == 0 {
			hi = openEnded
		}
		v.Set("organization_num_employees_ranges[]", fmt.Sprintf("%d,%d", max(1, f.MinEmployees), hi))
	}
	for k, l := range v {
		if len(l) == 0 {
			delete(v, k)
		}
	}
	v.Set("page", strconv.Itoa(page))
	v.Set("per_page", strconv.Itoa(per))
	return v
}

func (a apollo) search(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	if q.Kind == People {
		return a.people(ctx, pc, key, q)
	}
	return a.companies(ctx, pc, key, q)
}

func (a apollo) people(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	var res Result
	type found struct {
		ID string `json:"id"`
	}
	var ids []string
	collected := map[string]bool{}
	keywords := q.Filters.Keywords
	if len(keywords) == 0 {
		keywords = []string{""}
	}
	// Apollo pages by page × per_page, so per_page stays the same on every page.
	per := min(100, q.Limit)
	for _, keyword := range keywords {
		for page := 1; len(ids) < q.Limit; page++ {
			r, err := fetch(ctx, pc, core.Request{Method: "POST", URL: apolloBase + "mixed_people/api_search?" + a.params(q, keyword, page, per).Encode(),
				Header: apolloHeaders(key)}, false)
			if err != nil {
				return res, err
			}
			var body struct {
				Total  int     `json:"total_entries"`
				People []found `json:"people"`
			}
			if r.Status == 404 {
				break
			}
			if err := r.Decode(&body); err != nil {
				return res, &core.ProviderError{Message: "unreadable search answer"}
			}
			if page == 1 {
				res.Total += body.Total
			}
			for _, p := range body.People {
				if p.ID != "" && !collected[p.ID] {
					collected[p.ID] = true
					ids = append(ids, p.ID)
				}
			}
			if len(body.People) < per || page*per >= body.Total || page >= 500 {
				break
			}
		}
	}
	if len(ids) > q.Limit {
		ids = ids[:q.Limit]
	}

	type person struct {
		FirstName    string `json:"first_name"`
		LastName     string `json:"last_name"`
		Title        string `json:"title"`
		Email        string `json:"email"`
		LinkedIn     string `json:"linkedin_url"`
		City         string `json:"city"`
		State        string `json:"state"`
		Country      string `json:"country"`
		Organization struct {
			Name    string `json:"name"`
			Domain  string `json:"primary_domain"`
			Website string `json:"website_url"`
		} `json:"organization"`
	}
	seen := map[string]bool{}
	for start := 0; start < len(ids); start += 10 {
		batch := ids[start:min(start+10, len(ids))]
		details := make([]map[string]string, len(batch))
		for i, id := range batch {
			details[i] = map[string]string{"id": id}
		}
		r, err := fetch(ctx, pc, core.Request{Method: "POST", URL: apolloBase + "people/bulk_match?reveal_personal_emails=false&reveal_phone_number=false",
			Header: apolloHeaders(key), Body: map[string]any{"details": details}}, true)
		if err != nil {
			return res, err
		}
		if r.Status == 404 {
			return res, &core.ProviderError{Message: "enrichment isn't available to this API key (HTTP 404)", Status: 404}
		}
		var body struct {
			Matches []*person `json:"matches"`
		}
		if err := r.Decode(&body); err != nil {
			return res, &core.ProviderError{Message: "unreadable enrichment answer"}
		}
		for i := range batch {
			var p *person
			if i < len(body.Matches) {
				p = body.Matches[i]
			}
			if p == nil || strings.TrimSpace(p.LastName) == "" {
				res.Skipped++
				continue
			}
			res.Credits++
			email := strings.TrimSpace(p.Email)
			if apolloLocked.MatchString(email) {
				email = ""
			}
			domain := core.ExtractDomain(p.Organization.Domain)
			if domain == "" {
				domain = core.ExtractDomain(p.Organization.Website)
			}
			li := linkedIn(p.LinkedIn)
			k := strings.ToLower(firstNonEmpty(li, p.FirstName+" "+p.LastName+"@"+domain))
			if seen[k] {
				continue
			}
			seen[k] = true
			res.Rows = append(res.Rows, []string{strings.TrimSpace(p.FirstName), strings.TrimSpace(p.LastName), strings.TrimSpace(p.Title),
				strings.TrimSpace(p.Organization.Name), domain, email, li, joinNonEmpty(p.City, p.State, p.Country)})
		}
	}
	return res, nil
}

func (a apollo) companies(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error) {
	var res Result
	type org struct {
		Name      string `json:"name"`
		Domain    string `json:"primary_domain"`
		Website   string `json:"website_url"`
		Industry  string `json:"industry"`
		Employees any    `json:"estimated_num_employees"`
		Founded   any    `json:"founded_year"`
		City      string `json:"city"`
		State     string `json:"state"`
		Country   string `json:"country"`
		LinkedIn  string `json:"linkedin_url"`
	}
	seen := map[string]bool{}
	got := 0
	per := min(100, q.Limit)
	for page := 1; got < q.Limit; page++ {
		r, err := fetch(ctx, pc, core.Request{Method: "POST", URL: apolloBase + "mixed_companies/search?" + a.params(q, "", page, per).Encode(),
			Header: apolloHeaders(key)}, true)
		if err != nil {
			return res, err
		}
		if r.Status == 404 {
			break
		}
		res.Credits++
		var body struct {
			Pagination struct {
				Total int `json:"total_entries"`
			} `json:"pagination"`
			Organizations []org `json:"organizations"`
			Accounts      []org `json:"accounts"`
		}
		if err := r.Decode(&body); err != nil {
			return res, &core.ProviderError{Message: "unreadable search answer"}
		}
		res.Total = body.Pagination.Total
		all := append(body.Accounts, body.Organizations...)
		got += len(all)
		for _, o := range all {
			domain := core.ExtractDomain(o.Domain)
			if domain == "" {
				domain = core.ExtractDomain(o.Website)
			}
			k := strings.ToLower(firstNonEmpty(domain, strings.TrimSpace(o.Name)))
			if k == "" || seen[k] || len(res.Rows) >= q.Limit {
				continue
			}
			seen[k] = true
			res.Rows = append(res.Rows, []string{strings.TrimSpace(o.Name), domain, titleCase(o.Industry), numText(o.Employees),
				joinNonEmpty(o.City, o.State, o.Country), numText(o.Founded), linkedIn(o.LinkedIn)})
		}
		if len(all) < per || page*per >= res.Total || page >= 500 {
			break
		}
	}
	return res, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// numText writes a JSON number as text ("1200", not "1.2e+03"); "" for anything else.
func numText(v any) string {
	switch n := v.(type) {
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case string:
		if _, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return strings.TrimSpace(n)
		}
	}
	return ""
}

// apolloTech is a technology as Apollo names it: lower case, with underscores for spaces and dots
// ("Google Analytics" is google_analytics, "wordpress.org" is wordpress_org).
func apolloTech(t string) string {
	return strings.NewReplacer(" ", "_", ".", "_").Replace(strings.ToLower(strings.TrimSpace(t)))
}
