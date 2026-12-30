// A stand-in for the enrichment providers, the APIs HTTP columns call and the pages signals watch,
// for the README demos: start Dust with DUST_STANDIN_URL pointing here and every outside call
// comes here instead, as /<original host>/<path> (see apps/server/internal/standin). Fictional
// people at .example companies only. Only erasable TypeScript, so Node runs it without a build step.
//
//   node fakes/fakeProviders.ts 8784
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";

const delay = Number(process.env.FAKE_DELAY_MS ?? 0);

// Who each provider knows: Hunter finds some people, Apollo others, nobody finds the rest.
const HUNTER: Record<string, number> = { ada: 94, alan: 88, edsger: 81 };
const APOLLO: Record<string, string> = { katherine: "verified", margaret: "verified" };

// A pricing API for the HTTP column demo, and a jobs API whose numbers change, for signals.
const PLANS: Record<string, { plan: string; seats: number; price: number }> = {
  "acme.example": { plan: "Enterprise", seats: 250, price: 4800 },
  "initech.example": { plan: "Team", seats: 40, price: 900 },
  "umbrella.example": { plan: "Business", seats: 120, price: 2400 },
  "globex.example": { plan: "Starter", seats: 5, price: 99 },
};
let headcountBump = 0;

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
const COMPANIES = [
  { name: "Acme", primary_domain: "acme.example", industry: "computer software", keywords: ["software", "robotics"], estimated_num_employees: 1200, founded_year: 2009, city: "Austin", state: "Texas", country: "United States" },
  { name: "Initech", primary_domain: "initech.example", industry: "information technology", keywords: ["software", "fintech"], estimated_num_employees: 800, founded_year: 1998, city: "Dallas", state: "Texas", country: "United States" },
  { name: "Umbrella", primary_domain: "umbrella.example", industry: "biotechnology", keywords: ["biotech"], estimated_num_employees: 300, founded_year: 1999, city: "Houston", state: "Texas", country: "United States" },
  { name: "Globex", primary_domain: "globex.example", industry: "logistics", keywords: ["logistics", "software"], estimated_num_employees: 40, founded_year: 2015, city: "Denver", state: "Colorado", country: "United States" },
];

// Like Apollo, a value matches when all its words appear: "VP Sales" matches "VP of Sales".
const has = (text: string, wanted: string[]) =>
  wanted.length === 0 || wanted.some((w) => w.toLowerCase().split(/\s+/).every((word) => text.toLowerCase().includes(word)));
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

function route(req: IncomingMessage, res: ServerResponse, body: string) {
  const url = new URL(req.url ?? "/", "http://stand-in");
  const q = url.searchParams;
  const first = (q.get("first_name") ?? "").toLowerCase();
  const domain = (q.get("domain") ?? "").toLowerCase();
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
    case "/api.hunter.io/v2/email-finder":
      return HUNTER[first]
        ? json(res, 200, { data: { email: `${first}@${domain}`, score: HUNTER[first], verification: { status: "valid" } } })
        : json(res, 200, { data: { email: null, score: null } });
    case "/api.hunter.io/v2/email-verifier": {
      const email = q.get("email") ?? "";
      return json(res, 200, { data: { status: email.includes("globex") ? "invalid" : "valid", score: email.includes("globex") ? 10 : 92 } });
    }
    case "/api.apollo.io/api/v1/people/match":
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
        (c) => has([c.industry, ...c.keywords].join(" "), q.getAll("q_organization_keyword_tags[]")) && has(`${c.city}, ${c.state}, ${c.country}`, q.getAll("organization_locations[]")) && inRange(c.estimated_num_employees, q.getAll("organization_num_employees_ranges[]")),
      );
      return json(res, 200, { pagination: { total_entries: found.length }, organizations: page(q, found) });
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
