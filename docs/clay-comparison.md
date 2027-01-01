# Dust and Clay, product by product

What Clay offers today, and where Dust stands on each part. Clay's side comes from clay.com, its pricing page and
its product pages, read on **29 December 2026**. Clay changes often, and a few of its own pages disagree with
each other (noted below), so check clay.com for anything that matters to a decision. Dust's side was last updated
on **30 December 2026**.

**Legend:** ✅ Dust has it · 🟡 partly · ❌ not yet · ⛔ out of scope on purpose

Switching? [Moving from Clay to Dust](migrate-from-clay.md) is the step-by-step guide.

## Data and enrichment

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Tables** | Spreadsheet where columns enrich rows | All | ✅ Same core idea: import, edit, formula, enrichment, AI and HTTP columns, sort, filter, search, saved views |
| **Find people and companies** | Build a list from scratch: search companies and people by filters (industry, size, location, title) | All | 🟡 *Find people or companies* searches Apollo, People Data Labs, Prospeo, Ocean.io or G2 with your own key (title, industry or keywords, location, headcount, domains) into a new table ready for the waterfalls, also from the CLI and MCP. Lookalike companies through Ocean.io (*Similar to*: companies like the ones you name, by country and headcount). Buying signals through Apollo: technologies in use, roles being hired, a round in the last months. Paid buyer intent from G2 (companies researching your product, its category or its competitors, scored 0 to 100). Five sources, not Clay's dozens; no Bombora-style topic intent |
| **Lookups and deduplication** | Pull values from another table; keep rows unique | All | ✅ Lookup columns by a matching key; find and merge duplicates with a preview of what each merge keeps |
| **Lead scoring** | Score rows from other columns | All | ✅ Weighted rules over any column, explained per cell, updated live |
| **Waterfall enrichment** | Ask providers in order until one answers; pay only for hits | All | ✅ Waterfalls with per-column order, minimum confidence, retries, 30-day cache, per-cell provenance |
| **Data marketplace** | Buy data from its 150 or 200+ providers (Clay's pages give both numbers) with Clay credits | All | ⛔ Dust never resells data. You bring your own keys and pay providers directly |
| **Bring your own API key** | Use your own provider accounts (1 action per run, no data credit) | All | ✅ This is Dust's only model. Keys never reach the browser |
| **Provider coverage** | 150 or 200+ sources (Clay's pages give both numbers), including phone numbers, revenue, tech stack | All | 🟡 3 free sources plus Hunter, Apollo, Prospeo, Findymail, LeadMagic, Enrow, Dropcontact, Lusha, RocketReach, Datagma, PDL, BuiltWith, ZeroBounce, NeverBounce, Bouncer, Kickbox and Companies House: emails, email verification, UK company records (number, status, SIC codes, directors), US and European phone numbers (from LinkedIn, seven sources), revenue, funding, founded year, HQ and full tech stacks. Far fewer sources than Clay |
| **HTTP API integrations** | Call any API from a table | Growth+ | ✅ HTTP request column with templated URL, headers and body, server-side secrets, extract path, and a one-row test |
| **Hashed email enrichment** | Multi-provider enrichment from hashed emails | Growth+ | ✅ *Person from hashed email*: a waterfall over People Data Labs and Apollo for MD5 or SHA-256 hashes, keeping name, title, company and work email |

## AI

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Claygent** | AI web-research agent that returns structured data, with a reasoning trace and a prompt builder with rollback | All | ✅ AI research column: Claude with web search and source citations per cell. Each cell shows the model's reasoning and keeps its last 20 answers, and the column keeps earlier versions of its prompt to go back to |
| **Use AI** | Offline AI tasks (categorise, write copy) | All | ✅ The AI column with web search off, with ready-made presets: summarise, categorise, personalised opener, fit score, seniority, extract from text |
| **AI formulas** | Describe a formula in words and get it written | All | ✅ The formula helper: describe it, see it explained and tried on the first rows, then save it. Also from the CLI and MCP |
| **Account Agents** (beta) | Agents that keep researching every account in a segment, with memory, writing back to the CRM after approval | Launch+ | ✅ An AI column that remembers its last answer and reports what changed, with new answers waiting for approval before they reach the table or a CRM push; run it on an audience with a schedule and CRM sync |
| **Clay's global agent**, **Inbound SDR agent** | Long-running GTM agents | Not stated | ✅ *Ask Dust* works through all 34 of Dust's tools on request, asking before anything that deletes, spends or leaves Dust; *Scheduled tasks* run it on its own every hour, day, weekday or week, with only the steps you allow and a logged report per run. No ready-made inbound SDR persona: you write the instruction |

## Orchestration and automation

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Workflows** | Visual canvas for multi-step plays | All (Free: 100 runs per workflow) | 🟡 No canvas, but **Automations** act on each row once when it comes to match a condition: add it to a campaign, push it to a CRM or post it to a webhook, after any edit, run, import, webhook or CRM sync. Auto-run columns chain the enrichment before it, and a read-only *How rows flow* view shows the whole chain, from where rows come in to where they go out |
| **Functions** | Reusable building blocks | Flex+ | ✅ Saved columns: save an enrichment, AI prompt, HTTP call, formula or lookup once and add it to any table, its inputs matched by name or picked (also over the API and MCP). No multi-step functions: one column each |
| **Webhooks** | Start workflows from incoming webhooks | Growth+ | ✅ A signed webhook URL per table (HMAC with replay protection, or a secret header), upsert on a chosen column, delivery log. Auto-run columns enrich what arrives |
| **Agent plugin: API, CLI, MCP** | Drive Clay from code and coding agents | All | ✅ REST API, the `dust` command-line tool (import, run, export, formulas, Google Sheets; for scripts and cron) and an MCP server with 34 tools (read, write, add and run columns, duplicates, formulas, Google Sheets, warehouse imports, audiences, approvals, automations) |

## Data sync and segments

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Audiences** | Live segments that combine CRM, warehouse, signals and enrichments | Growth+ for syncs | ✅ Audiences: a table that follows the rows of other tables (CRM imports, signals, enriched lists, Sheets), each narrowed by a saved view, merged on Email or Domain and refreshed on its own when a source changes. It can be pushed to a CRM, a campaign, an ad audience (Meta, LinkedIn, Google Ads) or a warehouse like any table. Ad audiences are sent when you push, not kept in sync on their own |
| **CRM sync** (Salesforce, HubSpot, ...) | Enrich and write back to the CRM | Growth+ | 🟡 Import contacts and companies from HubSpot, Salesforce, Pipedrive and Attio with the fields you pick, then push back to HubSpot (contacts, companies), Salesforce (leads, contacts, accounts) Pipedrive (people, organizations) and Attio (people, companies), matched by record ID, email, domain or name. On demand, or on a schedule with *Keep in sync*: pull new and changed records in, push the table out, or both |
| **Data warehouse sync** (Snowflake, BigQuery, Postgres, Databricks, Fivetran) | Two-way warehouse sync | Enterprise | 🟡 Export to Postgres, BigQuery, Snowflake and Databricks (re-exporting updates rows in place), and to any warehouse Fivetran loads, through a Fivetran Webhooks connection (appended, with each row's id and time), import from all four with a read-only SQL query, and Google Sheets in and out, on demand or from cron. An imported table refreshes when asked or hourly, daily or weekly. Not two-way through Fivetran: nothing comes back from it |

## Signals

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Signals** | Job changes, promotions, new hires, company news, social listening, topic intent, custom signals | Launch+ | 🟡 Ready-made signals for job change, new title, headcount growth, new funding, tech-stack change, news, social mentions (LinkedIn, X, Reddit, forums) and topic intent (signs a company is working on a topic you name), plus custom rules on any column. Feed, live toasts and a webhook. Champion tracking: when a job change fires, the person is added at their new company as a new row (same or another table), with the new company's domain and their previous company. Social mentions and topic intent are a web search with Claude per company, not a stream of every post; third-party buyer intent comes from G2 in Find (companies researching your product), not Bombora topics |
| **Website de-anonymization** | Which companies visit your site | Enterprise per the table (the Growth plan card also lists it) | ⛔ Needs a tracking script and a data vendor; not planned |

## Outreach

| Clay product | What it does | Clay plans | Dust |
| --- | --- | --- | --- |
| **Clay Sequencer** | Cold email sequences, inbox and domain buying, AI copy, reply routing | Flex (1,000 leads) and up | ⛔ Dust stops at clean data. Export to your sending tool |
| **Ads** | Sync audiences to LinkedIn, Meta (and Google, per the homepage) | Growth+ | ✅ Send rows to a Meta (Facebook and Instagram) customer-list audience, a LinkedIn Matched Audience or a Google Ads Customer Match list, hashed with SHA-256, with your own credentials |
| **Email campaign integrations** | Push leads to 9 campaign tools | Launch+ | 🟡 Send → Add to a campaign pushes rows to Smartlead, Instantly, Lemlist, Mailshake, a Reply.io or Apollo sequence, a HeyReach LinkedIn campaign (matched by profile URL), a Salesloft cadence or an Outreach sequence (connected by signing in, sent from a mailbox you pick), matched by email, with AI-written copy as custom variables. The other tools take a CSV export or an HTTP column |

## Platform

| Clay | Dust |
| --- | --- |
| Hosted SaaS; data stored by Clay | ⛔ Self-hosted by design: one container, one SQLite file |
| Backups are Clay's to run | ✅ Yours: *Download a backup* in Settings or `dust backup` (from cron) saves a consistent copy of the whole database while Dust runs, admins only |
| Unlimited seats, SSO, SCIM, RBAC, credit budgets on Enterprise | ✅ Unlimited accounts with viewer, editor and admin roles, enforced by the server, and single sign-on with any OpenID Connect provider (Okta, Entra ID, Google Workspace, ...) and SCIM provisioning, plus the shared token for the CLI and MCP; credit budgets per column, an audit log of who did what, and per-table sharing |
| Row limits: Free 200 per table, Launch 50,000 | 50,000 rows per CSV import; no plan limits |
| Free $0 (100 data credits), Flex $50/mo, Launch $167/mo (FAQ says from $185), Growth $446/mo (FAQ says from $495), Enterprise custom | Free and MIT licensed. You pay only the providers you use |

## What this means for Dust's roadmap

Dust covers Clay's core loop and most of what surrounds it: tables, waterfalls, AI research, HTTP columns, CRM
import and push, webhooks, signals, scoring, and a CLI and MCP server for automation, without a platform fee.

Already done, from earlier versions of this list: scheduled re-runs and signals; more providers (phones,
firmographics, funding, tech stacks); CRM push and import; an MCP server and CLI; AI prompt presets, reasoning and
prompt history; credit tracking and budgets; export to Postgres, BigQuery, Snowflake and Google Sheets; audiences (live segments across tables); account agents (AI columns with memory and approval); Ask Dust, an in-app agent over all of Dust's tools.

The gaps that matter most now are the ones behind Clay's most common uses, in this order:

1. ~~**Find people and companies.**~~ Done: search Apollo or People Data Labs by title, industry, location,
   headcount and domains into a new table, with your own key; Dust still never resells data.
2. ~~**Push leads to sending tools.**~~ Done for Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach, Apollo, Salesloft and Outreach: Send → Add to a
   campaign, matched by email, with the AI column's copy as custom variables. Outreach is connected with your own
   OAuth app (sign in from Settings) and sends from a mailbox you pick; sequencing itself stays out of scope.
3. ~~**Champion tracking.**~~ Done: *When they move* on a job-change column adds the person at their new company as
   a new row (or in a chosen table), with the company's domain, so auto-run columns can find their new email.
4. ~~**Automatic CRM sync.**~~ Done: *Keep in sync with a CRM* pulls new and changed records into a table and pushes
   the table back on a schedule (hourly, daily or weekly).

Workflows on a canvas, outreach sequencing, ad syncing and website de-anonymization are deliberately left to other
tools: they would turn a focused enrichment tool into a platform.
