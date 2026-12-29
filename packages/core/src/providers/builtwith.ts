// BuiltWith: a company's full live tech stack from BuiltWith's crawl of the whole site,
// far deeper than the free homepage scan. Docs: api.builtwith.com/domain-api, /errorCodes.

import { extractDomain } from "../template.ts";
import { getJson, requireKey } from "./http.ts";
import { ProviderError, type Provider } from "./types.ts";

interface BuiltWithReply {
  Results?: { Result?: { Paths?: { Technologies?: { Name?: string | null; confidence?: number | null }[] | null }[] | null } | null }[];
  Errors?: { Code?: number | null; Message?: string | null }[];
}

export const builtwith: Provider = {
  id: "builtwith",
  name: "BuiltWith",
  description: "Every live technology BuiltWith has seen across a company's site, not just its homepage.",
  keyEnv: "BUILTWITH_API_KEY",
  signupUrl: "https://api.builtwith.com/",
  recipes: ["tech_stack"],
  async run(_recipe, input, ctx) {
    const key = requireKey(ctx, "builtwith");
    const domain = extractDomain(input.domain ?? "");
    if (!domain) return { fields: {}, credits: 0 };
    // Only technologies still in use, and none of the descriptions we don't show.
    const q = new URLSearchParams({ LOOKUP: domain, LIVEONLY: "yes", NOMETA: "yes", NOATTR: "yes", HIDETEXT: "yes" });
    // The key goes in a header so it never lands in a URL or a log.
    const { body } = await getJson<BuiltWithReply>(ctx, `https://api.builtwith.com/v27/api.json?${q}`, {
      headers: { Authorization: `API ${key}` },
    });

    const err = body?.Errors?.find((e) => typeof e?.Code === "number");
    if (err) {
      switch (err.Code) {
        case -2:
          throw new ProviderError("API key rejected");
        case -3:
          throw new ProviderError("out of credits");
        case -8:
          return { fields: {}, credits: 0 }; // not a domain BuiltWith knows
        case -99:
          throw new ProviderError("BuiltWith internal error", undefined, true);
        default:
          throw new ProviderError(`BuiltWith: ${err.Message ?? `error ${err.Code}`}`);
      }
    }

    const names = new Set<string>();
    for (const r of body?.Results ?? [])
      for (const p of r?.Result?.Paths ?? [])
        for (const t of p?.Technologies ?? []) {
          const name = typeof t?.Name === "string" ? t.Name.trim() : "";
          if (name && t?.confidence !== 0) names.add(name);
        }
    // A lookup costs a credit even when it finds nothing.
    if (!names.size) return { fields: {}, credits: 1 };
    const technologies = [...names].sort((a, b) => a.localeCompare(b)).join(", ");
    return { fields: { technologies }, confidence: 90, credits: 1 };
  },
};
