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

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "content-type": "application/json" });
  res.end(JSON.stringify(body));
}

function route(req: IncomingMessage, res: ServerResponse) {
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
        ? json(res, 200, { person: { email: `${first}@${domain}`, email_status: APOLLO[first], title: "", linkedin_url: null, organization: { name: domain.split(".")[0] } } })
        : json(res, 200, { person: null });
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
    req.resume();
    req.on("end", () => setTimeout(() => route(req, res), url(req) === "/health" ? 0 : delay));
  }).listen(port, "127.0.0.1");
}

function url(req: IncomingMessage) {
  return new URL(req.url ?? "/", "http://stand-in").pathname;
}
