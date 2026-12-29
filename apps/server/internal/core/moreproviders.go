package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// ---------------------------------------------------------------- BuiltWith

type builtwithProvider struct{}

func (builtwithProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "builtwith", Name: "BuiltWith", Description: "Every live technology BuiltWith has seen across a company's site, not just its homepage.",
		KeyEnv: "BUILTWITH_API_KEY", SignupURL: "https://api.builtwith.com/", Recipes: []string{"tech_stack"}}
}

func (builtwithProvider) Run(ctx context.Context, _ string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "builtwith")
	if err != nil {
		return ProviderResult{}, err
	}
	domain := ExtractDomain(in["domain"])
	if domain == "" {
		return missResult(), nil
	}
	// Only technologies still in use, and none of the descriptions we don't show.
	q := Query("LOOKUP", domain, "LIVEONLY", "yes", "NOMETA", "yes", "NOATTR", "yes", "HIDETEXT", "yes")
	// The key goes in a header so it never lands in a URL or a log.
	r, err := GetJSON(ctx, pc, Request{URL: "https://api.builtwith.com/v27/api.json?" + q, Header: map[string]string{"Authorization": "API " + key}})
	if err != nil {
		return ProviderResult{}, err
	}
	if errs := r.Body.Get("Errors"); errs != nil && errs.Kind == 'a' {
		for _, e := range errs.Vals {
			code := e.Get("Code")
			if code == nil || code.Kind != 'n' {
				continue
			}
			switch c := code.Text(); c {
			case "-2":
				return ProviderResult{}, &ProviderError{Message: "API key rejected"}
			case "-3":
				return ProviderResult{}, &ProviderError{Message: "out of credits"}
			case "-8":
				return missResult(), nil // not a domain BuiltWith knows
			case "-99":
				return ProviderResult{}, &ProviderError{Message: "BuiltWith internal error", Retryable: true}
			default:
				msg := jsText(e.Get("Message"))
				if msg == "" {
					msg = "error " + c
				}
				return ProviderResult{}, &ProviderError{Message: "BuiltWith: " + msg}
			}
		}
	}
	var names []string
	each(r.Body.Get("Results"), func(res *JNode) {
		each(jget(res, "Result", "Paths"), func(p *JNode) {
			each(p.Get("Technologies"), func(t *JNode) {
				name := ""
				if n := t.Get("Name"); n != nil && n.Kind == 's' {
					name = strings.TrimSpace(n.Str)
				}
				if c := t.Get("confidence"); name != "" && !(c != nil && c.Kind == 'n' && jfloat(c) != nil && *jfloat(c) == 0) {
					names = append(names, name)
				}
			})
		})
	})
	// A lookup costs a credit even when it finds nothing.
	if len(names) == 0 {
		return ProviderResult{Fields: map[string]string{}, Credits: 1}, nil
	}
	return ProviderResult{Fields: fields("technologies", strings.Join(sortedUnique(names), ", ")), Confidence: fp64(90), Credits: 1}, nil
}

// jsText is a JSON string's text (untrimmed, possibly empty); "" for anything else.
func jsText(n *JNode) string {
	if n == nil || n.Kind != 's' {
		return ""
	}
	return n.Str
}

// each calls fn for every item of a JSON array; nothing for anything else.
func each(n *JNode, fn func(*JNode)) {
	if n == nil || n.Kind != 'a' {
		return
	}
	for _, v := range n.Vals {
		fn(v)
	}
}

// ---------------------------------------------------------------- Dropcontact

const dropBase = "https://api.dropcontact.com/v1/enrich/all"

// DropcontactWaits are the waits before each poll: quick at first (most answers take a few
// seconds), then every 10 s. About 2 minutes in all.
var DropcontactWaits = func() []time.Duration {
	w := []time.Duration{3 * time.Second, 5 * time.Second}
	for i := 0; i < 11; i++ {
		w = append(w, 10*time.Second)
	}
	return w
}()

func qualification(n *JNode) (string, string) {
	s := strings.ToLower(jsText(n))
	if at := strings.IndexByte(s, '@'); at >= 0 {
		return s[:at], s[at+1:]
	}
	return s, ""
}

func dropStatus(n *JNode) (string, float64) {
	local, domain := qualification(n)
	switch {
	case local == "invalid" || strings.HasPrefix(domain, "invalid"):
		return "invalid", 90
	case domain == "disposable":
		return "disposable", 90
	case local == "do_not_contact":
		return "do_not_contact", 90
	case local == "catch-all":
		return "accept_all", 45
	case local == "non_validated":
		return "unknown", 30
	case domain == "perso":
		return "webmail", 80
	case local == "nominative" || local == "generic":
		return "valid", 90
	}
	return "unknown", 30
}

type dropFound struct {
	email, status string
	confidence    float64
	paid          bool
}

// dropWorkEmail is the person's own work address: named or catch-all, at a business domain.
func dropWorkEmail(rec *JNode) *dropFound {
	var out *dropFound
	each(rec.Get("email"), func(e *JNode) {
		if out != nil {
			return
		}
		email := jstr(e.Get("email"))
		local, domain := qualification(e.Get("qualification"))
		if email == "" || domain != "pro" {
			return
		}
		if local == "nominative" {
			out = &dropFound{email, "valid", 90, true}
		} else if local == "catch-all" {
			out = &dropFound{email, "accept_all", 45, false}
		}
	})
	return out
}

var (
	dropBadKey  = regexp.MustCompile(`(?i)invalid-api-key|no-credentials|unknown account`)
	dropCredits = regexp.MustCompile(`(?i)credits? left|credits`)
	dropAccess  = regexp.MustCompile(`(?i)enable your api access`)
)

func dropFailure(status int, body *JNode) *ProviderError {
	msg := firstNonEmpty(jstr(body.Get("reason")), jsText(body.Get("detail")), fmt.Sprintf("HTTP %d", status))
	switch {
	case status == 401 || dropBadKey.MatchString(msg):
		return &ProviderError{Message: "API key rejected", Status: status}
	case dropCredits.MatchString(msg):
		return &ProviderError{Message: "out of credits", Status: status}
	case dropAccess.MatchString(msg):
		return &ProviderError{Message: "API access isn't enabled on this account: ask Dropcontact support", Status: status}
	}
	return &ProviderError{Message: "Dropcontact: " + truncUTF16(msg, 200), Status: status}
}

// truncUTF16 cuts to n characters (runes; close enough to JavaScript's slice for messages).
func truncUTF16(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func failed(r JSONResponse) bool {
	isErr, _ := jbool(r.Body.Get("error"))
	return r.Status >= 400 || isErr
}

func dropEnrich(ctx context.Context, pc *ProviderContext, key string, record any) (*JNode, error) {
	sent, err := GetJSON(ctx, pc, Request{Method: "POST", URL: dropBase,
		Header: map[string]string{"X-Access-Token": key, "Content-Type": "application/json"},
		Body: struct {
			Data     []any  `json:"data"`
			Language string `json:"language"`
		}{[]any{record}, "en"}}, 400, 401, 403, 422)
	if err != nil {
		return nil, err
	}
	id := jstr(sent.Body.Get("request_id"))
	if failed(sent) || id == "" {
		return nil, dropFailure(sent.Status, sent.Body)
	}
	for _, wait := range DropcontactWaits {
		Pause(ctx, pc, wait)
		if ctx.Err() != nil {
			return nil, &ProviderError{Message: "cancelled"}
		}
		got, err := GetJSON(ctx, pc, Request{URL: dropBase + "/" + EncodeURIComponent(id), Header: map[string]string{"X-Access-Token": key}}, 400, 401, 403)
		if err != nil {
			// A blip while polling: poll again rather than let the waterfall resubmit (and pay twice).
			var pe *ProviderError
			if errors.As(err, &pe) && pe.Retryable && ctx.Err() == nil {
				continue
			}
			return nil, err
		}
		if failed(got) {
			return nil, dropFailure(got.Status, got.Body)
		}
		// 200 with success: false means "not ready yet".
		if ok, _ := jbool(got.Body.Get("success")); ok {
			if d := got.Body.Get("data"); d != nil && d.Kind == 'a' && len(d.Vals) > 0 {
				return d.Vals[0], nil
			}
			return nil, nil
		}
	}
	// Not retried: a second submit could be charged again.
	return nil, &ProviderError{Message: "Dropcontact is still working on it after 2 minutes; run the cell again later"}
}

type dropcontactProvider struct{}

func (dropcontactProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "dropcontact", Name: "Dropcontact", Description: "Work emails, job titles and mobile numbers; strongest in Europe. You only pay when it finds an email.",
		KeyEnv: "DROPCONTACT_API_KEY", SignupURL: "https://www.dropcontact.com/", Recipes: []string{"work_email", "person_profile", "verify_email", "phone_number"}}
}

type kv = struct {
	K, V string
}

// orderedObject marshals pairs as a JSON object in their order.
type orderedObject []kv

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, p := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(JSONString(p.K) + ":" + JSONString(p.V))
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func (dropcontactProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "dropcontact")
	if err != nil {
		return ProviderResult{}, err
	}
	switch recipe {
	case "verify_email":
		rec, err := dropEnrich(ctx, pc, key, orderedObject{{"email", in["email"]}})
		if err != nil {
			return ProviderResult{}, err
		}
		var q *JNode
		each(rec.Get("email"), func(e *JNode) {
			if q == nil && strings.EqualFold(jstr(e.Get("email")), in["email"]) && jstr(e.Get("email")) != "" {
				q = e
			}
		})
		if q == nil {
			if l := rec.Get("email"); l != nil && l.Kind == 'a' && len(l.Vals) > 0 {
				q = l.Vals[0]
			}
		}
		// Checking an email costs a credit whatever the answer.
		if q == nil {
			return ProviderResult{Fields: map[string]string{}, Credits: 1}, nil
		}
		st, c := dropStatus(q.Get("qualification"))
		return ProviderResult{Fields: fields("status", st), Confidence: &c, Credits: 1}, nil
	case "phone_number":
		rec, err := dropEnrich(ctx, pc, key, orderedObject{{"linkedin", in["linkedin_url"]}})
		if err != nil {
			return ProviderResult{}, err
		}
		// `phone` is the company switchboard; only `mobile_phone` is the person's.
		phone := jstr(rec.Get("mobile_phone"))
		credits := 0.0
		if f := dropWorkEmail(rec); f != nil && f.paid {
			credits = 1
		}
		if phone == "" {
			return ProviderResult{Fields: map[string]string{}, Credits: credits}, nil
		}
		return ProviderResult{Fields: fields("phone", phone, "phone_type", "Mobile"), Credits: credits}, nil
	}
	record := orderedObject{{"first_name", in["first_name"]}, {"last_name", in["last_name"]}, {"website", in["domain"]}}
	if recipe == "person_profile" && in["linkedin_url"] != "" {
		record = append(record, kv{"linkedin", in["linkedin_url"]})
	}
	rec, err := dropEnrich(ctx, pc, key, record)
	if err != nil {
		return ProviderResult{}, err
	}
	found := dropWorkEmail(rec)
	// Pay on success: a credit is only kept when a verified (nominative) email comes back.
	credits := 0.0
	if found != nil && found.paid {
		credits = 1
	}
	if recipe == "work_email" {
		if found == nil {
			return missResult(), nil
		}
		return ProviderResult{Fields: fields("email", found.email, "email_status", found.status), Confidence: &found.confidence, Credits: credits}, nil
	}
	email := ""
	if found != nil && found.paid {
		email = found.email
	}
	return ProviderResult{Fields: fields("title", jstr(rec.Get("job")), "linkedin_url", NormalizeURL(rec.Get("linkedin")),
		"email", email, "company_name", jstr(rec.Get("company"))), Credits: credits}, nil
}

// ---------------------------------------------------------------- Lusha

var phoneRank = []string{"mobile", "direct", "work", "unknown"}

func rankPhone(t string) int {
	if t == "" {
		t = "unknown"
	}
	for i, r := range phoneRank {
		if r == strings.ToLower(t) {
			return i
		}
	}
	return len(phoneRank)
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) + s[n:]
}

type lushaProvider struct{}

func (lushaProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "lusha", Name: "Lusha", Description: "Mobile and direct phone numbers and work emails, with good European coverage.",
		KeyEnv: "LUSHA_API_KEY", SignupURL: "https://www.lusha.com/", Recipes: []string{"phone_number", "work_email"}}
}

func (lushaProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "lusha")
	if err != nil {
		return ProviderResult{}, err
	}
	phone := recipe == "phone_number"
	contact := orderedObject{{"clientReferenceId", "1"}, {"firstName", in["first_name"]}, {"lastName", in["last_name"]}, {"companyDomain", in["domain"]}}
	reveal := "emails"
	if phone {
		contact, reveal = orderedObject{{"clientReferenceId", "1"}, {"linkedinUrl", in["linkedin_url"]}}, "phones"
	}
	r, err := GetJSON(ctx, pc, Request{Method: "POST", URL: "https://api.lusha.com/v3/contacts/search-and-enrich",
		Header: map[string]string{"api_key": key, "Content-Type": "application/json"},
		Body: struct {
			Contacts []orderedObject `json:"contacts"`
			Reveal   []string        `json:"reveal"`
		}{[]orderedObject{contact}, []string{reveal}}})
	if err != nil {
		return ProviderResult{}, err
	}
	charged := func(fallback float64) float64 {
		if c := jfloat(jget(r.Body, "billing", "creditsCharged")); c != nil {
			return *c
		}
		return fallback
	}
	var result *JNode
	if l := r.Body.Get("results"); l != nil && l.Kind == 'a' && len(l.Vals) > 0 {
		result = l.Vals[0]
	}
	code := jstr(jget(result, "error", "code"))
	// Not found and legal/compliance blocks are answers, and Lusha doesn't charge for them.
	if code == "NOT_FOUND" || code == "COMPLIANCE_RESTRICTED" {
		return ProviderResult{Fields: map[string]string{}, Credits: charged(0)}, nil
	}
	if code != "" {
		return ProviderResult{}, &ProviderError{Message: "Lusha: " + code, Retryable: code == "ENRICH_FAILED"}
	}
	if phone {
		var callable []*JNode
		each(result.Get("phones"), func(p *JNode) {
			if dnc, ok := jbool(p.Get("doNotCall")); jstr(p.Get("number")) != "" && !(ok && dnc) {
				callable = append(callable, p)
			}
		})
		sort.SliceStable(callable, func(i, j int) bool {
			return rankPhone(jsText(callable[i].Get("type"))) < rankPhone(jsText(callable[j].Get("type")))
		})
		if len(callable) == 0 {
			return ProviderResult{Fields: map[string]string{}, Credits: charged(0)}, nil
		}
		best := callable[0]
		return ProviderResult{Fields: fields("phone", jstr(best.Get("number")), "phone_type", capFirst(firstNonEmpty(jstr(best.Get("type")), "unknown"))),
			Credits: charged(6)}, nil
	}
	var emails []*JNode
	each(result.Get("emails"), func(e *JNode) {
		if jstr(e.Get("email")) != "" {
			emails = append(emails, e)
		}
	})
	var work *JNode
	for _, e := range emails {
		if jsText(e.Get("type")) == "work" {
			work = e
			break
		}
	}
	if work == nil {
		for _, e := range emails {
			if t := e.Get("type"); !(t != nil && t.Kind == 's' && t.Str == "private") {
				work = e
				break
			}
		}
	}
	if work == nil {
		return ProviderResult{Fields: map[string]string{}, Credits: charged(0)}, nil
	}
	// Lusha doesn't say how its emails were checked, so they aren't marked valid.
	return ProviderResult{Fields: fields("email", jstr(work.Get("email")), "email_status", "unverified"), Credits: charged(2)}, nil
}
