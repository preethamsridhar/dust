// Datagma: phone numbers from a LinkedIn profile. From its API reference (datagmaapi.readme.io,
// Search Phone Numbers): GET api/ingress/v1/search?apiId=<key>&username=<profile>. A mobile is
// picked first; the credits are its creditBurn, else 1 when a number is found.

import { getJson, requireKey } from "./http.ts";
import type { Provider, ProviderResult } from "./types.ts";

const SEARCH = "https://gateway.datagma.net/api/ingress/v1/search";

interface Phone {
  type?: string;
  country_code?: number;
  number?: number | string;
  display_international?: string;
}

/** A phone as Datagma gives it: its international display, else +<country><number>. */
function numberOf(p: Phone): string {
  const d = p.display_international?.trim();
  if (d) return d;
  if (typeof p.number === "number") return `${typeof p.country_code === "number" ? `+${p.country_code}` : ""}${p.number}`;
  return (p.number ?? "").trim();
}

export const datagma: Provider = {
  id: "datagma",
  name: "Datagma",
  description: "Mobile and direct numbers from a LinkedIn profile, mobiles first, with the line type.",
  keyEnv: "DATAGMA_API_KEY",
  signupUrl: "https://app.datagma.com/user-api",
  recipes: ["phone_number"],
  async run(_recipe, input, ctx): Promise<ProviderResult> {
    const key = requireKey(ctx, "datagma");
    const q = new URLSearchParams({ apiId: key, username: input.linkedin_url ?? "", minimumMatch: "1" });
    const { body } = await getJson<{ creditBurn?: number; person?: { phones?: Phone[] } }>(ctx, `${SEARCH}?${q}`, {}, []);
    const phones = body?.person?.phones ?? [];
    // A mobile first: it's what a cold call wants.
    const pick = phones.find((p) => ["mobile", "cell"].includes((p.type ?? "").toLowerCase())) ?? phones[0];
    const number = pick ? numberOf(pick) : "";
    if (!pick || !number) return { fields: {}, credits: 0 };
    const fields: Record<string, string> = { phone: number };
    if (pick.type?.trim()) fields.phone_type = pick.type.trim();
    return { fields, credits: typeof body?.creditBurn === "number" ? body.creditBurn : 1 };
  },
};
