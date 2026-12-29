# Adding a provider

A provider is one Go type in `apps/server/internal/core` (package `core`). It declares which recipes it can answer
and returns the fields it found. The waterfall, caching, retries, concurrency limits, Settings page and cell
provenance all work automatically once it's registered.

## 1. Write the adapter

```go
// apps/server/internal/core/paid.go (or a new file)
type acmeDataProvider struct{}

func (acmeDataProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "acmedata", // stable id, used in saved column configs
		Name:        "Acme Data",
		Description: "Work emails from Acme Data.",
		KeyEnv:      "ACMEDATA_API_KEY", // leave empty for free sources that need no key
		SignupURL:   "https://acmedata.example/api",
		Recipes:     []string{"work_email"},
	}
}

func (acmeDataProvider) Run(ctx context.Context, recipe string, in map[string]string, pc *ProviderContext) (ProviderResult, error) {
	key, err := RequireKey(pc, "acmedata")
	if err != nil {
		return ProviderResult{}, err
	}
	// Send keys in headers, never in the URL (URLs end up in logs).
	r, err := GetJSON(ctx, pc, Request{
		URL:    "https://api.acmedata.example/v1/find?" + Query("first", in["first_name"], "last", in["last_name"], "domain", in["domain"]),
		Header: map[string]string{"Authorization": "Bearer " + key},
	}, 404)
	if err != nil {
		return ProviderResult{}, err
	}
	email := jstr(r.Body.Get("email"))
	if r.Status == 404 || email == "" {
		return missResult(), nil // a miss, not an error
	}
	return ProviderResult{Fields: fields("email", email, "email_status", "unverified"), Confidence: jfloat(r.Body.Get("score")), Credits: 1}, nil
}
```

Rules:

- **Not found is not an error.** Return `missResult()`. Return an error only for real failures; `GetJSON` already
  turns 401/403/402/429/5xx into `*ProviderError`s, and 429/5xx/timeouts are retried for you. Statuses you pass as
  `accept` come back to you instead, for providers that explain errors in the body (Dropcontact sends "out of
  credits" as a 403). An asynchronous API should wait with `Pause(ctx, pc, d)`, which stops early when the run is
  cancelled.
- **Return every field you got**, not just the one the column asked for. Other columns reuse the cached result
  at no extra cost.
- **`Confidence`** is 0-100. Leave it nil if the provider doesn't score answers.
- **`Credits`** is what the call cost on the provider's side (usually 1 per match, 0 per miss).
- Field names must match the recipe's `Outputs` in `recipes.go`.

## 2. Register it

Add it to `ProviderList` in `registry.go`. To try it by default, add its id to the recipe's `DefaultProviders` in
`recipes.go` (free first, then cheapest paid).

## 3. Test it

Add cases to `providers_test.go` with the fake HTTP helper there (`newFake`): a hit, a miss, and an auth failure,
each inside `timedRun` so it has a time budget. Assert the key is sent in a header and never appears in the URL.
Never call the real API in tests.

## 4. Document it

Add a row to the providers table in `README.md` and the key to `.env.example`.
