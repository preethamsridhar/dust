package core

import (
	"encoding/base64"
	"net/url"
	"testing"
)

// Companies House, from its Public Data API docs (developer-specs.company-information.service.gov.uk):
// HTTP Basic with the key as the user name and no password; GET search/companies, company/{n} and
// company/{n}/officers. Free, 600 requests per 5 minutes.
func TestCompaniesHouse(t *testing.T) {
	const api = "https://api.company-information.service.gov.uk"
	ck := map[string]string{"companieshouse": "ch-key"}
	search := `{"total_results":3,"items":[
		{"company_number":"09999999","title":"ACME WIDGETS HOLDINGS LIMITED","company_status":"active"},
		{"company_number":"01111111","title":"ACME WIDGETS LIMITED","company_status":"dissolved","date_of_cessation":"2015-03-01"},
		{"company_number":"07654321","title":"ACME WIDGETS LTD.","company_status":"active","date_of_creation":"2011-06-14"}]}`
	profile := `{"company_name":"ACME WIDGETS LTD.","company_number":"07654321","company_status":"active","date_of_creation":"2011-06-14",
		"type":"ltd","jurisdiction":"england-wales","sic_codes":["62012","62020"],
		"registered_office_address":{"premises":"1","address_line_1":"Example Street","locality":"London","postal_code":"EC1A 1AA","country":"England"}}`
	officers := `{"active_count":2,"resigned_count":1,"total_results":3,"items":[
		{"name":"LOVELACE, Ada Augusta","officer_role":"director","appointed_on":"2011-06-14"},
		{"name":"BABBAGE, Charles","officer_role":"director","appointed_on":"2011-06-14","resigned_on":"2019-01-01"},
		{"name":"O'NEIL-SMITH, Grace","officer_role":"director","appointed_on":"2020-02-02"},
		{"name":"EXAMPLE SECRETARIES LIMITED","officer_role":"corporate-secretary","appointed_on":"2011-06-14"}]}`
	full := map[string]string{
		"company_number": "07654321", "legal_name": "ACME WIDGETS LTD.", "status": "Active", "incorporated_on": "2011-06-14",
		"company_type": "Private limited company", "sic_codes": "62012, 62020",
		"registered_address": "1 Example Street, London, EC1A 1AA, England", "directors": "Ada Augusta Lovelace; Grace O'Neil-Smith",
	}

	t.Run("companieshouse > finds the active company with exactly this name, then its record and directors", func(t *testing.T) {
		f := newFake(ck, map[string][]reply{api + "/search/companies": ok(search), api + "/company/07654321": ok(profile), api + "/company/07654321/officers": ok(officers)})
		res := timedRun(t, "companieshouse", func() ProviderResult {
			return mustRun(t, f, "companieshouse", "uk_company", map[string]string{"company_name": "Acme Widgets Limited"})
		})
		equal(t, res, result(full, fp(90), 0))
		equal(t, f.calls[0].header.Get("Authorization"), "Basic "+base64.StdEncoding.EncodeToString([]byte("ch-key:")))
		u, _ := url.Parse(f.calls[0].url)
		equal(t, u.Query().Get("q"), "Acme Widgets Limited")
		equal(t, len(f.calls), 3)
	})
	t.Run("companieshouse > a company number skips the search, padded to 8 characters", func(t *testing.T) {
		f := newFake(ck, map[string][]reply{api + "/company/07654321": ok(profile), api + "/company/07654321/officers": ok(officers)})
		res := mustRun(t, f, "companieshouse", "uk_company", map[string]string{"company_name": "Acme", "company_number": " 7654321 "})
		equal(t, res, result(full, fp(95), 0))
		equal(t, len(f.calls), 2)
	})
	t.Run("companieshouse > only a dissolved company of that name is returned, less sure", func(t *testing.T) {
		dissolved := `{"company_name":"ACME WIDGETS LIMITED","company_number":"01111111","company_status":"dissolved","date_of_creation":"1990-01-01","type":"ltd"}`
		f := newFake(ck, map[string][]reply{api + "/search/companies": ok(search), api + "/company/01111111": ok(dissolved), api + "/company/01111111/officers": ok(`{"items":[]}`)})
		res := mustRun(t, f, "companieshouse", "uk_company", map[string]string{"company_name": "The Acme Widgets Co Limited"})
		if res.Fields["company_number"] != "" {
			t.Fatalf("matched %v: 'the' and 'co' are part of the name", res.Fields)
		}
		res = mustRun(t, newFake(ck, map[string][]reply{api + "/search/companies": ok(`{"items":[{"company_number":"01111111","title":"ACME WIDGETS LIMITED","company_status":"dissolved"}]}`),
			api + "/company/01111111": ok(dissolved), api + "/company/01111111/officers": ok(`{"items":[]}`)}), "companieshouse", "uk_company", map[string]string{"company_name": "Acme Widgets Ltd"})
		equal(t, res.Fields["status"], "Dissolved")
		equal(t, *res.Confidence, 70.0)
	})
	t.Run("companieshouse > no company with exactly that name is a miss, never a guess", func(t *testing.T) {
		for _, body := range []string{`{"items":[{"company_number":"09999999","title":"ACME WIDGETS HOLDINGS LIMITED","company_status":"active"}]}`, `{"total_results":0,"items":[]}`} {
			f := newFake(ck, map[string][]reply{api + "/search/companies": ok(body)})
			equal(t, mustRun(t, f, "companieshouse", "uk_company", map[string]string{"company_name": "Acme Widgets"}), result(noFields, nil, 0))
			equal(t, len(f.calls), 1)
		}
	})
	t.Run("companieshouse > an unknown company number is a miss, and a malformed one says so", func(t *testing.T) {
		f := newFake(ck, map[string][]reply{api + "/company/SC123456": one(reply{status: 404, body: `{"errors":[{"error":"company-profile-not-found","type":"ch:service"}]}`})})
		equal(t, mustRun(t, f, "companieshouse", "uk_company", map[string]string{"company_name": "Acme", "company_number": "sc123456"}), result(noFields, nil, 0))
		_, err := newFake(ck, nil).run("companieshouse", "uk_company", map[string]string{"company_name": "Acme", "company_number": "12-34"})
		wantErr(t, err, "12-34 isn't a Companies House number")
	})
	t.Run("companieshouse > a rejected key stops the column", func(t *testing.T) {
		f := newFake(ck, map[string][]reply{api + "/search/companies": one(reply{status: 401, body: `{"error":"Invalid Authorization","type":"ch:service"}`})})
		_, err := f.run("companieshouse", "uk_company", map[string]string{"company_name": "Acme"})
		wantErr(t, err, "API key rejected")
	})
}

func TestCompanyNameMatch(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Acme Widgets Limited", "ACME WIDGETS LTD.", true},
		{"Smith & Jones plc", "SMITH AND JONES PLC", true},
		{"Acme Widgets", "ACME WIDGETS LIMITED", true},
		{"Acme Widgets", "ACME WIDGETS HOLDINGS LIMITED", false},
		{"Example LLP", "EXAMPLE L.L.P.", true},
	} {
		if got := sameCompanyName(c.a, c.b); got != c.same {
			t.Errorf("%q vs %q: %v", c.a, c.b, got)
		}
	}
}
