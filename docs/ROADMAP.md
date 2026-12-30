# Dust roadmap

## Next, after v0.1

The same items as the README roadmap, in the order they are being built. Each is ticked when it is on `main`
with its tests passing (every test asserts a latency budget) and CI green.

| #  | Item                                                                                         | Status |
| -- | -------------------------------------------------------------------------------------------- | ------ |
| N1 | A credit budget per column that stops a run when it is reached                               | ✅     |
| N2 | Import contacts and companies from HubSpot and Salesforce                                    | ✅     |
| N3 | A command-line tool: import, run and export tables from scripts and cron                     | ✅     |
| N4 | AI columns show their reasoning, and keep earlier versions of their prompt                   | ✅     |
| N5 | Saved views: named filter, sort and hidden-column sets, shareable by link                    | ✅     |
| N6 | Export a table to Postgres                                                                   | ✅     |
| N7 | Run conditions: a column runs only on rows that match its condition                         | ✅     |
| N8 | Lookup columns: pull a value from another table by a matching key                            | ✅     |
| N9 | Find and merge duplicate rows                                                                | ✅     |
| N10 | Lead score columns: weighted rules over other columns, explained per cell                   | ✅     |
| N11 | AI formula helper: describe a formula in plain words and check it before saving             | ✅     |
| N12 | Google Sheets import and export                                                             | ✅     |

Already shipped since v0.1.0: the Go server (all 276 ported TypeScript tests pass in Go), credits spent per
column and per run, and the rest of the README roadmap. See the [changelog](../CHANGELOG.md).

---

# The 10-day plan (v0.1, kept as a record)

This was the plan to v0.1.0, released on 29 Dec 2026. The statuses below are as they were left during
those days; the [changelog](../CHANGELOG.md) has what actually shipped.

Open-source, self-hosted alternative to Clay: a spreadsheet where each column enriches your rows, using
your own data-provider keys, with a waterfall that tries free and cheap sources before paid ones.

Window: **Sat 20 Dec 2026 → Mon 29 Dec 2026**, with 30 Dec – 1 Jan as buffer.
License: MIT. Repo name: `dust`.

**How to follow along:** this file is the source of truth. Each item is ticked when it is merged *and*
its tests pass. Every day ends with a short entry in the [Daily log](#daily-log): what shipped, test
counts, what's next and anything blocked on you. Once the GitHub repo exists (Day 9, with your approval),
each day becomes a milestone with issues, so you can follow it from the GitHub app.

Status key: ✅ done · 🟡 in progress · ⬜ not started · ⛔ blocked on you

---

## What "done" means for v0.1 (the scope from the chat)

| #   | Element                                                                                  | Status |
| --- | ---------------------------------------------------------------------------------------- | ------ |
| E1  | Spreadsheet UI where each column enriches your rows                                      | 🟡     |
| E2  | Enrichment waterfall across 3–4 providers, bring your own keys, cheap/free first         | ✅     |
| E3  | AI research column (Claude, with web search)                                             | ✅ backend · 🟡 UI |
| E4  | CSV import and export                                                                    | ✅ backend · 🟡 UI |
| E5  | Self-hostable (one command, one container, local SQLite)                                 | 🟡     |
| E6  | Open source: MIT, public repo, README, contributing guide, CI                            | ⬜ ⛔  |

---

## Day by day

### Day 1 · Sat 20 Dec: Engine ✅

- ✅ Monorepo (pnpm workspaces): `packages/core`, `apps/server`, `apps/web`; MIT `LICENSE`
- ✅ Data model: tables, columns (text, formula, enrichment, AI), rows, cells with status and provenance
- ✅ CSV parser/writer (RFC 4180, BOM, delimiter sniffing, spreadsheet-formula injection guard)
- ✅ `{{Column}}` templates and formulas (domain from URL/email, first/last name split, combine)
- ✅ Recipes: find work email, enrich person, enrich company, verify email
- ✅ Providers: Hunter, Apollo, People Data Labs (your keys); company website reader, email-pattern guess, MX check (free)
- ✅ Waterfall: first confident answer wins, low-confidence fallback, skip providers without keys, per-provider concurrency limits, 30-day result cache (no double-spending credits)
- ✅ Tests: 33 passing in `packages/core`

### Day 2 · Sun 21 Dec: Server ✅

- ✅ SQLite storage on Node's built-in `node:sqlite` (no native build step)
- ✅ HTTP API (Hono): tables, rows, columns, cell edits, CSV import/export, settings
- ✅ Background runner: run a column on empty/all/errored rows, stop, run all columns left to right, live progress
- ✅ Live updates to the browser over Server-Sent Events
- ✅ AI research via the Anthropic SDK: web search, pause/resume handling, refusal fallback, source links
- ✅ Settings: keys from env or the Settings page; keys never sent to the browser; optional `DUST_TOKEN` auth
- ✅ Tests: 11 passing end-to-end API tests in `apps/server`

### Day 3 · Mon 22 Dec: Spreadsheet UI 🟡

- 🟡 App shell: table list, create table, import CSV, rename/delete
- 🟡 Grid: sticky header and row numbers, inline editing, select rows, add rows, keyboard navigation
- 🟡 Column header menu: run empty / re-run all / retry errors / stop / edit / delete, progress bar
- ✅ Add/edit column dialog: type picker, input mapping with auto-guess, drag-free waterfall ordering, AI prompt builder
- ✅ Cell detail panel: value, source, confidence, credits, step-by-step waterfall, sources
- ✅ Settings dialog: provider keys, Anthropic key, default model
- ⬜ Acceptance: import a CSV of 20 leads → add Domain formula → add Work email → run → export; every step visible live

### Day 4 · Tue 23 Dec: UI tests and polish ⬜

- ⬜ Browser end-to-end tests (Playwright) for the acceptance flow above, against fake providers
- ⬜ Empty states, error toasts, loading skeletons, mobile-width sanity
- ⬜ Credits counter per column and per table ("this run used 14 Hunter credits")
- ⬜ Screenshots for the README

### Day 5 · Wed 24 Dec: Self-hosting and CI ⬜

- ⬜ `Dockerfile` (single image serving API and UI) and `docker-compose.yml` with a data volume
- ⬜ `.env.example`, health check, graceful shutdown
- ⬜ GitHub Actions: install, typecheck, unit tests, e2e tests, Docker build
- ⬜ Acceptance: `docker compose up` on a clean machine → working app at `localhost:8787`

### Day 6 · Thu 25 Dec: Scale ⬜

- ⬜ Virtualized grid: smooth scrolling at 10,000 rows
- ⬜ Sort and filter (e.g. "Email is empty"), search
- ⬜ Run on selected rows; auto-run enrichment columns on new rows (opt-in per column)
- ⬜ Load test: 5,000-row import and a 5,000-row run against fake providers, with the numbers recorded here

### Day 7 · Fri 26 Dec: More providers ⬜

- ⬜ Provider guide (`docs/providers.md`): how to add one in ~50 lines plus tests
- ⬜ 2–3 more adapters, chosen by checking current API docs (candidates: an email verifier such as ZeroBounce or NeverBounce, a second email finder)
- ⬜ "HTTP request" column: call any JSON API with `{{Column}}` templates (covers anything we don't ship)

### Day 8 · Sat 27 Dec: Hardening ⬜

- ⬜ Security pass: SSRF guard on the website reader (resolve DNS, block private ranges), size limits, auth on every route, key handling
- ⬜ Provider rate-limit retries with backoff; respect `Retry-After`
- ⬜ Backup/restore of the SQLite file; schema migrations
- ⬜ Run `/code-review` on the whole codebase and fix findings

### Day 9 · Sun 28 Dec: Docs and repo ⬜ ⛔

- ⬜ README: what it is, 60-second quickstart, screenshots, provider table, FAQ, honest limits
- ⬜ `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, issue and PR templates
- ⬜ Demo dataset (fictional companies only) and a demo GIF
- ⛔ **Needs your OK:** create GitHub repo `preethamsridhar/dust` (private first), push, turn on CI

### Day 10 · Mon 29 Dec: Release ⬜ ⛔

- ⬜ Tag `v0.1.0`, release notes, Docker image on GitHub Container Registry
- ⛔ **Needs your OK:** make the repo public
- ⬜ Draft (not post) a Show HN post and a short launch thread for you to review

### Buffer · 30 Dec – 1 Jan

- Slippage, bugs found in e2e, anything you add while travelling.

---

## Decisions that need you

| When  | Decision                                                                                     | Default if no answer |
| ----- | -------------------------------------------------------------------------------------------- | -------------------- |
| Day 9 | Create the GitHub repo (private) and push                                                    | wait                 |
| Day 10 | Make it public                                                                              | wait                 |
| Any   | Name: "Dust" collides with dust.tt, an existing AI-agent company with an open-source repo `dust-tt/dust`. Keep it, or pick another name before launch? | keep "dust" until you say otherwise |
| Any   | Real API keys for a live smoke test (Hunter, Apollo, PDL, Anthropic). Without them all tests use fakes. | fakes only |

## Not in v0.1 (on purpose)

Multi-user accounts and teams, hosted SaaS, CRM sync (HubSpot/Salesforce), scheduled re-enrichment,
LinkedIn scraping (against LinkedIn's terms), sending emails.

---

## Daily log

### 20 Dec 2026

- Shipped: Day 1 and Day 2 in full (engine and server), plus the column dialog, cell panel and settings
  dialog from Day 3.
- Tests: core 33/33, server 11/11; typecheck clean in both.
- Next: the rest of the grid UI, then the Day 3 acceptance flow in a real browser.
- Blocked on you: nothing yet.
