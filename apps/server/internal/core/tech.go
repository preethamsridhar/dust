package core

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// Free tech-stack detection from a homepage: script and stylesheet URLs, meta tags, framework
// markers and response headers. Only URL-like or tag-level fingerprints count, so a page that
// merely mentions "Stripe" in its copy doesn't.
//
// Matching is on the lower-cased page. Most fingerprints are plain substrings (fast on a 1 MB
// page); the few that need a pattern name a substring that must be present first.

type techSig struct {
	name   string
	any    []string       // matches when the page contains any of these
	need   string         // or: the page contains this, and...
	re     *regexp.Regexp // ...this pattern matches (written for lower-case text)
	header string
	hval   string // header value must contain this (lower case); "" means any value
}

var techSignatures = []techSig{
	{name: "Google Analytics", any: []string{"googletagmanager.com/gtag/js", "google-analytics.com/analytics.js", "google-analytics.com/ga.js"}},
	{name: "Google Tag Manager", any: []string{"googletagmanager.com/gtm.js"}},
	{name: "Segment", any: []string{"cdn.segment.com", "segment.io/analytics"}},
	{name: "Mixpanel", any: []string{"cdn.mxpnl.com", "cdn4.mxpnl.com"}},
	{name: "Amplitude", any: []string{"cdn.amplitude.com", "amplitude.com/libs"}},
	{name: "PostHog", any: []string{"posthog.com/static/array.js", "posthog.init("}},
	{name: "Heap", any: []string{"cdn.heapanalytics.com", "heap.load("}},
	{name: "Hotjar", any: []string{"static.hotjar.com"}},
	{name: "FullStory", any: []string{"fullstory.com/s/fs.js", "edge.fullstory.com"}},
	{name: "Plausible", any: []string{"plausible.io/js/"}},
	{name: "Microsoft Clarity", any: []string{"www.clarity.ms/tag"}},
	{name: "HubSpot", any: []string{"js.hs-scripts.com", "js.hsforms.net", "js.hs-analytics.net"}},
	{name: "Marketo", any: []string{"munchkin.marketo.net", "mktoforms"}},
	{name: "Salesforce Pardot", any: []string{"pi.pardot.com"}},
	{name: "LinkedIn Insight Tag", any: []string{"snap.licdn.com/li.lms-analytics"}},
	{name: "Meta Pixel", need: "/fbevents.js", re: regexp.MustCompile(`connect\.facebook\.net/[a-z_]+/fbevents\.js`)},
	{name: "Google Ads", any: []string{"googleadservices.com/pagead", "googleads.g.doubleclick.net"}},
	{name: "6sense", any: []string{"j.6sc.co"}},
	{name: "Clearbit", any: []string{"tag.clearbitscripts.com", "reveal.clearbit.com"}},
	{name: "Calendly", any: []string{"assets.calendly.com"}},
	{name: "Intercom", any: []string{"widget.intercom.io", "js.intercomcdn.com"}},
	{name: "Drift", any: []string{"js.driftt.com"}},
	{name: "Zendesk", any: []string{"static.zdassets.com"}},
	{name: "Crisp", any: []string{"client.crisp.chat"}},
	{name: "Stripe", any: []string{"js.stripe.com"}},
	{name: "Algolia", any: []string{"cdn.jsdelivr.net/npm/algoliasearch", "algolianet.com", "algolia.net"}},
	{name: "Sentry", any: []string{"browser.sentry-cdn.com", "js.sentry-cdn.com"}},
	{name: "Optimizely", any: []string{"cdn.optimizely.com"}},
	{name: "OneTrust", any: []string{"cdn.cookielaw.org"}},
	{name: "Cookiebot", any: []string{"consent.cookiebot.com"}},
	{name: "reCAPTCHA", any: []string{"google.com/recaptcha/", "recaptcha/api.js"}},
	{name: "WordPress", any: []string{"/wp-content/", "/wp-includes/"}, need: "wordpress", re: regexp.MustCompile(`<meta[^>]+generator[^>]+wordpress`)},
	{name: "Webflow", any: []string{"assets.website-files.com", "cdn.prod.website-files.com", "data-wf-page="}},
	{name: "Shopify", any: []string{"cdn.shopify.com"}},
	{name: "Framer", any: []string{"framerusercontent.com"}},
	{name: "Wix", any: []string{"static.wixstatic.com"}},
	{name: "Squarespace", any: []string{"static1.squarespace.com"}},
	{name: "Ghost", need: "ghost", re: regexp.MustCompile(`<meta[^>]+generator[^>]+ghost`)},
	{name: "Next.js", any: []string{"/_next/static/", `id="__next_data__"`}},
	{name: "Nuxt", any: []string{"/_nuxt/", "window.__nuxt__"}},
	{name: "Gatsby", any: []string{`id="___gatsby"`}},
	{name: "Vercel", header: "x-vercel-id"},
	{name: "Netlify", header: "server", hval: "netlify"},
	{name: "Cloudflare", header: "server", hval: "cloudflare"},
	{name: "Amazon CloudFront", header: "via", hval: "cloudfront"},
	{name: "Fastly", header: "x-served-by", hval: "cache-"},
}

// DetectTech lists the technologies found on a page, sorted alphabetically (case ignored).
func DetectTech(html string, headers http.Header) []string {
	page := strings.ToLower(html)
	seen := techScan(page)
	out := []string{}
	for _, s := range techSignatures {
		found := false
		for _, lit := range s.any {
			if seen[lit] {
				found = true
				break
			}
		}
		if !found && s.re != nil && seen[s.need] {
			found = s.re.MatchString(page)
		}
		if !found && s.header != "" {
			v := strings.ToLower(headers.Get(s.header))
			found = v != "" && strings.Contains(v, s.hval)
		}
		if found {
			out = append(out, s.name)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// techNeedles are every fingerprint substring, indexed by their first two bytes, so a page is read
// once for all of them rather than once per fingerprint.
var techNeedles = func() *[1 << 16][]string {
	var idx [1 << 16][]string
	seen := map[string]bool{}
	add := func(s string) {
		if len(s) >= 2 && !seen[s] {
			seen[s] = true
			k := uint16(s[0])<<8 | uint16(s[1])
			idx[k] = append(idx[k], s)
		}
	}
	for _, s := range techSignatures {
		for _, lit := range s.any {
			add(lit)
		}
		add(s.need)
	}
	return &idx
}()

// techScan is the set of fingerprint substrings the (lower-cased) page contains.
func techScan(page string) map[string]bool {
	found := map[string]bool{}
	for i := 0; i+1 < len(page); i++ {
		cands := techNeedles[uint16(page[i])<<8|uint16(page[i+1])]
		for _, lit := range cands {
			if !found[lit] && strings.HasPrefix(page[i:], lit) {
				found[lit] = true
			}
		}
	}
	// One-byte fingerprints, if any, are looked for directly.
	for _, s := range techSignatures {
		for _, lit := range s.any {
			if len(lit) < 2 && strings.Contains(page, lit) {
				found[lit] = true
			}
		}
		if len(s.need) == 1 && strings.Contains(page, s.need) {
			found[s.need] = true
		}
	}
	return found
}
