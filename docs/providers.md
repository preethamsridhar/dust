# Adding a provider

A provider is one object in `packages/core/src/providers/`. It declares which recipes it can answer and returns
the fields it found. The waterfall, caching, retries, concurrency limits, Settings page and cell provenance all
work automatically once it's registered.

## 1. Write the adapter

```ts
// packages/core/src/providers/paid.ts (or a new file)
import { getJson, requireKey } from "./http.ts";
import type { Provider } from "./types.ts";

export const acmeData: Provider = {
  id: "acmedata",                 // stable id, used in saved column configs
  name: "Acme Data",
  description: "Work emails from Acme Data.",
  keyEnv: "ACMEDATA_API_KEY",     // omit for free sources that need no key
  signupUrl: "https://acmedata.example/api",
  recipes: ["work_email"],
  async run(recipe, input, ctx) {
    const key = requireKey(ctx, "acmedata");
    const q = new URLSearchParams({ first: input.first_name!, last: input.last_name!, domain: input.domain! });
    // Send keys in headers, never in the URL (URLs end up in logs).
    const { status, body } = await getJson<{ email?: string; score?: number }>(
      ctx,
      `https://api.acmedata.example/v1/find?${q}`,
      { headers: { Authorization: `Bearer ${key}` } },
    );
    if (status === 404 || !body?.email) return { fields: {}, credits: 0 };   // a miss, not an error
    return { fields: { email: body.email, email_status: "unverified" }, confidence: body.score, credits: 1 };
  },
};
```

Rules:

- **Not found is not an error.** Return `{ fields: {}, credits: 0 }`. Throw only for real failures; `getJson`
  already turns 401/403/402/429/5xx into `ProviderError`s, and 429/5xx/timeouts are retried for you. Statuses you pass in
  `accept` come back to you instead, for providers that explain errors in the body (Dropcontact sends "out of credits"
  as a 403). An asynchronous API should wait with `pause(ctx, ms)`, which stops early when the run is cancelled.
- **Return every field you got**, not just the one the column asked for. Other columns reuse the cached result
  at no extra cost.
- **`confidence`** is 0-100. Leave it undefined if the provider doesn't score answers.
- **`credits`** is what the call cost on the provider's side (usually 1 per match, 0 per miss).
- Field names must match the recipe's `outputs` in `packages/core/src/recipes.ts`.

## 2. Register it

Add it to the list in `packages/core/src/providers/index.ts`. To try it by default, add its id to the recipe's
`defaultProviders` in `recipes.ts` (free first, then cheapest paid).

## 3. Test it

Add cases to `packages/core/test/providers.test.ts` with the fake `fetch` helper there: a hit, a miss, and an
auth failure. Assert the key is sent in a header and never appears in the URL. Never call the real API in tests.

## 4. Document it

Add a row to the providers table in `README.md` and the key to `.env.example`.
