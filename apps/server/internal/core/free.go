package core

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Free sources: no API key, no credits. They run first in the default waterfalls,
// so paid providers only see the rows these can't answer.

const (
	maxRedirects = 4
	maxHTMLBytes = 1_000_000
)

func missResult() ProviderResult { return ProviderResult{Fields: map[string]string{}} }

var (
	ipv4Literal = regexp.MustCompile(`^\d+(\.\d+){3}$`)
)

// IsPublicDomain rejects IP literals and local names, so the server can't be pointed at its own network.
func IsPublicDomain(domain string) bool {
	if domain == "" || domain != ExtractDomain(domain) || ipv4Literal.MatchString(domain) {
		return false
	}
	return !localSuffix.MatchString(domain)
}

func hasMx(ctx context.Context, pc *ProviderContext, domain string) bool {
	if pc.ResolveMx == nil {
		return false
	}
	recs, err := pc.ResolveMx(ctx, domain)
	if err != nil {
		return false
	}
	for _, r := range recs {
		if r.Exchange != "" && r.Exchange != "." {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- website

var (
	spaces     = regexp.MustCompile(`[\s\p{Z}]+`)
	titleTag   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	titleSplit = regexp.MustCompile(`\s[|\-–—:·]\s`)
	hrefAttr   = regexp.MustCompile(`(?i)href=["']([^"']+)["']`)
	linkedinCo = regexp.MustCompile(`(?i)linkedin\.com/(company|school)/`)
	twitterURL = regexp.MustCompile(`(?i)^https?://(www\.)?(twitter|x)\.com/([A-Za-z0-9_]+)/?$`)
	emailInTxt = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	ignoredEml = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|svg|webp)$|@(example|sentry|wixpress|domain)\.`)
	entities   = strings.NewReplacer("&amp;", "&", "&quot;", `"`, "&#39;", "'", "&apos;", "'", "&lt;", "<", "&gt;", ">", "&nbsp;", " ")
)

func decodeHTML(s string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(entities.Replace(s), " "))
}

func metaTag(html, key string) string {
	k := regexp.QuoteMeta(key)
	for _, p := range []string{
		`(?i)<meta[^>]+(?:name|property)=["']` + k + `["'][^>]*content=["']([^"']*)["']`,
		`(?i)<meta[^>]+content=["']([^"']*)["'][^>]*(?:name|property)=["']` + k + `["']`,
	} {
		if m := regexp.MustCompile(p).FindStringSubmatch(html); m != nil && m[1] != "" {
			return decodeHTML(m[1])
		}
	}
	return ""
}

// ParseHomepage pulls company details out of a homepage's HTML.
func ParseHomepage(html, domain string) map[string]string {
	name := metaTag(html, "og:site_name")
	if name == "" {
		if m := titleTag.FindStringSubmatch(html); m != nil {
			// "Acme | Build better rockets" -> "Acme"
			name = strings.TrimSpace(titleSplit.Split(decodeHTML(m[1]), 2)[0])
		}
	}
	description := metaTag(html, "description")
	if description == "" {
		description = metaTag(html, "og:description")
	}
	var links []string
	for _, m := range hrefAttr.FindAllStringSubmatch(html, -1) {
		links = append(links, decodeHTML(m[1]))
	}
	linkedin, twitter := "", ""
	for _, h := range links {
		if linkedin == "" && linkedinCo.MatchString(h) {
			linkedin = h
		}
		if twitter == "" {
			if m := twitterURL.FindStringSubmatch(h); m != nil {
				handle := strings.ToLower(m[3])
				if !strings.HasPrefix(handle, "share") && !strings.HasPrefix(handle, "intent") && !strings.HasPrefix(handle, "home") {
					twitter = h
				}
			}
		}
	}
	var emails []string
	seen := map[string]bool{}
	add := func(e string) {
		if !seen[e] {
			seen[e] = true
			emails = append(emails, e)
		}
	}
	for _, h := range links {
		if strings.HasPrefix(strings.ToLower(h), "mailto:") {
			add(strings.ToLower(strings.SplitN(h[7:], "?", 2)[0]))
		}
	}
	for _, e := range emailInTxt.FindAllString(html, -1) {
		add(strings.ToLower(e))
	}
	contact := ""
	for _, e := range emails {
		if ignoredEml.MatchString(e) {
			continue
		}
		if strings.HasSuffix(e, "@"+domain) {
			contact = e // prefer an address on the company's own domain
			break
		}
		if contact == "" {
			contact = e
		}
	}
	return map[string]string{"name": name, "description": description, "linkedin_url": linkedin, "twitter_url": twitter, "contact_email": contact}
}

type websiteProvider struct{}

func (websiteProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "website", Name: "Company website",
		Description: "Reads the company homepage: name, description, socials, contact email and the tools it uses. Free.",
		Recipes:     []string{"company_profile", "tech_stack"}}
}

func (websiteProvider) Run(ctx context.Context, _ string, input map[string]string, pc *ProviderContext) (ProviderResult, error) {
	domain := ExtractDomain(input["domain"])
	if !IsPublicDomain(domain) {
		return ProviderResult{}, &ProviderError{Message: "not a public domain"}
	}
	timeout := pc.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Follow redirects by hand so every hop is checked against private networks.
	u, _ := url.Parse("https://" + domain + "/")
	var res *http.Response
	for hop := 0; hop <= maxRedirects; hop++ {
		if u.Scheme != "https" && u.Scheme != "http" {
			return missResult(), nil
		}
		if !IsSafeHost(ctx, pc, u.Hostname()) {
			return ProviderResult{}, &ProviderError{Message: "site resolves to a private address"}
		}
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return missResult(), nil
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; dust-enrichment/0.1)")
		req.Header.Set("Accept", "text/html")
		res, err = pc.DoPublic(req)
		if err != nil {
			return missResult(), nil // unreachable site: a miss, not a provider failure
		}
		loc := ""
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			loc = res.Header.Get("location")
		}
		if loc == "" {
			break
		}
		res.Body.Close()
		next, err := u.Parse(loc)
		if err != nil {
			return missResult(), nil
		}
		u, res = next, nil
	}
	if res == nil {
		return missResult(), nil
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 || !strings.Contains(res.Header.Get("content-type"), "html") {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return missResult(), nil
	}
	html := ReadTextLimited(res.Body, maxHTMLBytes)
	fields := ParseHomepage(html, domain)
	fields["technologies"] = strings.Join(DetectTech(html, res.Header), ", ")
	return ProviderResult{Fields: fields, Confidence: fp64(60)}, nil
}

func fp64(f float64) *float64 { return &f }

// ---------------------------------------------------------------- pattern

func cleanName(s string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		r = unicode.ToLower(r)
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// EmailCandidates lists common corporate email formats, most common first.
func EmailCandidates(first, last, domain string) []string {
	f, l := cleanName(first), cleanName(last)
	if f == "" || domain == "" {
		return nil
	}
	locals := []string{f}
	if l != "" {
		locals = []string{f + "." + l, f, f[:1] + l, f + l, f + "_" + l, f + l[:1], l}
	}
	var out []string
	seen := map[string]bool{}
	for _, local := range locals {
		if !seen[local] {
			seen[local] = true
			out = append(out, local+"@"+domain)
		}
	}
	return out
}

type patternProvider struct{}

func (patternProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "pattern", Name: "Pattern guess",
		Description: "Guesses first.last@domain when the domain accepts mail. Free, unverified: use as a last resort.",
		Recipes:     []string{"work_email"}}
}

func (patternProvider) Run(ctx context.Context, _ string, input map[string]string, pc *ProviderContext) (ProviderResult, error) {
	domain := ExtractDomain(input["domain"])
	if !IsPublicDomain(domain) || !hasMx(ctx, pc, domain) {
		return missResult(), nil
	}
	c := EmailCandidates(input["first_name"], input["last_name"], domain)
	if len(c) == 0 {
		return missResult(), nil
	}
	return ProviderResult{Fields: map[string]string{"email": c[0], "email_status": "guessed"}, Confidence: fp64(30)}, nil
}

// ---------------------------------------------------------------- mx

var plausibleEmail = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[a-z]{2,}$`)

type mxProvider struct{}

func (mxProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "mx", Name: "MX check",
		Description: "Checks the email's domain has mail servers. Free; catches dead domains, not dead mailboxes.",
		Recipes:     []string{"verify_email"}}
}

func (mxProvider) Run(ctx context.Context, _ string, input map[string]string, pc *ProviderContext) (ProviderResult, error) {
	email := strings.ToLower(strings.TrimSpace(input["email"]))
	if !plausibleEmail.MatchString(email) {
		return ProviderResult{Fields: map[string]string{"status": "invalid", "score": "0"}, Confidence: fp64(95)}, nil
	}
	if hasMx(ctx, pc, strings.SplitN(email, "@", 2)[1]) {
		return ProviderResult{Fields: map[string]string{"status": "domain_ok"}, Confidence: fp64(40)}, nil
	}
	return ProviderResult{Fields: map[string]string{"status": "no_mail_server", "score": "0"}, Confidence: fp64(90)}, nil
}
