# Dust and Clay, product by product

What Clay offers today, and where Dust stands on each part. Clay's side comes from clay.com, its pricing page and
its product pages, read on **29 December 2026**. Clay changes often, and a few of its own pages disagree with
each other (noted below), so check clay.com for anything that matters to a decision.

**Legend:** ✅ Dust has it · 🟡 partly · ❌ not yet · ⛔ out of scope on purpose

## Data and enrichment

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Tables** | Spreadsheet where columns enrich rows | All | ✅ Same core idea: import, edit, formula, enrichment, AI and HTTP columns, sort, filter, search |
| **Waterfall enrichment** | Ask providers in order until one answers; pay only for hits | All | ✅ Waterfalls with per-column order, minimum confidence, retries, 30-day cache, per-cell provenance |
| **Data marketplace** | Buy data from its 150 or 200+ providers (Clay's pages give both numbers) with Clay credits | All | ⛔ Dust never resells data. You bring your own keys and pay providers directly |
| **Bring your own API key** | Use your own provider accounts (1 action per run, no data credit) | All | ✅ This is Dust's only model. Keys never reach the browser |
| **Provider coverage** | 150 or 200+ sources (Clay's pages give both numbers), including phone numbers, revenue, tech stack | All | 🟡 3 free sources plus Hunter, Apollo, Prospeo, Findymail, Dropcontact, Lusha, PDL and BuiltWith: emails, US and European phone numbers (from LinkedIn), revenue, funding, founded year, HQ and full tech stacks. Far fewer sources than Clay |
| **HTTP API integrations** | Call any API from a table | Growth+ | ✅ HTTP request column with templated URL, headers and body, server-side secrets, extract path, and a one-row test |
| **Hashed email enrichment** | Multi-provider enrichment from hashed emails | Growth+ | ❌ |

## AI

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Claygent** | AI web-research agent that returns structured data, with a reasoning trace and a prompt builder with rollback | All | 🟡 AI research column: Claude with web search and source citations per cell, and each cell keeps its last 20 answers. No reasoning trace or prompt version history |
| **Use AI** | Offline AI tasks (categorise, write copy) | All | ✅ The AI column with web search off, with ready-made presets: summarise, categorise, personalised opener, fit score, seniority, extract from text |
| **Account Agents** (beta) | Agents that keep researching every account in a segment, with memory, writing back to the CRM after approval | Launch+ | ❌ |
| **Clay's global agent**, **Inbound SDR agent** | Long-running GTM agents | Not stated | ❌ |

## Orchestration and automation

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Workflows** | Visual canvas for multi-step plays | All (Free: 100 runs per workflow) | ❌ Dust has columns that chain through auto-run, but no canvas |
| **Functions** | Reusable building blocks | Flex+ | ❌ |
| **Webhooks** | Start workflows from incoming webhooks | Growth+ | ✅ A signed webhook URL per table (HMAC with replay protection, or a secret header), upsert on a chosen column, delivery log. Auto-run columns enrich what arrives |
| **Agent plugin: API, CLI, MCP** | Drive Clay from code and coding agents | All | 🟡 REST API and an MCP server (11 tools: read, write, add and run columns). No CLI yet |

## Data sync and segments

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Audiences** | Live segments that combine CRM, warehouse, signals and enrichments | Growth+ for syncs | ❌ Saved views (filters) exist per browser; no shared segments |
| **CRM sync** (Salesforce, HubSpot, ...) | Enrich and write back to the CRM | Growth+ | 🟡 Push to HubSpot (contacts, companies) and Salesforce (leads, contacts, accounts), matched by email and domain, record IDs written back. No reading from the CRM yet, no automatic sync |
| **Data warehouse sync** (Snowflake, BigQuery, Postgres, Databricks, Fivetran) | Two-way warehouse sync | Enterprise | ❌ CSV export only |

## Signals

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Signals** | Job changes, promotions, new hires, company news, social listening, topic intent, custom signals | Launch+ | 🟡 Ready-made signals for job change, new title, headcount growth, new funding, tech-stack change and news, plus custom rules on any column. Feed, live toasts and a webhook. No social listening or topic intent |
| **Website de-anonymization** | Which companies visit your site | Enterprise per the table (the Growth plan card also lists it) | ⛔ Needs a tracking script and a data vendor; not planned |

## Outreach

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Clay Sequencer** | Cold email sequences, inbox and domain buying, AI copy, reply routing | Flex (1,000 leads) and up | ⛔ Dust stops at clean data. Export to your sending tool |
| **Ads** | Sync audiences to LinkedIn, Meta (and Google, per the homepage) | Growth+ | ❌ |
| **Email campaign integrations** | Push leads to 9 campaign tools | Launch+ | 🟡 CSV export, or an HTTP column that posts each row to the tool's API |

## Platform

| Clay | Dust |
| --- | --- |
| Hosted SaaS; data stored by Clay | ⛔ Self-hosted by design: one container, one SQLite file |
| Unlimited seats, SSO, SCIM, RBAC, credit budgets on Enterprise | ❌ Single user with an optional shared token |
| Row limits: Free 200 per table, Launch 50,000 | 50,000 rows per CSV import; no plan limits |
| Free $0 (100 data credits), Flex $50/mo, Launch $167/mo (FAQ says from $185), Growth $446/mo (FAQ says from $495), Enterprise custom | Free and MIT licensed. You pay only the providers you use |

## What this means for Dust's roadmap

Dust already covers Clay's core loop: tables, waterfalls, AI research, HTTP API columns and CSV, without a
platform fee. The biggest gaps, in the order they unlock the most:

1. ~~**Scheduled re-runs.**~~ Done: columns re-run hourly, daily or weekly and mark what changed. Signals with presets, a feed and a webhook are built on top of it.
2. ~~**More providers.**~~ Done for phones (Prospeo, Findymail), firmographics and funding (Apollo) and tech stack (free homepage scan, Apollo). Then Dropcontact, Lusha (European phones) and BuiltWith (full tech stacks).
3. ~~**CRM push**~~ Done: HubSpot and Salesforce, and each table has a signed inbound webhook.
4. ~~**An MCP server**~~ Done: Claude and coding agents can read, fill, enrich and run tables at `/mcp`.
5. ~~**Prompt presets for AI columns**~~ Done: six presets filled with your columns, and each cell keeps its last 20 runs and edits.
6. ~~**Credit tracking**~~ Done: each run lists the provider credits it spent, live and when it ends, and each column keeps a total. Each column can also have a credit budget: a run stops once the column has spent it.

Workflows on a canvas, outreach sequencing, ad syncing and website de-anonymization are deliberately left to other
tools: they would turn a focused enrichment tool into a platform.
