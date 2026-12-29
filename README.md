# Dust

**An open-source, self-hosted lead enrichment spreadsheet.** Import a list of people or companies, then add
columns that find work emails, job titles, LinkedIn pages and company details. Each enrichment column runs a
**waterfall**: free sources first, then the paid providers you bring keys for, cheapest first. A paid provider
only sees the rows everything before it missed.

It's an alternative to tools like Clay for teams that want to own their data, use their own provider
accounts, and not pay a per-seat platform fee on top.

![Dust: a table of leads with company name, description and LinkedIn enriched; a side panel shows where the selected value came from](docs/screenshot.png)

## What it does

- **Spreadsheet UI.** Import a CSV, edit cells inline, add rows, and add columns of four kinds:
  - **Text**: values you type or import.
  - **Formula**: domain from a URL or email, first/last name from a full name, or combine columns with `{{Column}}`.
  - **Enrichment**: a recipe (find work email, enrich person, enrich company, verify email) run as a waterfall across providers.
  - **AI research**: a prompt per row, sent to Claude with optional web search. Answers come with source links.
- **Waterfall with provenance.** Click any cell to see every provider that was tried, in order, with its result, confidence, time and credits used.
- **Bring your own keys.** Keys come from environment variables or the Settings page, never reach the browser, and are only sent to the provider they belong to.
- **No double-spending.** Provider answers are cached for 30 days. Two columns that read the same lookup (say, *Company name* and *Description*) cost one call.
- **Live.** Cells update as they finish, across every open tab.
- **CSV in and out.** Export is safe to open in Excel or Sheets (formula injection is neutralised).
- **Self-hosted.** One Docker container, one SQLite file. No external database, queue or cache.

### Providers

| Provider              | Key                | Enrichments                          | Notes                                                       |
| --------------------- | ------------------ | ------------------------------------ | ----------------------------------------------------------- |
| Company website       | none (free)        | company name, description, socials, contact email | Reads the homepage. Refuses private networks. |
| Email pattern guess   | none (free)        | work email                           | `first.last@domain` if the domain takes mail. Unverified, so it's a last resort. |
| MX check              | none (free)        | verify email                         | Catches malformed addresses and dead domains.               |
| [Hunter](https://hunter.io/api) | `HUNTER_API_KEY` | work email, verify email         |                                                             |
| [Apollo](https://www.apollo.io/) | `APOLLO_API_KEY` | work email, person (title, LinkedIn) |                                                      |
| [People Data Labs](https://www.peopledatalabs.com/) | `PDL_API_KEY` | work email, person, company (industry, size) |                              |
| [Anthropic](https://platform.claude.com/) | `ANTHROPIC_API_KEY` | AI research columns       | Default model `claude-opus-5-5`; change it in Settings.     |

Adding a provider is about 50 lines; see [docs/providers.md](docs/providers.md).

## Quick start

### Docker (recommended)

```bash
git clone https://github.com/preethamsridhar/dust.git
cd dust
cp .env.example .env        # optional: add any API keys you have
docker compose up -d
```

Open <http://localhost:8787>. Data lives in the `dust-data` volume.

### From source

Needs Node 24+ and pnpm (via `corepack enable`).

```bash
pnpm install
pnpm build
pnpm start                  # http://localhost:8787
```

For development, `pnpm dev` runs the API on :8787 and the UI with hot reload on <http://localhost:5173>.

## Configuration

| Variable              | Default            | What it does                                                         |
| --------------------- | ------------------ | -------------------------------------------------------------------- |
| `HOST`                | `127.0.0.1`        | Interface to listen on. The Docker image uses `0.0.0.0`.             |
| `PORT`                | `8787`             |                                                                      |
| `DUST_DB`             | `data/dust.db`     | SQLite file.                                                         |
| `DUST_TOKEN`          | unset              | If set, every API call needs `Authorization: Bearer <token>`; the UI asks for it once. **Set this whenever Dust is reachable by anyone but you.** |
| `DUST_AI_MODEL`       | `claude-opus-5-5`  | Default model for AI columns.                                        |
| `HUNTER_API_KEY`, `APOLLO_API_KEY`, `PDL_API_KEY`, `ANTHROPIC_API_KEY` | unset | Provider keys. Keys saved on the Settings page take precedence. |

**Backups:** stop the container (or use `sqlite3 dust.db ".backup copy.db"`) and copy the database file.

## How the waterfall decides

For each row, Dust tries the column's providers top to bottom:

1. A provider with no key configured is **skipped**.
2. A provider that errors (rate limit, timeout, 5xx) is **retried** with backoff, honouring `Retry-After`, then recorded as an error. The waterfall moves on.
3. An answer below the column's **minimum confidence** is kept aside and the waterfall moves on.
4. The first answer that meets the bar **wins**, and no later (paid) provider is called.
5. If nothing meets the bar, the best weaker answer is used and flagged with an amber dot.

Rows missing a required input (no last name, say) are marked *missing input* without calling anything.

## Honest limits

- Data quality is only as good as the providers you use. Dust shows where each value came from so you can judge it.
- Pattern-guessed emails are unverified. Verify before sending to them.
- Single-user by design: there are no accounts, only an optional shared token.
- Respect each provider's terms and the privacy laws that apply to the people in your lists. Dust doesn't scrape LinkedIn and won't add it.

## Project layout

```
packages/core   data model, CSV, formulas, recipes, providers, waterfall (no I/O of its own)
apps/server     Hono API, SQLite storage, background runner, live updates, Claude research
apps/web        React + Tailwind spreadsheet UI
e2e             Playwright browser tests against the built app
```

`pnpm test` runs the unit tests, `pnpm e2e` the browser tests (after `pnpm build`), and `pnpm smoke` boots the
built server and checks it end to end.

## Contributing

Issues and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md). For security problems, see
[SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
