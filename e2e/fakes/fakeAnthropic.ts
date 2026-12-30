// A stand-in for the Anthropic Messages API, so AI columns are tested without a real key or a
// paid call. It answers every request at once, and when the request asks for thinking it returns
// a summarized-thinking block, as Claude does with display "summarized".
import { createServer } from "node:http";

type Body = { messages?: { content?: { type: string; text?: string }[] | string }[]; thinking?: { type: string; display?: string } };

export function answer(body: Body) {
  const first = body.messages?.[0]?.content;
  const prompt = typeof first === "string" ? first : (first?.find((b) => b.type === "text")?.text ?? "");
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
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify(answer(JSON.parse(Buffer.concat(chunks).toString() || "{}") as Body)));
  }).listen(port, "127.0.0.1");
}
