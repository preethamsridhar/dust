# Moving the server to Go

The server (`apps/server`) is being rewritten in Go. The web app stays React and TypeScript, and so
does `packages/core`, which the web app uses in the browser. The Go code lives in `apps/server` next to
the TypeScript until the switch.

## Done means

1. **Every logged TypeScript test passes in Go.** [`ts-tests.json`](ts-tests.json) lists the 276
   tests of `packages/core` and `apps/server` as they were before the port (from
   `scripts/go-port/log-ts-tests.mjs`). Each one gets a Go subtest with the same name:
   `t.Run("parseCsv > keeps empty trailing fields", ...)`. `node scripts/go-port/check.mjs` runs
   `go test` and shows how many pass; CI runs it on every push. Every Go test keeps a latency budget,
   as the TypeScript one did or tighter.
2. **The browser tests and the smoke test pass against the Go binary.** They only speak HTTP, so they
   are the end-to-end check that the API is the same.
3. **Existing data keeps working.** Same SQLite schema and the same JSON in it, so a `dust-data`
   volume from the TypeScript server opens as is.

Then the TypeScript server is deleted, the Docker image builds the Go binary, and
`check.mjs --strict` (all 276) becomes a required CI step.

## Choices

| | |
| --- | --- |
| Language | Go 1.26 (Rust was the alternative; Go is what the rest of the team's services use) |
| HTTP | `net/http` with Go's method and path patterns; no framework |
| SQLite | `modernc.org/sqlite`: pure Go, so the binary stays static with no cgo (like the distroless images in kawl.ai) |
| MCP | The official Go SDK, `github.com/modelcontextprotocol/go-sdk` |
| Claude | The official Go SDK, `github.com/anthropics/anthropic-sdk-go` |
| Layout | `cmd/dust` (main), `internal/core` (port of `packages/core`), `internal/...` (server) |

## Order

1. Core: CSV, templates and formulas ✔, schedules and signals, webhook payloads, recipes and presets,
   limiter, network safety, HTTP request columns, providers, waterfall, HubSpot, Salesforce.
2. Server: store, settings, runner and Claude, REST API, live events, webhook, MCP, CRM push,
   scheduler and signals, `main`.
3. Switch: e2e and smoke against Go, Dockerfile, delete the TypeScript server, strict check.
