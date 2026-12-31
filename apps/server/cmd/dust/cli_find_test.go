package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// dust find searches a provider (here a stand-in Apollo) into a new table and prints its id.
func TestCLIFind(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api.apollo.io/api/v1/mixed_companies/search" {
			w.WriteHeader(404)
			return
		}
		if strings.Contains(r.URL.RawQuery, "quantum") {
			fmt.Fprint(w, `{"pagination":{"total_entries":0},"organizations":[]}`)
			return
		}
		fmt.Fprint(w, `{"pagination":{"total_entries":2},"organizations":[
			{"name":"Acme","primary_domain":"acme.example","industry":"computer software","estimated_num_employees":1200},
			{"name":"Initech","primary_domain":"initech.example","industry":"information technology","estimated_num_employees":800}]}`)
	}))
	defer fake.Close()
	env, url := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "APOLLO_API_KEY": "demo"})

	r := dust(env, "", "find", "companies", "--keyword", "software,fintech", "--location", "Texas", "--min-employees", "100", "--limit", "50")
	testutil.Within(t, "dust find against a local stand-in", r.took, 500*time.Millisecond)
	if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || strings.TrimSpace(r.err) != "Found 2 companies with Apollo · 1 credit. Table: Companies: software +1, Texas." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	snap := apiJSON(t, "GET", url+"/api/tables/"+strings.TrimSpace(r.out), nil)
	if len(snap["rows"].([]any)) != 2 || columnID(snap, "Domain") == "" {
		t.Fatal(snap)
	}
	mu.Lock()
	q := queries[0]
	mu.Unlock()
	for _, want := range []string{"q_organization_keyword_tags%5B%5D=software", "q_organization_keyword_tags%5B%5D=fintech", "organization_locations%5B%5D=Texas", "per_page=50"} {
		if !strings.Contains(q, want) {
			t.Fatalf("%s not in %s", want, q)
		}
	}

	// Nothing matched: no table, and a non-zero exit so a script notices.
	r = dust(env, "", "find", "companies", "--keyword", "quantum", "--name", "Quantum")
	if r.code != 1 || r.out != "" || strings.TrimSpace(r.err) != "dust: Nothing matched: try fewer or broader filters." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}

	// Wrong usage is exit code 2, and the server's refusals come back as they are.
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"find"}, 2, "usage: dust find <people|companies>"},
		{[]string{"find", "jobs", "--keyword", "x"}, 2, "usage: dust find <people|companies>"},
		{[]string{"find", "companies", "--title", "CTO"}, 1, "job titles only apply to people"},
		{[]string{"find", "people"}, 1, "add at least one filter"},
		{[]string{"find", "people", "--title", "CTO", "--provider", "pdl"}, 1, "add a People Data Labs API key in Settings to search"},
	} {
		r := dust(env, "", c.args...)
		if r.code != c.code || !strings.Contains(r.err, c.err) {
			t.Fatalf("%v: %d %q", c.args, r.code, r.err)
		}
	}
}

// dust find companies --similar-to finds lookalikes with Ocean.io, the source that finds them.
func TestCLIFindLookalikes(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.URL.Path+" "+r.Header.Get("X-Api-Token")+" "+string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api.ocean.io/v3/search/companies" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"total":310,"companies":[
			{"company":{"domain":"northwind.example","name":"Northwind","industries":["Software"],"employeeCountLinkedin":140,"primaryCountry":"us"},"relevance":"A"},
			{"company":{"domain":"contoso.example","name":"Contoso","industries":["Software"],"employeeCountLinkedin":90,"primaryCountry":"gb"},"relevance":"B"}]}`)
	}))
	defer fake.Close()
	// Apollo has a key too: a lookalike search still goes to Ocean.io.
	env, url := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "APOLLO_API_KEY": "demo", "OCEAN_API_KEY": "ocean-demo"})

	r := dust(env, "", "find", "companies", "--similar-to", "https://www.attio.example/, hubspot.example", "--location", "US,GB", "--limit", "2")
	testutil.Within(t, "dust find --similar-to against a local stand-in", r.took, 500*time.Millisecond)
	if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || strings.TrimSpace(r.err) != "Found 2 companies with Ocean.io (of 310 matches) · 0.4 credits. Table: Companies like attio.example +1, US +1." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	snap := apiJSON(t, "GET", url+"/api/tables/"+strings.TrimSpace(r.out), nil)
	if len(snap["rows"].([]any)) != 2 {
		t.Fatal(snap)
	}
	mu.Lock()
	got := bodies[0]
	mu.Unlock()
	for _, want := range []string{"/api.ocean.io/v3/search/companies ocean-demo ", `"lookalikeDomains":["attio.example","hubspot.example"]`, `"includeCountries":["us","gb"]`, `"size":2`} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s not in %s", want, got)
		}
	}

	r = dust(env, "", "find", "people", "--similar-to", "attio.example")
	if r.code != 1 || !strings.Contains(r.err, "Similar to finds companies, not people") {
		t.Fatalf("%d %q", r.code, r.err)
	}
}

func TestCLIFindIntent(t *testing.T) {
	var mu sync.Mutex
	var query string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api.apollo.io/api/v1/mixed_companies/search" {
			w.WriteHeader(404)
			return
		}
		mu.Lock()
		query = r.URL.RawQuery
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"pagination":{"total_entries":40,"total_pages":1},"organizations":[{"id":"o1","name":"Northwind","primary_domain":"northwind.example"}]}`)
	}))
	defer fake.Close()
	env, _ := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "APOLLO_API_KEY": "demo"})
	r := dust(env, "", "find", "companies", "--technology", "Salesforce", "--hiring", "SDR", "--funded-since", "2026-07-01", "--limit", "1")
	testutil.Within(t, "dust find with intent filters against a local stand-in", r.took, 500*time.Millisecond)
	want := "Found 1 company with Apollo (of 40 matches) · 1 credit. Table: Companies: using Salesforce, hiring SDR, funded since 2026-07-01."
	if r.code != 0 || strings.TrimSpace(r.err) != want {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range []string{"currently_using_any_of_technology_uids%5B%5D=salesforce", "q_organization_job_titles%5B%5D=SDR", "latest_funding_date_range%5Bmin%5D=2026-07-01"} {
		if !strings.Contains(query, p) {
			t.Fatal(query)
		}
	}
	if r := dust(env, "", "find", "people", "--hiring", "SDR"); r.code == 0 || !strings.Contains(r.err, "Hiring and Funded since find companies") {
		t.Fatalf("%d %q", r.code, r.err)
	}
}

func TestCLIFindG2Intent(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/data.g2.com/api/v2/products/dust-crm/buyer_intent" || r.Header.Get("Authorization") != "Bearer demo" || r.URL.Query().Get("dimension_filters[company_intent_score_gteq]") != "80" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"id":"a","attributes":{"company_name":"Northwind","company_domain":"northwind.example","company_intent_score":93,"total_activity":40}}],"links":{"next":null}}`)
	}))
	defer fake.Close()
	env, _ := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL, "G2_API_TOKEN": "demo"})
	r := dust(env, "", "find", "companies", "--g2-product", "dust-crm", "--min-intent", "80")
	testutil.Within(t, "dust find --g2-product against a local stand-in", r.took, 500*time.Millisecond)
	want := "Found 1 company with G2. Table: Researching dust-crm on G2, intent 80+."
	if r.code != 0 || strings.TrimSpace(r.err) != want {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
}
