package core

import (
	"context"
	"encoding/base64"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// ---------------------------------------------------------------- Companies House

// Companies House is the UK's register of companies: its Public Data API is free with a key
// (HTTP Basic, the key as the user name and no password), 600 requests per 5 minutes. Docs:
// developer-specs.company-information.service.gov.uk (search companies, company profile, officers
// list). A name is matched exactly (ignoring case, punctuation and Limited / Ltd / PLC / LLP), never
// guessed: the register holds many similar names.
const companiesHouseAPI = "https://api.company-information.service.gov.uk"

type companiesHouseProvider struct{}

func (companiesHouseProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "companieshouse", Name: "Companies House",
		Description: "The UK register: company number, registered name, status, incorporation date, SIC codes, registered address and directors. Free with a key.",
		KeyEnv:      "COMPANIES_HOUSE_API_KEY", SignupURL: "https://developer.company-information.service.gov.uk/get-started", Recipes: []string{"uk_company"}}
}

var (
	chNumber      = regexp.MustCompile(`^[A-Z0-9]{8}$`)
	chShortNumber = regexp.MustCompile(`^\d{1,7}$`)
	chSuffixes    = map[string]bool{"limited": true, "ltd": true, "plc": true, "llp": true}
	chPunctuation = regexp.MustCompile(`[^\p{L}\p{N}\s]+`)
)

// chNameKey is a company name as compared: lower case, "&" as "and", no punctuation, and no
// Limited / Ltd / PLC / LLP at the end.
func chNameKey(name string) string {
	s := strings.ToLower(strings.ReplaceAll(name, "&", " and "))
	// "L.L.P." is LLP: drop dots before other punctuation turns them into spaces.
	s = strings.ReplaceAll(s, ".", "")
	words := strings.Fields(chPunctuation.ReplaceAllString(s, " "))
	for len(words) > 1 && chSuffixes[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}

func sameCompanyName(a, b string) bool {
	ka := chNameKey(a)
	return ka != "" && ka == chNameKey(b)
}

// chPersonName turns the register's "LOVELACE, Ada Augusta" into "Ada Augusta Lovelace".
func chPersonName(name string) string {
	surname, forenames, ok := strings.Cut(name, ",")
	if !ok {
		return strings.TrimSpace(name) // a company acting as an officer
	}
	upNext := true
	sur := strings.Map(func(r rune) rune {
		out := unicode.ToLower(r)
		if upNext {
			out = unicode.ToUpper(r)
		}
		upNext = r == ' ' || r == '-' || r == '\''
		return out
	}, strings.TrimSpace(surname))
	return strings.TrimSpace(strings.TrimSpace(forenames) + " " + sur)
}

var chTypes = map[string]string{
	"ltd": "Private limited company", "plc": "Public limited company", "llp": "Limited liability partnership",
	"private-unlimited": "Private unlimited company", "private-limited-guarant-nsc": "Private company limited by guarantee",
	"limited-partnership": "Limited partnership", "oversea-company": "Overseas company",
}

func chWords(s string) string { return capFirst(strings.ReplaceAll(s, "-", " ")) }

func (companiesHouseProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	name := strings.TrimSpace(in["company_name"])
	number := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in["company_number"]), " ", ""))
	if name == "" && number == "" {
		return missResult(), nil
	}
	if number != "" {
		if chShortNumber.MatchString(number) {
			number = strings.Repeat("0", 8-len(number)) + number
		}
		if !chNumber.MatchString(number) {
			return ProviderResult{}, &ProviderError{Message: "Companies House: " + strings.TrimSpace(in["company_number"]) + " isn't a Companies House number (8 characters, like 01234567 or SC123456)"}
		}
	}
	key, err := RequireKey(pc, "companieshouse")
	if err != nil {
		return ProviderResult{}, err
	}
	header := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(key+":"))}
	get := func(path string) (*JNode, error) {
		r, err := GetJSON(ctx, pc, Request{URL: companiesHouseAPI + path, Header: header})
		if err != nil || r.Status == 404 {
			return nil, err
		}
		return r.Body, nil
	}

	confidence := 95.0 // a number given is the company
	if number == "" {
		found, err := get("/search/companies?" + url.Values{"q": {name}, "items_per_page": {"20"}}.Encode())
		if err != nil {
			return ProviderResult{}, err
		}
		// The active company with exactly this name (names are unique among active companies);
		// failing that, a dissolved one, less sure: the name may since have gone to someone else.
		var dissolved string
		each(found.Get("items"), func(it *JNode) {
			if number != "" || !sameCompanyName(name, jstr(it.Get("title"))) {
				return
			}
			if jstr(it.Get("company_status")) == "active" {
				number = jstr(it.Get("company_number"))
			} else if dissolved == "" {
				dissolved = jstr(it.Get("company_number"))
			}
		})
		confidence = 90
		if number == "" {
			number, confidence = dissolved, 70
		}
		if number == "" {
			return missResult(), nil
		}
	}

	profile, err := get("/company/" + number)
	if err != nil || profile == nil {
		return missResult(), err
	}
	officers, err := get("/company/" + number + "/officers?" + url.Values{"items_per_page": {"100"}}.Encode())
	if err != nil {
		return ProviderResult{}, err
	}
	var directors []string
	each(officers.Get("items"), func(o *JNode) {
		role := jstr(o.Get("officer_role"))
		if jstr(o.Get("resigned_on")) == "" && (strings.Contains(role, "director") || strings.HasPrefix(role, "llp-")) {
			directors = append(directors, chPersonName(jstr(o.Get("name"))))
		}
	})
	var sic []string
	each(profile.Get("sic_codes"), func(s *JNode) { sic = append(sic, jstr(s)) })
	addr := profile.Get("registered_office_address")
	var parts []string
	for _, k := range []string{"address_line_1", "address_line_2", "locality", "region", "postal_code", "country"} {
		if v := strings.TrimSpace(jstr(addr.Get(k))); v != "" {
			parts = append(parts, v)
		}
	}
	// "1" and "Example Street" read as one line: "1 Example Street".
	if p := strings.TrimSpace(jstr(addr.Get("premises"))); p != "" {
		if len(parts) > 0 {
			parts[0] = p + " " + parts[0]
		} else {
			parts = []string{p}
		}
	}
	typ := jstr(profile.Get("type"))
	if t, ok := chTypes[typ]; ok {
		typ = t
	} else {
		typ = chWords(typ)
	}
	fields := map[string]string{
		"company_number": firstNonEmpty(jstr(profile.Get("company_number")), number), "legal_name": jstr(profile.Get("company_name")),
		"status": chWords(jstr(profile.Get("company_status"))), "incorporated_on": jstr(profile.Get("date_of_creation")),
		"company_type": typ, "sic_codes": strings.Join(sic, ", "), "registered_address": strings.Join(parts, ", "),
		"directors": strings.Join(directors, "; "),
	}
	for k, v := range fields {
		if v == "" {
			delete(fields, k)
		}
	}
	return ProviderResult{Fields: fields, Confidence: &confidence}, nil
}
