// A stand-in for the Anthropic Messages API, so AI columns are tested without a real key or a
// paid call. It answers every request at once, and when the request asks for thinking it returns
// a summarized-thinking block, as Claude does with display "summarized".
import { createServer } from "node:http";
import { AGENT_SYSTEM, agentAnswer } from "./fakeAgent.ts";

type Body = { system?: { text?: string }[] | string; messages?: { content?: { type: string; text?: string }[] | string }[]; thinking?: { type: string; display?: string } };

/**
 * The formula helper's stand-in: reads the table's columns and the description from the prompt, as
 * Claude would, and answers with one JSON formula built from those columns. It knows full names,
 * domains and lead scores; anything else gets a formula naming a column that doesn't exist, so
 * Dust's check, retry and "couldn't" path run too.
 */
export function writeFormula(prompt: string): object {
  const columnsLine = /The table's columns: (.*)/.exec(prompt)?.[1] ?? "";
  const columns = [...columnsLine.matchAll(/"((?:[^"\\]|\\.)*)"/g)].map((m) => JSON.parse(`"${m[1]}"`) as string);
  const wanted = prompt.split("The formula wanted: ")[1]?.split("\n")[0] ?? "";
  const find = (...patterns: RegExp[]) => patterns.map((p) => columns.find((c) => p.test(c))).find(Boolean);
  if (/full name/i.test(wanted)) {
    return { formula: { op: "template", template: "{{First name}} {{Last name}}" }, explanation: "Joins the first and last name." };
  }
  if (/domain/i.test(wanted)) {
    const source = find(/website|url/i, /e-?mail/i);
    if (source) return { formula: { op: "domain", source }, explanation: `The domain of each row's ${source}, without https:// or www.` };
  }
  if (/score|priorit|rank/i.test(wanted)) {
    const rules: object[] = [];
    const parts: string[] = [];
    const title = find(/title|role/i);
    const size = find(/employee|headcount|size/i);
    const email = find(/e-?mail/i);
    if (title) rules.push({ column: title, test: "contains", value: "VP", points: 30 }), parts.push(`+30 when ${title} has VP`);
    if (size) rules.push({ column: size, test: "greater_than", value: "500", points: 20 }), parts.push(`+20 above 500 ${size.toLowerCase()}`);
    if (email) rules.push({ column: email, test: "is_empty", points: -10 }), parts.push(`-10 without ${/^[aeiou]/i.test(email) ? "an" : "a"} ${email.toLowerCase()}`);
    if (rules.length) return { formula: { op: "score", rules }, explanation: `A lead score: ${parts.join(", ")}.` };
  }
  return { formula: { op: "domain", source: "No such column" }, explanation: "?" };
}

export function answer(body: Body) {
  const first = body.messages?.[0]?.content;
  const prompt = typeof first === "string" ? first : (first?.find((b) => b.type === "text")?.text ?? "");
  // The formula helper: a formula as JSON, for the few descriptions the tests use.
  const system = typeof body.system === "string" ? body.system : (body.system?.map((b) => b.text ?? "").join("") ?? "");
  if (system.startsWith(AGENT_SYSTEM)) return agentAnswer(body.messages as Parameters<typeof agentAnswer>[0]);
  if (system.startsWith("You write formula columns for Dust")) {
    const formula = writeFormula(prompt);
    return { id: "msg_fake", type: "message", role: "assistant", model: "claude-opus-5-5", content: [{ type: "text", text: JSON.stringify(formula) }], stop_reason: "end_turn", usage: { input_tokens: 1, output_tokens: 1 } };
  }
  const content: object[] = [];
  // A column that remembers sends what it found last time: the tests' model has nothing new, and the
  // demos' reports what changed since.
  const remembered = prompt.split("\n\nWhat you found when you last researched this");
  if (remembered.length > 1) {
    const demo = process.env.FAKE_DEMO ? demoChange(remembered[0]!) : null;
    content.push({ type: "text", text: demo ?? "NO CHANGE" });
    return { id: "msg_fake", type: "message", role: "assistant", model: "claude-opus-5-5", content, stop_reason: "end_turn", usage: { input_tokens: 1, output_tokens: 1 } };
  }
  const demo = process.env.FAKE_DEMO ? demoAnswer(prompt) : null;
  if (demo) {
    if (body.thinking?.display === "summarized") content.push({ type: "thinking", thinking: demo.thinking, signature: "fake" });
    const citations = demo.source ? [{ type: "web_search_result_location", url: demo.source, title: "About", cited_text: demo.text, encrypted_index: "fake" }] : null;
    content.push({ type: "text", text: demo.text, citations });
    return { id: "msg_fake", type: "message", role: "assistant", model: "claude-opus-5-5", content, stop_reason: "end_turn", usage: { input_tokens: 1, output_tokens: 1 } };
  }
  if (body.thinking?.display === "summarized") {
    content.push({ type: "thinking", thinking: `The request: ${prompt}\n\nThe company's About page gives the year it was founded.`, signature: "fake" });
  }
  content.push({ type: "text", text: `Answer: ${prompt}` });
  return { id: "msg_fake", type: "message", role: "assistant", model: "claude-opus-5-5", content, stop_reason: "end_turn", usage: { input_tokens: 1, output_tokens: 1 } };
}

// FAKE_DEMO=1: plausible answers about the demos' fictional companies, with web sources and a short
// reasoning summary, so recorded AI columns read like real ones. The browser tests leave it off.
const COMPANIES: Record<string, { name: string; does: string; recent: string; category: string; fit: string }> = {
  acme: { name: "Acme", does: "Acme makes warehouse robots and sells them to mid-size retailers.", recent: "opening its Rotterdam fulfilment centre last month", category: "E-commerce", fit: "8 - mid-size B2B, sells to operations teams" },
  globex: { name: "Globex", does: "Globex builds billing software for small energy and water utilities.", recent: "its new usage-based billing module", category: "SaaS", fit: "6 - B2B software, but under 50 employees" },
  initech: { name: "Initech", does: "Initech sells expense-report software to finance teams at mid-size companies.", recent: "the expense-policy assistant it shipped in March", category: "Fintech", fit: "9 - B2B software, 800 staff, sells to finance teams" },
  umbrella: { name: "Umbrella", does: "Umbrella runs clinical-trial logistics for biotech companies.", recent: "its cold-chain partnership announced this week", category: "Healthcare", fit: "4 - services, not software" },
  hooli: { name: "Hooli", does: "Hooli makes search and cloud storage products for large enterprises.", recent: "moving its storage pricing to per-seat plans", category: "SaaS", fit: "5 - B2B software, but 2,500 employees" },
};

/** The demos' account agents: what changed at a fictional company since the last look. */
function demoChange(prompt: string): string | null {
  const key = Object.keys(COMPANIES).find((k) => prompt.toLowerCase().includes(k));
  if (!key || key === "globex") return null; // nothing new at Globex this week
  return `New: ${COMPANIES[key]!.recent}. ${COMPANIES[key]!.does}`;
}

export function demoAnswer(prompt: string): { text: string; source?: string; thinking: string } | null {
  const key = Object.keys(COMPANIES).find((k) => prompt.toLowerCase().includes(k));
  const c = key ? COMPANIES[key]! : null;
  const source = key ? `https://${key}.example/about` : undefined;
  const title = /Classify the job title "([^"]+)"/.exec(prompt)?.[1];
  if (title) {
    const level = /^(CEO|CTO|CFO|COO|Chief)/i.test(title) ? "C-level" : /\bVP\b|Vice/i.test(title) ? "VP" : /Head|Director/i.test(title) ? "Director" : "Individual contributor";
    return { text: level, thinking: `"${title}" is a ${level} title.` };
  }
  if (!c) return null;
  const topic = /is working on (.+?): job posts/.exec(prompt)?.[1];
  if (topic) {
    if (key === "globex") return { text: "Not found", thinking: `No sign in the last 30 days that ${c.name} is working on ${topic}.` };
    return { text: `Hiring a Head of ${topic.replace(/\b\w/g, (l) => l.toUpperCase())}, posted 9 days ago — https://${key}.example/careers`, source: `https://${key}.example/careers`, thinking: `${c.name}'s careers page lists a role about ${topic}.` };
  }
  if (/^Search LinkedIn, X \(Twitter\), Reddit/.test(prompt)) {
    if (key === "globex") return { text: "Not found", thinking: `No posts about ${c.name} in the last 7 days.` };
    return { text: `A Reddit thread praising ${c.recent} — https://reddit.example/r/ops/${key}`, source: `https://reddit.example/r/ops/${key}`, thinking: `Searched social sites for ${c.name}: the most discussed post is about ${c.recent}.` };
  }
  if (/what .* does and who it sells to/i.test(prompt)) return { text: c.does, source, thinking: `${c.name}'s About page and recent news describe its product and customers.` };
  if (/opening line of a cold email to (\w+)/i.test(prompt)) {
    const who = /cold email to (\w+)/i.exec(prompt)![1];
    return { text: `Congratulations on ${c.recent}, ${who}: I'd love to hear how it changes things for your team.`, source, thinking: `Searched ${c.name}'s news for something recent and specific: ${c.recent}.` };
  }
  if (/into exactly one of these categories/i.test(prompt)) return { text: c.category, source, thinking: `${c.does} That fits ${c.category} best.` };
  if (/Score from 1 to 10/i.test(prompt)) return { text: c.fit, source, thinking: `Compared ${c.name}'s size and customers with the ideal customer described.` };
  return { text: c.does, source, thinking: `Read ${c.name}'s About page.` };
}

if (import.meta.main) {
  const port = Number(process.argv[2] ?? 8794);
  createServer(async (req, res) => {
    if (req.url === "/health") return res.end("ok");
    const chunks: Buffer[] = [];
    for await (const c of req) chunks.push(c as Buffer);
    if (req.method !== "POST" || !req.url?.startsWith("/v1/messages")) {
      res.writeHead(404, { "content-type": "application/json" });
      return res.end(JSON.stringify({ type: "error", error: { type: "not_found_error", message: "not found" } }));
    }
    // FAKE_DELAY_MS makes it answer as slowly as the real thing, for recorded demos.
    await new Promise((r) => setTimeout(r, Number(process.env.FAKE_DELAY_MS ?? 0)));
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify(answer(JSON.parse(Buffer.concat(chunks).toString() || "{}") as Body)));
  }).listen(port, "127.0.0.1");
}
