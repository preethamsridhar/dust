<div align="center">

<img alt="Dust: open-source lead enrichment. Your keys, your data, your server." src="docs/images/banner-pixel.gif" width="860">

<p>
  <a href="https://github.com/preethamsridhar/dust/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/preethamsridhar/dust/ci.yml?branch=main&label=CI&logo=github"></a>
  <a href="https://github.com/preethamsridhar/dust/releases"><img alt="Version" src="https://img.shields.io/github/v/tag/preethamsridhar/dust?label=version&color=d9962b"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/license-MIT-1c1917"></a>
  <img alt="Go 1.26" src="https://img.shields.io/badge/server-Go%201.26-00add8?logo=go&logoColor=white">
  <img alt="TypeScript" src="https://img.shields.io/badge/web-TypeScript-3178c6?logo=typescript&logoColor=white">
  <a href="#run-it"><img alt="Docker" src="https://img.shields.io/badge/docker-one%20container-2496ed?logo=docker&logoColor=white"></a>
  <a href="CONTRIBUTING.md"><img alt="PRs welcome" src="https://img.shields.io/badge/PRs-welcome-d9962b"></a>
</p>

<p>
  <a href="#what-is-dust">What it is</a> ·
  <a href="#features">Features</a> ·
  <a href="#how-the-waterfall-works">Waterfall</a> ·
  <a href="#run-it">Run it</a> ·
  <a href="#providers">Providers</a> ·
  <a href="#roadmap">Roadmap</a> ·
  <a href="CONTRIBUTING.md">Contribute</a>
</p>

</div>

<br>

![Dust: a table of eight leads enriched with company name, description and LinkedIn page](docs/images/table.png)

## What is Dust?

**Dust is an open-source, self-hosted alternative to Clay.** It is a spreadsheet where every column can go and
find data for you.

You import a list of people or companies. Then you add columns like *Work email*, *Job title*, *Company
description* or *"Are they hiring for sales?"*, and Dust fills them in, row by row, live:

- **Enrichment columns** ask data providers (Hunter, Apollo, Prospeo, Findymail, LeadMagic, Enrow, Dropcontact, Lusha, RocketReach, Datagma, People Data Labs, BuiltWith, ZeroBounce, NeverBounce, Bouncer, Kickbox, Companies House, and free sources) in a
  **waterfall**: cheapest first, and a paid provider only sees the rows everything before it missed.
- **AI research columns** send a prompt per row to Claude with web search, and return an answer with its sources.
- **HTTP request columns** call any API per row and keep the field you pick.
- **Formula columns** derive values: a domain from a URL, a first name from a full name, or any combination of
  columns.

It runs on your machine or your server as **one Docker container with one SQLite file**. You bring your own API
keys and pay the providers directly, with no platform credits or per-seat fee on top, and your lead lists never
leave your infrastructure.

> **Who it's for:** founders, sales and growth teams, recruiters and researchers who want Clay-style enrichment,
> but need to own their data, control their spend, or just prefer software they can read and change.

## Features

> 🎬 **[Every feature, recorded](demos/README.md)**: a GIF and a video per user scenario.

<table>
<tr>
<td width="50%" valign="top">

### 🌊 Enrichment waterfalls
Pick a recipe (*find work email*, *enrich person*, *enrich company*, *verify email*, *UK company record*...), map its inputs to your
columns, and order the providers. Reorder, disable, and set a minimum confidence per column.

</td>
<td width="50%" valign="top">

### 🔎 See where every value came from
Click any cell for its full trail: each provider that was tried, in order, what it returned, its
confidence, how long it took and the credits it cost. Its history keeps the last 20 runs, re-runs and edits, so
you can see what it said before. Re-run a single cell in one click.

</td>
</tr>
<tr>
<td><img alt="Add an enrichment column: choose a recipe, map inputs, order the waterfall" src="docs/images/waterfall.png"></td>
<td><img alt="Cell details panel showing the value, its source, confidence and the waterfall steps" src="docs/images/provenance.png"></td>
</tr>
<tr>
<td width="50%" valign="top">

### ✨ AI research columns
Write a prompt with `{{Column}}` references, or start from a preset (summarise, categorise, personalised opener,
fit score, seniority, extract from text) filled in with your own columns. Each row gets its own answer from Claude,
with optional web search, adjustable effort, and source links kept with the cell. Each cell keeps the model's
reasoning, and every prompt change is a version you can restore, so you can see which prompt filled which cell.

</td>
<td width="50%" valign="top">

### 🔐 Bring your own keys
Keys come from the Settings page or environment variables. They never reach the browser and are only sent to the
provider they belong to. Free sources work with no keys at all.

</td>
</tr>
<tr>
<td><img alt="Add an AI research column with a prompt referencing other columns" src="docs/images/ai-column.png"></td>
<td><img alt="Settings page listing each provider with its key status" src="docs/images/settings.png"></td>
</tr>
</table>

<table>
<tr>
<td width="50%" valign="top">

### 🔌 Call any API
The **HTTP request** column calls any API once per row. Put `{{Column}}` values in the URL, headers or body, keep
one field with a path like `data.company.name`, and try it on one row before saving. API keys go in as
`{{secret:NAME}}` and are filled in on the server from `DUST_SECRET_NAME`, so they never sit in the table.

</td>
<td width="50%"><img alt="HTTP request column editor calling GitHub's API with the Company column, showing a test result of 105 public repos" src="docs/images/http-column.png"></td>
</tr>
</table>

<table>
<tr>
<td width="50%"><img alt="Column editor with 'Re-run on a schedule' set to Every day, noting it's up to 8 API calls each time" src="docs/images/schedule.png"></td>
<td width="50%" valign="top">

### 🔁 Keep data fresh
Set any enrichment, AI or HTTP column to **re-run every hour, day or week**. When a value changes, Dust keeps
what it was and when it changed: a blue dot marks the cell, and the filter **changed in the last 7 days** finds
every job change, new headcount or new funding round. A re-run that fails keeps the old value, values typed in by
hand are never touched, and a server that was off catches up once when it starts.

</td>
</tr>
</table>

### 🎯 Run conditions: spend only where it counts
Give any enrichment, AI or HTTP column a condition such as **Employees > 50 and Email is empty**, or several
rules where any one may match. The column then runs only on matching rows, whether you run it by hand, it runs
automatically or on a schedule; the rest are skipped for free, and the run says how many. When a value the
condition reads changes, auto-run fills the rows that now match without re-running the ones already filled.
Agents can set one too (`add_column` takes `only_when`).

### 🔗 Lookup columns
Pull a value from another table: for each row, Dust finds the rows of the other table whose column matches this
row's (case and surrounding spaces ignored) and shows the first value, every distinct value, or how many rows
match. Lookups are free and run like enrichments, so they can run automatically when the key changes, on a
schedule (to catch changes in the other table) or only on rows that match a run condition. 5,000 rows look up
in a 5,000-row table in about 0.4 s. A column or table a lookup reads can't be deleted from under it.

### 🧹 Find and merge duplicates
Pick the columns that identify a row (an email, a website, a first and last name) and Dust lists the rows that
match on all of them, ignoring case, extra spaces, `www.` and URL paths, so `acme.io` and
`https://www.acme.io/about` are the same company. Each group shows the row it keeps, how many of its empty cells the
others will fill, and any value it would drop because two rows disagree. Untick the groups to leave alone, then
merge: the kept row is filled in, the others are deleted, all in one transaction. Also `dust dedupe <table> --by
Email [--merge]` and the MCP tools `find_duplicates` and `merge_duplicates`. 1,000 groups among 10,000 rows are
found in well under a second and merged in under one.

### 🏆 Lead scores, explained cell by cell
A lead score is a formula column made of rules: *Employees > 1000* is worth 30 points, *Title contains VP* 20,
*Email is empty* -10. Each row's score is the sum of the rules it passes, and clicking a cell shows which ones
counted. Scores update the moment a cell they read changes, sort as numbers, can drive a run condition (enrich
only the leads that score 40 or more), and cost nothing. Up to 30 rules a score; 10,000 rows score in about
0.3 s. Over MCP, `add_column` takes `{type: formula, formula: {op: score, rules: [{column, test, value, points}]}}`.

### 🪄 Describe a formula, and Claude writes it
In the column dialog, pick *Formula* and type what you want (*full name*, *the domain of their email*, *score VPs
at companies over 500 people higher*) and press *Write it*. Claude writes the formula with your Anthropic key,
then Dust checks it exactly as it would a formula you wrote (every column it names must exist; anything wrong goes
back to Claude once, with what was wrong) and shows what it gives on your first rows. *Use this formula* fills the
form; nothing is saved until you add the column. API: `POST /api/tables/{id}/formula/suggest {description}`; also
`dust formula Leads "their full name" --add "Full name"` and the MCP tool `suggest_formula`.

<p align="center"><img alt="Typing &quot;the company domain from their website&quot; and &quot;score VPs at big companies higher&quot;: Claude writes each formula, Dust shows its values on the first rows, the columns are added, and a score explains itself" src="demos/gifs/formula-helper.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/formula-helper.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

### 📚 Saved columns: set a column up once, use it in every table
A waterfall you tuned, an AI prompt that writes good openers, an HTTP call to your own API, a lead score: open the
column's menu and pick **Save for other tables**. In any table, **Add column → Saved** adds it again. The columns
it reads are found by name; where a table calls them something else (*Job title* rather than *Title*), you pick the
column, and prompts and templates follow the pick. Everything else comes along: providers, prompt, model, run
condition, auto-run, schedule and budget. Saving under the same name replaces the saved one; columns already added
stay as they are. API: `POST /api/tables/{id}/columns/{col}/save`, `GET /api/saved-columns`,
`POST /api/tables/{id}/saved-columns/{saved} {inputs}`; MCP tools `save_column`, `list_saved_columns` and
`add_saved_column`.

<p align="center"><img alt="A lead score saved from the Q1 VPs table with Save for other tables; in Inbound leads, Add column, Saved, the score picked, Title mapped to Job title, and every row scored" src="demos/gifs/saved-columns.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/saved-columns.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

### 👥 Audiences: live segments across your tables

**New audience** makes a table that keeps itself in step with the rows of other tables: your HubSpot import narrowed
to its *Leads* saved view, say, plus everyone a signal flagged, merged on Email. Rows that match come in, rows that stop
matching leave, and the first source's values win where two disagree. It refreshes on its own a moment after a source
changes (and on **Refresh**); columns you add to it, like an enrichment or a score, keep their values for rows that
stay. Because it is an ordinary table, it can be pushed to a CRM, kept in sync, sent to a campaign or exported. Agents
use `create_audience` and `refresh_audience`; scripts `POST /api/audiences`.

<p align="center"><img alt="New audience from HubSpot contacts narrowed by its Leads view and Job changes, matched on Email; the Hot leads table shows where its rows come from; a new lead appears a moment later, and a lead who became a customer drops out" src="demos/gifs/audiences.gif" width="860"></p>
<p align="center"><sub>An audience following its sources. <a href="demos/videos/audiences.webm">Full-quality video</a></sub></p>

### 🕵️ Account agents: research that remembers, changes you approve

Two options on an AI column turn it into an agent that keeps watch over a list of accounts. **Remember what it
found** shows each re-run the cell's last answer and when it was found, and asks what changed: an answer of NO
CHANGE keeps the cell, its sources and its history as they are, so a weekly re-run only touches what really moved.
**Ask before changing a value** keeps new answers beside the value as proposals: the cell shows *to review*, a bar
counts what's waiting, and **Review** lists each change with the current value, the new one and its sources, to
approve or reject one by one or all at once. Nothing unapproved reaches formulas, auto-run columns, signals or a CRM
push. Point it at an audience, give it a schedule and keep the table in sync with your CRM, and approved findings
flow back to HubSpot or Salesforce. API: `"memory": true` and `"approve": true` on an AI column,
`GET /api/tables/{id}/proposals` and `POST /api/tables/{id}/proposals {action, cells?, columnId?}`; MCP
`add_column` (`ai.memory`, `ai.approve`), `list_proposals` and `review_proposals`.

<p align="center"><img alt="An Accounts table gets a News column that remembers and asks first; three changes wait for review; approving them fills the cells; a weekly re-run finds news at two companies and nothing new at the third" src="demos/gifs/agents.gif" width="860"></p>
<p align="center"><sub>An account agent: what changed, waiting for approval. <a href="demos/videos/agents.webm">Full-quality video</a></sub></p>

### #️⃣ Person from hashed email

Ad platforms, CDPs and site pixels hand you SHA-256 or MD5 hashes of email addresses, not the addresses.
**Person from hashed email** (an enrichment) asks People Data Labs, then Apollo, who is behind each one, with your
own keys: the column shows the field you pick (the work email, say) and each cell keeps the rest, the person's name,
title, company and LinkedIn, under *Also found*. Hashes can be upper or lower case, with or without an `md5:` or
`sha256:` prefix; anything that isn't a hash fails before any request, so it costs nothing.

<p align="center"><img alt="Site visitors with hashed emails get a Who column; three of four are found, by PDL and Apollo, and the cell panel shows name, title and company" src="demos/gifs/hashed-email.gif" width="860"></p>
<p align="center"><sub>Who is behind a hashed email. <a href="demos/videos/hashed-email.webm">Full-quality video</a></sub></p>

### 🔭 Find people and companies

No list yet? **Find people or companies** (sidebar) builds one. Search by job title, industry or keywords,
location, headcount or company domain, and Dust asks a data provider you have a key for (Apollo, People Data
Labs or Prospeo) and puts what it finds in a new table. People come with first and last name, title, company, company domain,
email, LinkedIn URL and location, which are exactly the inputs the email and person waterfalls take, so the next
step is just adding a column. The dialog says what a search costs before you run it: Apollo's people search is
free and each person revealed costs 1 credit, its company search costs 1 credit per 100 companies, and People Data
Labs charges 1 credit per record. Prospeo charges 1 credit per page of up to 25 (a page seen again within 30 days is
free), and its results carry no email: the email waterfall finds them. Prospeo only takes its own place names, which
have commas in them ("Austin, Texas, United States"), so separate places with semicolons; Prospeo says which name
it doesn't know.

**Lookalike companies.** Name a few companies you already sell well to under **Similar to (lookalikes)** and
[Ocean.io](https://app.ocean.io/docs/) finds more companies like them, narrowed by country (two-letter codes such as
`us`, `de`, `gb`) and headcount. Ocean.io finds companies only, costs 0.2 Ocean.io credits per company found, and is
the only source here that finds lookalikes: a search with *Similar to* and no source picked goes to it. Add its key
under **Settings → Find (search only)** or as `OCEAN_API_KEY`. Also `dust find companies --similar-to attio.com
--location us` and `similar_to` in the MCP tool `find_prospects`.

**Buying signals.** With Apollo, the dialog adds **Buying signals**: the tools a company uses now (*Uses*:
Salesforce, HubSpot), the job titles in its open postings (*Hiring for*: SDR), and whether it **raised a round**
in the last 3, 6, 12 or 24 months. A people search can use the first (people whose company uses Salesforce).
Values within one are alternatives; every one you fill must match. A search with any of them and no source picked
goes to Apollo, the only one here that filters on them. Also `dust find companies --technology Salesforce --hiring
SDR --funded-since 2026-06-30`, and `technologies`, `hiring` and `funded_since` in `find_prospects`.

<p align="center"><img alt="Find companies in Texas that use Salesforce, are hiring SDRs and raised in the last 6 months: one company, Acme" src="demos/gifs/buying-signals.gif" width="860"></p>
<p align="center"><sub><a href="demos/videos/buying-signals.webm">Full-quality video</a></sub></p>

**Buyer intent from G2.** With a [G2 Buyer Intent](https://documentation.g2.com/docs/buyer-intent) plan, pick
**G2** under *Search with* and name your product (its slug, or its g2.com link): Dust finds the companies researching
it, its category or its competitors on G2, Capterra, GetApp and Software Advice, highest intent score first. Narrow
by the lowest intent score (0 to 100, from the last 7 days), how recent the activity is (7 to 90 days) and domains.
Each row has the company, its domain, intent score, activity, when it was last seen, country, industry and size,
ready for the waterfalls. It spends no credits: it is part of the G2 plan. Add a token with the `buyer_intent.read`
scope (from [my.g2.com/developers](https://my.g2.com/developers)) under **Settings → Find (search only)** or as
`G2_API_TOKEN`. Also `dust find companies --g2-product your-product --min-intent 70` and `intent_product`,
`min_intent` and `active_days` in `find_prospects`.

<p align="center"><img alt="Find with G2: companies researching the product dust-crm with intent 70 or more, Acme at 92 and Umbrella at 81, with their activity and when they were last seen" src="demos/gifs/g2-intent.gif" width="860"></p>
<p align="center"><sub><a href="demos/videos/g2-intent.webm">Full-quality video</a></sub></p>

Rate limits are retried, but a request that costs credits is never sent twice;
if a provider fails part-way the rows already paid for are kept, and a search finishes even if you close the tab.
Dust never resells data: you search with your own account.
API: `POST /api/tables/find {provider, kind, filters, limit, name?}`; also `dust find people --title "VP Sales"
--location Texas` and the MCP tool `find_prospects`.

<p align="center"><img alt="The Find people or companies dialog searching Apollo for VP Sales in Texas, with the cost shown; a new table of people appears, then a company search for software companies in Texas" src="demos/gifs/find.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/find.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

### 📗 Google Sheets in and out
*Import from Google Sheets* (sidebar) turns a tab into a table: paste the sheet's link, and its first row becomes the
column names. A sheet shared with *anyone with the link* needs no setup at all. For private sheets and for writing,
add a Google service account: create one in Google Cloud, enable the Google Sheets API on its project, add a JSON key,
and paste the file in Settings (or set `DUST_GOOGLE_SERVICE_ACCOUNT`). Share the sheet with the service account's
address, and *Send → Export to Google Sheets* writes the table into a tab: created if it doesn't exist, replaced if it
does, values kept as text so nothing turns into a formula. Dust remembers the sheet and tab for the next export.
API: `POST /api/tables/import/sheets {url, tab?, name?}` and `POST /api/tables/{id}/sheets/export {url?, tab?}`; also
`dust import-sheet <link>`, `dust export-sheet <table> --url <link>` and the MCP tools `import_google_sheet` and
`export_to_google_sheet`.

<p align="center"><img alt="A sheet of leads imported from its link, then the scored table exported into a new tab of the sheet, Domain and Score columns included" src="demos/gifs/google-sheets.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/google-sheets.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

### 🔔 Signals: know when something changes

Pick a ready-made signal (**job change**, **new title**, **headcount growth**, **new funding round**, **tech stack
change**, **in the news**, **social mentions** or **topic intent**) and Dust adds a column that re-checks every row on a schedule. When a value changes
the way the rule says, the signal shows up in the **Signals** feed, as a live toast, and is POSTed to your webhook
(a Slack incoming webhook works as is). The first run is the baseline, so you're only told about real changes.
Any enrichment, AI or HTTP column can have a signal rule: *the value changes*, or *the number goes up or down by at
least N%*. **Refresh now** in a column's menu runs a check on the spot.

**Social listening and topic intent.** *Social mentions* asks Claude, with web search, every day for the most
notable post from the last week about each company on LinkedIn, X, Reddit, Hacker News or a forum. *Topic intent*
asks you for a topic (say, *warehouse automation*) and checks each company every week for signs from the last 30
days that it is working on it: job posts, blog posts, talks, case studies, or its leaders posting about it. Each
answer is one line with its source link, and a new one fires the signal. Both are ordinary AI columns, so you can
edit the prompt.

**Champion tracking.** On a job-change column, set *When they move* to add the person at their new company: when
the check finds they moved, a new row gets their name, LinkedIn URL, new company and its domain, with the old company
under *Previous company*, in the same table or one you pick. Their old work email stays behind, so an auto-run email
column finds the new one. Each move is added once. Over MCP, `add_column` takes `signal: "changed"` and
`champions: "this table"` or a table name.

<table>
<tr>
<td width="50%"><img alt="Add column dialog showing the ready-made signals: job change, new title, headcount growth, new funding round, tech stack change, in the news (plus social mentions and topic intent)" src="docs/images/signal-presets.png"></td>
<td width="50%"><img alt="Signals feed listing two changes found by a re-run, each with the person, the column and the old and new value" src="docs/images/signals-feed.png"></td>
</tr>
</table>

### ⚡ Automations: act on a row when it comes to match

**Automations** (in a table's header) turn a table into a play: *when Score > 70, add the lead to the Smartlead
campaign*, *when Stage is Customer, push the company to HubSpot*, *when Funding is not empty, post it to Slack*. Each
row is acted on once, the first time it matches, whatever changed it: an edit, an enrichment run, an import, a row
POSTed to the table's webhook or a CRM sync. Rows that already match when you make it are left alone, unless you
tick *Also act on the rows that match now*.

- **Add to a campaign** keeps adding to the campaign of the table's last *Add to a campaign*, with the same fields
  and custom variables, in any sending tool Dust supports.
- **Push to a CRM** uses the field mapping (and write-back) of the table's last push to that HubSpot, Salesforce,
  Pipedrive or Attio object.
- **Post to a webhook** sends the rows as JSON with a `text` line, so a Slack, Teams, Zapier or n8n webhook works as
  is. Private and local addresses are refused. A webhook that's down is tried again; after 10 failures in a row the
  automation turns itself off and says why in its log.

Above the list, **How rows flow** shows the table's whole play at a glance: where rows come in (its webhook, a CRM
sync, a warehouse refresh, an audience's sources), the columns that fill themselves in (auto-run and scheduled
columns with their run conditions, formulas, lookups) and where rows go out (automations, a CRM sync push).

Each automation shows how many rows it acted on and its last run, with a log of the last 50. It reuses the run
condition rules, so numbers like 1,200 compare as numbers. Over MCP, `automate` makes one and `list_automations`
lists them; `dust automations` lists them from a script, and turns one on or off.

### 📤 Import from and push to HubSpot, Salesforce, Pipedrive or Attio

**Import from CRM** in the left menu reads HubSpot contacts or companies, or Salesforce leads, contacts or accounts,
into a new table: pick the fields (the usual ones start ticked) and how many records, up to 10,000. Each row keeps
its record ID, so when you push the enriched rows back they update those same records, even a company whose domain
changed. Salesforce imports the newest records first and leaves out converted leads. Over the API:
`POST /api/crm/hubspot/contacts/import` with `{"fields": ["email", "jobtitle"], "limit": 500, "name": "…"}`.

**Send → Push to HubSpot** or **Push to Salesforce** sends the table's rows (or just the selected or filtered ones) to
your CRM: HubSpot **contacts** or **companies**, Salesforce **leads**, **contacts** or **accounts**. Columns are matched
to CRM fields by name, and you can change any of them. People are matched by email and companies by domain, so
existing records are updated and new ones created. Pushing again updates the same records. Each row's record ID can
be saved in a column. Empty cells are left out, so a push never clears anything in the CRM. Rows the CRM rejects
(a Salesforce duplicate rule, say) are listed with the reason, and the rest still go through.

**HubSpot:** create a **service key** (*Development → Keys → Service keys*) with the scopes
`crm.objects.contacts.write`, `crm.objects.companies.write`, `crm.schemas.contacts.read` and
`crm.schemas.companies.read` (and `crm.objects.contacts.read`, `crm.objects.companies.read` to import), then paste it in Settings or set `HUBSPOT_ACCESS_TOKEN`.

**Salesforce:** in Setup → **External Client Apps Manager**, create an app with OAuth on, the `api` scope and
**Enable Client Credentials Flow**, and in its policies pick a **Run As** user who can edit leads, contacts and
accounts. Paste your My Domain URL, the consumer key and the consumer secret in Settings (or set
`SALESFORCE_DOMAIN`, `SALESFORCE_CLIENT_ID` and `SALESFORCE_CLIENT_SECRET`). Dust only offers the fields that user
can write, and says which ones Salesforce needs to create a record (a Lead needs Last Name and Company). Converted
leads are left alone, because Salesforce won't update them.

**Pipedrive:** copy your personal API token (*Personal preferences → API*) into Settings, or set
`PIPEDRIVE_API_TOKEN`. **Send → Push to Pipedrive** writes **people** (matched by exact email) or **organizations**
(matched by exact name); new people are created with their email and phone, and an existing person's emails and
phones are left as Pipedrive has them. Custom fields that take text, numbers or dates are offered by their label.
Pipedrive has no batch write, so a push makes one request a row; **Import from CRM** reads people or organizations,
500 a page. Pushes and imports act as you.

**Attio:** create an access token in *Workspace settings → Developers* with the `record_permission:read-write` and
`object_configuration:read` scopes, and paste it in Settings, or set `ATTIO_API_TOKEN`. **Send → Push to Attio** writes
**people** (matched by email) or **companies** (matched by domain) through Attio's own upsert; lists such as email
addresses, phone numbers and domains are added to, never replaced. First and last name columns become one Attio name.
Attributes that take text, numbers, dates, checkboxes, emails, phone numbers or domains are offered by their title;
selects and links to other records are left out. **Import from CRM** reads people or companies, 500 a page.

<table>
<tr>
<td width="50%"><img alt="Push to HubSpot dialog: Contacts selected, each column matched to a HubSpot property such as First name to firstname and Title to jobtitle" src="docs/images/hubspot-mapping.png"></td>
<td width="50%"><img alt="Push to Salesforce dialog: Leads selected, each column matched to a Salesforce field such as First name to FirstName and Company to Company" src="docs/images/salesforce-mapping.png"></td>
</tr>
<tr>
<td width="50%"><img alt="Push result: 5 created, 1 skipped, with the skipped row listed as having no email" src="docs/images/hubspot-result.png"></td>
<td width="50%"></td>
</tr>
</table>

**Keep in sync.** *Send → Keep in sync with a CRM* runs on a schedule (every hour, day or week) so a table and a
HubSpot or Salesforce object stay in step without importing or pushing by hand. **Pull** reads the CRM's records
into a table imported from it, matched by its record ID column: new records become rows, so auto-run columns enrich
them as they arrive, and changed values are updated; a blank never clears a cell. **Push** sends the table with the
column mapping saved by its last push. **Sync now** runs it on the spot, and each run says what it did. Also
`PUT /api/tables/{id}/crm-sync`, `dust sync` and the MCP tool `sync_with_crm`.

### 📨 Add leads to Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach, Apollo, Outreach, or a Meta, LinkedIn or Google Ads audience

Enriched a list and wrote an opener per lead with an AI column? **Send → Add to a campaign** hands the rows to
your sending tool. Pick Smartlead, Instantly, Lemlist, Reply.io or Mailshake (your own API key, in Settings) and one of your
campaigns (a sequence, in Reply.io);
Dust guesses which columns are the email, name, company, title, website and LinkedIn URL from their names, and you
can fill the campaign's own template variables (an `opener`, say) from any column. Leads are matched by email:
each address is sent once, rows without a usable email are left out, and people already in one of your campaigns
are left alone, so pushing the same table twice never emails anyone twice. It runs in the background, for all
rows, the rows in view or the ones selected, and a toast says what happened: added, already there, refused (an
invalid email or a blocked address) or left out. API: `GET /api/sending/{tool}/campaigns`,
`POST /api/tables/{id}/send`; also `dust send` and the MCP tools `list_campaigns` and `send_to_campaign`.

Reply.io creates the leads as contacts and enrolls them in the sequence, 100 at a time. It needs a first name for
every lead, and a person Reply.io already has is left as they are and not enrolled again, since they may be in
another of your sequences. Custom variables fill the Reply.io custom fields with the same names.

**Mailshake** adds the leads as recipients, 100 at a time, and Dust waits for each import to finish (Mailshake
works through them in the background) so the toast can say who was already in the campaign, who had unsubscribed
and who was past the account's recipient limit. Mailshake only checks the campaign you picked, not your other
campaigns. Archived campaigns aren't offered. The company goes in as the account, the title, website and custom
variables as Mailshake text fields (up to 30 per recipient).

**HeyReach** takes leads to LinkedIn. It matches people on their LinkedIn profile URL instead of their email, so a
row needs that column (the email is passed along when there is one), and each push goes out from one of your
LinkedIn accounts in HeyReach (the only one that can send is picked for you). Paused and finished campaigns are not
woken up by a push. HeyReach reports counts, not names: someone it updated was already there.

**Apollo** sequences use the Apollo key you already gave Dust to find and enrich people (Settings shows it once).
Leads are found or created as Apollo contacts by email, 100 at a time, without overwriting a contact Apollo already
has, then added to the sequence from one of your Apollo mailboxes. Apollo skips anyone already in this sequence or
active or finished in another one, and those count as already there. Apollo sequences read Apollo's own contact
fields, so no custom variables are sent.

**Salesloft** cadences: paste an API key (Salesloft -> Your Applications -> API Keys, `SALESLOFT_API_KEY`); it acts as
the user who made it, so Dust lists the cadences that user sees (archived ones are left out) and adds people as them.
Each lead is looked up by email, 100 at a time, and created as a person only if Salesloft doesn't have it (an existing
person is never overwritten), then added to the cadence; someone already on it counts as already there. Custom
variables fill the person's Salesloft custom fields, by name, for people Dust creates. Salesloft allows 600 requests a
minute per team and Dust waits out a rate limit, so a large push takes a few minutes.

**Meta ads** (Facebook and Instagram): pick one of your customer-list audiences, and the rows go into it as people to
advertise to. Make a system user in Meta Business Settings with access to your ad accounts, give its token the
`ads_management` permission, and paste it as the Meta access token in Settings (`META_ACCESS_TOKEN`). Dust lists the
customer-list audiences of every ad account the token reaches (lookalikes and website audiences take no uploads).
People are matched by email, first and last name, each normalized and hashed with SHA-256 in Dust, so no address
leaves in the clear; up to 10,000 go in one request, all in one upload session. Meta takes up to 24 hours to update
the audience and only says roughly how many rows it couldn't use. Accept Meta's Custom Audience terms for the ad
account first (Ads Manager, Audiences): Dust says so if they aren't.

**LinkedIn Ads** (Matched Audiences) works the same way, into a contact-list audience in any ad account the token
reaches. The token needs the `rw_dmp_segments` and `r_ads` scopes, and LinkedIn grants `rw_dmp_segments` only to apps
it has approved for Matched Audiences, so apply for that first; paste the token in Settings (`LINKEDIN_ADS_TOKEN`), from
an account with a role above viewer. Emails go as SHA-256 hashes (lower case, no whitespace), with first and last name,
title and company to help matching, up to 5,000 to a request; LinkedIn answers for each person, so a refusal is named.
List uploads and company lists can't take people this way and aren't offered.

**Google Ads** (Customer Match) goes through Google's Data Manager API, which Google now points Customer Match uploads
to (since April 2026 the Google Ads API turns away accounts that weren't already uploading). Dust uploads with the Google
service account it uses for Sheets: add the service account's email as a user of the Google Ads account, turn on the Data
Manager API in its Google Cloud project, and enter the Google Ads account id in Settings (`GOOGLE_ADS_ACCOUNT_ID`; several,
separated by commas, are fine). Open customer lists that take contact information are offered. Emails go as SHA-256 hashes,
normalized as Google asks (for Gmail addresses, without dots or a +tag), up to 10,000 to a request. Google doesn't say who
matched, so the outcome says how many were sent; sending accepts Google's Customer Match terms, and no consent signal is
sent, so people in the EEA aren't matched until Google has their consent another way.

**Outreach** has no API keys: you connect it by signing in. Register an app in
[Outreach's developer portal](https://developers.outreach.io/) with the redirect URI that Settings shows
(`<your Dust URL>/api/oauth/outreach/callback`; behind a proxy, set `DUST_PUBLIC_URL`), put its client ID and
secret in Settings (or `OUTREACH_CLIENT_ID` and `OUTREACH_CLIENT_SECRET`), and click **Connect Outreach**. The
tokens stay on your server and refresh themselves. Then pick a sequence and the mailbox it sends from; each lead is
found by email or created as a prospect and added to the sequence, and people already in it are left alone.
Columns fill Outreach's own custom fields, so name the variables `custom1` to `custom150` and use those in
your templates; a prospect already in Outreach gets its mapped custom fields updated.

<p align="center"><img alt="Send, Add to a campaign: Smartlead picked, the Q1 VP outreach campaign chosen, the lead fields guessed from the columns and an opener variable mapped; the toast says how many leads were added" src="demos/gifs/send.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/send.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

<p align="center"><img alt="Settings, Connect Outreach signs in and comes back connected; Send, Add to a campaign with Outreach, the Q1 VP outreach sequence and a mailbox picked and the AI opener mapped to custom1; the toast says 3 leads were added and 1 was already in a sequence" src="demos/gifs/outreach.gif" width="860"></p>
<p align="center"><sub>Outreach, connected by signing in. <a href="demos/videos/outreach.webm">Full-quality video</a></sub></p>

### 🐘 Export to Postgres

**Send → Export to Postgres** copies a table into a table in your own Postgres: one text column per column, keyed by
`dust_row_id`, with `dust_exported_at`. Export again (it remembers where) and the Postgres table is brought up to
date in one transaction: changed rows updated, new rows and columns added, deleted rows removed. Columns you add on
the Postgres side are left alone, and Dust won't write into a table it didn't make. Paste a connection URL in
Settings or set `DUST_POSTGRES_URL`; only the user, host and database are ever shown again. From scripts:
`dust export-pg "Q3 leads" --to crm.leads`.

**Import from a warehouse** (sidebar, source Postgres) goes the other way: one SQL query against the same connection becomes a new
table, each result column a column, values as Postgres prints them. The query runs in a read-only transaction with a
60-second limit, so it can only read; a write, a second statement or more than 50,000 rows is refused with a message
saying what to change. From scripts: `dust import-pg "SELECT name, domain FROM accounts" --name Accounts`; for
agents, the MCP tool `import_from_postgres`.

### 🏬 Export to BigQuery

**Send → Export to BigQuery** does the same into BigQuery, with the Google service account key Google Sheets already
uses: one STRING column per column, keyed by `dust_row_id`, in `dataset.table` (`dust.<table name>` by default)
or `project.dataset.table`. The dataset and table are made if missing. Rows are loaded into a short-lived staging
table, which BigQuery doesn't charge for, then one `MERGE` updates changed rows, adds new ones and removes deleted
ones; new columns are added and columns added on the BigQuery side are left alone. Give the service account the
**BigQuery Data Editor** and **BigQuery Job User** roles on the project. From scripts:
`dust export-bq "Q3 leads" --to sales.leads`.

**Import from a warehouse** with source BigQuery goes the other way: one GoogleSQL query, run in the service
account's project, becomes a new table. A dry run checks it first and only a `SELECT` runs; timestamps come back in
RFC 3339, repeated values joined with ", ", records as JSON. The query is billed to the project by bytes scanned;
reading needs **BigQuery Data Viewer** and **BigQuery Job User**. From scripts:
`` dust import-bq "SELECT name, domain FROM `sales.accounts`" ``; for agents, the MCP tool `import_from_bigquery`.

### ❄️ Export to Snowflake

**Send → Export to Snowflake** does the same into Snowflake through its SQL API, signed in with key-pair
authentication: no driver, and no password stored. In Settings, give the connection
(`snowflake://USER@ACCOUNT/DATABASE?warehouse=WH`, `role=` optional) and an unencrypted RSA private key; Settings
then shows the one `ALTER USER … SET RSA_PUBLIC_KEY` statement an admin runs, and the key's fingerprint. Tables go
to `SCHEMA.TABLE` (`DUST.<TABLE NAME>` by default) or `DATABASE.SCHEMA.TABLE`, with upper-case names so they're
queried without quotes: one VARCHAR column per column, keyed by `DUST_ROW_ID`. Rows are loaded into a transient
staging table, then one transaction merges in new and changed rows (unchanged ones aren't rewritten) and deletes
the ones gone from Dust. The role needs USAGE on the warehouse and database and CREATE SCHEMA (or CREATE TABLE on the
schema). From scripts: `dust export-snowflake "Q3 leads" --to SALES.LEADS`.

**Import from a warehouse** with source Snowflake goes the other way: one query, run as the connection's user on its
warehouse, becomes a new table. Dust first compiles it as `SELECT * FROM (your query)` with `EXPLAIN`, which runs
nothing and which only a query can be, so a statement that would change anything never runs. Dates and timestamps
come back in RFC 3339. From scripts: `dust import-snowflake "SELECT NAME, DOMAIN FROM SALES.ACCOUNTS"`; for agents,
the MCP tool `import_from_snowflake`.

**Refresh** keeps an imported table up to date. A table made from a warehouse query remembers the query and the
column that tells its rows apart (the first whose values are all there and all different; pick another in the
dialog). The table header's **Refresh** runs the query again: new rows are added (so auto-run columns enrich them),
changed values are updated and new result columns added. Rows the query no longer returns stay, and a blank never
clears a cell. Set it to run every hour, day or week, and Dust refreshes on its own. From scripts: `dust refresh
"Accounts"`; for agents, the MCP tool `refresh_import`.

<p align="center"><img alt="Settings with a Snowflake connection and the ALTER USER statement Dust writes; Send, Export to Snowflake; the stand-in warehouse shows the rows; after a change, dust export-snowflake updates the row in place and removes the deleted one" src="demos/gifs/snowflake.gif" width="860"></p>
<p align="center"><sub>Recorded against a stand-in warehouse. <a href="demos/videos/snowflake.webm">Full-quality video</a></sub></p>

### 🧱 Export to Databricks

**Send → Export to Databricks** copies a table into a Delta table through a SQL warehouse's Statement Execution API,
with a personal access token (or a service principal's): no driver, no cluster. In Settings, paste the warehouse's
Server hostname and HTTP path as `https://HOST/sql/1.0/warehouses/ID?catalog=main` (`DUST_DATABRICKS_URL`) and the
token (`DUST_DATABRICKS_TOKEN`). The token's user needs CAN USE on the warehouse, USE CATALOG on the catalog, and
CREATE SCHEMA on it (or USE SCHEMA and CREATE TABLE on the schema). Each Dust column becomes a STRING column, keyed by
`dust_row_id`, with `dust_exported_at`. Exporting again stages the rows and runs one MERGE: changed rows are updated,
new ones inserted and rows deleted in Dust removed, so a reader never sees half an export; columns you add in
Databricks are left alone. From scripts: `dust export-databricks "Q3 leads" --to sales.leads`.

**Import from a warehouse** with source Databricks goes the other way: one query, run on the same warehouse as the
token's user, becomes a new table, and **Refresh** runs it again (when asked, or hourly, daily or weekly). It is
compiled first as `EXPLAIN SELECT * FROM (query)`, which runs nothing and which only a query can be, so a statement
that would change anything never runs. At most 50,000 rows. From scripts:
`dust import-databricks "SELECT name, domain FROM main.sales.accounts"`; for agents, the MCP tool
`import_from_databricks`.

<p align="center"><img alt="Settings with a Databricks connection and token; Send, Export to Databricks; the stand-in warehouse shows the rows keyed by dust_row_id; after a change, dust export-databricks updates the row in place and removes the deleted one" src="demos/gifs/databricks.gif" width="860"></p>
<p align="center"><sub>Recorded against a stand-in warehouse. <a href="demos/videos/databricks.webm">Full-quality video</a></sub></p>

### 🚚 Send to Fivetran

If Fivetran already loads your warehouse, send a table there through a Fivetran
[Webhooks connection](https://fivetran.com/docs/connectors/events/webhooks): **Send → Send to Fivetran**, paste the
connection's webhook URL (`https://webhooks.fivetran.com/webhooks/<id>`), and the header and secret if it uses Token
Based authentication. Every row goes as one JSON object, column names as keys, in batches of 500; Fivetran loads them
into its destination (Redshift, Snowflake, BigQuery, Databricks and the rest) on its next sync. Use the connection's
*Unpacked* format to get one warehouse column per Dust column. Fivetran only appends, so each row also carries
`_dust_row_id`, `_dust_table` and `_dust_exported_at`: keep the latest copy of each `_dust_row_id`. The URL and header
are remembered for the table; the secret stays on the server. From scripts:
`dust export-fivetran "Q3 leads" --url https://webhooks.fivetran.com/webhooks/<id>`, then just
`dust export-fivetran "Q3 leads"`.

<p align="center"><img alt="Send, Send to Fivetran: the webhook URL and a secret header; the stand-in shows the five rows it got, each with _dust_row_id and _dust_exported_at; then dust export-fivetran sends again from a terminal" src="demos/gifs/fivetran.gif" width="860"></p>
<p align="center"><sub>Recorded against a stand-in Fivetran. <a href="demos/videos/fivetran.webm">Full-quality video</a></sub></p>

### 🧑‍🤝‍🧑 Team accounts: viewers, editors and admins

Share one Dust with your team. Open **People** in the left menu and add the first account, an admin; from then on
everyone signs in with an email and password, and the admin adds people with a role:

| Role | Can |
| --- | --- |
| **Viewer** | See every table, sort and search it, and export it as CSV. Nothing that changes data, runs a column or uses Ask Dust is offered, and the server refuses it. |
| **Editor** | Also edit and run tables, which spends provider credits. |
| **Admin** | Also change settings and API keys, and add, remove or change the role of people. |

Passwords are hashed with PBKDF2-SHA256 (600,000 rounds) and sessions are stored only as a hash; a session lasts 14
days, a new password signs that person out everywhere else, and five wrong passwords lock an email out for 15
minutes. Dust always keeps at least one admin. `DUST_TOKEN` keeps working as an admin for the CLI, scripts and MCP.
MCP doesn't take personal sign-ins: without `DUST_TOKEN` it still answers only localhost, so set a token when the
server is shared.
Without accounts or `DUST_TOKEN`, Dust answers only requests addressed to this machine, from its own pages: another
site open in the same browser can't use it. To reach it by another name with no sign-in, add the name to
`DUST_ALLOWED_HOSTS`.

**Single sign-on** works with any OpenID Connect provider (Okta, Microsoft Entra ID, Google Workspace, Auth0,
Keycloak, ...). Register Dust as a web app with the redirect URI `<your Dust URL>/api/auth/oidc/callback` (set
`DUST_PUBLIC_URL` behind a proxy), then set `DUST_OIDC_ISSUER`, `DUST_OIDC_CLIENT_ID` and `DUST_OIDC_CLIENT_SECRET`;
the sign-in screen gets a *Sign in with ...* button (`DUST_OIDC_NAME` names it). The first sign-in links to the
account with the same verified email, and later ones go by the provider's own id. Someone with no account is turned
away, unless their email's domain is in `DUST_OIDC_ALLOWED_DOMAINS`, when they get `DUST_OIDC_DEFAULT_ROLE` (viewer
unless set): to keep someone out for good, remove them at the provider too. Dust uses the code flow with PKCE, checks
the ID token's issuer, audience, expiry and nonce, needs an https issuer, and never puts the session in a URL.

**SCIM provisioning** lets the identity provider keep People in step by itself. Set `DUST_SCIM_TOKEN` to a long random
secret, then in Okta or Microsoft Entra ID point a SCIM 2.0 app at `<your Dust URL>/scim/v2` with that bearer token.
It creates people (their email is the SCIM `userName`; no password, they sign in with single sign-on), updates names,
emails and roles (the SCIM `roles` value admin, editor or viewer, else `DUST_SCIM_DEFAULT_ROLE`, viewer unless set),
turns people off (`active` false signs them out and keeps them out until turned back on; People marks them *turned
off*) and deletes them. Both Entra's and Okta's request shapes work. It never turns off or removes the last admin, and
the first account it makes in an empty Dust is an admin.

**Per-table sharing**: the people icon in a table's header shows who can see it. Its owner, or anyone who can edit an
open table, can keep it to the people they pick, each as viewer or editor (never more than their role in this Dust:
a viewer stays a viewer); whoever keeps it becomes its owner, and admins always see every table. For everyone else the
table doesn't exist: it isn't listed, can't be opened, changed, exported, looked up into or built into an audience,
and its signals aren't listed. Ask Dust works across every table, so it's off for someone any table is kept from. A
lookup or audience made before a table was kept keeps showing what it already reads.

**Activity** (at the bottom of People, admins only) is the audit log: who created, changed, ran, sent, exported or
deleted what, newest first, with sign-ins, wrong passwords, single sign-on and SCIM changes. A person is named by
email; the server token and changes made before there were accounts are named as such. It records what was done and to
which table or person, never cell values, prompts or keys, and keeps the latest 50,000 entries
(`GET /api/audit?before=<id>&limit=<n>` pages through it).

### And also

![Dust in dark mode with the left menu folded into an icon rail, showing the details of an enriched cell](docs/images/dark-theme.png)

| | |
| --- | --- |
| 📥 **CSV in, CSV out** | Import up to 50,000 rows (delimiter sniffed automatically). Export is safe for Excel and Sheets: formula injection is neutralised. |
| ⚡ **Fast with big tables** | Rows are virtualized. 2,000 rows render in well under a second, and live updates are batched per frame. |
| 🔴 **Live, across tabs** | Cells fill in as they finish, in every open tab, over a live event stream that reconnects on its own. |
| 💸 **Never pay twice** | Provider answers are cached for 30 days and shared between columns: *Company name* and *Description* cost one lookup. |
| 🪄 **Auto-run** | Columns can enrich new rows by themselves, and re-run when their inputs change. Blank rows wait until they have what the column needs. |
| 🔁 **Resilient runs** | Rate limits and server errors are retried with backoff (honouring `Retry-After`). Per-provider concurrency limits. Stop a run at any time. |
| 🛡️ **Safe by default** | Listens on localhost only. Optional access token. The website reader refuses private networks and cloud-metadata addresses on every redirect. |
| 👁️ **Saved views** | Save a search, filters, sort and hidden columns under a name; the whole team sees it in the **Views** menu, and its link opens the table that way. |
| 🌙 **Light or dark** | Light, Dark or System from the header; the left menu folds into an icon rail (Ctrl+B) when you want the width. |
| 📦 **One container** | One bundled server file plus a static UI. No Postgres, no Redis, no queue. Back up one file (see Backups below). |

## How the waterfall works

```mermaid
flowchart LR
    R([Row]) --> I{Inputs present?}
    I -- no --> M[missing input]
    I -- yes --> F1[Free source]
    F1 -- confident answer --> W([✓ Cell filled])
    F1 -- miss / low confidence --> P1[Provider A]
    P1 -- confident answer --> W
    P1 -- miss --> P2[Provider B]
    P2 -- confident answer --> W
    P2 -- miss --> B{Any weaker answer?}
    B -- yes --> L([Best guess, flagged])
    B -- no --> N([no result])
```

For every row, Dust tries the column's providers top to bottom:

1. A provider with **no key** is skipped.
2. A provider that **errors** (rate limit, timeout, 5xx) is retried with backoff, then recorded, and the waterfall moves on.
3. An answer **below the column's minimum confidence** is kept aside, and the waterfall moves on.
4. The **first confident answer wins**. Nothing after it is called, so you don't pay for it.
5. If nothing clears the bar, the best weaker answer is used and **flagged** with an amber dot.

## Run it

### Docker (recommended)

```bash
git clone https://github.com/preethamsridhar/dust.git
cd dust
cp .env.example .env        # optional: add the API keys you have
docker compose up -d
```

Open **<http://localhost:8787>**. Your data lives in the `dust-data` volume.

**Putting it on a server for your team?** [Deploy Dust for your team](docs/deploy.md) walks through it step by step,
with HTTPS on your own domain, the first admin, nightly backups and what it costs (about $7 to $15 a month for
the server and domain).

**Coming from Clay?** [Moving from Clay to Dust](docs/migrate-from-clay.md) covers exporting your tables, importing
them, rebuilding each kind of column, and switching over safely.

### From source

Needs Go 1.26+ (the server), Node 24+ and pnpm (`corepack enable`; the web app).

```bash
pnpm install
pnpm build                  # the Go server binary and the web app
pnpm start                  # http://localhost:8787
```

For development, `pnpm dev` runs the API on :8787 and the UI with hot reload on <http://localhost:5173>.

### Your first enrichment in a minute

1. **Import CSV**: any list with names and company websites or domains.
2. **+ Column → Formula → Domain from** your website column.
3. **+ Column → Enrichment → Enrich company → Company name.** It runs with no keys, using the free website reader.
4. Add a Hunter, Apollo, Prospeo, Findymail or PDL key in **Settings**, then add a **Find work email** column.
5. **Export CSV**.

### Feed it rows from anywhere

Turn on **Run automatically** on an enrichment or AI column, and every new row gets enriched as it arrives.
That works for rows typed into the grid, and for rows posted to the API by a form, a script, Zapier or n8n:

```bash
curl -X POST http://localhost:8787/api/tables/<table-id>/rows   -H "content-type: application/json"   -H "authorization: Bearer $DUST_TOKEN"   -d '{"values": {"First name": "Ada", "Last name": "Lovelace", "Website": "acme.example"}}'
```

Values are keyed by column name (any case) or column id. Auto-run columns also re-run when a column they read
changes, and chain: an AI column that reads *Email* runs once the email is found. Values typed in by hand are
never overwritten.

**A signed webhook per table.** For tools that shouldn't hold your Dust token, click **Webhook** on a table to
get a URL of its own (`/hooks/hk_…`) and a secret. Post one JSON object, a list, or `{"rows": [...]}`: fields
are matched to columns by name, nested objects become `company.name`, and new fields can add columns.
Pick a column such as *Email* and a row that's already there is updated instead of duplicated (a blank never
clears a value).

- **Signed (recommended):** `X-Dust-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<raw body>">`.
  Requests more than 5 minutes old are refused, so a captured request can't be replayed.
- **For tools that can't sign:** `X-Dust-Secret: <secret>`. Simpler, but anyone who sees one request can send more.
- `X-Dust-Delivery: <id>` applies a resent request only once. A new secret works at once and the old one keeps
  working for 24 hours. The dialog lists recent deliveries, refused ones with the reason. Up to 1 MB and 1,000 rows
  per request.

If Dust sits behind a reverse proxy, expose `/hooks/` as well as `/api/`.

<img alt="Inbound webhook dialog: matching rows on Email, a Node signing snippet, and recent deliveries including one refused because the signature didn't match" src="docs/images/inbound-webhook.png" width="560">

### Script it from the command line

The same `dust` binary is a command line for a running server, for scripts and cron:

```bash
id=$(dust import leads.csv --name "Q3 leads")   # prints the new table's id
dust run "Q3 leads" "Work email"                 # runs the column and waits for it
dust export "Q3 leads" -o enriched.csv
dust backup --dir /backups                       # a consistent copy of the whole database (admins)
dust export-pg "Q3 leads" --to crm.leads       # mirror it into Postgres
dust import-pg "SELECT name, domain FROM accounts" --name Accounts  # a query as a new table
dust import-bq "SELECT name, domain FROM \`sales.accounts\`"   # the same from BigQuery
dust export-bq "Q3 leads" --to sales.leads     # or into BigQuery
dust export-snowflake "Q3 leads" --to SALES.LEADS  # or into Snowflake
dust export-databricks "Q3 leads" --to sales.leads  # or into Databricks
dust export-fivetran "Q3 leads" --url https://webhooks.fivetran.com/webhooks/ID  # or to a Fivetran Webhooks connection
dust import-databricks "SELECT name, domain FROM main.sales.accounts"  # a Databricks query as a new table
dust import-snowflake "SELECT NAME, DOMAIN FROM SALES.ACCOUNTS"  # a Snowflake query as a new table
dust refresh "Accounts"                   # run an imported table's query again
dust import-crm hubspot contacts --fields email,jobtitle --limit 500
dust find people --title "VP Sales" --location Texas --limit 200   # with your Apollo key
dust send Leads --campaign "Q1 VP outreach" --custom opener="AI opener"   # to Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach or Apollo
dust send Leads --tool outreach --campaign "Q1 VP outreach" --from sam@acme.example --custom custom1="AI opener"
dust sync "HubSpot contacts" --crm hubspot --object contacts --every daily --pull   # keep it in step
dust automations Leads --off "Hot leads to Smartlead"   # list automations, or turn one on or off
dust import-sheet "https://docs.google.com/spreadsheets/d/…/edit" --name Leads
dust formula Leads "score VPs at big companies higher" --add Score   # Claude writes it
dust export-sheet Leads --url "https://docs.google.com/spreadsheets/d/…/edit" --tab Scored
dust tables                                      # id, name, rows
```

Tables and columns are named by id or by name. `dust run` reports the cells filled, empty and failed and the credits
spent, and exits 1 when the run stopped early (at its credit budget, say). It talks to `DUST_URL`
(default `http://127.0.0.1:8787`) with `DUST_TOKEN`, so in Docker it is `docker compose exec dust /app/dust tables`.
`dust help` lists every command.

<p align="center"><img alt="A terminal runs dust import, dust formula, dust dedupe, dust run, dust export-sheet and dust export, while the table beside it gains Domain, Work email and Score columns" src="demos/gifs/cli.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/cli.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

### ✨ Ask Dust: an agent inside the app

**Ask Dust** in the sidebar opens a chat with Claude that works through Dust's own tools, the same 34 the MCP
server offers: *"merge the duplicate emails in this table"*, *"add a column with each company's domain and run
it"*, *"import last week's signups from Postgres"*. It reads before it writes, shows each step as it runs, and the
table updates in place. Anything that deletes or merges rows, spends provider credits, runs a warehouse query or
reaches outside Dust (sending, CRM sync, exports) waits for your **Approve**; decline and nothing changes. It knows
which table you are looking at, so "this table" works. It uses your Anthropic key and the AI model from Settings;
chats live in the server's memory (a restart ends them). API: `POST /api/agent {text, chat?, table?}` or
`{chat, confirm: "approve" | "deny"}`, answered as server-sent events.

<p align="center"><img alt="Ask Dust opens beside the table; asked to merge the duplicate emails it finds one, asks for approval, and after Approve the table loses the duplicate row" src="demos/gifs/ask.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/ask.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

#### Scheduled tasks: Ask Dust on its own

Admins can set Ask Dust to work on a schedule: the clock button in its header opens **Scheduled tasks**. Say what
to do in plain words (*"merge duplicate emails in Inbound and tell me what you found"*) and when: every hour, day,
weekday or week, at a time in the server's time zone. Each run uses the same tools as the chat and ends with a
short report; the last 20 runs are kept, step by step.

No one is there to approve a step, so steps that would wait for a yes (deleting or merging, spending credits,
sending, reaching outside Dust) are refused unless the task allows them by name. A refused step doesn't stop the
run: the agent reports what it would have done. **Run now** runs a task outside its schedule. Tasks run with
access to every table, so only admins see them. The API is `/api/agent-tasks`.

<p align="center"><img alt="The Scheduled tasks dialog: a task refused a merge it wasn't allowed, then merged once allowed" src="demos/gifs/scheduled-tasks.gif" width="860"></p>
<p align="center"><sub><a href="demos/videos/scheduled-tasks.webm">Full-quality video</a></sub></p>

### Let Claude and coding agents work in your tables (MCP)

Dust is an MCP server too, at `/mcp` on the same port. Connect Claude Code, Claude Desktop, Cursor or any
MCP client and ask in plain words: *"add these 40 people to my Leads table, find their work emails, and tell me
which ones failed"*.

```bash
claude mcp add --transport http dust http://localhost:8787/mcp
# with DUST_TOKEN set:
claude mcp add --transport http dust http://localhost:8787/mcp --header "Authorization: Bearer $DUST_TOKEN"
```

| Tool | What it does |
| --- | --- |
| `list_tables`, `describe_table` | Tables, their columns (what each computes or calls) and how full each column is |
| `read_rows`, `get_cell` | Rows a page at a time with a simple filter; one cell in full, with its source, confidence, waterfall and recent runs |
| `create_table`, `write_rows`, `update_cell` | Make a table, add rows or update them by a key column (blanks never clear a value), fix one cell |
| `list_enrichments`, `add_column` | What can run, which providers have keys and the AI prompt presets; add a formula, enrichment, AI or HTTP column |
| `save_column`, `list_saved_columns`, `add_saved_column` | Save a column for other tables and add it to any table, the columns it reads found by name or picked |
| `create_audience`, `refresh_audience` | Make a table that follows the rows of other tables (each narrowed by a saved view), merged on a key, and bring it up to date |
| `run_column`, `run_status` | Run a column on empty, all or failed cells, wait for it, and report filled / empty / failed |
| `find_duplicates`, `merge_duplicates` | Rows that match on some columns, and merging them (marked destructive) |
| `suggest_formula` | Claude writes a formula column from plain words, checked and previewed on the first rows; changes nothing |
| `import_google_sheet`, `export_to_google_sheet` | A Google Sheet's tab into a new table; a table into a tab (marked destructive: it replaces the tab) |
| `find_prospects` | Search Apollo, People Data Labs, Prospeo, Ocean.io or G2 for people or companies (lookalikes of companies you name, or companies researching your product on G2) into a new table (marked as reaching outside services: it spends credits) |
| `list_campaigns` | The campaigns in Smartlead, Instantly, Lemlist, Mailshake or HeyReach, and the sequences in Reply.io, Apollo and Outreach, and Meta, LinkedIn and Google Ads audiences, that rows can be added to |
| `send_to_campaign` | Add a table's rows as leads to a campaign, matched by email, and report what was added (the agent is told to confirm first) |
| `sync_with_crm` | Set up, run or turn off a table's scheduled sync with HubSpot, Salesforce, Pipedrive or Attio (pull, push or both) |
| `list_automations` | List a table's automations: rule, action, rows acted on, last run |
| `automate` | Make, change, turn off or delete an automation: when a row comes to match, add it to the last campaign, push it to a CRM or post it to a webhook |

Tables and columns are named the way you see them, and every change goes through the same code as the app, so
formulas update, auto-run columns start, and open tabs refresh live. There is nothing to delete tables or
columns, and `run_column` is marked as reaching outside services, so clients ask before spending credits.
Without `DUST_TOKEN`, `/mcp` only answers requests addressed to localhost (so a web page can't reach it through
DNS rebinding); add other names in `DUST_ALLOWED_HOSTS`. If Dust sits behind a reverse proxy, expose `/mcp` too.

<p align="center"><img alt="An MCP client calls import_google_sheet, suggest_formula, add_column, run_column and export_to_google_sheet; each call and its answer is shown, and the table beside it fills in" src="demos/gifs/mcp.gif" width="860"></p>
<p align="center"><sub>Recorded with Playwright against stand-ins, with fictional people. <a href="demos/videos/mcp.webm">Full-quality video</a> · <a href="demos/README.md">every demo</a></sub></p>

## Configuration

| Variable | Default | What it does |
| --- | --- | --- |
| `HOST` | `127.0.0.1` | Interface to listen on. The Docker image uses `0.0.0.0` and Compose publishes it on localhost only. |
| `PORT` | `8787` | |
| `DUST_DB` | `data/dust.db` | SQLite file. |
| `DUST_TOKEN` | *unset* | When set, every API call needs `Authorization: Bearer <token>`, and the UI asks for it once. **Set it whenever anyone but you can reach Dust.** With team accounts it acts as an admin, for the CLI and MCP. |
| `DUST_OIDC_ISSUER`, `DUST_OIDC_CLIENT_ID`, `DUST_OIDC_CLIENT_SECRET` | *unset* | Single sign-on for team accounts through an OpenID Connect provider (https issuer). See Team accounts. |
| `DUST_OIDC_NAME` | `single sign-on` | The provider's name on the sign-in button. |
| `DUST_OIDC_ALLOWED_DOMAINS` | *unset* | Comma-separated email domains whose people may sign in without an account; one is made for them. |
| `DUST_OIDC_DEFAULT_ROLE` | `viewer` | The role those people get: viewer, editor or admin. |
| `DUST_SCIM_TOKEN` | *unset* | Turns on SCIM 2.0 provisioning at `/scim/v2`; the identity provider sends it as a bearer token. |
| `DUST_SCIM_DEFAULT_ROLE` | `viewer` | The role of people SCIM creates without a role. |
| `DUST_MCP` | `on` | `off` turns off the MCP server at `/mcp`. |
| `DUST_ALLOWED_HOSTS` | *unset* | Comma-separated host names Dust answers with no sign-in (the app and `/mcp`), besides localhost. |
| `DUST_DOMAIN` | *unset* | Only with `docker-compose.server.yml`: the domain Caddy serves Dust at, with HTTPS. See [the deploy guide](docs/deploy.md). |
| `DUST_AI_MODEL` | `claude-opus-5-5` | Default model for AI columns (overridable per column). |
| `HUNTER_API_KEY` · `APOLLO_API_KEY` · `PROSPEO_API_KEY` · `FINDYMAIL_API_KEY` · `LEADMAGIC_API_KEY` · `ENROW_API_KEY` · `DROPCONTACT_API_KEY` · `LUSHA_API_KEY` · `ROCKETREACH_API_KEY` · `DATAGMA_API_KEY` · `PDL_API_KEY` · `BUILTWITH_API_KEY` · `ZEROBOUNCE_API_KEY` · `NEVERBOUNCE_API_KEY` · `BOUNCER_API_KEY` · `KICKBOX_API_KEY` · `COMPANIES_HOUSE_API_KEY` · `OCEAN_API_KEY` · `G2_API_TOKEN` · `ANTHROPIC_API_KEY` | *unset* | Provider keys. Keys saved on the Settings page take precedence. |
| `DUST_POSTGRES_URL` | *unset* | Postgres connection URL for **Export to Postgres** (`postgres://user:password@host:5432/db`). One saved in Settings takes precedence. |
| `DUST_SNOWFLAKE_URL` | *unset* | Snowflake connection for **Export to Snowflake** (`snowflake://USER@ACCOUNT/DATABASE?warehouse=WH&role=ROLE`). One saved in Settings takes precedence. |
| `DUST_SNOWFLAKE_PRIVATE_KEY` | *unset* | The unencrypted RSA private key (PEM, or the path of the key file) Dust signs in to Snowflake with. One saved in Settings takes precedence. |
| `DUST_DATABRICKS_URL` | *unset* | Databricks SQL warehouse for **Export to Databricks** (`https://HOST/sql/1.0/warehouses/ID?catalog=CATALOG`). One saved in Settings takes precedence. |
| `DUST_DATABRICKS_TOKEN` | *unset* | The personal access token Dust runs statements with. One saved in Settings takes precedence. |
| `DUST_GOOGLE_SERVICE_ACCOUNT` | *unset* | A Google service account's JSON key (the JSON itself, or the path of the key file) for **Export to Google Sheets**, importing private sheets and **Export to BigQuery**. One saved in Settings takes precedence. |
| `SMARTLEAD_API_KEY` · `INSTANTLY_API_KEY` · `LEMLIST_API_KEY` · `MAILSHAKE_API_KEY` | *unset* | Sending-tool keys for **Send → Add to a campaign**. Keys saved in Settings take precedence. |
| `OUTREACH_CLIENT_ID` · `OUTREACH_CLIENT_SECRET` | *unset* | Your Outreach app, for **Connect Outreach** in Settings (values saved there take precedence). |
| `DUST_PUBLIC_URL` | *the request's host* | The URL people reach Dust at, for OAuth redirect URIs (Outreach) when Dust sits behind a proxy. |
| `HUBSPOT_ACCESS_TOKEN` | *unset* | HubSpot service key for **Push to HubSpot**. A key saved in Settings takes precedence. |
| `SALESFORCE_DOMAIN`, `SALESFORCE_CLIENT_ID`, `SALESFORCE_CLIENT_SECRET` | *unset* | Salesforce My Domain URL and the External Client App's consumer key and secret, for **Push to Salesforce**. Values saved in Settings take precedence. |
| `PIPEDRIVE_API_TOKEN` | *unset* | Pipedrive personal API token for **Push to Pipedrive** and imports. A token saved in Settings takes precedence. |
| `ATTIO_API_TOKEN` | *unset* | Attio access token for **Push to Attio** and imports. A token saved in Settings takes precedence. |
| `DUST_SIGNAL_WEBHOOK` | *unset* | Where signals are POSTed (JSON with a `text` line, so Slack incoming webhooks work as is). The Settings page can set it too. |
| `DUST_SECRET_<NAME>` | *unset* | Secrets for HTTP request columns, used as `{{secret:NAME}}`. Only the names are shown in the UI. |

### 💾 Backups

Everything is in one SQLite file. While Dust runs, recent changes sit beside it in `dust.db-wal`, so copying
`dust.db` alone can give a broken copy. Instead, an admin can:

- click **Download a backup** in Settings, or
- run `dust backup` (from cron, say): it saves `dust-backup-<time>.db` in the current folder (or `--dir D`, or name
  the file), and never overwrites one.

Both make a consistent, self-contained copy while Dust keeps running (SQLite's `VACUUM INTO`). It holds every table,
setting and saved key, so keep it somewhere safe. To restore, stop Dust and put the copy in place of `dust.db`
(delete any `dust.db-wal` and `dust.db-shm` beside it).

<img alt="Download a backup in Settings, then dust backup in a terminal" src="demos/gifs/backup.gif" width="860">

## Providers

| Provider | Key | Finds | Notes |
| --- | --- | --- | --- |
| 🌐 Company website | free | company name, description, socials, contact email, **tech stack** | Reads the homepage; refuses private networks. Tech is detected from scripts, tags and headers (about 45 tools) |
| ✉️ Email pattern | free | work email | `first.last@domain` when the domain takes mail. Unverified, so it's the last resort |
| 📮 MX check | free | email validity | Catches malformed addresses and dead domains |
| [Hunter](https://hunter.io/api) | `HUNTER_API_KEY` | work email, verification | |
| [Apollo](https://www.apollo.io/) | `APOLLO_API_KEY` | work email, title, LinkedIn; company size, revenue, founded year, HQ, funding, tech stack | |
| [Prospeo](https://prospeo.io/api) | `PROSPEO_API_KEY` | work email, **mobile number** (from LinkedIn) | Masked numbers are ignored |
| [Findymail](https://www.findymail.com/) | `FINDYMAIL_API_KEY` | verified work email, **phone** (from LinkedIn, US only), verification | |
| [LeadMagic](https://leadmagic.io/) | `LEADMAGIC_API_KEY` | verified work email, **mobile phone** (from LinkedIn), verification | Misses and unknown checks are free |
| [Enrow](https://enrow.io/) | `ENROW_API_KEY` | verified work email | Tried after LeadMagic. Asynchronous: Dust starts a search, then polls for the answer for up to 2 minutes. A search that finds nothing is usually free; each cell records what Enrow says it charged |
| [Dropcontact](https://www.dropcontact.com/) | `DROPCONTACT_API_KEY` | work email, title, LinkedIn, **mobile number** (from LinkedIn), verification | Strongest in Europe. Pay on success: a credit only when it finds an email. Answers take a few seconds to a minute |
| [Lusha](https://www.lusha.com/) | `LUSHA_API_KEY` | **mobile and direct numbers** (from LinkedIn), work email | Good European coverage. Numbers marked do-not-call are skipped |
| [RocketReach](https://rocketreach.co/) | `ROCKETREACH_API_KEY` | **mobile and direct-dial numbers** from a LinkedIn profile | Tried after Lusha. A mobile beats a direct dial; its grade (A, A-, B) becomes the confidence. A lookup that is still running is checked again for up to 2 minutes. Its docs don't give the cost of a lookup, so Dust counts 1 credit for each person it returns a phone for |
| [Datagma](https://datagma.com/) | `DATAGMA_API_KEY` | **mobile and direct numbers** from a LinkedIn profile | Tried after RocketReach. A mobile beats a work line, and the line type is kept. Credits are what Datagma reports burning (its `creditBurn`, in Datagma credits); a miss is free |
| [ZeroBounce](https://www.zerobounce.net/) | `ZEROBOUNCE_API_KEY` | **email verification**: valid, invalid, catch-all, disposable, do-not-mail | Tried right after the free MX check. An address it can't check (`unknown`) is free and left for the next verifier |
| [NeverBounce](https://neverbounce.com/) | `NEVERBOUNCE_API_KEY` | **email verification**: valid, invalid, catch-all, disposable | Tried after ZeroBounce. Unknown results go to the next verifier; Dust reports the credits NeverBounce says each check used |
| [Bouncer](https://www.usebouncer.com/) | `BOUNCER_API_KEY` | **email verification**: deliverable, undeliverable, catch-all, disposable, toxic | Tried after NeverBounce. Its score becomes the confidence. Unknown results go to the next verifier. Bouncer's docs don't say which results are charged, so Dust counts 1 credit per answered check |
| [Kickbox](https://kickbox.com/) | `KICKBOX_API_KEY` | **email verification**: deliverable, undeliverable, accept-all, disposable | Tried after Bouncer. Its Sendex quality score (0 to 1) becomes the confidence. Unknown results go to the next verifier. Dust counts 1 credit per answered check |
| [People Data Labs](https://www.peopledatalabs.com/) | `PDL_API_KEY` | person and company profiles | |
| [BuiltWith](https://api.builtwith.com/) | `BUILTWITH_API_KEY` | **full tech stack** | Every live technology across the whole site. Tried before the free scan when it has a key |
| [Companies House](https://developer.company-information.service.gov.uk/get-started) | `COMPANIES_HOUSE_API_KEY` | **UK company record**: company number, registered name, status, incorporation date, SIC codes, registered address, directors | Free (600 requests per 5 minutes). Takes a company name, or its company number when you have it. A name must match the register exactly (case, punctuation and Limited / Ltd / PLC / LLP aside): a near match is no result, never a guess. A dissolved company of that name counts only when no active one has it, with lower confidence |
| [Anthropic](https://platform.claude.com/) | `ANTHROPIC_API_KEY` | AI research columns | Web search, effort control, citations |
| 🔌 Any HTTP API | `DUST_SECRET_*` | anything the API returns | HTTP request column: templated URL, headers and body, extract path |

A new provider is about 50 lines of Go plus tests: see **[docs/providers.md](docs/providers.md)**.

## Dust and Clay

| | Dust | Clay |
| --- | --- | --- |
| Hosting | Your machine or server | Hosted SaaS |
| Your data | Stays in your SQLite file | Stored by the vendor |
| Provider billing | Your own accounts, at the providers' prices | Through the platform's credits |
| Source code | MIT, every line readable | Closed |
| Breadth | 11 providers, AI research and any HTTP API today | Many more integrations, automations, teams |

Dust is deliberately small: the core loop of import, enrich in a waterfall, research with AI, and export, done well
and owned by you. See the [roadmap](#roadmap) for what's next.

## Architecture

```
packages/core   data model, CSV, formulas, recipes: TypeScript for the browser (mirrored in apps/server/internal/core)
apps/server     Go: HTTP API · SQLite (pure Go) · background runner · live event stream · Claude research · MCP
apps/web        React 19 + Tailwind 4 spreadsheet UI, virtualized grid
e2e             Playwright browser tests against the built app
```

```mermaid
flowchart LR
    UI[React UI] -- REST --> API[Go API]
    API -- events --> UI
    API --> DB[(SQLite)]
    API --> RUN[Runner]
    RUN --> WF[Waterfall]
    WF --> FREE[Free sources]
    WF --> PAID[Hunter · Apollo · Prospeo · Findymail · LeadMagic · Enrow · Dropcontact · Lusha · RocketReach · Datagma · PDL · BuiltWith · ZeroBounce · NeverBounce · Bouncer · Kickbox · Companies House]
    RUN --> AI[Claude + web search]
```

### Quality

Every push runs typecheck, unit tests, a production build, a boot smoke test, Playwright browser tests and a
Docker build in CI. Tests never call a paid API. The browser tests also assert timing: an edit shows up in under
1.5 s, and the first enriched cells in under 3 s.

```bash
pnpm test     # unit tests: core and web (Vitest), server (go test)
pnpm e2e      # browser tests (after pnpm build)
pnpm smoke    # boots the built server and checks it end to end
pnpm demo:record  # re-records every demo in demos/ (after pnpm build; or name scenes: pnpm demo:record cli)
```

## Roadmap

- [x] Spreadsheet UI: import, edit, add rows and columns, virtualized grid
- [x] Waterfall enrichment across free and paid providers, with provenance
- [x] AI research columns with web search and citations
- [x] CSV import and export
- [x] Docker image, CI, browser tests
- [x] Sort, filter and search
- [x] Auto-run enrichment on new and changed rows
- [x] HTTP request column (call any API per row)
- [x] Scheduled re-runs, with changed values marked
- [x] LeadMagic: work emails, mobile numbers and email checks in the waterfalls
- [x] Enrow: verified work emails in the waterfall, after LeadMagic
- [x] RocketReach: mobile and direct-dial numbers in the phone waterfall, after Lusha
- [x] Datagma: mobile numbers in the phone waterfall, after RocketReach
- [x] Companies House: UK company records (number, status, SIC codes, registered address, directors), free with a key
- [x] More providers: phone numbers, firmographics and funding, tech stack (Prospeo, Findymail, Apollo, free scan)
- [x] Ready-made signals (job change, headcount, funding, tech, news), a signals feed and a webhook
- [x] Social mentions and topic intent signals (web search with Claude, per company)
- [x] More providers: Dropcontact, Lusha (European phones) and BuiltWith (full tech stacks)
- [x] NeverBounce email verification, after ZeroBounce in the Verify email waterfall
- [x] Bouncer email verification, after NeverBounce
- [x] Kickbox email verification, after Bouncer
- [x] ZeroBounce email verification, first in the Verify email waterfall after the free MX check
- [x] Push rows to HubSpot as contacts or companies
- [x] A signed inbound webhook per table
- [x] Push rows to Salesforce as leads, contacts or accounts
- [x] Push rows to Pipedrive as people or organizations, and import them
- [x] Push rows to Attio as people or companies, and import them
- [x] Automations: add a row to a campaign, push it to a CRM or post it to a webhook when it comes to match
- [x] MCP server, so Claude and coding agents can read and fill tables
- [x] AI prompt presets and per-cell run history
- [x] Credits spent per column and per run
- [x] A credit budget per column that stops a run when it is reached
- [x] Import contacts and companies from HubSpot and Salesforce
- [x] A command-line tool: import, run and export tables from scripts and cron
- [x] AI columns show their reasoning, and keep earlier versions of their prompt
- [x] Saved views: named filter, sort and hidden-column sets, shareable by link
- [x] Audiences: live segments that combine tables, narrowed by saved views and merged on a key
- [x] Export a table to Postgres
- [x] Export a table to BigQuery
- [x] Export a table to Snowflake (key-pair sign-in, no driver)
- [x] Export a table to Databricks (a SQL warehouse and an access token, one MERGE)
- [x] Import from Databricks: a read-only query becomes a new table
- [x] Send a table to Fivetran through a Webhooks connection, which loads it into your warehouse
- [x] Run conditions: a column runs only on rows that match its condition
- [x] Lookup columns: pull a value from another table by a matching key
- [x] Find and merge duplicate rows
- [x] Lead score columns: weighted rules over other columns, explained per cell
- [x] AI formula helper: describe a formula in plain words and check it before saving
- [x] Google Sheets import and export
- [x] Find people and companies: build a list from scratch through the search APIs of providers you have keys for
- [x] Find by buying signals: technologies in use, open roles and recent funding (Apollo)
- [x] Buyer intent from G2: companies researching your product, its category or its competitors
- [x] Prospeo as a third Find source, and semicolons to separate places that have commas
- [x] Lookalike companies: find companies like the ones you name (Ocean.io)
- [x] Push leads to sending tools (Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach for LinkedIn, Apollo sequences, Salesloft cadences, and Outreach connected by signing in), matched by email
- [x] Sync rows to a Meta (Facebook and Instagram) customer-list ad audience, hashed
- [x] Sync rows to a LinkedIn Matched Audience contact list, hashed
- [x] Sync rows to a Google Ads Customer Match audience, through the Data Manager API
- [x] Champion tracking: when someone changes jobs, add them at their new company
- [x] Automatic CRM sync: keep a table and a HubSpot, Salesforce, Pipedrive or Attio list in step on a schedule
- [x] Saved columns: reusable building blocks (a waterfall, a prompt, an API call, a score) added to any table
- [x] Account agents: AI columns that remember what they found and ask before changing a value
- [x] Person from hashed email: who is behind an MD5 or SHA-256 email hash (People Data Labs, Apollo)
- [x] Import from Postgres: a read-only query becomes a new table
- [x] Import from BigQuery: a read-only query becomes a new table
- [x] Import from Snowflake: a read-only query becomes a new table
- [x] Refresh warehouse imports, on demand or hourly, daily or weekly
- [x] Ask Dust: an in-app agent that works through Dust's tools and asks before anything that deletes, spends or leaves Dust
- [x] Scheduled tasks: Ask Dust runs an instruction every hour, day, weekday or week, with only the steps you allow
- [x] Team accounts: sign-in with viewer, editor and admin roles
- [x] Single sign-on (OIDC) for team accounts
- [x] SCIM provisioning for team accounts
- [x] Audit log: who changed, ran or exported what, for admins
- [x] Per-table sharing: give a person or role access to only some tables
- [x] Backups while Dust runs: *Download a backup* in Settings, or `dust backup` from cron

How this compares with everything Clay offers, product by product: **[docs/clay-comparison.md](docs/clay-comparison.md)**.

Ideas and votes are welcome in [issues](https://github.com/preethamsridhar/dust/issues).

## Good to know

- Results are only as good as the providers you use. Dust shows the source of every value so you can judge it.
- Pattern-guessed emails are unverified. Verify them before sending.
- Dust is single-user by design: one optional shared token, no accounts.
- Respect each provider's terms and the privacy laws that apply to the people in your lists. Dust doesn't scrape LinkedIn and won't.

## Contributing

Issues and pull requests are very welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md). For security
reports, see [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE). Use it, fork it, ship it.

<div align="center"><br><img src="docs/images/logo.svg" width="48" alt="Dust logo"></div>
