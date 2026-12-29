# Contributing to Dust

Thanks for helping. Small, focused pull requests get reviewed fastest.

## Setup

The server is Go (1.26+, `apps/server`); the web app and `packages/core` are TypeScript (Node 24+, pnpm).

```bash
corepack enable
pnpm install
pnpm dev            # API on :8787, UI on :5173 with hot reload
```

## Before you open a pull request

```bash
pnpm typecheck      # tsc, and go vet for the server
pnpm test           # unit tests: core and web (Vitest), server (go test)
node scripts/go-port/check.mjs --strict   # every test the old TypeScript server had still passes in Go
pnpm build          # the Go server binary (apps/server/bin) and the web app
pnpm smoke          # boots the built server
pnpm e2e            # browser tests (first time: pnpm --filter @dust/e2e exec playwright install chromium)
```

CI runs all of these plus a Docker build.

## Guidelines

- **Tests come with the change.** A bug fix starts with a test that fails without it. Behaviour users wait on
  (a run, an import, a live update) gets a timing assertion as well, as the existing tests do.
- **Never call a real paid API from a test.** Use the fakes in `apps/server/internal/core/providers_test.go`,
  `internal/crm` and `internal/server/crmfakes_test.go`. Browser tests use `.example` domains and free providers
  only, and stand-in CRMs from `e2e/fakes`.
- **Keep `internal/core` free of I/O.** Network, DNS and storage are passed in through `ProviderContext` so
  everything can be tested with fakes.
- **No secrets in logs, responses or the browser.** API keys stay on the server.
- **Adding a provider?** Follow [docs/providers.md](docs/providers.md).

## Reporting bugs

Open an issue with what you did, what you expected, and what happened. Leave out real names, emails and API
keys from screenshots and logs.

## Code of conduct

This project follows the [Contributor Covenant 2.1](https://www.contributor-covenant.org/version/2/1/code_of_conduct/).
Be kind and assume good intent.
