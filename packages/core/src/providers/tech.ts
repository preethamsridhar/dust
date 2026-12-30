// Free tech-stack detection from a homepage: script and stylesheet URLs, meta
// tags, framework markers and response headers. Only URL-like or tag-level
// fingerprints are used, so a page that merely mentions "Stripe" in its copy
// doesn't count.

interface Signature {
  name: string;
  html?: RegExp;
  header?: [string, RegExp];
}

const SIGNATURES: Signature[] = [
  // Analytics and product analytics
  { name: "Google Analytics", html: /googletagmanager\.com\/gtag\/js|google-analytics\.com\/(analytics|ga)\.js/i },
  { name: "Google Tag Manager", html: /googletagmanager\.com\/gtm\.js/i },
  { name: "Segment", html: /cdn\.segment\.com|segment\.io\/analytics/i },
  { name: "Mixpanel", html: /cdn\.mxpnl\.com|cdn4\.mxpnl\.com/i },
  { name: "Amplitude", html: /cdn\.amplitude\.com|amplitude\.com\/libs/i },
  { name: "PostHog", html: /posthog\.com\/static\/array\.js|posthog\.init\(/i },
  { name: "Heap", html: /cdn\.heapanalytics\.com|heap\.load\(/i },
  { name: "Hotjar", html: /static\.hotjar\.com/i },
  { name: "FullStory", html: /fullstory\.com\/s\/fs\.js|edge\.fullstory\.com/i },
  { name: "Plausible", html: /plausible\.io\/js\//i },
  { name: "Microsoft Clarity", html: /www\.clarity\.ms\/tag/i },
  // Marketing, sales and ads
  { name: "HubSpot", html: /js\.hs-scripts\.com|js\.hsforms\.net|js\.hs-analytics\.net/i },
  { name: "Marketo", html: /munchkin\.marketo\.net|mktoForms/i },
  { name: "Salesforce Pardot", html: /pi\.pardot\.com/i },
  { name: "LinkedIn Insight Tag", html: /snap\.licdn\.com\/li\.lms-analytics/i },
  { name: "Meta Pixel", html: /connect\.facebook\.net\/[a-z_]+\/fbevents\.js/i },
  { name: "Google Ads", html: /googleadservices\.com\/pagead|googleads\.g\.doubleclick\.net/i },
  { name: "6sense", html: /j\.6sc\.co/i },
  { name: "Clearbit", html: /tag\.clearbitscripts\.com|reveal\.clearbit\.com/i },
  { name: "Calendly", html: /assets\.calendly\.com/i },
  // Support and chat
  { name: "Intercom", html: /widget\.intercom\.io|js\.intercomcdn\.com/i },
  { name: "Drift", html: /js\.driftt\.com/i },
  { name: "Zendesk", html: /static\.zdassets\.com/i },
  { name: "Crisp", html: /client\.crisp\.chat/i },
  // Payments, search, monitoring, testing, consent
  { name: "Stripe", html: /js\.stripe\.com/i },
  { name: "Algolia", html: /cdn\.jsdelivr\.net\/npm\/algoliasearch|algolianet\.com|algolia\.net/i },
  { name: "Sentry", html: /browser\.sentry-cdn\.com|js\.sentry-cdn\.com/i },
  { name: "Optimizely", html: /cdn\.optimizely\.com/i },
  { name: "OneTrust", html: /cdn\.cookielaw\.org/i },
  { name: "Cookiebot", html: /consent\.cookiebot\.com/i },
  { name: "reCAPTCHA", html: /google\.com\/recaptcha\/|recaptcha\/api\.js/i },
  // Site builders and frameworks
  { name: "WordPress", html: /\/wp-content\/|\/wp-includes\/|<meta[^>]+generator[^>]+WordPress/i },
  { name: "Webflow", html: /assets\.website-files\.com|cdn\.prod\.website-files\.com|data-wf-page=/i },
  { name: "Shopify", html: /cdn\.shopify\.com/i },
  { name: "Framer", html: /framerusercontent\.com/i },
  { name: "Wix", html: /static\.wixstatic\.com/i },
  { name: "Squarespace", html: /static1\.squarespace\.com/i },
  { name: "Ghost", html: /<meta[^>]+generator[^>]+Ghost/i },
  { name: "Next.js", html: /\/_next\/static\/|id="__NEXT_DATA__"/i },
  { name: "Nuxt", html: /\/_nuxt\/|window\.__NUXT__/i },
  { name: "Gatsby", html: /id="___gatsby"/i },
  // Hosting and CDN
  { name: "Vercel", header: ["x-vercel-id", /./] },
  { name: "Netlify", header: ["server", /netlify/i] },
  { name: "Cloudflare", header: ["server", /cloudflare/i] },
  { name: "Amazon CloudFront", header: ["via", /cloudfront/i] },
  { name: "Fastly", header: ["x-served-by", /cache-/i] },
];

// The page is lowercased once and matched case-sensitively: V8 scans a lowercase literal far faster
// than a case-insensitive pattern, and every pattern here is plain text, classes and escapes of
// lowercase letters, so lowercasing its source keeps its meaning.
const LOWER = new Map(SIGNATURES.filter((s) => s.html).map((s) => [s, new RegExp(s.html!.source.toLowerCase())]));

/** Technology names found on a page, sorted alphabetically. */
export function detectTech(html: string, headers: Headers): string[] {
  const found = new Set<string>();
  const page = html.toLowerCase();
  for (const s of SIGNATURES) {
    if (s.html && LOWER.get(s)!.test(page)) found.add(s.name);
    if (s.header) {
      const v = headers.get(s.header[0]);
      if (v && s.header[1].test(v)) found.add(s.name);
    }
  }
  return [...found].sort((a, b) => a.localeCompare(b));
}
