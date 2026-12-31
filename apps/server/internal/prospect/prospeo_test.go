package prospect

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const (
	prospeoPeople    = "api.prospeo.io/search-person"
	prospeoCompanies = "api.prospeo.io/search-company"
)

var prospeoKey = map[string]string{"prospeo": "px-789"}

// prospeoPage is a page of n people (25 a page at most), numbered from first.
func prospeoPage(first, n, page, pages, total int) string {
	var rs []string
	for i := first; i < first+n; i++ {
		rs = append(rs, fmt.Sprintf(`{"person":{"person_id":"p%d","first_name":"Person%d","last_name":"Example","full_name":"Person%d Example","current_job_title":"VP Sales",
"linkedin_url":"https://www.linkedin.com/in/p%d","location":{"country":"United States","state":"Texas","city":"Austin"},"email":{"status":"VERIFIED","revealed":false},"mobile":{"revealed":false}},
"company":{"name":"Acme","website":"https://www.acme.example","domain":"acme.example","industry":"Software Development","employee_count":240}}`, i, i, i, i))
	}
	return fmt.Sprintf(`{"error":false,"free":false,"results":[%s],"pagination":{"current_page":%d,"per_page":25,"total_page":%d,"total_count":%d}}`, strings.Join(rs, ","), page, pages, total)
}

func TestProspeo(t *testing.T) {
	t.Run("people: maps the filters, pages 25 at a time and pays a credit a page", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			prospeoPeople: func(c call) (int, string) {
				switch c.body["page"] {
				case float64(1):
					return 200, prospeoPage(0, 25, 1, 3, 60)
				case float64(2):
					return 200, prospeoPage(25, 25, 2, 3, 60)
				}
				return 200, prospeoPage(50, 10, 3, 3, 60)
			},
		}}
		res := search(t, f, prospeoKey, Query{Provider: "prospeo", Kind: People, Limit: 30, Filters: Filters{
			Titles: []string{"VP Sales"}, Keywords: []string{"fintech"}, Locations: []string{"Texas, United States"}, Domains: []string{"https://www.acme.example/about"}, MinEmployees: 100,
		}})
		equal(t, len(res.Rows), 30)
		equal(t, res.Rows[0], []string{"Person0", "Example", "VP Sales", "Acme", "acme.example", "", "https://www.linkedin.com/in/p0", "Austin, Texas, United States"})
		equal(t, res.Total, 60)
		// Two pages for 30 people: a credit each.
		equal(t, res.Credits, 2.0)
		calls := f.to(prospeoPeople)
		equal(t, len(calls), 2)
		equal(t, calls[0].method, "POST")
		equal(t, calls[0].header.Get("X-KEY"), "px-789")
		equal[any](t, calls[0].body["filters"], map[string]any{
			"person_job_title":         map[string]any{"include": []any{"VP Sales"}, "match_mode": "CONTAINS"},
			"company_keywords":         map[string]any{"include": []any{"fintech"}},
			"person_location_search":   map[string]any{"include": []any{"Texas, United States"}},
			"company":                  map[string]any{"websites": map[string]any{"include": []any{"acme.example"}}},
			"company_headcount_custom": map[string]any{"min": float64(100), "max": float64(999999)},
		})
	})

	t.Run("a page Prospeo serves again within 30 days is free", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			prospeoPeople: func(call) (int, string) {
				return 200, strings.Replace(prospeoPage(0, 3, 1, 1, 3), `"free":false`, `"free":true`, 1)
			},
		}}
		res := search(t, f, prospeoKey, Query{Provider: "prospeo", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"VP Sales"}}})
		equal(t, len(res.Rows), 3)
		equal(t, res.Credits, 0.0)
	})

	t.Run("no results is an empty result, not an error", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			prospeoPeople: func(call) (int, string) { return 400, `{"error":true,"error_code":"NO_RESULTS"}` },
		}}
		res := search(t, f, prospeoKey, Query{Provider: "prospeo", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"Astronaut"}}})
		equal(t, len(res.Rows), 0)
		equal(t, res.Credits, 0.0)
	})

	t.Run("companies, with a headcount ceiling", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			prospeoCompanies: func(call) (int, string) {
				return 200, `{"error":false,"free":false,"results":[{"company":{"name":"Umbrella","website":"https://umbrella.example","domain":"umbrella.example","industry":"Biotechnology",
"employee_count":300,"founded":1999,"linkedin_url":"https://www.linkedin.com/company/umbrella","location":{"country":"United States","state":"Missouri","city":"Raccoon City"}}}],
"pagination":{"current_page":1,"per_page":25,"total_page":1,"total_count":1}}`
			},
		}}
		res := search(t, f, prospeoKey, Query{Provider: "prospeo", Kind: Companies, Limit: 10, Filters: Filters{Keywords: []string{"biotech"}, MaxEmployees: 500}})
		equal(t, res.Rows, [][]string{{"Umbrella", "umbrella.example", "Biotechnology", "300", "Raccoon City, Missouri, United States", "1999", "https://www.linkedin.com/company/umbrella"}})
		equal(t, res.Credits, 1.0)
		equal[any](t, f.to(prospeoCompanies)[0].body["filters"], map[string]any{
			"company_keywords":         map[string]any{"include": []any{"biotech"}},
			"company_headcount_custom": map[string]any{"min": float64(1), "max": float64(500)},
		})
	})

	t.Run("Prospeo's own refusals, in its words", func(t *testing.T) {
		for _, c := range []struct{ body, want string }{
			{`{"error":true,"error_code":"INVALID_API_KEY"}`, "Prospeo: API key rejected"},
			{`{"error":true,"error_code":"INSUFFICIENT_CREDITS"}`, "Prospeo: out of credits"},
			{`{"error":true,"error_code":"INVALID_FILTERS","filter_error":"Invalid location(s) in include list: ['Texas']"}`, "Prospeo: Invalid location(s) in include list: ['Texas']"},
			{`{"error":true,"error_code":"PLAN_REQUIRED","filter_error":"company_keywords (GROWTH+)"}`, "Prospeo: your plan can't use company_keywords (GROWTH+)"},
		} {
			f := &fake{routes: map[string]func(c call) (int, string){prospeoPeople: func(call) (int, string) { return 400, c.body }}}
			_, err := Search(context.Background(), f.pc(prospeoKey), Query{Provider: "prospeo", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"CTO"}}})
			if err == nil || err.Error() != c.want {
				t.Fatalf("%s: want %q, got %v", c.body, c.want, err)
			}
		}
	})

	t.Run("Prospeo's limits are checked before anything is spent", func(t *testing.T) {
		f := &fake{}
		for _, c := range []struct {
			f    Filters
			want string
		}{
			{Filters{Keywords: []string{"ai"}}, "Prospeo keywords need at least 3 characters: ai"},
			{Filters{Keywords: strings.Split("aaa bbb ccc ddd eee fff ggg hhh iii jjj kkk lll mmm nnn ooo ppp qqq rrr sss ttt uuu", " ")}, "Prospeo takes up to 20 keywords"},
		} {
			_, err := Search(context.Background(), f.pc(prospeoKey), Query{Provider: "prospeo", Kind: Companies, Limit: 10, Filters: c.f})
			if err == nil || err.Error() != c.want {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		}
		equal(t, len(f.calls), 0)
	})
}
