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

type techSig struct {
	name      string
	html      *regexp.Regexp
	header    string
	headerVal *regexp.Regexp
}

func re(s string) *regexp.Regexp { return regexp.MustCompile("(?i)" + s) }

var techSignatures = []techSig{
	{name: "Google Analytics", html: re(`googletagmanager\.com/gtag/js|google-analytics\.com/(analytics|ga)\.js`)},
	{name: "Google Tag Manager", html: re(`googletagmanager\.com/gtm\.js`)},
	{name: "Segment", html: re(`cdn\.segment\.com|segment\.io/analytics`)},
	{name: "Mixpanel", html: re(`cdn\.mxpnl\.com|cdn4\.mxpnl\.com`)},
	{name: "Amplitude", html: re(`cdn\.amplitude\.com|amplitude\.com/libs`)},
	{name: "PostHog", html: re(`[a-z.]*posthog\.com/static/array\.js|posthog\.init\(`)},
	{name: "Heap", html: re(`cdn\.heapanalytics\.com|heap\.load\(`)},
	{name: "Hotjar", html: re(`static\.hotjar\.com`)},
	{name: "FullStory", html: re(`fullstory\.com/s/fs\.js|edge\.fullstory\.com`)},
	{name: "Plausible", html: re(`plausible\.io/js/`)},
	{name: "Microsoft Clarity", html: re(`www\.clarity\.ms/tag`)},
	{name: "HubSpot", html: re(`js\.hs-scripts\.com|js\.hsforms\.net|js\.hs-analytics\.net`)},
	{name: "Marketo", html: re(`munchkin\.marketo\.net|mktoForms`)},
	{name: "Salesforce Pardot", html: re(`pi\.pardot\.com`)},
	{name: "LinkedIn Insight Tag", html: re(`snap\.licdn\.com/li\.lms-analytics`)},
	{name: "Meta Pixel", html: re(`connect\.facebook\.net/[a-z_]+/fbevents\.js`)},
	{name: "Google Ads", html: re(`googleadservices\.com/pagead|googleads\.g\.doubleclick\.net`)},
	{name: "6sense", html: re(`j\.6sc\.co`)},
	{name: "Clearbit", html: re(`tag\.clearbitscripts\.com|reveal\.clearbit\.com`)},
	{name: "Calendly", html: re(`assets\.calendly\.com`)},
	{name: "Intercom", html: re(`widget\.intercom\.io|js\.intercomcdn\.com`)},
	{name: "Drift", html: re(`js\.driftt\.com`)},
	{name: "Zendesk", html: re(`static\.zdassets\.com`)},
	{name: "Crisp", html: re(`client\.crisp\.chat`)},
	{name: "Stripe", html: re(`js\.stripe\.com`)},
	{name: "Algolia", html: re(`cdn\.jsdelivr\.net/npm/algoliasearch|algolianet\.com|algolia\.net`)},
	{name: "Sentry", html: re(`browser\.sentry-cdn\.com|js\.sentry-cdn\.com`)},
	{name: "Optimizely", html: re(`cdn\.optimizely\.com`)},
	{name: "OneTrust", html: re(`cdn\.cookielaw\.org`)},
	{name: "Cookiebot", html: re(`consent\.cookiebot\.com`)},
	{name: "reCAPTCHA", html: re(`google\.com/recaptcha/|recaptcha/api\.js`)},
	{name: "WordPress", html: re(`/wp-content/|/wp-includes/|<meta[^>]+generator[^>]+WordPress`)},
	{name: "Webflow", html: re(`assets\.website-files\.com|cdn\.prod\.website-files\.com|data-wf-page=`)},
	{name: "Shopify", html: re(`cdn\.shopify\.com`)},
	{name: "Framer", html: re(`framerusercontent\.com`)},
	{name: "Wix", html: re(`static\.wixstatic\.com`)},
	{name: "Squarespace", html: re(`static1\.squarespace\.com`)},
	{name: "Ghost", html: re(`<meta[^>]+generator[^>]+Ghost`)},
	{name: "Next.js", html: re(`/_next/static/|id="__NEXT_DATA__"`)},
	{name: "Nuxt", html: re(`/_nuxt/|window\.__NUXT__`)},
	{name: "Gatsby", html: re(`id="___gatsby"`)},
	{name: "Vercel", header: "x-vercel-id", headerVal: re(`.`)},
	{name: "Netlify", header: "server", headerVal: re(`netlify`)},
	{name: "Cloudflare", header: "server", headerVal: re(`cloudflare`)},
	{name: "Amazon CloudFront", header: "via", headerVal: re(`cloudfront`)},
	{name: "Fastly", header: "x-served-by", headerVal: re(`cache-`)},
}

// DetectTech lists the technologies found on a page, sorted alphabetically (case ignored).
func DetectTech(html string, headers http.Header) []string {
	found := map[string]bool{}
	for _, s := range techSignatures {
		if s.html != nil && s.html.MatchString(html) {
			found[s.name] = true
		}
		if s.header != "" {
			if v := headers.Get(s.header); v != "" && s.headerVal.MatchString(v) {
				found[s.name] = true
			}
		}
	}
	out := make([]string, 0, len(found))
	for n := range found {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}
