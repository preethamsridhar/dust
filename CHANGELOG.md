# Changelog

All notable changes to Dust are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Changed

- Focus is neutral instead of amber: a clicked field gets a darker border and a soft grey halo, and buttons and
  links show a grey ring only when reached from the keyboard. The amber outline appeared on every field clicked.
- PNG versions of the pixel cube (`favicon-32.png`, and `apple-touch-icon.png` on the banner's night sky) for Safari,
  iPhone home screens and browsers that don't take an SVG icon.
- A new pixel-art look: the README opens with an animated pixel banner (`docs/images/banner-pixel.gif`), and the
  favicon, sidebar logo and `docs/images/logo.svg` are a matching pixel cube. `pnpm logo` redraws them
  (`scripts/pixel-logo.mjs`).
- CI runs the server's Go tests again under the race detector (`go test -race`), with latency budgets widened 10x
  in that run only.
- **A list filter with a semicolon splits on semicolons only**, in Find people or companies and `dust find`, so a
  place keeps its commas: `Texas, United States; Austin, Texas, United States`.
- When every provider in a waterfall fails for the same reason, the cell now says that reason instead of only
  "every provider failed".
- A calmer layout: the sidebar sits on the page background with no dividing line, and the table sits beside it
  in a rounded, lightly bordered panel (in the light and dark themes). Menus and popovers in it (saved views, filters,
  the header menus) fit inside the panel: they narrow to it and scroll when long, so nothing is cut off.
- The browser tests never reach a real provider, website or DNS server any more: every outside call goes to the
  providers stand-in (`DUST_STANDIN_URL`), so they give the same answer on every machine.
- The Clay comparison (`docs/clay-comparison.md`) is up to date with everything shipped since it was written (CLI,
  CRM import, AI reasoning and prompt history, Postgres and Google Sheets, lookups, duplicates, scoring, formulas),
  and the roadmap now leads with the gaps behind Clay's most common uses: finding people and companies, pushing
  leads to sending tools, champion tracking and automatic CRM sync.
- **Formula columns save faster:** recomputed cells are written in one transaction instead of one at a time.
- **Runs are faster for every column type:** a run queues its cells in one transaction, reads its rows in one
  query, and the statements that save cells and their history are prepared once instead of parsed per row.
- **The server is now written in Go.** One static binary (`apps/server/bin/dust`) replaces the Node server: same
  HTTP API, web app, live event stream, inbound webhooks, CRM push and MCP server, over the same SQLite file, so an
  existing database keeps working (the Docker image keeps uid 1000, so existing volumes stay writable). All 276
  tests of the TypeScript server were logged (`docs/go-port/ts-tests.json`) and pass in Go under the same names,
  with their time budgets; CI fails if any stops passing. The browser tests run against the Go binary. Building
  from source now needs Go 1.26+ as well as Node 24+ (for the web app). The Docker image no longer ships Node.
- The MCP server uses the official Go MCP SDK. `pnpm dev` and `pnpm start` still read `.env`.
- **Inbound webhooks parse 2.6x faster:** rows are read straight from the request body instead of through a full
  JSON tree, cutting memory per 1,000-row request from 8.5 MB to 2 MB.

### Fixed

- A browser tab that stopped reading its live updates (a laptop asleep, the connection still open) let the server
  hold every event of a run for it, without limit. Past 5,000 waiting events it now holds one "reload" instead, and
  the page re-reads the table when it wakes.
- A Snowflake or Databricks import query ending in a `--` comment was refused with a syntax error: the check that
  runs it as a subquery first put the closing bracket inside the comment. The query now sits on lines of its own.
- The sidebar's count of signals in the last 7 days parsed every signal's time; with thousands of signals it was
  slow enough to fail its 20 ms budget on CI. It now compares the server's timestamps as text, about 10x faster.
- Table and column names had no length limit: a 25 MB name was stored. Names are now at most 200 characters: a longer
  one typed in is refused with the reason, and a longer one from an import (a CSV header, say) is cut short.
- The README said Dust is backed up by copying one file. While it runs, recent changes are in `dust.db-wal`, so a
  copy of `dust.db` alone can be broken; it now says to stop Dust first or use `sqlite3 .backup`.
- Sign-in remembered each wrong password's email until that email was tried again, so made-up emails, tried once
  each, piled up in memory for as long as Dust ran. Past 10,000 emails, those whose 15-minute window has passed are
  dropped.
- A viewer could read an automation's full webhook URL, such as a Slack incoming webhook that lets whoever has it
  post to the channel. Viewers now see only its host, as settings already showed the signal webhook.
- With no sign-in (no users, no `DUST_TOKEN`) anyone who reached Dust was an admin, including another site open in
  the same browser: its page could POST to localhost (text/plain needs no preflight), for example an automation that
  sends every row to its own webhook, or rebind its name to 127.0.0.1 and read the answers. Dust now answers only
  requests addressed to this machine from its own pages, as `/mcp` already did; `DUST_ALLOWED_HOSTS` adds names.
- HTTP columns, the website lookup, automation webhooks and signal webhooks checked that a URL's name resolved to a
  public address, then connected after resolving it again: a name that changed its answer in between (DNS rebinding)
  reached a private or local address, such as a cloud server's metadata service. The address is now checked as it is
  connected to. These calls no longer go through an HTTP_PROXY set in the environment.
- A cell value or AI source starting with `javascript:` or `data:` was shown as a link, which ran script when
  clicked (a value can come from an import, a provider or the web). Only http and https addresses are links now, and the
  server drops citation sources that aren't.
- The server was built with Go 1.26.0, which has 36 known standard-library vulnerabilities its code can reach
  (crypto/x509, net/url and others); it now needs 1.26.12, and CI runs govulncheck on every push.
- API request bodies had no size limit (imports and webhooks did): an endless one was read into memory whole. Every
  request body is now capped at the import size, 25 MB, and a bigger one gets 413.
- Stopping Dust cut off a scheduled agent task that was running, with no record of the run, and could start a new
  one while shutting down. It now stops the run, logs it as "Stopped: Dust was shut down." and starts no more.
- A bug in a scheduled agent task, a signal's webhook delivery or champion tracking would have taken the whole server
  down, since they run in the background where nothing caught it. A task run now ends as an error saying so, and the
  others are logged.
- A request that failed at the network level quoted its whole URL in the error a cell, signal or HTTP column showed:
  a key some providers take in the query string (Datagma, NeverBounce), a secret filled into an HTTP column's URL, or a
  signal webhook URL (a Slack one is itself the secret). Errors now name only the host and what went wrong.
- Find with G2 dropped companies without a domain without saying so; they are now counted, and the summary says how
  many were left out and why.
- A Find search that only one source can run (Ocean.io lookalikes, G2 intent) with that source's key missing said to
  pick it, even though it was the only choice; it now says which key to add.
- Five provider tests (Enrow, Bouncer, LeadMagic, NeverBounce, RocketReach) timed a single run, so one slow run on a
  busy CI machine failed them; they take the fastest of a few runs, each with its own stand-in.
- The table header said "1 rows" for a table with one row; it now says "1 row" (and "1 column").
- Attio: a company pushed from a website like https://www.acme.com was stored as www.acme.com, so it could not match an existing acme.com company and became a duplicate. Domains now drop www. as everywhere else in Dust.
- A search's summary dropped fractional credits ("0.4 credits" showed as nothing), and a table found by pasted links was named after the raw URL instead of its domain.
- A database-open speed test failed CI on a busy runner (259 ms against 250 ms); it now times the fastest of three opens.
- Attio: a record the token may not edit now fails on its own row instead of stopping the whole push. A token
  without the scopes to read attributes still stops it, naming the scopes it needs.
- A saved-views speed test could fail on a busy machine; it now times the fastest of three runs.
- Bouncer: an address that doesn't exist now shows as invalid even when Bouncer also rates it toxic, instead of do_not_contact.
- A BigQuery import test could fail on a busy machine; it now times the fastest of three queries.
- **Tech-stack detection is 4x faster.** A homepage is now read once for every fingerprint instead of once per
  technology: a 1 MB page takes about 2 ms instead of 9.
- **Deleting a table forgets its Databricks export.** The saved Databricks export settings were left behind when
  their table was deleted.
- **Agents can reach every sending tool.** The MCP tools `list_campaigns` and `send_to_campaign` offered only the
  first seven tools, so an agent couldn't pick a Meta, LinkedIn Ads or Google Ads audience; their choices now come
  from the same list as the app's.
- The Go port's test ledger (`docs/go-port/ts-tests.json`) had fallen behind: its script crashed now that the server
  has no TypeScript tests, and 8 newer core tests had never been logged. The script keeps a package's logged tests
  once its TypeScript is gone, Go subtests now carry the logged names, and the champion-tracking editor helpers moved
  from `@dust/core` to the web app, the only place they run. All 286 logged tests pass in Go.
- A short Postgres password no longer cuts letters out of error messages (an "exists" read "e***ists"): the
  password is now hidden only where it stands alone.
- demos/README.md's title line had stray table cells since the BigQuery demo was added.
- Deleting a table again removes all of its own settings: since the BigQuery export, the settings query had
  one value more than it had placeholders, so the table's CRM field mapping was left behind.
- Champion tracking added no one when the job-change column was the table's only company column: the person's
  own row, already showing the new company, counted as them being there.
- CRM sync no longer adds records made well before the table was imported that the import left out (it reads
  1,000 by default), for HubSpot and Salesforce alike: they aren't new, and adding them would start paid
  enrichment on the whole CRM. A CRM field sharing its label with another is filled from the field the import put
  in its column (imports now record that); a column added later, named after a field, is filled too. A sync run from the CLI or an agent shows a toast in open tabs again;
  only a run from the sync dialog doesn't.
- CRM sync: a pull reads as many records as a table can hold (50,000), not the first 10,000, so new records on a
  large HubSpot account come in; when there are more it says so. A table near the row limit can still take
  updates. A field whose label another field shares isn't guessed at. `dust sync <table> --every weekly` keeps the
  other settings. A scheduled run that changed nothing, or a *Sync now* run, no longer pops a toast. Deleting a
  table also removes its sync and its last sending settings.
- Writes are faster: the database commits without waiting on the disk (SQLite WAL with synchronous=NORMAL). It
  still can't be corrupted; only a power cut, not a crash, could lose the last few changes.
- Champion tracking: someone moving back to the company their row already lists is no longer added again, and the
  same move signalled twice at once is added once. People who moved are added in the background, so a weekly
  re-run with many moves isn't held up. Only job-change columns keep the provider's extra fields (the company
  domain), so other enrichment cells stay small. A champions table deleted since shows as *here* in the column
  editor, which is where people are then added.
- A new column's first values sometimes never appeared until the page was reloaded: the table was fetched again
  when the column was added, and values that arrived while that fetch was on its way were overwritten by it. They
  are now replayed onto the fetched table.
- Pushes to sending tools: stopping the server no longer waits up to two hours for a running push; the push stops
  and says so, and pushing again adds the rest. Smartlead and Instantly refusals are listed with their reasons
  (invalid emails, unsubscribed, block list) instead of only counted. Lemlist duplicates reported as a 409, or in
  other words, count as already there rather than refused. An upload that timed out or hit a server error is no
  longer sent again (it may have been stored), so the counts stay right; rate limits are still retried. A campaign
  name passed where an id belongs is refused up front, not after the push starts. *Add to a campaign* no longer
  sends a column deleted since the last push, forgets a campaign that's gone from the tool, and says when the
  campaigns can't be loaded. Lemlist progress is sent a few times a second, not once per lead, and pushing a large
  selection no longer slows down with its size. MCP `send_to_campaign` without `tool` uses the tool with a key.
- A lead score rule's points box took the whole row, squeezing the value box to a sliver and running past the
  dialog's edge.
- The Google Sheets export dialog no longer breaks the service account's address in the middle of a word.
- Export to Google Sheets writes first and only then clears what's left of the tab's old content, so a failed
  write never leaves the tab empty. A cell over Google's 50,000-character limit is reported (row and column)
  before anything is sent.
- Google Sheets errors are more precise: a Sheets API that's off on the key's project says to turn it on instead
  of asking to share the sheet, a token Google revoked is replaced at once, and a link to a tab that no longer
  exists says so instead of importing the first tab.
- Importing a sheet or a CSV keeps values past the last header cell, in columns named "Column N"; they were
  dropped before.
- A lead score that reads a formula column to its right updates in the same edit; it showed the old value before.
  Points have 2 decimals at most, and a score never reads "-0".
- If saving recomputed formula cells together fails, they're saved one by one, so one bad cell doesn't lose them
  all and dependent columns only run for cells that were saved.
- The formula helper uses its own instructions for Claude (not the cell-filling ones, which could make it answer
  "Not found"), and when editing a formula column it leaves that column out.
- Pressing Enter twice in the Google Sheets, Postgres and formula helper dialogs sends one request, not two.
- Deleting a table now also removes where it was last exported (Postgres and Google Sheets); those settings stayed
  behind before.
- **Credit budgets hold with rows running in parallel:** paid provider calls of a column with a budget now go
  through one at a time, each checked against the budget first, so a run stops within one call of it. Before,
  8 rows in flight could spend several times the budget. A failure to read past spend now refuses the run
  instead of skipping the check.
- **AI columns on models without adaptive thinking still answer:** the cell is asked again without it, and later
  cells on that model skip it from the start.
- **Runs starting together no longer fail on a prompt version clash** (two runs of a new AI column at once).
- **Find duplicates only treats real domains with a path as domains,** so values like 4.5/5 and 4.5/10 or
  v1.2/beta and v1.2/rc are no longer grouped and merged. A merge refuses groups sent in the wrong shape or twice
  instead of merging everything.
- **Lookups ignore extra spaces inside values,** as they said they did.
- **Saved-view links keep the page's query and file name** instead of adding a stray slash to them.
- **Postgres exports keep each column in its place:** names that clash are settled by column id, so reordering
  columns never moves values to another Postgres column on the next export.
- Matching rows on a formula column (webhook or MCP `write_rows`) is refused: its values are computed, so nothing ever
  matched and every delivery added duplicates.
- The cell panel names values written by an agent or a webhook in words instead of showing `mcp` or `webhook`.
- Saving a column from its edit dialog no longer drops the credit budget set from its menu.

### Added

- [Moving from Clay to Dust](docs/migrate-from-clay.md): exporting every Clay table, importing it, rebuilding each
  kind of Clay column in Dust (a table from Clay feature to Dust feature), a week side by side, switching over, and
  a checklist.
- [Deploy Dust for your team](docs/deploy.md): a step-by-step guide to running Dust on a small server with HTTPS on
  your own domain (`docker-compose.server.yml` adds Caddy, which gets the certificate), the first admin, nightly
  backups, updates, troubleshooting, and what it costs each month.
- Backups while Dust runs: *Download a backup* in Settings, or `dust backup [file.db] [--dir D]`, saves a consistent,
  self-contained copy of the whole database (SQLite's `VACUUM INTO`, `GET /api/backup`), admins only. The CLI never
  overwrites a file.
- Datagma in the phone number waterfall, after RocketReach: mobiles first, with the line type; a miss is free.
- Kickbox email verification in the waterfall, after Bouncer: deliverable, undeliverable, accept-all and disposable,
  with its Sendex score as the confidence.
- Send to Fivetran: every row of a table goes to a Fivetran Webhooks connection, which loads it into its warehouse.
  Remembers the URL and secret header per table (the secret stays on the server); `dust export-fivetran` too.
- Find with G2 buyer intent: the companies researching your product, its category or its competitors on G2, highest
  intent score first, with their activity and when they were last seen. No credits (part of a G2 Buyer Intent plan).
  In the Find dialog, `dust find --g2-product`, and `find_prospects` (`intent_product`, `min_intent`, `active_days`).
- Find by buying signals with Apollo: the tools a company uses, the job titles it is hiring for, and a funding
  round in the last 3 to 24 months. In the Find dialog, `dust find --technology/--hiring/--funded-since` and
  `find_prospects` (`technologies`, `hiring`, `funded_since`).
- Scheduled tasks: Ask Dust carries out an instruction on its own every hour, day, weekday or week. Steps that
  would wait for a yes are refused unless the task allows them; every run is logged with its steps and report.
  Admin-only, at `/api/agent-tasks`.
- Companies House as a free source: a **UK company record** enrichment (company number, registered name, status, incorporation date, SIC codes, registered address, directors) from a company name or number. A name must match the register exactly, never a near match. Key: Settings or `COMPANIES_HOUSE_API_KEY`.
- The column dialog guesses a "Company" (or "Organisation", "Account") column for a company name, and a "CRN" or "Registration number" column for a company number.
- Lookalike companies: **Similar to** in Find (and `dust find --similar-to`, MCP `similar_to`) finds companies like the ones you name through Ocean.io, by country and headcount, at 0.2 Ocean.io credits per company. Its key goes under Settings → Find (search only) or `OCEAN_API_KEY`.
- **Attio as a CRM.** Push rows to Attio as people (matched by email) or companies (matched by domain) through
  Attio's upsert, with write-back of the record IDs; import people or companies into a new table; and keep a table in
  step with *Keep in sync*. Email addresses, phone numbers and domains are added to, never replaced, and first and
  last name columns become one Attio name. Use an access token (`ATTIO_API_TOKEN` or Settings). In the app, the CLI
  (`dust import-crm attio`, `dust sync --crm attio`) and the MCP tools.
- **RocketReach.** Mobile and direct-dial numbers from a LinkedIn profile, with your own key (`ROCKETREACH_API_KEY` or
  Settings), after Lusha in the Find phone number waterfall. A mobile beats a direct dial, and RocketReach's grade
  becomes the confidence. A lookup that is still running is checked again for up to 2 minutes, never looked up twice.
- **Enrow.** Verified work emails with your own key (`ENROW_API_KEY` or Settings), after LeadMagic in the Work email
  waterfall. Enrow answers asynchronously, so Dust starts the search and polls for the result for up to 2 minutes;
  a blip while polling never starts a second, paid search. A search that finds nothing is usually free, and each
  cell records what Enrow says it charged.
- **Bouncer.** Email verification with your own key (`BOUNCER_API_KEY` or Settings), after NeverBounce in the Verify
  email waterfall. Its score becomes the confidence; catch-all, disposable and toxic addresses are flagged, and an
  address it can't check goes to the next verifier.
- **NeverBounce.** Email verification with your own key (`NEVERBOUNCE_API_KEY` or Settings), right after ZeroBounce
  in the Verify email waterfall: valid, invalid, catch-all or disposable. An address it can't check goes to the next
  verifier, and each cell records the credits NeverBounce says the check used.
- **Social mentions and topic intent signals.** Two more ready-made signals, both a web search with Claude per
  company: *Social mentions* (daily) finds the most notable recent post about it on LinkedIn, X, Reddit, Hacker News
  or a forum; *Topic intent* (weekly) asks you for a topic and looks for signs the company is working on it, such
  as job posts, blog posts and talks. A new answer fires the signal.
- **Find people or companies with Prospeo.** A third source for building a list, with your own Prospeo key: people
  or companies by title, keywords, location, headcount and domain, 1 credit per page of up to 25 (pages seen again
  within 30 days are free). Results carry no email, so the email waterfall finds them. Also `dust find --provider
  prospeo` and the MCP tool `find_prospects`.
- **Mailshake.** Send → Add to a campaign (and `dust send`, the MCP tools and automations) adds rows to a
  Mailshake campaign with your own key (`MAILSHAKE_API_KEY` or Settings). Dust waits for Mailshake's import to
  finish, so the toast says who was already in the campaign, unsubscribed or past the account's limit. Archived
  campaigns aren't offered.
- **LeadMagic.** A new provider for work emails, mobile numbers from a LinkedIn profile and email checks, with
  your own key (`LEADMAGIC_API_KEY` or Settings). It joins the email waterfall after Findymail, the phone waterfall
  after Prospeo, and the verification waterfall after ZeroBounce. Misses and unknown checks cost nothing, so the
  next provider gets a go.
- **Automations.** A table can act on each row once, when the row comes to match a condition: add it to the campaign
  of the table's last send, push it to a CRM with the mapping of its last push, or post it to a webhook as JSON (with a
  line Slack and Teams show as is). Edits, runs, imports, inbound webhooks and CRM syncs all count; rows that matched
  before are left alone unless you say otherwise. Each has a log; a webhook that's down is tried again, and one
  that stays down turns its automation off.
  Agents can make and list them with the MCP tools `automate` and `list_automations`, and `dust automations`
  lists them or turns one on or off from a script.
  Above them, **How rows flow** shows where a table's rows come in, which columns fill themselves in, and where
  rows go out (`GET /api/tables/{id}/flow`).
- **Pipedrive.** Send -> Push to Pipedrive writes a table's rows as people (matched by exact email) or organizations
  (by exact name) with a personal API token, writing each person's ID back; Import from CRM reads them into a new
  table, and Keep in sync, `dust sync --crm pipedrive` and the MCP tool `sync_with_crm` work with it too.
- **Salesloft cadences.** Send -> Add to a campaign (and `dust send --tool salesloft`, and the MCP tool
  `send_to_campaign`) adds a table's people to a Salesloft cadence with an API key: each is found by email or created
  as a person (never overwritten), then added; someone already on it counts as already there.
- **Export to Databricks.** Send -> Export to Databricks (and `dust export-databricks`) copies a table into a Delta
  table through a SQL warehouse's Statement Execution API with an access token: rows are staged and one MERGE inserts,
  updates and deletes, so exporting again mirrors the table. Set the warehouse and token in Settings or
  `DUST_DATABRICKS_URL` and `DUST_DATABRICKS_TOKEN`.
- **Import from Databricks.** Import from a warehouse with source Databricks (and `dust import-databricks`, and the MCP
  tool `import_from_databricks`) makes a table from one query on the SQL warehouse, compiled first with EXPLAIN so only
  a query runs; it refreshes like the other warehouse imports.
- **Google Ads Customer Match audiences.** Send -> Add to a campaign -> Google Ads adds a table's people to a customer
  list through Google's Data Manager API, signed in as the Google service account Dust uses for Sheets, as SHA-256
  email hashes (Gmail addresses without dots or +tags), up to 10,000 per request. Set the Google Ads account id in
  Settings (`GOOGLE_ADS_ACCOUNT_ID`). Also in the CLI (`dust send --tool googleads`) and MCP.
- **LinkedIn Matched Audiences.** Send -> Add to a campaign -> LinkedIn Ads adds a table's people to a contact-list
  audience in any ad account the token reaches, as SHA-256 email hashes with name, title and company, up to 5,000 per
  request, with LinkedIn's answer for each person. Needs a token with `rw_dmp_segments`, which LinkedIn grants to apps
  it approves for Matched Audiences. Also in the CLI (`dust send --tool linkedinads`) and MCP.
- **Meta ad audiences.** Send -> Add to a campaign -> Meta adds a table's people to a customer-list Custom Audience in
  any ad account your system-user token reaches, matched by email, first and last name, normalized and hashed with
  SHA-256 before they leave Dust, up to 10,000 per request in one upload session. Clear messages for unaccepted
  Custom Audience terms and rejected tokens; also in the CLI (`dust send --tool meta`) and MCP.
- **Per-table sharing.** A table can be kept to the people its owner picks, each as viewer or editor (capped at
  their role in the Dust); admins always see every table. To anyone else it doesn't exist: it's left out of the table
  list and signals, and every `/api/tables/{id}` route answers 404, including events, exports, lookups into it and
  audiences from it. Ask Dust is off for someone any table is kept from. `GET`/`PUT /api/tables/{id}/access`; the
  people icon in the table header opens it.
- **Activity: an audit log for admins.** Every change through the API is recorded by who made it (a person, the
  server token, or SCIM) in plain words ("Deleted a table", "Ran a column", "Exported a table as CSV"), with the table
  or person it touched; so are sign-ins, wrong passwords and single sign-on. Refused calls and reads (apart from
  exports) aren't, and values, prompts and keys never are. It shows at the bottom of People with *Show older*, is
  admin-only at `GET /api/audit`, and keeps the latest 50,000 entries.
- **SCIM 2.0 provisioning** for team accounts at `/scim/v2` (set `DUST_SCIM_TOKEN`): Okta and Microsoft Entra ID
  create, update, turn off and delete people by themselves. Users only; filters `userName`, `externalId` and work
  email with `eq`; PATCH in both Entra's (capitalised ops with paths) and Okta's (path-less value object) shapes;
  service provider config, schemas and resource types. A turned-off person is signed out and can't sign in by password
  or single sign-on until turned back on, and People marks them. The last admin can't be turned off or removed.
- **Single sign-on (OpenID Connect)** for team accounts: set `DUST_OIDC_ISSUER`, `DUST_OIDC_CLIENT_ID` and
  `DUST_OIDC_CLIENT_SECRET` and the sign-in screen offers *Sign in with ...* (Okta, Entra ID, Google Workspace, Auth0,
  Keycloak, ...). Code flow with PKCE (S256), state and nonce; the ID token's issuer, audience (only this app),
  authorized party, expiry and nonce are checked, and the issuer must be https. A first sign-in links to the account
  with the same verified email, later ones go by the provider's subject; people at `DUST_OIDC_ALLOWED_DOMAINS` get an
  account with `DUST_OIDC_DEFAULT_ROLE`, anyone else is turned away. The callback hands the browser a one-time code
  (60 seconds) that the app trades for the session, so a session never appears in a URL.
- **Team accounts**: open *People* in the left menu and add the first account, an admin; from then on everyone signs
  in with an email and password and has a role. Viewers see every table and can export CSV but change nothing,
  editors also edit and run tables, and admins also change settings and API keys and manage people. The server
  enforces the roles on every call (403 with the reason); the app hides what a role can't do and makes Settings
  read-only for non-admins. Passwords are PBKDF2-SHA256 with 600,000 rounds, sessions are random tokens stored only
  as a hash and last 14 days, a new password signs that person out elsewhere, five wrong passwords lock an email
  for 15 minutes, an unknown email costs a hash like a real one, and the last admin can't be removed or demoted.
  `DUST_TOKEN` still works, as an admin, for the CLI and MCP; without accounts nothing changes. `/api/health` no
  longer needs a token, so container health checks work behind one.
- **ZeroBounce email verification**: a new provider for *Verify email*, tried right after the free MX check. Its
  statuses map onto the ones the other verifiers use (valid, invalid, accept_all, disposable, do_not_contact), and an
  address it can't check is free and left for the next verifier. Set `ZEROBOUNCE_API_KEY` or save it in Settings.
- **Apollo sequences**: *Send → Add to a campaign* adds rows to an Apollo sequence with the Apollo key Dust already
  uses to find people (Settings shows that key once, for both). Leads are found or created as contacts by email
  (`contacts/bulk_create` with dedupe, never overwriting), then enrolled from one of your Apollo mailboxes; people in
  this sequence or active or finished in another are skipped and counted as already there, and other skips are listed
  in words. No custom variables: Apollo sequences read Apollo's own fields (the dialog leaves any out, the API and
  CLI refuse them). Also: which tools send from a mailbox or account is now one helper, `sending.Sender`.

- **HeyReach**: *Send → Add to a campaign* adds rows to a HeyReach LinkedIn campaign with your own API key, sent from
  one of your LinkedIn accounts (`GET /api/sending/heyreach/mailboxes` lists them; `--from` in `dust send`, `from` in
  `send_to_campaign`). Leads are matched on their LinkedIn profile URL, however it's written, so rows without one are
  left out and a profile in two rows is sent once; paused and finished campaigns are never resumed by a push.
  `HEYREACH_API_KEY` or a key in Settings.

- **Reply.io**: *Send → Add to a campaign* adds rows to a Reply.io sequence with your own API key (API v3). Leads are
  created as contacts and enrolled 100 at a time; a person Reply.io already has is left alone and counted as already
  there; a lead needs a first name, and the dialog, API, CLI and MCP tools say so before anything is sent. Refusals
  (opted out, bounced before, blacklisted) are listed by email. `REPLYIO_API_KEY` or a key in Settings.

- **Refresh warehouse imports**: a table imported from Postgres, BigQuery or Snowflake remembers its query and a key
  column (guessed as the first whose values are all there and all different). **Refresh** in the table header runs
  the query again: new rows are added, changed values updated and new result columns added; rows the query no longer
  returns stay, and a blank never clears a cell. On demand, or hourly, daily or weekly
  (`GET|PUT /api/tables/:id/refresh`, `POST /api/tables/:id/refresh/run`, `dust refresh <table>`, MCP tool
  `refresh_import`, 31 tools).

- **Ask Dust**, an agent inside the app: a chat panel (sidebar, *Ask Dust*) where Claude works through the same
  31 tools as the MCP server, step by step, knowing which table is open. Steps that delete or merge, spend credits,
  query a warehouse or reach outside Dust wait for Approve or Decline; a new message while one waits declines it.
  Each turn is at most 12 model steps, tool answers over 40,000 characters are cut, and long chats drop their
  oldest turns. `POST /api/agent`, streamed as server-sent events. The MCP server and the agent now share one
  tool list.

- **Import from Snowflake**: Snowflake joins Postgres and BigQuery in **Import from a warehouse**. The query is compiled
  first as `EXPLAIN SELECT * FROM (query)`, which runs nothing and only a query passes, then run as the connection's
  user; every result partition is read, and dates and timestamps come back in RFC 3339
  (`POST /api/tables/import/snowflake {query, name?}`, `dust import-snowflake <query>`, MCP tool
  `import_from_snowflake`, 30 tools).

- **Import from BigQuery**: the sidebar's import button is now **Import from a warehouse**, with Postgres or BigQuery as
  the source. A BigQuery import runs one GoogleSQL query with the Google service account after a dry run confirms it
  is a `SELECT` (`POST /api/tables/import/bigquery {query, name?}`, `dust import-bq <query>`, MCP tool
  `import_from_bigquery`, 29 tools). All pages are read; timestamps come back in RFC 3339.

- **Import from Postgres**: one read-only SQL query against the Postgres connection in Settings becomes a new table
  (sidebar, `POST /api/tables/import/postgres {query, name?}`, `dust import-pg <query>`, MCP tool
  `import_from_postgres`, 28 tools). Writes, a second statement, more than 50,000 rows and queries over 60 seconds
  are refused with a message saying what to change.

- **Person from hashed email**: a new enrichment that asks People Data Labs, then Apollo, who is behind an MD5 or
  SHA-256 email hash, and keeps their name, title, company, work email and LinkedIn with the cell (shown under *Also
  found* in the cell panel). Anything that isn't a hash fails before a request, so it costs nothing.
- **Account agents: changes you approve.** *Ask before changing a value* on an AI column keeps a run's new answers
  beside the value as proposals: the cell shows *to review*, a bar counts what's waiting, and **Review** approves
  or rejects them one by one or all at once. Approving writes the value (the old one becomes the previous one, with
  a history entry) and lets formulas, auto-run columns and CRM pushes follow; nothing unapproved reaches them. A
  change approved while a run is still going is kept, a run that fails or finds nothing leaves an approved value
  as it is, and an answer you rejected isn't proposed again. API `GET`/`POST /api/tables/{id}/proposals`, MCP
  `list_proposals` and `review_proposals` (27 tools).
- **AI columns that remember** (the first part of account agents): *Remember what it found* shows a re-run the
  cell's last answer and when it was found, and asks what changed. An answer of NO CHANGE keeps the cell, its sources
  and its history as they are, so scheduled re-runs of an account list only change what really changed. Also over
  the API (`"memory": true`) and MCP (`add_column` with `ai.memory`).
- **Export to Snowflake**: *Send → Export to Snowflake* (or `dust export-snowflake <table> [--to schema.table]`)
  mirrors a table into Snowflake through its SQL API, signed in with key-pair authentication (no driver, no password
  stored). Settings takes the connection (`snowflake://USER@ACCOUNT/DATABASE?warehouse=WH`) and a private key, and
  shows the `ALTER USER … SET RSA_PUBLIC_KEY` statement and fingerprint for the user. Rows load into a transient
  staging table, then one transaction inserts new rows, updates changed ones and deletes the rest; names are upper
  case, new columns are added, and a table Dust didn't make is never written to. API
  `GET/POST /api/tables/{id}/export/snowflake`; env `DUST_SNOWFLAKE_URL` and `DUST_SNOWFLAKE_PRIVATE_KEY`.
- **Audiences**, live segments: *New audience* makes a table that keeps itself in step with the rows of other
  tables, each narrowed by one of its saved views, merged on a key column (Email, Domain) with the first source's
  values winning. It refreshes on its own a moment after a source changes, or on *Refresh*: matching rows come in,
  rows that stop matching leave, and columns added to the audience keep their values. *Stop* turns it back into a
  plain table. Saved-view filters are now read the same way on the server as in the app. API `POST /api/audiences`,
  `GET/PUT/DELETE /api/tables/{id}/audience`, `POST /api/tables/{id}/audience/refresh`; MCP tools
  `create_audience` and `refresh_audience`. A table an audience takes its rows from can't be deleted until that audience
  is edited or stopped; while a source can't be read (its key column renamed, its view deleted) the audience
  keeps its rows and values and says why.
- **Export to BigQuery**: *Send → Export to BigQuery* (or `dust export-bq <table> [--to dataset.table]`) mirrors a
  table into BigQuery with the Google service account key Sheets uses, one STRING column per column keyed by
  `dust_row_id`. The dataset and table are made if missing; each export loads the rows into a staging table (free in
  BigQuery) and runs one `MERGE` that updates, inserts and deletes, adding new columns and leaving columns added in
  BigQuery alone. A table Dust didn't make is never written to, and the last target is remembered per table. API:
  `GET/POST /api/tables/{id}/export/bigquery`.
- **Saved columns**, reusable building blocks: *Save for other tables* in a column's menu keeps an enrichment,
  AI, HTTP, formula or lookup column, and *Add column → Saved* adds it to any table. The columns it reads are kept by
  name and matched by name in the new table, or picked when the table calls them something else (prompts and
  templates follow the pick); everything else about the column comes along. API `POST
  /api/tables/{id}/columns/{col}/save`, `GET /api/saved-columns`, `POST /api/tables/{id}/saved-columns/{saved}`,
  `DELETE /api/saved-columns/{id}`; MCP tools `save_column`, `list_saved_columns` and `add_saved_column`.
- **Outreach**: *Send → Add to a campaign* adds rows to an Outreach sequence, sent from the mailbox you pick.
  Outreach has no API keys, so it is connected by signing in: register an app in Outreach's developer portal with
  the redirect URI Settings shows, add its client ID and secret (or `OUTREACH_CLIENT_ID` and
  `OUTREACH_CLIENT_SECRET`), and click **Connect Outreach**. The tokens stay on the server, are never shown, and
  refresh themselves (one refresh at a time, keeping the new refresh token Outreach hands out each time); a
  revoked connection says to connect again. Each lead is found by email or created as a prospect, then added to the
  sequence; people already in it are left alone. Columns fill Outreach's own custom fields (`custom1` to
  `custom150`), which sequence templates read; someone already in Outreach gets theirs updated. Behind a proxy, `DUST_PUBLIC_URL` sets the redirect URI's host.
  Also `dust send --tool outreach --from <mailbox>`, `from` on the MCP tool `send_to_campaign`, and
  `GET /api/sending/outreach/mailboxes`.
- **Automatic CRM sync**: *Send → Keep in sync with a CRM* keeps a table and a HubSpot or Salesforce object in step
  every hour, day or week. Pull reads the CRM's records into a table imported from it, matched by the record ID
  column: new records become rows (so auto-run columns enrich them) and changed values are updated, without ever
  clearing a cell. Push sends the table with the mapping saved by its last push. *Sync now* runs it on the spot and
  each run says what it did; a failed run says why and the next one still happens. Also
  `GET/PUT/DELETE /api/tables/{id}/crm-sync`, `POST /api/tables/{id}/crm-sync/run`, `dust sync` and the MCP tool
  `sync_with_crm`.
- **Champion tracking**: on a job-change column (*Add column → Signal → Job change*), *When they move* adds the
  person at their new company as a new row, in the same table or one you pick, when the weekly check finds they
  moved. The row gets their name, LinkedIn URL, the new company and its domain (Apollo and People Data Labs now
  return a person's company domain), and the old company under *Previous company*; their old email and title stay
  behind so auto-run columns can fill in new ones. Each move is added once. Over MCP, `add_column` takes `signal`
  and `champions`.
- **Add leads to Smartlead, Instantly or Lemlist**: *Send → Add to a campaign* adds a table's rows (all, the rows in
  view or the ones selected) as leads to one of your campaigns, with your own API key. Leads are matched by email:
  each address goes once, rows without a usable email are left out, and people already in one of your campaigns are
  left alone. Lead fields are guessed from column names, and any column can fill one of the campaign's own template
  variables, such as an AI-written opener. The push runs in the background and a toast says how many leads were
  added, already there, refused or left out; the dialog remembers the last campaign and mapping. Also
  `GET /api/sending/tools`, `GET /api/sending/{tool}/campaigns`, `POST /api/tables/{id}/send`, `dust campaigns`,
  `dust send` and the MCP tools `list_campaigns` and `send_to_campaign`.
- **Find people and companies**: build a list from scratch. *Find people or companies* (sidebar) searches Apollo or
  People Data Labs, with your own key, by job title, industry or keywords, location, headcount and company domains,
  and puts what it finds in a new table whose columns the email and person waterfalls take as they are. The dialog
  says what a search costs before it runs (Apollo's people search is free and each person revealed costs a credit;
  its company search costs a credit per 100; People Data Labs a credit per record). Rate limits are retried, but a
  request that costs credits is never sent again after a timeout or server error, so nothing is paid for twice. Rows
  already paid for are kept when a provider fails part-way, and a search finishes even if the browser, the CLI or an
  MCP client stops waiting. Several keywords widen an Apollo people search (each is a search of its own). Also
  `POST /api/tables/find`, `GET /api/find/providers`, `dust find people|companies` and the MCP tool
  `find_prospects`.

- **A demos page, [`demos/README.md`](demos/README.md):** every user scenario recorded, each with a GIF that plays on
  GitHub and a full-quality video: from a first table, enrichment waterfalls, AI and HTTP columns, signals, run
  conditions and budgets, lookups, duplicates and lead scores to Google Sheets, HubSpot and Salesforce, webhooks,
  Postgres, settings, the command line and an agent working over MCP (real commands and real MCP calls beside the
  live app). The stand-in Claude gains plausible demo answers (`FAKE_DEMO=1`), and a stand-in for the enrichment
  providers and the APIs the demos call joins the fakes. `pnpm demo:record [scene…]` records them against the built app, and
  `DUST_STANDIN_URL` sends every provider, HTTP column and signal call to one local stand-in (for demos and tests
  only; the server warns when it's set). The README's demos moved from `docs/` to `demos/`.
- **The formula helper and Google Sheets from the command line and MCP:** `dust formula <table> "<description>"
  [--add <name> | --column <formula column>]` shows Claude's formula and its first values and can add it;
  `dust import-sheet <link>` and `dust export-sheet <table> [--url] [--tab]` move tables in and out of Google Sheets.
  MCP gains `suggest_formula` (read-only; returns the formula as `add_column` takes it), `import_google_sheet` and
  `export_to_google_sheet` (marked destructive, since it replaces the tab). The API, the CLI and MCP share one
  implementation, and a cancelled MCP call now cancels its request to Claude or Google.
- **Recorded demos in the README** of the AI formula helper and Google Sheets import and export: GIFs, and the
  full Playwright videos in `docs/videos`. `pnpm demo:record` re-records them against the built app and the
  browser tests' stand-ins for Claude and Google (now able to write domain, full-name and lead-score formulas
  from a table's real columns), checking every step like a test.
- **Google Sheets import and export:** import a tab as a table from its link (no setup for sheets shared with
  anyone with the link), and write a table into a tab with a Google service account (Settings or
  `DUST_GOOGLE_SERVICE_ACCOUNT`): the tab is created or replaced, values are written as text, and the sheet and
  tab are remembered for the next export. Errors say what to do: share the sheet with the service account, check
  the link, or pick one of the tabs that are there.
- **AI formula helper:** describe a formula in plain words in the column dialog and Claude writes it (domain,
  first or last name, lowercase, trim, a template or a lead score). The server checks it like a saved formula,
  gives Claude one more try with the problem when it doesn't check out, and previews it on the first 5 rows;
  it fills the form only when you choose to. `POST /api/tables/{id}/formula/suggest`.
- **Lead score columns:** a formula (`op: score`) that adds up points for the rules a row passes (the same tests as
  run conditions, up to 30 rules, points from -10,000 to 10,000). Each cell keeps its breakdown, shown in the cell
  panel as the rules that counted, and the header's tooltip lists the rules. Scores recompute when a cell they read
  changes; columns a score reads can't be deleted from under it. MCP `add_column` and `describe_table` support it.
- **Find and merge duplicate rows:** a toolbar button opens a preview of the rows that match on the chosen columns
  (case, spaces, `www.` and URL paths ignored), what a merge fills and which values in conflict it drops; merging
  keeps each group's first row, fills its empty cells from the others and deletes them in one transaction. Groups can
  be left out, and a group that changed since the preview is refused. API `POST /api/tables/{id}/duplicates` and
  `/duplicates/merge`, `dust dedupe <table> --by <columns> [--merge]`, and MCP `find_duplicates` /
  `merge_duplicates`. Nothing merges while a column of the table is running.
- **Lookup columns:** a new column type that, for each row, finds the rows of another table whose match column
  equals this row's key (case and spaces ignored) and shows the first non-empty value, every distinct value, or
  the number of matches, with the cell panel saying how many rows matched. Free, and runnable like an enrichment
  (auto-run on key changes, schedules, run conditions). Deleting a table or column a lookup reads is refused with
  the columns that use it. MCP `add_column` takes `type: lookup`; `GET /api/tables/{id}/columns` lists a
  table's columns without its rows.
- **Run conditions:** an enrichment, AI or HTTP column can run only on rows that match its condition (up to 10
  rules on other columns: is, is not, contains, doesn't contain, is empty, is not empty, >, <; all or any must
  match). Every run respects it, by hand, automatic or scheduled, and skips the rest without spending. Runs report
  the rows skipped (`{queued, skipped}` from the run endpoint, `dust run`, and `skipped_by_run_condition` over MCP),
  the column header shows the condition, and MCP `add_column` takes `only_when`. When a column a condition reads
  changes, auto-run fills newly matching rows without re-running filled ones.

- **Export to Postgres:** Send → Export to Postgres (or `dust export-pg <table> [--to schema.table]`) mirrors a table
  into a Postgres table, one text column per column keyed by `dust_row_id`. Exporting again updates it in one
  transaction: changed rows updated, new rows and columns added, deleted rows removed; columns added in Postgres are
  kept, and a table Dust didn't make is never written to. The connection comes from Settings or `DUST_POSTGRES_URL`
  and its password is never shown again. API: `GET/POST /api/tables/{id}/export/postgres`. 5,000 rows export in
  about 0.1 s.
- **Saved views:** hide columns from their menu, then save the search, filters, sort and hidden columns as a named
  view from the **Views** menu. Views are kept with the table, so everyone using this Dust sees them; each has a
  link (`#/t/<table>/v/<view>`) that opens the table with it applied. A changed view shows "(edited)" until you save
  the changes into it. API: `GET/POST /api/tables/{id}/views`, `PATCH/DELETE /api/tables/{id}/views/{viewId}`; the
  table snapshot carries its views, and open tabs pick up changes live. 50 views a table at most.
- **AI reasoning and prompt versions:** an AI cell keeps the model's reasoning (its summarized thinking), shown in
  the cell panel; a column can turn it off ("Keep the model's reasoning", `reasoning: false`). Every change to an AI
  column's prompt, model, effort or web search is saved as a version: **Prompt history** in the column menu lists them
  with how many cells each filled, and restores any of them as the newest version. The cell panel says which version
  filled a cell and flags cells from an older prompt. API: `GET /api/tables/{id}/columns/{colId}/prompts` and
  `POST …/prompts/{version}/restore`.
- **A command line:** the `dust` binary also runs commands against a running server: `dust import` (a CSV
  file or standard input), `dust import-crm`, `dust run` (runs a column and waits, then reports filled, empty, failed
  and credits), `dust export` and `dust tables`, with tables and columns named by id or name. A new
  `GET /api/tables/{id}/columns/{colId}/run` reports a column's run and cell counts.
- **Import from HubSpot and Salesforce:** "Import from CRM" in the left menu reads HubSpot contacts or companies,
  or Salesforce leads, contacts or accounts, into a new table, with the fields you pick and up to 10,000 records
  (`POST /api/crm/{crm}/{object}/import`). Each row keeps its record ID, so pushing the enriched rows back updates
  those records instead of creating new ones.

- **A credit budget per column:** set one from the column menu ("Credit budget…") and a run stops once the column
  has spent it, across all its runs, scheduled re-runs and auto-runs included. Rows it didn't reach stay as they
  were, the run is listed as "stopped at the budget", and a toast says so. A column already at its budget won't start
  (the API answers 409) until the budget is raised. The menu shows "12 of 50 credits spent". Set it over the API as
  `config.budget`; MCP `run_status` reports `credit_budget`. Rows already in flight can take it slightly over.
- **Credits per column and per run:** each run of a column is recorded with the provider credits it spent, by
  provider. A running column shows its spend next to its progress, a toast says what the run used when it ends
  ("Work email: this run used 14 credits (Hunter 12, Apollo 2)"), each column's menu shows its total, and the
  **credits used** button by the table name lists totals by column and the last runs. Answers reused from the cache
  cost nothing, so a re-run of the same rows shows 0. Served at `GET /api/tables/:id/credits`; MCP `run_column`
  reports what the run spent and `run_status` each column's total. Credits are written as each cell spends them, so
  a stop or a restart never loses them. Totals start from this version: earlier runs aren't counted.

- **AI prompt presets:** start an AI column from Summarise, Categorise, Personalised opener, Fit score, Seniority or
  Extract from text. The prompt is filled in with the table's own columns; what only you can decide is left in
  `<angle brackets>`. MCP agents get them from `list_enrichments` and pass `ai.preset` to `add_column`.
- **Run history per cell:** each run, scheduled re-run and edit of an enrichment, AI or HTTP cell is kept (the last 20),
  with its value or error, source, time taken and credits. Shown in the cell panel, served at
  `GET /api/tables/:id/rows/:rowId/history?column=`, and in MCP `get_cell`.
- **MCP server** at `/mcp`: Claude Code, Claude Desktop, Cursor and other MCP clients can list, read and write
  tables (upsert by a key column), add formula, enrichment, AI and HTTP columns by name, run them and wait for the
  result. Same token as the API; without one it only answers localhost (`DUST_ALLOWED_HOSTS` adds names).
  `DUST_MCP=off` turns it off. No delete tools; running a column is flagged as spending credits.
- **Dark theme:** a Light / Dark / System menu at the top right of the header. System follows the OS live; the pick is
  remembered per browser and applied before the first paint, so a dark page never flashes white.
- **Collapsible menu:** the left menu shrinks to an icon rail (button next to the logo, or Ctrl+B / Cmd+B) so the
  table gets the width. Remembered per browser; every button keeps its name and a hover label.
- **Push to Salesforce:** send all, selected or filtered rows as leads or contacts (matched by email; converted leads
  are left alone) or accounts (matched by the record ID from the last push, else by website domain). Signs in with an
  External Client App's client credentials and keeps the session. Only fields the Run As user can write are offered,
  values are sent typed (numbers, true/false, dates) and cut to the field's length, and a push won't start without the
  fields Salesforce needs to create a record. Duplicate-rule blocks and other per-record errors land on their rows; a
  remembered record that was deleted is matched again. Settings: My Domain URL, consumer key, consumer secret (or
  `SALESFORCE_DOMAIN` / `SALESFORCE_CLIENT_ID` / `SALESFORCE_CLIENT_SECRET`).

- **Inbound webhook per table:** a URL of its own (`/hooks/hk_…`) that other tools POST rows to without the Dust
  token. Requests are signed (`X-Dust-Signature`, HMAC-SHA256 over timestamp and body, 5-minute replay window) or
  carry the secret (`X-Dust-Secret`). Optional upsert on a chosen column, new columns for new fields, nested JSON
  flattened to `a.b`, `X-Dust-Delivery` de-duplication, secret rotation with a 24-hour overlap, and a log of recent
  deliveries with the reason for each refusal. 1 MB / 1,000 rows per request.
- **Push to HubSpot:** send all, selected or filtered rows to HubSpot as contacts (matched by email) or companies
  (matched by domain, then by the record ID from the last push). Columns are matched to HubSpot properties by name
  and the mapping is remembered per table. Values are cleaned for each property's type, empty cells are never sent,
  rows HubSpot rejects are listed with the reason while the rest go through, and each row's record ID can be written
  back to a column. Pushes run in the background with live progress. Key: `HUBSPOT_ACCESS_TOKEN` or Settings.
- **More providers:** Dropcontact (work email, title, LinkedIn, mobile number and email verification; strongest in
  Europe; pay on success), Lusha (mobile and direct numbers from LinkedIn, work email; skips do-not-call numbers) and
  BuiltWith (every live technology across a company's site). *Find phone number* now also tries Lusha and
  Dropcontact for European numbers, and *Detect tech stack* asks BuiltWith first when it has a key, falling back to
  the free homepage scan.
- Sort any column A → Z or Z → A from its menu. Numbers sort by value, text naturally, and empty cells always go last.
- Search across every column, and filters: contains, doesn't contain, is, is empty, is not empty, greater than,
  less than, has an error, is low confidence. Rows must match every filter.
- Each table's view (search, filters, sort) is saved in the browser and restored on reload.
- With a search or filter on, running a column and "select all" only apply to the visible rows.
- **Run automatically** option on enrichment and AI columns: new rows are enriched as they arrive (from the grid or
  the API), cells re-run when a column they read changes, and auto-run columns chain into each other. Rows without
  the needed inputs wait; hand-typed values are never overwritten; rows that arrive mid-run are queued.
- **Signals:** six ready-made signals in *Add column → Signal* (job change, new title or promotion, headcount
  growth of 10%+, new funding round, tech-stack change, in the news). Any scheduled column can have a rule: the value
  changes, or a number goes up or down by at least N%. Signals go to a feed (sidebar, with a 7-day count), a live
  toast, and an optional webhook (Settings or `DUST_SIGNAL_WEBHOOK`; only its host is ever shown again; private
  addresses and redirects are refused; deliveries are queued one at a time and their outcome recorded).
- **Refresh now** in the column menu re-runs a column on the spot, the way a scheduled run would.
- A value appearing where a re-run found nothing before (a first funding round) now counts as a change.
- **New providers:** Prospeo (work email; mobile from LinkedIn) and Findymail (verified work email; US phone from
  LinkedIn; email verification). Apollo now also enriches companies: size, revenue, founded year, HQ, total and
  latest funding, technologies.
- **New enrichments:** *Find phone number* (from a LinkedIn URL) and *Detect tech stack* (free homepage scan of
  about 45 tools from scripts, tags and headers, then Apollo). *Enrich company* gains revenue, founded year,
  headquarters and funding outputs.
- The app now uses the Outfit font, bundled with the app (no request to Google Fonts).
- **Scheduled re-runs**: any enrichment, AI or HTTP column can re-run every hour, day or week on every row that
  has its inputs. A changed value keeps what it replaced and when (shown in the cell panel, marked with a dot, and
  found with the new "changed in the last 7 days" filter). Re-runs skip the provider cache, never touch values typed
  in by hand, keep the old value when a provider fails, and feed changes on to formulas and auto-run columns. When
  each column last ran is stored in the database, so an overdue column runs once after a restart.
- Fix: "Run all" now includes HTTP columns, and stopping a run puts cells back to the value they had.
- **HTTP request** column: call any API once per row (GET, POST, PUT, PATCH, DELETE) with `{{Column}}` values in the
  URL, headers and body, keep one field with an extract path, and test the request on one row before saving.
  API keys are `{{secret:NAME}}` references filled from `DUST_SECRET_NAME` on the server. Same protections as the
  website reader (no private or local addresses on any redirect hop, 1 MB cap, timeout), retries on 429 and 5xx,
  and the raw response is shown in the cell panel.
- `docs/clay-comparison.md`: Clay's products one by one, and where Dust stands on each.
- `POST /api/tables/:id/rows` accepts values keyed by column name, and rejects unknown or computed columns.

### Changed

- **Icons:** Hugeicons Stroke Rounded (the free, MIT-licensed set) replace Lucide, for a lighter, more modern look.
- **Tighter UI:** smaller buttons, inputs and grid rows (13 px text, 30 px rows). Export CSV, the CRM pushes and the
  inbound webhook sit under one **Send** menu, so the header stays on one line.

## [0.1.0] - 2026-12-29

First public release.

### Added

- Spreadsheet UI: CSV import (up to 50,000 rows), inline editing, rows and columns, a virtualized grid, keyboard
  navigation, resizable columns, CSV export with formula-injection protection.
- Column types: text, formula (domain, first/last name, lower, trim, templates), enrichment and AI research.
- Waterfall enrichment with recipes for work email, person, company and email verification. Providers: company
  website, email pattern, MX check (free), Hunter, Apollo and People Data Labs.
- Per-cell provenance: every provider tried, its result, confidence, time and credits.
- AI research columns with Claude, optional web search, effort control and source citations.
- 30-day provider cache shared across columns, retries with backoff, per-provider concurrency limits.
- Live updates across tabs over Server-Sent Events.
- Bring-your-own-keys settings; keys never reach the browser. Optional `DUST_TOKEN` access token.
- SSRF protection for the website reader, response size limits.
- Docker image, Docker Compose file, CI with unit, smoke, browser and Docker checks.

[0.1.0]: https://github.com/preethamsridhar/dust/releases/tag/v0.1.0
