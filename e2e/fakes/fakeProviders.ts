// A stand-in for the enrichment providers, the APIs HTTP columns call and the pages signals watch,
// for the README demos: start Dust with DUST_STANDIN_URL pointing here and every outside call
// comes here instead, as /<original host>/<path> (see apps/server/internal/standin). Fictional
// people at .example companies only. Only erasable TypeScript, so Node runs it without a build step.
//
//   node fakes/fakeProviders.ts 8784
import { createHash } from "node:crypto";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { databricks } from "./fakeDatabricks.ts";
import { attio } from "./fakeAttio.ts";
import { pipedrive } from "./fakePipedrive.ts";

/** RocketReach lookups in flight: profile id -> LinkedIn URL. */
const rocketreachLookups = new Map<string, string>();
// What the Fivetran webhook stand-in got: every row, and the secret header of each batch.
const fivetranRows: Record<string, string>[] = [];
const fivetranSecrets: string[] = [];

const delay = Number(process.env.FAKE_DELAY_MS ?? 0);

// Who each provider knows: Hunter finds some people, Apollo others, nobody finds the rest.
const HUNTER: Record<string, number> = { ada: 94, alan: 88, edsger: 81 };
const APOLLO: Record<string, string> = { katherine: "verified", margaret: "verified" };

// Who is behind an email hash (SHA-256 or MD5 of the address): PDL knows Jordan and Morgan, Apollo
// knows Riley, nobody knows the rest.
interface Hashed { first: string; last: string; email: string; title: string; company: string; domain: string }
const byHash = (people: Hashed[]) =>
  new Map(people.flatMap((p) => ["sha256", "md5"].map((alg) => [createHash(alg).update(p.email).digest("hex"), p] as const)));
const PDL_HASHED = byHash([
  { first: "jordan", last: "ellis", email: "jordan@acme.example", title: "vp sales", company: "acme", domain: "acme.example" },
  { first: "morgan", last: "lee", email: "morgan@initech.example", title: "head of sales", company: "initech", domain: "initech.example" },
]);
const APOLLO_HASHED = byHash([{ first: "Riley", last: "Chen", email: "riley@umbrella.example", title: "Chief Revenue Officer", company: "Umbrella", domain: "umbrella.example" }]);

// A pricing API for the HTTP column demo, and a jobs API whose numbers change, for signals.
const PLANS: Record<string, { plan: string; seats: number; price: number }> = {
  "acme.example": { plan: "Enterprise", seats: 250, price: 4800 },
  "initech.example": { plan: "Team", seats: 40, price: 900 },
  "umbrella.example": { plan: "Business", seats: 120, price: 2400 },
  "globex.example": { plan: "Starter", seats: 5, price: 99 },
};
let headcountBump = 0;

// Outreach: prospects made so far (email -> id), and who is in which sequence.
const outreachProspects = new Map<string, number>();
const outreachStates = new Set<string>();
// Mailshake imports the stand-in has taken, by status id: the addresses each one carried.
const mailshakeImports = new Map<number, string[]>();
const outreachAuthed = (req: IncomingMessage) => req.headers.authorization === "Bearer standin-outreach-access";

// Who Apollo's people and company search knows. Casey can be found but not revealed.
interface Prospect { id: string; first: string; last: string; title: string; company: string; domain: string; city: string; state: string; employees: number }
const PROSPECTS: Prospect[] = [
  { id: "ap1", first: "Jordan", last: "Ellis", title: "VP Sales", company: "Acme", domain: "acme.example", city: "Austin", state: "Texas", employees: 1200 },
  { id: "ap2", first: "Morgan", last: "Lee", title: "Head of Sales", company: "Initech", domain: "initech.example", city: "Dallas", state: "Texas", employees: 800 },
  { id: "ap3", first: "Sasha", last: "Novak", title: "VP Sales", company: "Globex", domain: "globex.example", city: "Denver", state: "Colorado", employees: 40 },
  { id: "ap4", first: "Riley", last: "Chen", title: "Chief Revenue Officer", company: "Umbrella", domain: "umbrella.example", city: "Houston", state: "Texas", employees: 300 },
  { id: "ap5", first: "Taylor", last: "Brooks", title: "VP of Sales", company: "Hooli", domain: "hooli.example", city: "Austin", state: "Texas", employees: 2500 },
  { id: "ap6", first: "Casey", last: "", title: "VP Sales", company: "Vandelay", domain: "vandelay.example", city: "El Paso", state: "Texas", employees: 90 },
];
// Buying signals: tools in use, open roles, and the latest round, days ago (so "in the last 6 months" stays true).
const daysAgo = (n: number) => new Date(Date.now() - n * 86_400_000).toISOString().slice(0, 10);
const SIGNALS: Record<string, { tech: string[]; hiring: string[]; funded: string | null }> = {
  "acme.example": { tech: ["salesforce", "hubspot"], hiring: ["SDR", "Account Executive"], funded: daysAgo(108) },
  "initech.example": { tech: ["salesforce"], hiring: ["Data Engineer"], funded: daysAgo(1000) },
  "umbrella.example": { tech: ["hubspot"], hiring: ["SDR"], funded: daysAgo(60) },
  "globex.example": { tech: [], hiring: ["SDR"], funded: null },
};

// G2 buyer intent: fictional companies researching the product dust-crm, highest score first.
const G2_INTENT = [
  { company_name: "Acme", company_domain: "acme.example", company_country: "United States", company_industry: "Software Publishers", company_employees: "1001-5000", company_intent_score: 92, total_activity: 41, last_seen_at: `${daysAgo(1)}T09:12:00Z` },
  { company_name: "Umbrella", company_domain: "umbrella.example", company_country: "United States", company_industry: "Biotechnology", company_employees: "201-500", company_intent_score: 81, total_activity: 17, last_seen_at: `${daysAgo(3)}T14:40:00Z` },
  { company_name: "Globex", company_domain: "globex.example", company_country: "United States", company_industry: "Logistics", company_employees: "11-50", company_intent_score: 64, total_activity: 6, last_seen_at: `${daysAgo(9)}T08:05:00Z` },
  { company_name: "Initech", company_domain: "initech.example", company_country: "United States", company_industry: "IT Services", company_employees: "501-1000", company_intent_score: 45, total_activity: 2, last_seen_at: `${daysAgo(20)}T17:30:00Z` },
];

const COMPANIES = [
  { name: "Acme", primary_domain: "acme.example", industry: "computer software", keywords: ["software", "robotics"], estimated_num_employees: 1200, founded_year: 2009, city: "Austin", state: "Texas", country: "United States" },
  { name: "Initech", primary_domain: "initech.example", industry: "information technology", keywords: ["software", "fintech"], estimated_num_employees: 800, founded_year: 1998, city: "Dallas", state: "Texas", country: "United States" },
  { name: "Umbrella", primary_domain: "umbrella.example", industry: "biotechnology", keywords: ["biotech"], estimated_num_employees: 300, founded_year: 1999, city: "Houston", state: "Texas", country: "United States" },
  { name: "Globex", primary_domain: "globex.example", industry: "logistics", keywords: ["logistics", "software"], estimated_num_employees: 40, founded_year: 2015, city: "Denver", state: "Colorado", country: "United States" },
];

// Like Apollo, a value matches when all its words appear: "VP Sales" matches "VP of Sales".
const has = (text: string, wanted: string[]) =>
  wanted.length === 0 || wanted.some((w) => w.toLowerCase().split(/\s+/).every((word) => text.toLowerCase().includes(word)));
// Apollo's buying-signal filters: any of the technologies, any of the open roles, a round since the date.
function hasSignals(domain: string, q: URLSearchParams) {
  const s = SIGNALS[domain]!;
  const tech = q.getAll("currently_using_any_of_technology_uids[]");
  const since = q.get("latest_funding_date_range[min]");
  return (tech.length === 0 || tech.some((t) => s.tech.includes(t))) && has(s.hiring.join(" | "), q.getAll("q_organization_job_titles[]")) && (!since || (s.funded !== null && s.funded >= since));
}
function inRange(n: number, ranges: string[]) {
  return ranges.length === 0 || ranges.some((r) => {
    const [lo, hi] = r.split(",").map(Number);
    return n >= (lo ?? 0) && n <= (hi ?? Infinity);
  });
}
function page<T>(q: URLSearchParams, all: T[]) {
  const n = Number(q.get("page") ?? 1);
  const per = Number(q.get("per_page") ?? 10);
  return all.slice((n - 1) * per, n * per);
}

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
}

// A stand-in OpenID provider for single sign-on, under /idp: it signs Grace Hopper in at once, and its token
// endpoint checks the client secret and the PKCE verifier like a real one.
const idpCodes = new Map<string, { nonce: string; challenge: string; redirect: string }>();
function idp(req: IncomingMessage, res: ServerResponse, body: string, url: URL): boolean {
  if (!url.pathname.startsWith("/idp/")) return false;
  const issuer = `http://${req.headers.host}/idp`;
  const q = url.searchParams;
  switch (url.pathname) {
    case "/idp/.well-known/openid-configuration":
      json(res, 200, { issuer, authorization_endpoint: `${issuer}/authorize`, token_endpoint: `${issuer}/token`, jwks_uri: `${issuer}/jwks` });
      return true;
    case "/idp/authorize": {
      const code = `code-${idpCodes.size + 1}`;
      idpCodes.set(code, { nonce: q.get("nonce") ?? "", challenge: q.get("code_challenge") ?? "", redirect: q.get("redirect_uri") ?? "" });
      const back = new URL(q.get("redirect_uri") ?? "");
      back.searchParams.set("code", code);
      back.searchParams.set("state", q.get("state") ?? "");
      res.writeHead(302, { location: back.toString() });
      res.end();
      return true;
    }
    case "/idp/token": {
      const form = new URLSearchParams(body);
      const c = idpCodes.get(form.get("code") ?? "");
      idpCodes.delete(form.get("code") ?? "");
      const basic = Buffer.from((req.headers.authorization ?? "").replace(/^Basic /, ""), "base64").toString();
      const challenge = createHash("sha256").update(form.get("code_verifier") ?? "").digest("base64url");
      if (basic !== "dust-e2e:e2e-secret") return json(res, 401, { error: "invalid_client" }), true;
      if (!c || c.challenge !== challenge || c.redirect !== form.get("redirect_uri")) return json(res, 400, { error: "invalid_grant" }), true;
      const b64 = (v: unknown) => Buffer.from(JSON.stringify(v)).toString("base64url");
      const now = Math.floor(Date.now() / 1000);
      const claims = { iss: issuer, aud: "dust-e2e", sub: "idp-grace", email: "grace@acme.example", email_verified: true, name: "Grace Hopper", nonce: c.nonce, iat: now, exp: now + 300 };
      json(res, 200, { access_token: "at", token_type: "Bearer", id_token: `${b64({ alg: "RS256" })}.${b64(claims)}.c2ln` });
      return true;
    }
  }
  return false;
}

let salesloftNext = 2000; // Salesloft people the stand-in creates
const hookPosts: unknown[] = []; // what automations posted to hooks.example

function route(req: IncomingMessage, res: ServerResponse, body: string) {
  const url = new URL(req.url ?? "/", "http://stand-in");
  const q = url.searchParams;
  if (idp(req, res, body, url)) return;
  if (databricks(req, res, body, url)) return;
  if (pipedrive(req, res, body, url)) return;
  if (attio(req, res, body, url)) return;
  // LeadMagic (POST JSON, X-API-Key): finds anyone except at globex.example, mobiles for any profile,
  // and validates acme.example; everything else is unknown (free, no answer).
  // RocketReach (Api-Key). A lookup comes back "searching"; checkStatus?ids= then has the phones.
  // Hedy is unknown to it (404). Numbers come from a hash of the profile URL.
  if (url.pathname.startsWith("/api.rocketreach.co/api/v2/person/")) {
    if (req.headers["api-key"] !== "rr_e2e" && req.headers["api-key"] !== "demo") return json(res, 401, { status: 401, message: "Invalid API Key" });
    const profileOf = (li: string) => {
      const id = [...li].reduce((s, c) => (s * 31 + c.charCodeAt(0)) % 100000, 11);
      const n = String(id % 10000).padStart(4, "0");
      return { id, status: "complete", linkedin_url: li, phones: [{ number: `+1 628-555-${n}`, e164: `+1628555${n}`, type: "mobile", grade: "A", recommended: true }, { number: "+1 628-555-0000", e164: "+16285550000", type: "other", grade: "B", recommended: false }] };
    };
    if (url.pathname.endsWith("/lookup")) {
      const li = url.searchParams.get("linkedin_url") ?? "";
      if (li.includes("hedy")) return json(res, 404, { detail: "Not found." });
      const p = profileOf(li);
      rocketreachLookups.set(String(p.id), li);
      return json(res, 200, { id: p.id, status: "searching", linkedin_url: li });
    }
    const li = rocketreachLookups.get(url.searchParams.get("ids") ?? "");
    return json(res, 200, li ? [profileOf(li)] : []);
  }
  // Fivetran's Webhooks connector: a JSON array of objects, each one a row; one endpoint, e2e_dust.
  if (url.pathname.startsWith("/webhooks.fivetran.com/webhooks/")) {
    if (url.pathname !== "/webhooks.fivetran.com/webhooks/e2e_dust") return json(res, 404, { status: "endpoint not found" });
    if (req.method !== "POST" || !String(req.headers["content-type"]).startsWith("application/json")) return json(res, 400, { status: "send JSON" });
    const rows = JSON.parse(body || "[]") as Record<string, string>[];
    if (!Array.isArray(rows)) return json(res, 400, { status: "send an array" });
    fivetranRows.push(...rows);
    fivetranSecrets.push(String(req.headers["x-dust-secret"] ?? ""));
    return json(res, 200, { status: "ok" });
  }
  // Enrow (x-api-key), asynchronous like the real one: POST starts a search, GET ?id= answers.
  // The id carries the search, so the stand-in keeps no state. Found at every domain but globex.
  if (url.pathname === "/api.enrow.io/email/find/single") {
    const key = String(req.headers["x-api-key"] ?? "");
    if (key !== "en_e2e" && key !== "demo") return json(res, 401, { message: "This apikey is not valid" });
    if (req.method === "POST") {
      const b = JSON.parse(body || "{}") as Record<string, string>;
      if (!b.fullname) return json(res, 400, { message: "missing fullname" });
      const id = Buffer.from(JSON.stringify([b.fullname, b.company_domain ?? ""])).toString("base64url");
      return json(res, 200, { message: "Single search operating", id, credits_used: 1 });
    }
    const [fullname, domain] = JSON.parse(Buffer.from(url.searchParams.get("id") ?? "", "base64url").toString() || "[]") as string[];
    if (!fullname) return json(res, 500, { message: "Could not retrieve single search results" });
    if (domain === "globex.example") return json(res, 200, { qualification: "invalid", credits_used: 0 });
    const email = `${fullname.toLowerCase().split(/\s+/).join(".")}@${domain}`;
    return json(res, 200, { email, qualification: "valid", credits_used: 1, info: { company_domain: domain, fullname } });
  }
  if (url.pathname.startsWith("/api.leadmagic.io/v1/people/")) {
    const key = String(req.headers["x-api-key"] ?? "");
    if (key !== "lm_e2e" && key !== "demo") return json(res, 401, { status: 401, code: "invalid_api_key", title: "Invalid API Key" });
    const b = JSON.parse(body || "{}") as Record<string, string>;
    switch (url.pathname.slice("/api.leadmagic.io/v1/people/".length)) {
      case "email-finder": {
        const d = (b.domain ?? "").toLowerCase();
        if (!d || d === "globex.example") return json(res, 200, { email: null, status: null, credits_consumed: 0, message: "No email found for this person at this company." });
        const email = `${(b.first_name ?? "").toLowerCase()}.${(b.last_name ?? "").toLowerCase()}@${d}`;
        return json(res, 200, { email, status: "valid", credits_consumed: 1, message: "Email was confidently found and verified." });
      }
      case "mobile-finder": {
        const n = String([...(b.profile_url ?? "")].reduce((s, c) => (s * 31 + c.charCodeAt(0)) % 10000, 7)).padStart(4, "0");
        return json(res, 200, { profile_url: b.profile_url, mobile_number: `+1415555${n}`, credits_consumed: 5, message: "Phone number found" });
      }
      case "email-validation": {
        const ok = (b.email ?? "").endsWith("@acme.example");
        return json(res, 200, { email: b.email, email_status: ok ? "valid" : "unknown", credits_consumed: ok ? 0.25 : 0 });
      }
    }
    return json(res, 404, { status: 404, code: "route_not_found" });
  }
  // Prospeo search (POST JSON, X-KEY): it only knows its own place names, so a bare "Texas" is refused.
  if (url.pathname === "/api.prospeo.io/search-person" || url.pathname === "/api.prospeo.io/search-company") {
    if (req.headers["x-key"] !== "e2e-prospeo" && req.headers["x-key"] !== "demo") return json(res, 400, { error: true, error_code: "INVALID_API_KEY" });
    const f = (JSON.parse(body || "{}") as { filters?: Record<string, { include?: string[] }> }).filters ?? {};
    const places = [...(f.person_location_search?.include ?? []), ...(f.company_location_search?.include ?? [])];
    const bad = places.filter((p) => !p.includes(", "));
    if (bad.length) return json(res, 400, { error: true, error_code: "INVALID_FILTERS", filter_error: `Invalid location(s) in include list: ['${bad.join("', '")}']` });
    const people = [
      { first: "Riley", last: "Park", title: "VP Sales", company: "Acme", domain: "acme.example", city: "Austin" },
      { first: "Sam", last: "Okafor", title: "Head of Sales", company: "Umbrella", domain: "umbrella.example", city: "Dallas" },
    ];
    const company = (p: (typeof people)[number]) => ({ name: p.company, website: `https://${p.domain}`, domain: p.domain, industry: "Software Development", employee_count: 240, location: { country: "United States", state: "Texas", city: p.city } });
    const results = url.pathname.endsWith("search-person")
      ? people.map((p, i) => ({ person: { person_id: `pp${i}`, first_name: p.first, last_name: p.last, full_name: `${p.first} ${p.last}`, current_job_title: p.title, linkedin_url: `https://www.linkedin.com/in/${p.first.toLowerCase()}-example`, location: { country: "United States", state: "Texas", city: p.city }, email: { revealed: false } }, company: company(p) }))
      : people.map((p) => ({ company: company(p) }));
    return json(res, 200, { error: false, free: false, results, pagination: { current_page: 1, per_page: 25, total_page: 1, total_count: results.length } });
  }
  // Companies House (HTTP Basic, the key as the user name): one registered company, Acme Widgets Ltd.
  if (url.pathname.startsWith("/api.company-information.service.gov.uk/")) {
    const auth = Buffer.from(String(req.headers.authorization ?? "").replace(/^Basic /, ""), "base64").toString();
    if (auth !== "ch_e2e:" && auth !== "demo:") return json(res, 401, { error: "Invalid Authorization", type: "ch:service" });
    const path = url.pathname.slice("/api.company-information.service.gov.uk".length);
    if (path === "/search/companies") {
      return json(res, 200, { total_results: 2, items: [
        { company_number: "09999999", title: "ACME WIDGETS HOLDINGS LIMITED", company_status: "active" },
        { company_number: "07654321", title: "ACME WIDGETS LTD.", company_status: "active" },
      ] });
    }
    if (path === "/company/07654321") {
      return json(res, 200, { company_name: "ACME WIDGETS LTD.", company_number: "07654321", company_status: "active", date_of_creation: "2011-06-14", type: "ltd", sic_codes: ["62012", "62020"],
        registered_office_address: { premises: "1", address_line_1: "Example Street", locality: "London", postal_code: "EC1A 1AA", country: "England" } });
    }
    if (path === "/company/07654321/officers") {
      return json(res, 200, { items: [
        { name: "LOVELACE, Ada Augusta", officer_role: "director" },
        { name: "BABBAGE, Charles", officer_role: "director", resigned_on: "2019-01-01" },
        { name: "O'NEIL-SMITH, Grace", officer_role: "director" },
      ] });
    }
    return json(res, 404, { errors: [{ error: "company-profile-not-found", type: "ch:service" }] });
  }
  // Ocean.io lookalike search (POST JSON, X-Api-Token): countries must be lowercase two-letter codes.
  if (url.pathname === "/api.ocean.io/v3/search/companies") {
    const token = req.headers["x-api-token"];
    if (token !== "e2e-ocean" && token !== "demo") return json(res, 403, { detail: "Invalid API token" });
    const b = JSON.parse(body || "{}") as { size?: number; companiesFilters?: { lookalikeDomains?: string[]; primaryLocations?: { includeCountries?: string[] } } };
    const bad = (b.companiesFilters?.primaryLocations?.includeCountries ?? []).find((c) => !/^[a-z]{2}$/.test(c));
    if (bad) return json(res, 422, { detail: [{ loc: ["body", "companiesFilters", "primaryLocations"], msg: `'${bad}' is not a valid country code`, type: "enum" }] });
    if (!b.companiesFilters?.lookalikeDomains?.length) return json(res, 200, { companies: [], total: 0 });
    const all = [
      { name: "Northwind Analytics", domain: "northwind.example", industry: "Software", employees: 140, country: "us", founded: 2016 },
      { name: "Contoso CRM", domain: "contoso.example", industry: "Software", employees: 90, country: "gb", founded: 2019 },
      { name: "Fabrikam Cloud", domain: "fabrikam.example", industry: "Information Technology", employees: 310, country: "us", founded: 2012 },
    ].slice(0, b.size ?? 50);
    const companies = all.map((c) => ({
      company: { name: c.name, domain: c.domain, industries: [c.industry], employeeCountLinkedin: c.employees, primaryCountry: c.country, yearFounded: c.founded, medias: { linkedin: { url: `https://www.linkedin.com/company/${c.domain.replace(".", "-")}` } } },
      relevance: "A",
    }));
    return json(res, 200, { companies, total: 1240 });
  }
  // A webhook automations post to (any path on hooks.example); GET /hooks.example/_seen lists what came in.
  if (url.pathname.startsWith("/hooks.example/")) {
    if (url.pathname === "/hooks.example/_seen") return json(res, 200, hookPosts);
    if (req.method === "POST") hookPosts.push(JSON.parse(body || "null"));
    return json(res, 200, { ok: true });
  }
  const first = (q.get("first_name") ?? "").toLowerCase();
  const domain = (q.get("domain") ?? "").toLowerCase();
  // Outreach: updating a prospect's custom fields.
  const prospectId = url.pathname.match(/^\/api\.outreach\.io\/api\/v2\/prospects\/(\d+)$/)?.[1];
  if (prospectId && req.method === "PATCH") {
    if (!outreachAuthed(req)) return json(res, 401, { errors: [{ title: "Unauthorized" }] });
    return json(res, 200, { data: { type: "prospect", id: Number(prospectId) } });
  }
  // Apollo: adding contacts to a sequence (the path carries the sequence id).
  if (/^\/api\.apollo\.io\/api\/v1\/emailer_campaigns\/[^/]+\/add_contact_ids$/.test(url.pathname)) {
    const ids = q.getAll("contact_ids[]");
    const skipped = Object.fromEntries(ids.filter((id) => id.includes("@globex.example")).map((id) => [id, "contacts_active_in_other_campaigns"]));
    return json(res, 200, { contacts: ids.filter((id) => !(id in skipped)).map((id) => ({ id })), skipped_contact_ids: skipped });
  }
  switch (url.pathname) {
    case "/health":
      return res.end("ok");
    case "/_mx":
      // Every .example company in the demos takes mail, except Globex.
      return domain.includes("globex") ? json(res, 404, []) : json(res, 200, [{ exchange: `mx1.${q.get("domain")}`, priority: 10 }]);
    // Smartlead: two campaigns; anyone at globex.example is already in one of them.
    case "/server.smartlead.ai/api/v1/campaigns":
      if (!q.get("api_key")) return json(res, 401, { error: "no key" });
      return json(res, 200, [
        { id: 42, name: "Q1 VP outreach", status: "ACTIVE" },
        { id: 7, name: "Founders follow-up", status: "PAUSED" },
      ]);
    case "/server.smartlead.ai/api/v1/campaigns/42/leads":
    case "/server.smartlead.ai/api/v1/campaigns/7/leads": {
      if (!q.get("api_key")) return json(res, 401, { error: "no key" });
      const leads = (JSON.parse(body || "{}") as { lead_list?: { email: string }[] }).lead_list ?? [];
      const already = leads.filter((l) => l.email.endsWith("@globex.example")).length;
      return json(res, 200, { ok: true, upload_count: leads.length - already, total_leads: leads.length, already_added_to_campaign: already });
    }
    // Reply.io: two sequences; anyone at globex.example is a contact already, so the import skips them.
    case "/api.reply.io/v3/sequences":
      if (!/^Bearer \S+$/.test(req.headers.authorization ?? "")) return json(res, 401, {});
      return json(res, 200, {
        items: [
          { id: 501, name: "Q1 VP outreach", status: "active", isArchived: false },
          { id: 502, name: "Webinar follow-up", status: "paused", isArchived: false },
        ],
        hasMore: false,
      });
    case "/api.reply.io/v3/contacts/import": {
      if (!/^Bearer \S+$/.test(req.headers.authorization ?? "")) return json(res, 401, {});
      const items = (JSON.parse(body || "{}") as { items?: { email: string; firstName?: string }[] }).items ?? [];
      return json(res, 200, {
        items: items.map((it, i) =>
          !it.firstName
            ? { id: null, status: "failed", error: "Invalid data", enrollment: null }
            : it.email.endsWith("@globex.example")
              ? { id: 900 + i, status: "skipped", error: null, enrollment: { status: "notEnrolled", error: null, reason: "contactAlreadyInSequence" } }
              : { id: 800 + i, status: "created", error: null, enrollment: { status: "enrolled", error: null, reason: null } },
        ),
      });
    }
    // Mailshake: one live campaign, one paused, one archived (never offered). Imports finish on the first
    // status check; anyone at globex.example is in the campaign already, anyone at initech.example unsubscribed.
    case "/api.mailshake.com/2017-04-01/campaigns/list":
      if (!/^Bearer \S+$/.test(req.headers.authorization ?? "")) return json(res, 401, { code: "invalid_api_key", error: "Invalid api key" });
      return json(res, 200, {
        nextToken: null,
        results: [
          { object: "campaign", id: 61, title: "Founders in Austin", isArchived: false, isPaused: false },
          { object: "campaign", id: 62, title: "Webinar invites", isArchived: false, isPaused: true },
          { object: "campaign", id: 63, title: "Last year", isArchived: true, isPaused: false },
        ],
      });
    case "/api.mailshake.com/2017-04-01/recipients/add": {
      if (!/^Bearer \S+$/.test(req.headers.authorization ?? "")) return json(res, 401, { code: "invalid_api_key", error: "Invalid api key" });
      const b = JSON.parse(body || "{}") as { campaignID?: number; addresses?: { emailAddress: string }[] };
      if (b.campaignID !== 61 && b.campaignID !== 62) return json(res, 404, { code: "not_found", error: "Campaign not found" });
      const id = mailshakeImports.size + 1;
      mailshakeImports.set(id, (b.addresses ?? []).map((a) => a.emailAddress));
      return json(res, 200, { invalidEmails: [], isEmpty: false, checkStatusID: id });
    }
    case "/api.mailshake.com/2017-04-01/recipients/add-status": {
      const emails = mailshakeImports.get(Number(q.get("statusID"))) ?? [];
      const already = emails.filter((e) => e.endsWith("@globex.example"));
      const unsubscribed = emails.filter((e) => e.endsWith("@initech.example"));
      return json(res, 200, { isFinished: true, problems: { unsubscribedEmails: unsubscribed, alreadyInCampaignEmails: already, passedAccountLimitEmails: [], hasProblems: already.length + unsubscribed.length > 0 } });
    }
    // Meta: one ad account with a customer-list audience (and a lookalike, which takes no uploads).
    case "/graph.facebook.com/v25.0/me/adaccounts":
      if (!req.headers.authorization?.startsWith("Bearer ")) return json(res, 401, { error: { message: "no token", code: 190 } });
      return json(res, 200, { data: [{ id: "act_111", name: "Acme US" }] });
    case "/graph.facebook.com/v25.0/act_111/customaudiences":
      return json(res, 200, { data: [ { id: "901", name: "Q1 VPs", subtype: "CUSTOM" }, { id: "902", name: "Lookalike US", subtype: "LOOKALIKE" } ] });
    case "/graph.facebook.com/v25.0/901/users": {
      if (!req.headers.authorization?.startsWith("Bearer ")) return json(res, 401, { error: { message: "no token", code: 190 } });
      const payload = JSON.parse((JSON.parse(body || "{}") as { payload?: string }).payload ?? "{}") as { data?: string[][] };
      // Every email must arrive hashed: 64 hex characters, never an address.
      const rows = payload.data ?? [];
      if (rows.some((r) => !/^[0-9a-f]{64}$/.test(r[0]))) return json(res, 400, { error: { message: "Invalid parameter", code: 100 } });
      return json(res, 200, { audience_id: "901", num_received: rows.length, num_invalid_entries: 0 });
    }
    // Google Ads through Data Manager: one customer list and one website list (which takes no uploads).
    case "/datamanager.googleapis.com/v1/accountTypes/GOOGLE_ADS/accounts/1234567890/userLists":
      if (req.headers.authorization !== "Bearer ya29.fake") return json(res, 401, { error: { code: 401, message: "Request had invalid authentication credentials.", status: "UNAUTHENTICATED" } });
      return json(res, 200, { userLists: [ { id: "555", displayName: "Q1 VPs", membershipStatus: "OPEN", ingestedUserListInfo: { uploadKeyTypes: ["CONTACT_ID"] } }, { id: "556", displayName: "Website visitors", membershipStatus: "OPEN" } ] });
    case "/datamanager.googleapis.com/v1/audienceMembers:ingest": {
      const b = JSON.parse(body || "{}") as { audienceMembers?: { userData: { userIdentifiers: { emailAddress: string }[] } }[]; encoding?: string };
      // Every email must arrive hashed: 64 hex characters, never an address.
      const bad = (b.audienceMembers ?? []).findIndex((m) => !/^[0-9a-f]{64}$/.test(m.userData?.userIdentifiers?.[0]?.emailAddress ?? ""));
      if (b.encoding !== "HEX" || bad >= 0) return json(res, 400, { error: { code: 400, message: `audience_members[${bad}]: INVALID_HEX_ENCODING`, status: "INVALID_ARGUMENT" } });
      return json(res, 200, { requestId: "req-1" });
    }
    // LinkedIn Ads: one ad account with a contact list (and a company list, which takes no people).
    case "/api.linkedin.com/rest/adAccounts":
      if (!req.headers.authorization?.startsWith("Bearer ")) return json(res, 401, { status: 401, message: "no token" });
      return json(res, 200, { elements: [{ id: 516848833, name: "Acme US" }], metadata: {} });
    case "/api.linkedin.com/rest/dmpSegments":
      return json(res, 200, { elements: [ { id: 7001, name: "Q1 VPs", type: "USER" }, { id: 7003, name: "Target firms", type: "COMPANY" } ] });
    case "/api.linkedin.com/rest/dmpSegments/7001/users": {
      if (req.headers["x-restli-method"] !== "BATCH_CREATE") return json(res, 400, { status: 400, message: "not a batch" });
      const els = (JSON.parse(body || "{}") as { elements?: { userIds: { idValue: string }[] }[] }).elements ?? [];
      // Every email must arrive hashed: 64 hex characters, never an address.
      return json(res, 200, { elements: els.map((e) => (/^[0-9a-f]{64}$/.test(e.userIds[0]?.idValue ?? "") ? { status: 201 } : { status: 400, error: { status: 400, message: "Invalid idValue" } })) });
    }
    // Salesloft: one cadence (and an archived one); a globex person exists already and is on the cadence.
    case "/api.salesloft.com/v2/cadences":
      if (!req.headers.authorization?.startsWith("Bearer ")) return json(res, 401, { error: "Unauthorized" });
      return json(res, 200, { data: [ { id: 11, name: "Q1 VPs", archived_at: null, team_cadence: true }, { id: 12, name: "Old", archived_at: "2026-01-01T00:00:00Z", team_cadence: true } ], metadata: { paging: { per_page: 100, current_page: 1, next_page: null } } });
    case "/api.salesloft.com/v2/people": {
      if (req.method === "POST") {
        const p = JSON.parse(body || "{}") as { email_address?: string };
        return json(res, 200, { data: { id: ++salesloftNext, email_address: p.email_address } });
      }
      const emails = url.searchParams.getAll("email_addresses[]");
      return json(res, 200, { data: emails.filter((e) => e.endsWith("@globex.example")).map((e) => ({ id: 1500, email_address: e })), metadata: { paging: { next_page: null } } });
    }
    case "/api.salesloft.com/v2/cadence_memberships":
      if (url.searchParams.get("person_id") === "1500") return json(res, 422, { errors: { base: ["Person is already in this cadence"] } });
      return json(res, 200, { data: { id: 9, added_at: new Date().toISOString() } });
    // HeyReach: one LinkedIn campaign and two LinkedIn accounts (one signed out); a globex profile is in it already.
    case "/api.heyreach.io/api/public/campaign/GetAll":
      if (!req.headers["x-api-key"]) return json(res, 401, {});
      return json(res, 200, { totalCount: "1", items: [{ id: 77, name: "LinkedIn VPs", status: "IN_PROGRESS" }] });
    case "/api.heyreach.io/api/public/li_account/GetAll":
      if (!req.headers["x-api-key"]) return json(res, 401, {});
      return json(res, 200, {
        totalCount: "2",
        items: [
          { id: 5, emailAddress: "sam@dust-demo.example", isActive: true, authIsValid: true },
          { id: 6, emailAddress: "old@dust-demo.example", isActive: true, authIsValid: false },
        ],
      });
    case "/api.heyreach.io/api/public/campaign/AddLeadsToCampaignV2": {
      if (!req.headers["x-api-key"]) return json(res, 401, {});
      const pairs = (JSON.parse(body || "{}") as { accountLeadPairs?: { lead: { profileUrl: string } }[] }).accountLeadPairs ?? [];
      const already = pairs.filter((p) => p.lead.profileUrl.includes("globex")).length;
      return json(res, 200, { addedLeadsCount: pairs.length - already, updatedLeadsCount: already, failedLeadsCount: 0 });
    }
    // Outreach: the sign-in page signs straight in and goes back with a code.
    case "/api.outreach.io/oauth/authorize": {
      const back = new URL(q.get("redirect_uri") ?? "");
      back.searchParams.set("code", "standin-code");
      back.searchParams.set("state", q.get("state") ?? "");
      res.writeHead(302, { location: back.toString() });
      return res.end();
    }
    case "/api.outreach.io/oauth/token": {
      const form = new URLSearchParams(body);
      if (!form.get("client_id") || !form.get("client_secret")) return json(res, 401, { error: "invalid_client" });
      return json(res, 200, { access_token: "standin-outreach-access", refresh_token: "standin-outreach-refresh", expires_in: 7200, token_type: "bearer" });
    }
    case "/api.outreach.io/api/v2/sequences":
      if (!outreachAuthed(req)) return json(res, 401, { errors: [{ title: "Unauthorized" }] });
      return json(res, 200, {
        data: [
          { type: "sequence", id: 12, attributes: { name: "Q1 VP outreach", enabled: true } },
          { type: "sequence", id: 13, attributes: { name: "Event follow-up", enabled: false } },
        ],
        links: {},
      });
    case "/api.outreach.io/api/v2/mailboxes":
      if (!outreachAuthed(req)) return json(res, 401, { errors: [{ title: "Unauthorized" }] });
      return json(res, 200, {
        data: [
          { type: "mailbox", id: 3, attributes: { email: "sam@dust-demo.example", sendDisabled: false } },
          { type: "mailbox", id: 4, attributes: { email: "team@dust-demo.example", sendDisabled: false } },
        ],
        links: {},
      });
    case "/api.outreach.io/api/v2/prospects": {
      if (!outreachAuthed(req)) return json(res, 401, { errors: [{ title: "Unauthorized" }] });
      if (req.method === "GET") {
        const id = outreachProspects.get((q.get("filter[emails]") ?? "").toLowerCase());
        return json(res, 200, { data: id ? [{ type: "prospect", id }] : [] });
      }
      const email = String(JSON.parse(body || "{}")?.data?.attributes?.emails?.[0] ?? "").toLowerCase();
      const id = 500 + outreachProspects.size;
      outreachProspects.set(email, id);
      // Anyone at globex.example was already in a sequence.
      if (email.endsWith("@globex.example")) outreachStates.add(`${id}:12`);
      return json(res, 201, { data: { type: "prospect", id } });
    }
    case "/api.outreach.io/api/v2/sequenceStates": {
      if (!outreachAuthed(req)) return json(res, 401, { errors: [{ title: "Unauthorized" }] });
      const rel = JSON.parse(body || "{}")?.data?.relationships ?? {};
      const key = `${rel.prospect?.data?.id}:${rel.sequence?.data?.id}`;
      if (outreachStates.has(key)) return json(res, 422, { errors: [{ id: "validationError", title: "Validation Error", detail: "Prospect is already in this sequence" }] });
      outreachStates.add(key);
      return json(res, 201, { data: { type: "sequenceState", id: outreachStates.size } });
    }
    case "/api.hunter.io/v2/email-finder":
      return HUNTER[first]
        ? json(res, 200, { data: { email: `${first}@${domain}`, score: HUNTER[first], verification: { status: "valid" } } })
        : json(res, 200, { data: { email: null, score: null } });
    // ZeroBounce: acme is deliverable, globex accepts everything, initech can't be checked (free, no answer).
    case "/api.zerobounce.net/v2/validate": {
      const email = q.get("email") ?? "";
      if (q.get("api_key") !== "zb-test-key" && q.get("api_key") !== "demo") return json(res, 200, { error: "Invalid API key or your account ran out of credits" });
      const status = email.endsWith("@acme.example") ? "valid" : email.endsWith("@globex.example") ? "catch-all" : "unknown";
      return json(res, 200, { address: email, status, sub_status: status === "unknown" ? "greylisted" : "" });
    }
    // NeverBounce: errors come back as HTTP 200 with a status. acme is valid, globex a catch-all, initech can't
    // be checked (unknown, no answer); a credit for each address it could answer for.
    case "/api.neverbounce.com/v4.2/single/check": {
      if (q.get("key") !== "nb-e2e" && q.get("key") !== "demo") return json(res, 200, { status: "auth_failure", message: "Invalid API key", execution_time: 2 });
      const email = q.get("email") ?? "";
      const result = email.endsWith("@acme.example") ? "valid" : email.endsWith("@globex.example") ? "catchall" : "unknown";
      return json(res, 200, { status: "success", result, flags: ["has_dns"], suggested_correction: "", execution_time: 120, credits_info: { paid_credits_used: result === "unknown" ? 0 : 1, free_credits_used: 0 } });
    }
    // Bouncer (x-api-key): acme is deliverable, globex a catch-all (risky), initech unknown (no answer).
    case "/api.usebouncer.com/v1.1/email/verify": {
      if (req.headers["x-api-key"] !== "bn-e2e" && req.headers["x-api-key"] !== "demo") return json(res, 401, { status: 401, error: "Unauthorized", message: "user not found" });
      const email = q.get("email") ?? "";
      const [status, reason] = email.endsWith("@acme.example") ? ["deliverable", "accepted_email"] : email.endsWith("@globex.example") ? ["risky", "low_deliverability"] : ["unknown", "timeout"];
      return json(res, 200, { email, status, reason, domain: { name: email.split("@")[1], acceptAll: email.endsWith("@globex.example") ? "yes" : "no", disposable: "no", free: "no" }, score: status === "deliverable" ? 97 : undefined, toxicity: 0 });
    }
    case "/gateway.datagma.net/api/ingress/v1/search": {
      // Datagma: a UK mobile (and a work line) for ada-example, nothing for anyone else.
      const key = q.get("apiId");
      if (key !== "dg-e2e" && key !== "demo") return json(res, 401, { code: 16, message: "invalid apiId", details: [] });
      if (!(q.get("username") ?? "").includes("ada-example")) return json(res, 200, { httpStatusCode: 200, personsCount: 0, creditBurn: 0 });
      return json(res, 200, {
        httpStatusCode: 200,
        personsCount: 1,
        creditBurn: 30,
        person: {
          match: 1,
          phones: [
            { type: "work_phone", country_code: 44, number: 2071234567, display: "020 7123 4567", display_international: "+44 20 7123 4567" },
            { type: "mobile", country_code: 44, number: 7700900123, display: "07700 900123", display_international: "+44 7700 900123", linkedWhatsapp: true },
          ],
        },
      });
    }
    case "/api.kickbox.com/v2/verify": {
      // Kickbox: deliverable at acme, a disposable domain at globex, unknown elsewhere.
      if (req.headers.authorization !== "token kb-e2e" && req.headers.authorization !== "token demo") return json(res, 403, { success: false, message: "Invalid API key" });
      const email = q.get("email") ?? "";
      const [result, reason] = email.endsWith("@acme.example") ? ["deliverable", "accepted_email"] : email.endsWith("@globex.example") ? ["risky", "low_quality"] : ["unknown", "no_connect"];
      const [user, domain] = email.split("@");
      res.setHeader("X-Kickbox-Balance", "4999");
      return json(res, 200, { result, reason, role: false, free: false, disposable: email.endsWith("@globex.example"), accept_all: false, did_you_mean: null, sendex: result === "deliverable" ? 0.93 : 0.2, email, user, domain, success: true, message: null });
    }
    case "/api.hunter.io/v2/email-verifier": {
      const email = q.get("email") ?? "";
      return json(res, 200, { data: { status: email.includes("globex") ? "invalid" : "valid", score: email.includes("globex") ? 10 : 92 } });
    }
    case "/api.peopledatalabs.com/v5/person/enrich": {
      const p = PDL_HASHED.get(q.get("email_hash") ?? "");
      if (!p) return json(res, 404, { status: 404, error: { type: "not_found" } });
      return json(res, 200, { status: 200, likelihood: 9, data: { first_name: p.first, last_name: p.last, work_email: p.email, job_title: p.title, job_company_name: p.company, job_company_website: p.domain, linkedin_url: `linkedin.com/in/${p.first}-${p.last}` } });
    }
    // Apollo sequences: one active and one paused; anyone at globex.example is in another sequence already.
    case "/api.apollo.io/api/v1/emailer_campaigns/search":
      return json(res, 200, {
        pagination: { page: 1, total_pages: 1 },
        emailer_campaigns: [
          { id: "seq_founders", name: "Founders", active: true, archived: false },
          { id: "seq_webinar", name: "Webinar follow-up", active: false, archived: false },
        ],
      });
    case "/api.apollo.io/api/v1/email_accounts":
      return json(res, 200, { email_accounts: [{ id: "ea_sam", email: "sam@dust-demo.example", active: true }] });
    case "/api.apollo.io/api/v1/contacts/bulk_create": {
      const contacts = (JSON.parse(body || "{}") as { contacts?: { email: string }[] }).contacts ?? [];
      return json(res, 200, { created_contacts: contacts.map((c) => ({ id: `c_${c.email}`, email: c.email })), existing_contacts: [] });
    }
    case "/api.apollo.io/api/v1/people/match":
      if (q.has("hashed_email")) {
        const p = APOLLO_HASHED.get(q.get("hashed_email")!);
        return json(res, 200, { person: p ? { first_name: p.first, last_name: p.last, email: p.email, email_status: "verified", title: p.title, linkedin_url: null, organization: { name: p.company, primary_domain: p.domain } } : null });
      }
      return APOLLO[first]
        ? json(res, 200, { person: { email: `${first}@${domain}`, email_status: APOLLO[first], title: "", linkedin_url: null, organization: { name: domain.split(".")[0], primary_domain: domain } } })
        : json(res, 200, { person: null });
    case "/api.apollo.io/api/v1/mixed_people/api_search": {
      if (!req.headers["x-api-key"]) return json(res, 401, { error: "no key" });
      const found = PROSPECTS.filter(
        (p) => has(p.title, q.getAll("person_titles[]")) && has(`${p.city}, ${p.state}`, q.getAll("person_locations[]")) && inRange(p.employees, q.getAll("organization_num_employees_ranges[]")),
      );
      const people = page(q, found).map((p) => ({ id: p.id, first_name: p.first, last_name_obfuscated: `${p.last.slice(0, 2)}***`, title: p.title, organization: { name: p.company } }));
      return json(res, 200, { total_entries: found.length, people });
    }
    case "/api.apollo.io/api/v1/people/bulk_match": {
      if (!req.headers["x-api-key"]) return json(res, 401, { error: "no key" });
      const details = (JSON.parse(body || "{}").details ?? []) as { id: string }[];
      const matches = details.map((d) => {
        const p = PROSPECTS.find((x) => x.id === d.id);
        if (!p || !p.last) return null;
        return { first_name: p.first, last_name: p.last, title: p.title, email: `${p.first.toLowerCase()}@${p.domain}`, linkedin_url: `http://www.linkedin.com/in/${p.first.toLowerCase()}-${p.last.toLowerCase()}`,
          city: p.city, state: p.state, country: "United States", organization: { name: p.company, primary_domain: p.domain } };
      });
      return json(res, 200, { matches });
    }
    case "/api.apollo.io/api/v1/mixed_companies/search": {
      if (!req.headers["x-api-key"]) return json(res, 401, { error: "no key" });
      const found = COMPANIES.filter(
        (c) => has([c.industry, ...c.keywords].join(" "), q.getAll("q_organization_keyword_tags[]")) && has(`${c.city}, ${c.state}, ${c.country}`, q.getAll("organization_locations[]")) && inRange(c.estimated_num_employees, q.getAll("organization_num_employees_ranges[]")) && hasSignals(c.primary_domain, q),
      );
      return json(res, 200, { pagination: { total_entries: found.length }, organizations: page(q, found) });
    }
    case "/data.g2.com/api/v2/products/dust-crm/buyer_intent": {
      // G2 buyer intent for the product dust-crm: companies researching it, highest score first.
      if (!["Bearer e2e-g2", "Bearer demo"].includes(String(req.headers.authorization))) return json(res, 401, { errors: [{ status: "401", title: "Bad Credentials" }] });
      const min = Number(q.get("dimension_filters[company_intent_score_gteq]") ?? 0);
      const only = q.get("dimension_filters[company_domain_in]")?.split(",");
      const data = G2_INTENT.filter((c) => c.company_intent_score >= min && (!only || only.includes(c.company_domain))).map((c, i) => ({ id: `g2-${i}`, type: "buyer_intent", attributes: c }));
      return json(res, 200, { data, links: { next: null } });
    }
    case "/api.pricing.example/v1/accounts": {
      if (req.headers.authorization !== "Bearer demo-pricing-key") return json(res, 401, { error: "bad key" });
      const plan = PLANS[domain];
      return plan ? json(res, 200, { account: { domain, ...plan } }) : json(res, 404, { error: "no account" });
    }
    case "/api.jobs.example/v1/openings": {
      // Open roles per company; Acme hires more each time the demo bumps it.
      const open: Record<string, number> = { "acme.example": 12 + headcountBump * 6, "globex.example": 2, "initech.example": 9, "umbrella.example": 4, "hooli.example": 31 };
      return domain in open ? json(res, 200, { domain, openings: open[domain] }) : json(res, 404, { error: "unknown company" });
    }
    case "/_fivetran/view": {
      // A page that shows the rows Fivetran would load, as its destination table, for the demo.
      const esc = (s: string) => s.replace(/[&<>"]/g, (c) => `&#${c.charCodeAt(0)};`);
      const cols = [...new Set(fivetranRows.flatMap((r) => Object.keys(r)))];
      const head = cols.map((c) => `<th>${esc(c)}</th>`).join("");
      const rows = fivetranRows.map((r) => `<tr>${cols.map((c) => `<td>${esc(r[c] ?? "")}</td>`).join("")}</tr>`).join("");
      res.writeHead(200, { "content-type": "text/html; charset=utf-8" });
      res.end(
        `<!doctype html><title>Fivetran</title><style>body{font:14px system-ui;margin:24px;color:#1b1b1b}h1{font-size:16px;color:#0073ff}table{border-collapse:collapse}th,td{border:1px solid #ddd;padding:6px 10px;text-align:left}th{background:#f5f5f5}</style><h1>Fivetran Webhooks connection (stand-in): rows received for the warehouse</h1><table><tr>${head}</tr>${rows}</table>`,
      );
      return;
    }
    case "/_fivetran":
      // What the Fivetran webhook stand-in got, for tests to read back.
      return json(res, 200, { rows: fivetranRows, secrets: fivetranSecrets });
    case "/_bump":
      headcountBump++;
      return json(res, 200, { bumped: headcountBump });
    default:
      return json(res, 404, { error: `the stand-in has no ${url.pathname}` });
  }
}

if (import.meta.main) {
  const port = Number(process.argv[2] ?? 8784);
  createServer((req, res) => {
    let body = "";
    req.on("data", (c: Buffer) => (body += c));
    req.on("end", () => setTimeout(() => route(req, res, body), url(req) === "/health" ? 0 : delay));
  }).listen(port, "127.0.0.1");
}

function url(req: IncomingMessage) {
  return new URL(req.url ?? "/", "http://stand-in").pathname;
}
