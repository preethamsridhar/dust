// A stand-in for the Anthropic Messages API, so AI columns are tested without a real key or a
// paid call. It answers every request at once, and when the request asks for thinking it returns
// a summarized-thinking block, as Claude does with display "summarized".
import { createServer } from "node:http";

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
  if (system.startsWith("You write formula columns for Dust")) {
    const formula = writeFormula(prompt);
    return { id: "msg_fake", type: "message", role: "assistant", model: "claude-opus-5-5", content: [{ type: "text", text: JSON.stringify(formula) }], stop_reason: "end_turn", usage: { input_tokens: 1, output_tokens: 1 } };
  }
  const content: object[] = [];
  if (body.thinking?.display === "summarized") {
    content.push({ type: "thinking", thinking: `The request: ${prompt}\n\nThe company's About page gives the year it was founded.`, signature: "fake" });
  }
  content.push({ type: "text", text: `Answer: ${prompt}` });
  return { id: "msg_fake", type: "message", role: "assistant", model: "claude-opus-5-5", content, stop_reason: "end_turn", usage: { input_tokens: 1, output_tokens: 1 } };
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
