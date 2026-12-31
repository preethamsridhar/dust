package prospect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// call is one request the fake saw.
type call struct {
	method string
	url    *url.URL
	header http.Header
	body   map[string]any
}

// fake answers requests by path with a handler, and records them.
type fake struct {
	mu     sync.Mutex
	calls  []call
	routes map[string]func(c call) (int, string)
}

func (f *fake) pc(keys map[string]string) *core.ProviderContext {
	return &core.ProviderContext{Keys: keys, Fetch: func(req *http.Request) (*http.Response, error) {
		c := call{method: req.Method, url: req.URL, header: req.Header}
		if req.Body != nil {
			raw, _ := io.ReadAll(req.Body)
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &c.body); err != nil {
					return nil, fmt.Errorf("body isn't JSON: %s", raw)
				}
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, c)
		h, ok := f.routes[req.URL.Host+req.URL.Path]
		f.mu.Unlock()
		status, body := 404, `{"error":"no route"}`
		if ok {
			status, body = h(c)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	}}
}

func (f *fake) to(path string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.url.Host+c.url.Path == path {
			out = append(out, c)
		}
	}
	return out
}

func search(t *testing.T, f *fake, keys map[string]string, q Query) Result {
	t.Helper()
	start := time.Now()
	res, err := Search(context.Background(), f.pc(keys), q)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Within(t, "search "+q.Provider+" "+string(q.Kind), time.Since(start), testutil.ColdCall)
	return res
}

func equal[T any](t *testing.T, got, want T) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		var i int
		fmt.Sscan(n, &i)
		return i
	}
	return 0
}

const (
	apolloPeople    = "api.apollo.io/api/v1/mixed_people/api_search"
	apolloMatch     = "api.apollo.io/api/v1/people/bulk_match"
	apolloCompanies = "api.apollo.io/api/v1/mixed_companies/search"
	pdlPeople       = "api.peopledatalabs.com/v5/person/search"
	pdlCompanies    = "api.peopledatalabs.com/v5/company/search"
)

var apolloKey = map[string]string{"apollo": "ak-123"}
var pdlKey = map[string]string{"pdl": "pk-456"}

// apolloPeopleFake has n people; person i is "Person{i} Surname{i}" at co{i%3}.example. Every
// fifth person can't be matched when revealed.
func apolloPeopleFake(n int) *fake {
	return &fake{routes: map[string]func(c call) (int, string){
		apolloPeople: func(c call) (int, string) {
			page, per := asInt(c.url.Query().Get("page")), asInt(c.url.Query().Get("per_page"))
			var people []string
			for i := (page - 1) * per; i < page*per && i < n; i++ {
				people = append(people, fmt.Sprintf(`{"id":"p%d","first_name":"Person%d","last_name_obfuscated":"Su***%d","title":"VP Sales","has_email":true,"organization":{"name":"Co %d"}}`, i, i, i, i%3))
			}
			return 200, fmt.Sprintf(`{"total_entries":%d,"people":[%s]}`, n, strings.Join(people, ","))
		},
		apolloMatch: func(c call) (int, string) {
			var matches []string
			for _, d := range c.body["details"].([]any) {
				id := d.(map[string]any)["id"].(string)
				var i int
				fmt.Sscanf(id, "p%d", &i)
				if i%5 == 4 {
					matches = append(matches, "null")
					continue
				}
				email := fmt.Sprintf(`"person%d@co%d.example"`, i, i%3)
				if i%5 == 3 {
					email = `"email_not_unlocked@domain.com"`
				}
				matches = append(matches, fmt.Sprintf(`{"id":"%s","first_name":"Person%d","last_name":"Surname%d","title":"VP Sales","email":%s,"email_status":"verified",
					"linkedin_url":"http://www.linkedin.com/in/person%d","city":"Austin","state":"Texas","country":"United States",
					"organization":{"name":"Co %d","primary_domain":"co%d.example","website_url":"http://www.co%d.example"}}`, id, i, i, email, i, i%3, i%3, i%3))
			}
			return 200, `{"matches":[` + strings.Join(matches, ",") + `]}`
		},
	}}
}

func TestApolloPeople(t *testing.T) {
	t.Run("searches for free, then reveals each person in batches of ten", func(t *testing.T) {
		f := apolloPeopleFake(30)
		res := search(t, f, apolloKey, Query{Provider: "apollo", Kind: People, Limit: 12, Filters: Filters{
			Titles: []string{"VP Sales", "Head of Sales"}, Locations: []string{"Texas"}, Domains: []string{"https://www.co1.example/about"},
			MinEmployees: 50, MaxEmployees: 500,
		}})
		equal(t, res.Header, []string{"First name", "Last name", "Title", "Company", "Company domain", "Email", "LinkedIn URL", "Location"})
		// Person 4 and 9 can't be matched, so they're skipped, not imported with a masked name.
		equal(t, len(res.Rows), 10)
		equal(t, res.Skipped, 2)
		equal(t, res.Rows[0], []string{"Person0", "Surname0", "VP Sales", "Co 0", "co0.example", "person0@co0.example", "https://www.linkedin.com/in/person0", "Austin, Texas, United States"})
		// Apollo's placeholder for a locked email is left out.
		equal(t, res.Rows[3][5], "")
		equal(t, res.Total, 30)
		// Search is free; a revealed person costs one credit.
		equal(t, res.Credits, 10.0)

		searches := f.to(apolloPeople)
		equal(t, len(searches), 1)
		q := searches[0].url.Query()
		equal(t, q["person_titles[]"], []string{"VP Sales", "Head of Sales"})
		equal(t, q["person_locations[]"], []string{"Texas"})
		equal(t, q["q_organization_domains_list[]"], []string{"co1.example"})
		equal(t, q["organization_num_employees_ranges[]"], []string{"50,500"})
		equal(t, q.Get("per_page"), "12")
		equal(t, searches[0].header.Get("x-api-key"), "ak-123")
		if strings.Contains(searches[0].url.String(), "ak-123") {
			t.Fatal("the key is in the URL")
		}
		matches := f.to(apolloMatch)
		equal(t, len(matches), 2)
		equal(t, len(matches[0].body["details"].([]any)), 10)
		equal(t, len(matches[1].body["details"].([]any)), 2)
		equal(t, matches[0].url.Query().Get("reveal_personal_emails"), "false")
		equal(t, matches[0].url.Query().Get("reveal_phone_number"), "false")
	})

	t.Run("pages through results, 100 at a time, until the limit or the end", func(t *testing.T) {
		f := apolloPeopleFake(250)
		res := search(t, f, apolloKey, Query{Provider: "apollo", Kind: People, Limit: 1000, Filters: Filters{Titles: []string{"CTO"}}})
		equal(t, len(f.to(apolloPeople)), 3)
		equal(t, len(f.to(apolloMatch)), 25)
		equal(t, len(res.Rows), 200)
		equal(t, res.Skipped, 50)
	})

	t.Run("an open-ended headcount still sends a range Apollo accepts", func(t *testing.T) {
		f := apolloPeopleFake(1)
		search(t, f, apolloKey, Query{Provider: "apollo", Kind: People, Limit: 5, Filters: Filters{Titles: []string{"CTO"}, MinEmployees: 1000}})
		equal(t, f.to(apolloPeople)[0].url.Query()["organization_num_employees_ranges[]"], []string{"1000,10000000"})
	})
}

func TestApolloCompanies(t *testing.T) {
	f := &fake{routes: map[string]func(c call) (int, string){
		apolloCompanies: func(c call) (int, string) {
			return 200, `{"pagination":{"page":1,"per_page":100,"total_entries":3,"total_pages":1},"organizations":[
				{"id":"o1","name":"Acme","primary_domain":"acme.example","website_url":"http://www.acme.example","industry":"computer software","estimated_num_employees":1200,"founded_year":2009,"city":"Austin","country":"United States","linkedin_url":"http://www.linkedin.com/company/acme"},
				{"id":"o2","name":"Globex","website_url":"https://globex.example/","industry":"logistics"},
				{"id":"o3","name":"Acme (duplicate)","primary_domain":"acme.example"}
			]}`
		},
	}}
	res := search(t, f, apolloKey, Query{Provider: "apollo", Kind: Companies, Limit: 100, Filters: Filters{
		Keywords: []string{"software"}, Locations: []string{"United States"}, MinEmployees: 200,
	}})
	equal(t, res.Header, []string{"Company", "Domain", "Industry", "Employees", "Location", "Founded", "LinkedIn URL"})
	equal(t, res.Rows, [][]string{
		{"Acme", "acme.example", "Computer Software", "1200", "Austin, United States", "2009", "https://www.linkedin.com/company/acme"},
		{"Globex", "globex.example", "Logistics", "", "", "", ""},
	})
	// One credit per page searched.
	equal(t, res.Credits, 1.0)
	q := f.to(apolloCompanies)[0].url.Query()
	equal(t, q["q_organization_keyword_tags[]"], []string{"software"})
	equal(t, q["organization_locations[]"], []string{"United States"})
	equal(t, q["organization_num_employees_ranges[]"], []string{"200,10000000"})
}

func TestPDL(t *testing.T) {
	t.Run("people: builds a query from the filters and scrolls until the limit", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			pdlPeople: func(c call) (int, string) {
				if c.body["scroll_token"] == nil {
					return 200, `{"status":200,"total":3,"scroll_token":"t1","data":[
						{"first_name":"ada","last_name":"lovelace","full_name":"ada lovelace","job_title":"chief technology officer","job_company_name":"acme","job_company_website":"acme.example","work_email":"ada@acme.example","linkedin_url":"linkedin.com/in/ada","location_name":"austin, texas, united states"},
						{"first_name":"grace","last_name":"hopper","job_title":"cto","job_company_name":"globex","job_company_website":"www.globex.example","work_email":true}
					]}`
				}
				return 200, `{"status":200,"total":3,"scroll_token":null,"data":[{"first_name":"alan","last_name":"turing","job_company_website":"initech.example"}]}`
			},
		}}
		res := search(t, f, pdlKey, Query{Provider: "pdl", Kind: People, Limit: 3, Filters: Filters{
			Titles: []string{"CTO"}, Locations: []string{"Texas"}, Domains: []string{"acme.example"}, MinEmployees: 100,
		}})
		equal(t, res.Rows, [][]string{
			{"Ada", "Lovelace", "Chief Technology Officer", "Acme", "acme.example", "ada@acme.example", "https://linkedin.com/in/ada", "Austin, Texas, United States"},
			// PDL sends `true` for an email the plan can't see: left out.
			{"Grace", "Hopper", "CTO", "Globex", "globex.example", "", "", ""},
			{"Alan", "Turing", "", "", "initech.example", "", "", ""},
		})
		// A credit per record returned.
		equal(t, res.Credits, 3.0)
		calls := f.to(pdlPeople)
		equal(t, len(calls), 2)
		equal(t, calls[0].header.Get("X-Api-Key"), "pk-456")
		equal[any](t, calls[0].body["size"], float64(3))
		equal[any](t, calls[1].body["scroll_token"], "t1")
		equal[any](t, calls[1].body["size"], float64(1))
		must := calls[0].body["query"].(map[string]any)["bool"].(map[string]any)["must"]
		equal[any](t, must, []any{
			map[string]any{"bool": map[string]any{"should": []any{map[string]any{"match": map[string]any{"job_title": "CTO"}}}}},
			map[string]any{"bool": map[string]any{"should": []any{map[string]any{"match": map[string]any{"location_name": "Texas"}}}}},
			map[string]any{"terms": map[string]any{"job_company_website": []any{"acme.example"}}},
			map[string]any{"range": map[string]any{"job_company_employee_count": map[string]any{"gte": float64(100)}}},
		})
	})

	t.Run("people: no match is an empty result, not an error", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			pdlPeople: func(c call) (int, string) {
				return 404, `{"status":404,"error":{"type":"not_found","message":"No records were found"}}`
			},
		}}
		res := search(t, f, pdlKey, Query{Provider: "pdl", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"Astronaut"}}})
		equal(t, len(res.Rows), 0)
		equal(t, res.Credits, 0.0)
	})

	t.Run("companies", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			pdlCompanies: func(c call) (int, string) {
				return 200, `{"status":200,"total":1,"data":[{"name":"umbrella","website":"umbrella.example","industry":"biotechnology","employee_count":300,"founded":1999,"linkedin_url":"linkedin.com/company/umbrella","location":{"name":"raccoon city, missouri, united states"}}]}`
			},
		}}
		res := search(t, f, pdlKey, Query{Provider: "pdl", Kind: Companies, Limit: 10, Filters: Filters{Keywords: []string{"biotechnology"}, MaxEmployees: 500}})
		equal(t, res.Rows, [][]string{{"Umbrella", "umbrella.example", "Biotechnology", "300", "Raccoon City, Missouri, United States", "1999", "https://linkedin.com/company/umbrella"}})
		must := f.to(pdlCompanies)[0].body["query"].(map[string]any)["bool"].(map[string]any)["must"]
		equal[any](t, must, []any{
			map[string]any{"bool": map[string]any{"should": []any{map[string]any{"match": map[string]any{"industry": "biotechnology"}}}}},
			map[string]any{"range": map[string]any{"employee_count": map[string]any{"lte": float64(500)}}},
		})
	})
}

func TestRefusals(t *testing.T) {
	f := &fake{}
	cases := []struct {
		name string
		keys map[string]string
		q    Query
		want string
	}{
		{"no filters", apolloKey, Query{Provider: "apollo", Kind: People, Limit: 10}, "add at least one filter"},
		{"blank filters", apolloKey, Query{Provider: "apollo", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"  "}}}, "add at least one filter"},
		{"titles on companies", apolloKey, Query{Provider: "apollo", Kind: Companies, Limit: 10, Filters: Filters{Titles: []string{"CTO"}}}, "job titles only apply to people"},
		{"limit", apolloKey, Query{Provider: "apollo", Kind: People, Limit: 1001, Filters: Filters{Titles: []string{"CTO"}}}, "limit must be from 1 to 1,000"},
		{"headcount", apolloKey, Query{Provider: "apollo", Kind: People, Limit: 10, Filters: Filters{MinEmployees: 500, MaxEmployees: 50}}, "the most employees must be at least the fewest"},
		{"kind", apolloKey, Query{Provider: "apollo", Kind: "jobs", Limit: 10, Filters: Filters{Titles: []string{"CTO"}}}, "find people or companies"},
		{"provider", apolloKey, Query{Provider: "hunter", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"CTO"}}}, "hunter can't search; use apollo, pdl, prospeo, ocean or g2"},
		{"no key", nil, Query{Provider: "apollo", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"CTO"}}}, "add an Apollo API key in Settings to search"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Search(context.Background(), f.pc(c.keys), c.q)
			var in *InputError
			if !errors.As(err, &in) || err.Error() != c.want {
				t.Fatalf("got %v, want input error %q", err, c.want)
			}
		})
	}
	if len(f.calls) != 0 {
		t.Fatalf("refused searches still called out: %d", len(f.calls))
	}

	t.Run("a rejected key says which provider", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){apolloPeople: func(call) (int, string) { return 401, `{"error":"invalid"}` }}}
		_, err := Search(context.Background(), f.pc(apolloKey), Query{Provider: "apollo", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"CTO"}}})
		if err == nil || err.Error() != "Apollo: API key rejected" {
			t.Fatalf("got %v", err)
		}
	})
}

// The same cases as the app's toast (apps/web/test/find.test.ts), so the CLI and MCP say the same.
func TestSummary(t *testing.T) {
	for _, c := range []struct {
		kind                 Kind
		provider             string
		rows, total, skipped int
		credits              float64
		want                 string
	}{
		{People, "Apollo", 120, 4200, 0, 120, "Found 120 people with Apollo (of 4,200 matches) · 120 credits."},
		{Companies, "People Data Labs", 1, 1, 0, 1, "Found 1 company with People Data Labs · 1 credit."},
		{People, "Apollo", 8, 10, 2, 8, "Found 8 people with Apollo · 8 credits · 2 that Apollo couldn't reveal were left out."},
		{People, "Apollo", 3, 3, 0, 0, "Found 3 people with Apollo."},
	} {
		got, took := testutil.Fastest(100, func() string { return Summary(c.kind, c.provider, c.rows, c.total, c.skipped, c.credits) })
		testutil.Within(t, "a summary", took, time.Millisecond)
		if got != c.want {
			t.Fatalf("got %q, want %q", got, c.want)
		}
	}
}

func TestFailuresPartWayThrough(t *testing.T) {
	t.Run("rate limits and server errors are retried, honouring Retry-After", func(t *testing.T) {
		f := apolloPeopleFake(12)
		reveal, find := f.routes[apolloMatch], f.routes[apolloPeople]
		tries, searches := 0, 0
		f.routes[apolloMatch] = func(c call) (int, string) {
			if tries++; tries == 1 {
				return 429, `{"error":"slow down"}`
			}
			return reveal(c)
		}
		// The search is free, so a server error there is retried too.
		f.routes[apolloPeople] = func(c call) (int, string) {
			if searches++; searches == 1 {
				return 503, `{}`
			}
			return find(c)
		}
		var waits []time.Duration
		pc := f.pc(apolloKey)
		pc.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
		res, err := Search(context.Background(), pc, Query{Provider: "apollo", Kind: People, Limit: 12, Filters: Filters{Titles: []string{"CTO"}}})
		if err != nil || len(res.Rows) != 10 || res.Partial != "" {
			t.Fatal(err, len(res.Rows), res.Partial)
		}
		equal(t, len(waits), 2)
	})

	t.Run("a failure after some rows were paid for keeps them, and says why it stopped", func(t *testing.T) {
		f := apolloPeopleFake(30)
		reveal := f.routes[apolloMatch]
		batches := 0
		f.routes[apolloMatch] = func(c call) (int, string) {
			batches++
			if batches > 1 {
				return 402, `{"error":"insufficient credits"}`
			}
			return reveal(c)
		}
		res, err := Search(context.Background(), f.pc(apolloKey), Query{Provider: "apollo", Kind: People, Limit: 30, Filters: Filters{Titles: []string{"CTO"}}})
		if err != nil {
			t.Fatal(err)
		}
		equal(t, len(res.Rows), 8)
		equal(t, res.Credits, 8.0)
		equal(t, res.Partial, "Apollo: out of credits (stopped after 8 people)")
	})

	t.Run("a failure before anything was found is an error", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){pdlPeople: func(call) (int, string) { return 402, `{}` }}}
		_, err := Search(context.Background(), f.pc(pdlKey), Query{Provider: "pdl", Kind: People, Limit: 10, Filters: Filters{Titles: []string{"CTO"}}})
		if err == nil || err.Error() != "People Data Labs: out of credits" {
			t.Fatal(err)
		}
	})
}

func TestPaidCallsAndAnswersReviewed(t *testing.T) {
	t.Run("a paid request is not retried after a server error: it may already have been charged", func(t *testing.T) {
		f := apolloPeopleFake(12)
		tries := 0
		f.routes[apolloMatch] = func(call) (int, string) { tries++; return 503, `{}` }
		pc := f.pc(apolloKey)
		pc.Sleep = func(context.Context, time.Duration) error { return nil }
		start := time.Now()
		_, err := Search(context.Background(), pc, Query{Provider: "apollo", Kind: People, Limit: 12, Filters: Filters{Titles: []string{"CTO"}}})
		testutil.Within(t, "failing without a retry", time.Since(start), testutil.ColdCall)
		if err == nil || err.Error() != "Apollo: server error 503" || tries != 1 {
			t.Fatal(err, tries)
		}
	})

	t.Run("each Apollo keyword is its own search, so more keywords find more people", func(t *testing.T) {
		f := apolloPeopleFake(5)
		res := search(t, f, apolloKey, Query{Provider: "apollo", Kind: People, Limit: 50, Filters: Filters{Keywords: []string{"software", "fintech"}}})
		searches := f.to(apolloPeople)
		equal(t, len(searches), 2)
		equal(t, searches[0].url.Query().Get("q_keywords"), "software")
		equal(t, searches[1].url.Query().Get("q_keywords"), "fintech")
		// The same people from both searches are revealed (and paid for) once.
		equal(t, len(f.to(apolloMatch)), 1)
		equal(t, len(res.Rows)+res.Skipped, 5)
	})

	t.Run("a 404 from bulk enrichment is an error, not people Apollo couldn't reveal", func(t *testing.T) {
		f := apolloPeopleFake(5)
		f.routes[apolloMatch] = func(call) (int, string) { return 404, `{"error":"not found"}` }
		_, err := Search(context.Background(), f.pc(apolloKey), Query{Provider: "apollo", Kind: People, Limit: 5, Filters: Filters{Titles: []string{"CTO"}}})
		if err == nil || err.Error() != "Apollo: enrichment isn't available to this API key (HTTP 404)" {
			t.Fatal(err)
		}
	})

	t.Run("credits spent before a failure are reported with it", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){apolloCompanies: func(call) (int, string) { return 200, `not json` }}}
		_, err := Search(context.Background(), f.pc(apolloKey), Query{Provider: "apollo", Kind: Companies, Limit: 5, Filters: Filters{Keywords: []string{"quantum"}}})
		if err == nil || err.Error() != "Apollo: unreadable search answer (1 credit spent)" {
			t.Fatal(err)
		}
	})
}

func TestNoRows(t *testing.T) {
	for _, c := range []struct {
		kind    Kind
		skipped int
		want    string
	}{
		{People, 0, "Nothing matched: try fewer or broader filters."},
		{People, 40, "Apollo found 40 people but couldn't reveal any of them, so nothing was charged or added."},
		{People, 1, "Apollo found 1 person but couldn't reveal them, so nothing was charged or added."},
	} {
		got, took := testutil.Fastest(100, func() string { return NoRows(c.kind, "Apollo", c.skipped) })
		testutil.Within(t, "a no-rows message", took, time.Millisecond)
		if got != c.want {
			t.Fatalf("got %q, want %q", got, c.want)
		}
	}
}

func TestIntentFilters(t *testing.T) {
	t.Run("Apollo finds companies by the tools they use, the jobs they post and recent funding", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			apolloCompanies: func(c call) (int, string) {
				return 200, `{"pagination":{"page":1,"per_page":100,"total_entries":1,"total_pages":1},"organizations":[{"id":"o1","name":"Acme","primary_domain":"acme.example"}]}`
			},
		}}
		res := search(t, f, apolloKey, Query{Provider: "apollo", Kind: Companies, Limit: 10, Filters: Filters{
			Technologies: []string{"Salesforce", "Google Analytics", " wordpress.org "}, Hiring: []string{"Sales Manager", "sales manager"}, FundedSince: "2026-06-30",
		}})
		equal(t, len(res.Rows), 1)
		q := f.to(apolloCompanies)[0].url.Query()
		// Apollo names technologies in lower case, with underscores for spaces and dots.
		equal(t, q["currently_using_any_of_technology_uids[]"], []string{"salesforce", "google_analytics", "wordpress_org"})
		equal(t, q["q_organization_job_titles[]"], []string{"Sales Manager"})
		equal(t, q.Get("latest_funding_date_range[min]"), "2026-06-30")
	})

	t.Run("Apollo finds people at companies using a technology", func(t *testing.T) {
		f := apolloPeopleFake(1)
		search(t, f, apolloKey, Query{Provider: "apollo", Kind: People, Limit: 5, Filters: Filters{Titles: []string{"CTO"}, Technologies: []string{"HubSpot"}}})
		equal(t, f.to(apolloPeople)[0].url.Query()["currently_using_any_of_technology_uids[]"], []string{"hubspot"})
	})

	f := &fake{}
	for _, c := range []struct {
		name string
		q    Query
		want string
	}{
		{"hiring on people", Query{Provider: "apollo", Kind: People, Limit: 10, Filters: Filters{Hiring: []string{"SDR"}}}, "Hiring and Funded since find companies: search companies to use them"},
		{"funding on people", Query{Provider: "apollo", Kind: People, Limit: 10, Filters: Filters{FundedSince: "2026-01-01"}}, "Hiring and Funded since find companies: search companies to use them"},
		{"bad date", Query{Provider: "apollo", Kind: Companies, Limit: 10, Filters: Filters{FundedSince: "last year"}}, "Funded since is a date like 2026-01-31"},
		{"other provider", Query{Provider: "pdl", Kind: Companies, Limit: 10, Filters: Filters{Technologies: []string{"Stripe"}}}, "only Apollo filters by technology, hiring or funding: pick it to use them"},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			_, err := Search(context.Background(), f.pc(map[string]string{"apollo": "ak", "pdl": "pk"}), c.q)
			testutil.Within(t, "refusing a search", time.Since(start), 5*time.Millisecond)
			var in *InputError
			if !errors.As(err, &in) || err.Error() != c.want {
				t.Fatalf("got %v, want input error %q", err, c.want)
			}
		})
	}
	if len(f.calls) != 0 {
		t.Fatal("refused searches still called out")
	}
}
