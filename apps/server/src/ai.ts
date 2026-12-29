// AI research column: one Claude call per row, optionally with web search.

import Anthropic from "@anthropic-ai/sdk";

export interface ResearchRequest {
  prompt: string;
  webSearch: boolean;
  model: string;
  effort?: "low" | "medium" | "high";
  signal?: AbortSignal;
}

export interface ResearchResult {
  text: string;
  sources: string[];
}

export interface Researcher {
  research(req: ResearchRequest): Promise<ResearchResult>;
}

const SYSTEM = `You fill in one cell of a sales research spreadsheet.
Answer with only the value for the cell: no preamble, no restating the question, no markdown headings.
Keep it short (a phrase or one to three sentences) unless the request asks for more.
If you can't find a reliable answer, reply exactly: Not found
Never invent people, numbers, emails or URLs.`;

export const NO_KEY_MESSAGE = "No Anthropic API key: add one in Settings or set ANTHROPIC_API_KEY";

/** Turns the SDK's credential errors into something a spreadsheet user can act on. */
export function explainAuthError(err: unknown): never {
  if (err instanceof Anthropic.AuthenticationError) throw new Error("Anthropic rejected the API key: check it in Settings");
  if (err instanceof Anthropic.PermissionDeniedError) throw new Error("This Anthropic key can't use that model");
  if (err instanceof Error && /resolve authentication method|apiKey|authToken/i.test(err.message)) throw new Error(NO_KEY_MESSAGE);
  throw err;
}

export class ClaudeResearcher implements Researcher {
  private client: Anthropic;

  constructor(apiKey?: string) {
    // Without an explicit key the SDK falls back to ANTHROPIC_API_KEY or an `ant auth login` profile.
    this.client = apiKey ? new Anthropic({ apiKey }) : new Anthropic();
  }

  async research(req: ResearchRequest): Promise<ResearchResult> {
    const messages: Anthropic.Beta.BetaMessageParam[] = [{ role: "user", content: req.prompt }];
    const tools: Anthropic.Beta.BetaToolUnion[] = req.webSearch
      ? [{ type: "web_search_20260318", name: "web_search", max_uses: 5 }]
      : [];
    let container: string | undefined;

    const send = () =>
      this.client.beta.messages.create(
        {
          model: req.model,
          max_tokens: 16000,
          system: SYSTEM,
          messages,
          ...(tools.length ? { tools } : {}),
          ...(req.effort ? { output_config: { effort: req.effort } } : {}),
          ...(container ? { container } : {}),
          // Retry a safety decline on another model instead of failing the cell.
          betas: ["server-side-fallback-2026-07-01"],
          fallbacks: "default",
        },
        { signal: req.signal },
      );

    let response = await send().catch(explainAuthError);
    // Server tools can pause a long turn; send it back unchanged to resume.
    for (let i = 0; i < 5 && response.stop_reason === "pause_turn"; i++) {
      if (response.container?.id) container = response.container.id;
      messages.push({ role: "assistant", content: response.content });
      response = await send().catch(explainAuthError);
    }
    if (response.stop_reason === "refusal") throw new Error("the model declined this request");
    if (response.stop_reason === "pause_turn") throw new Error("research did not finish");

    const text = response.content
      .filter((b): b is Anthropic.Beta.BetaTextBlock => b.type === "text")
      .map((b) => b.text)
      .join("")
      .trim();

    const sources = new Set<string>();
    for (const block of response.content) {
      if (block.type === "text") {
        for (const c of block.citations ?? []) if ("url" in c && c.url) sources.add(c.url);
      }
    }
    return { text, sources: [...sources].slice(0, 5) };
  }
}
