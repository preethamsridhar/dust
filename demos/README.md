# Dust demos

Every user scenario in Dust, recorded. Each GIF below plays right here on GitHub; the link under it is the
full-quality video (WebM: download it, or open it in a browser).

All demos are recorded by a script with Playwright against the real, built Dust. Claude, Google, the
enrichment providers (Hunter, Apollo), HubSpot and Salesforce are local stand-ins, and every person and
company is fictional (`.example` domains). The commands and MCP calls on screen are really run, and what they
print is their real output. Each scene checks what it shows, like a test, so a demo can't show something Dust
doesn't do. To record them again:

```bash
pnpm build
pnpm demo:record              # every scene
pnpm demo:record cli mcp      # some of them
```

The Postgres scene needs a throwaway database, so it is skipped unless you give one:
`DEMO_POSTGRES_URL=postgres://… DEMO_POSTGRES_CONTAINER=<its docker container> pnpm demo:record postgres`.

The scenes are in [`e2e/demo/scenes.ts`](../e2e/demo/scenes.ts).

## Scenarios

| # | Scenario | Demo |
| --- | --- | --- |
| 1 | [Your first table: import a CSV, sort, filter, search and save a view](#1-your-first-table) | ✅ Recorded |
| 2 | [Find work emails with an enrichment waterfall, see where each came from, and verify them](#2-enrichment-waterfall) | ✅ Recorded |
| 3 | [AI research columns: presets, web search, the model's reasoning and earlier prompts](#3-ai-research-columns) | ✅ Recorded |
| 4 | [Call any API with an HTTP column](#4-call-any-api) | ✅ Recorded |
| 5 | [Keep data fresh: scheduled re-runs and signals when something changes](#5-schedules-and-signals) | ✅ Recorded |
| 6 | [Spend only where it counts: run conditions and credit budgets](#6-run-conditions-and-credit-budgets) | ✅ Recorded |
| 7 | [Lookup columns: pull a value from another table](#7-lookup-columns) | ✅ Recorded |
| 8 | [Find and merge duplicate rows](#8-duplicates) | ✅ Recorded |
| 9 | [Lead scores that explain themselves](#9-lead-scores) | ✅ Recorded |
| 10 | [Describe a formula, and Claude writes it](#10-the-formula-helper) | ✅ Recorded |
| 11 | [Google Sheets in and out](#11-google-sheets) | ✅ Recorded |
| 12 | [Import from and push to HubSpot and Salesforce](#12-hubspot-and-salesforce) | ✅ Recorded |
| 13 | [Feed rows in from anywhere with an inbound webhook](#13-inbound-webhooks) | ✅ Recorded |
| 14 | [Export to and import from Postgres](#14-export-to-postgres) | ✅ Recorded |
| 15 | [Export a table to BigQuery, again from a script, and import back and refresh](#15-export-to-bigquery) | ✅ Recorded |
| 16 | [Export a table to Snowflake, signed in with a key pair, and import back](#16-export-to-snowflake) | ✅ Recorded |
| 17 | [Script it from the command line](#17-the-command-line) | ✅ Recorded |
| 18 | [Let an agent work in your tables over MCP](#18-agents-over-mcp) | ✅ Recorded |
| 19 | [Settings: bring your own keys, and a dark theme](#19-settings-and-theme) | ✅ Recorded |
| 20 | [Find people and companies: build a list from scratch](#20-find-people-and-companies) | ✅ Recorded |
| 21 | [Add leads to a Smartlead, Instantly, Lemlist, Reply.io, HeyReach or Apollo campaign](#21-add-leads-to-a-campaign) | ✅ Recorded |
| 22 | [Connect Outreach by signing in and add leads to a sequence](#22-add-leads-to-an-outreach-sequence) | ✅ Recorded |
| 23 | [Saved columns: reuse a lead score in another table](#23-saved-columns) | ✅ Recorded |
| 24 | [Audiences: a live segment across two tables](#24-audiences) | ✅ Recorded |
| 25 | [Account agents: research that remembers, changes you approve](#25-account-agents) | ✅ Recorded |
| 26 | [Champion tracking: follow past buyers to their new company](#26-champion-tracking) | ✅ Recorded |
| 27 | [Keep a table and HubSpot in sync on a schedule](#27-keep-in-sync-with-a-crm) | ✅ Recorded |
| 28 | [Who is behind a hashed email](#28-person-from-hashed-email) | ✅ Recorded |
| 29 | [Ask Dust: an agent that works in your tables](#29-ask-dust) | ✅ Recorded |
| 30 | [Team accounts: viewers, editors and admins](#30-team-accounts) | ✅ Recorded |
| 31 | [Export a table to Databricks through a SQL warehouse, and import back](#31-export-to-databricks) | ✅ Recorded |
| 32 | [Push to Pipedrive and import back](#32-pipedrive) | ✅ Recorded |
| 33 | [Act on a row when it comes to match: add it to a campaign](#33-automations) | ✅ Recorded |
| 34 | [LeadMagic finds the emails Hunter missed, and mobile numbers](#34-leadmagic) | ✅ Recorded |
| 35 | [Add rows to a Mailshake campaign](#35-mailshake) | ✅ Recorded |
| 36 | [Find people with Prospeo, then find their emails](#36-find-people-with-prospeo) | ✅ Recorded |
| 37 | [Social mentions and topic intent signals](#37-social-mentions-and-topic-intent) | ✅ Recorded |
| 38 | [NeverBounce in the email verification waterfall](#38-neverbounce) | ✅ Recorded |
| 39 | [Bouncer in the email verification waterfall](#39-bouncer) | ✅ Recorded |
| 40 | [Enrow in the work email waterfall](#40-enrow) | ✅ Recorded |
| 41 | [RocketReach in the phone number waterfall](#41-rocketreach) | ✅ Recorded |
| 42 | [Attio as a CRM: push, write back, import](#42-attio) | ✅ Recorded |
| 43 | [Lookalike companies with Ocean.io](#43-lookalike-companies-with-oceanio) | ✅ Recorded |
| 44 | [UK company records from Companies House](#44-companies-house) | ✅ Recorded |
| 45 | [Scheduled tasks: Ask Dust on a schedule](#45-scheduled-tasks) | ✅ Recorded |
| 46 | [Find by buying signals](#46-find-by-buying-signals) | ✅ Recorded |
| 47 | [Buyer intent from G2](#47-buyer-intent-from-g2) | ✅ Recorded |
| 48 | [Send to Fivetran](#48-send-to-fivetran) | ✅ Recorded |
| 49 | [Kickbox email verification](#49-kickbox-email-verification) | ✅ Recorded |
| 50 | [Datagma phone numbers](#50-datagma-phone-numbers) | ✅ Recorded |
| 51 | [Backups](#51-backups) | ✅ Recorded |

## 1. Your first table

Import a CSV of leads, sort and filter it, search it, and save the view so its link opens it the same way.

<img alt="A CSV of leads imported, sorted by last name, a column hidden, searched, filtered to rows without an email, a cell edited, and the view saved" src="gifs/first-table.gif" width="860">

[Full-quality video](videos/first-table.webm)

## 2. Enrichment waterfall

Add a *Find work email* column that asks Hunter first, then Apollo for the people Hunter missed; open a cell to
see which provider found it, how confident it is, and what the run cost.

<img alt="A Work email enrichment column added with Hunter then Apollo; cells fill live, and a cell's details show Hunter found no match and Apollo found it, with its confidence and credit; then an Email check column verifies the found emails with ZeroBounce" src="gifs/waterfall.gif" width="860">

[Full-quality video](videos/waterfall.webm)

## 3. AI research columns

An AI column from a ready-made prompt, filled with Claude and web search; open a cell to see the model's
reasoning and its sources, and bring back an earlier prompt.

<img alt="Two AI columns added from presets (a company summary and a personalised opener); every row fills, a cell shows its source and the model's reasoning, and a changed prompt is restored from its history" src="gifs/ai-columns.gif" width="860">

[Full-quality video](videos/ai-columns.webm)

## 4. Call any API

An HTTP column that calls an API per row with the row's values, tested before it's saved, with a path into the
JSON answer.

<img alt="An HTTP request column calling a pricing API with each row's domain and a key from a server secret, tested on the first row, filling each row's plan; an unknown account fails clearly" src="gifs/http-column.gif" width="860">

[Full-quality video](videos/http-column.webm)

## 5. Schedules and signals

A column that re-runs daily, and a signal that fires when a re-run finds a change, shown in the signals feed.

<img alt="An HTTP column counting each company's open roles, set to re-run daily with a signal when it grows 25%; a refresh finds Acme went from 12 to 18, the signal pops up, and the Signals feed links back to the cell" src="gifs/signals.gif" width="860">

[Full-quality video](videos/signals.webm)

## 6. Run conditions and credit budgets

A column that only runs on the rows that match its rules, and a credit budget that stops a run before it
overspends.

<img alt="A work email waterfall that runs only where Employees is over 500, with a 2-credit budget; the run skips the small companies and stops at its budget, saying so" src="gifs/run-conditions.gif" width="860">

[Full-quality video](videos/run-conditions.webm)

## 7. Lookup columns

For each row, the matching rows of another table: the first value, all of them, or how many.

<img alt="A lookup column added to a table of leads: it finds each lead's domain in an Accounts table and shows the account owner; a lead with no account says no row matched" src="gifs/lookups.gif" width="860">

[Full-quality video](videos/lookups.webm)

## 8. Duplicates

Find rows that match on some columns (ignoring case, `www.` and URL paths), see what a merge keeps and drops,
and merge them.

<img alt="Find duplicates on a contacts table: matching on Email finds two groups, the preview shows what each merge keeps, fills and drops, and both are merged" src="gifs/duplicates.gif" width="860">

[Full-quality video](videos/duplicates.webm)

## 9. Lead scores

Points per rule, added up per row, recomputed whenever a cell changes, and a breakdown in every cell.

<img alt="A lead score built from three rules (Title contains VP +30, Employees over 500 +20, no email -10); a cell's breakdown, and a score that updates as soon as Employees is edited" src="gifs/lead-scores.gif" width="860">

[Full-quality video](videos/lead-scores.webm)

## 10. The formula helper

Describe a formula in plain words; Claude writes it, Dust checks it, tries it on the first rows, and fills the
column dialog. Nothing is saved until you add the column.

<img alt="Typing &quot;the company domain from their website&quot; and &quot;score VPs at big companies higher&quot;: Claude writes each formula, Dust shows its values on the first rows, the columns are added, and a score explains itself" src="gifs/formula-helper.gif" width="860">

[Full-quality video](videos/formula-helper.webm)

## 11. Google Sheets

Import a tab of a Google Sheet from its link, then write an enriched table back into a new tab of the same
sheet (with a Google service account).

<img alt="A sheet of leads imported from its link, then the scored table exported into a new tab of the sheet, Domain and Score columns included" src="gifs/google-sheets.gif" width="860">

[Full-quality video](videos/google-sheets.webm)

## 12. HubSpot and Salesforce

Import HubSpot contacts into a table with the fields you pick, and push rows to HubSpot or Salesforce, again to
update them.

<img alt="HubSpot contacts imported into a new table with the fields picked; then a table pushed to Salesforce as leads, columns matched by name, a row without a company listed as skipped, and the record IDs written back" src="gifs/crm.gif" width="860">

[Full-quality video](videos/crm.webm)

## 13. Inbound webhooks

An outside tool posts signed rows to a table's webhook, and they appear live.

<img alt="An inbound webhook turned on for a table, then signed rows posted to it appear live, one updating an existing row by email; the delivery log shows a forged request refused" src="gifs/webhooks.gif" width="860">

[Full-quality video](videos/webhooks.webm)

## 14. Export to Postgres

Copy a table into a Postgres table, then again to the same place: rows added, updated and deleted to match. Then
the other way: a read-only SQL query on that Postgres becomes a new table.

<img alt="A table exported to Postgres from the Send menu; a terminal queries the rows in Postgres, a cell changes in the app, dust export-pg runs again, and the query shows the row updated; back in the app, Import from a warehouse turns a query for the top three leads into a new table" src="gifs/postgres.gif" width="860">

[Full-quality video](videos/postgres.webm)

## 15. Export to BigQuery

Copy a table into BigQuery with the Google service account Sheets already uses, then change it and export again
from a script (`dust export-bq`): one MERGE updates the changed row and removes the deleted one. Then
the other way: Import from a warehouse runs a read-only BigQuery query into a new table. After a new lead lands
upstream, the imported table's Refresh runs the query again (daily from now on) and adds it.

<img alt="Send, Export to BigQuery to sales.scored_leads in the acme-analytics project; the stand-in BigQuery shows five rows keyed by dust_row_id; a terminal runs dust export-bq after a title changes and a row is deleted, and BigQuery then shows four rows with the new title; back in the app, Import from a warehouse with source BigQuery reads the four rows back into a new table; after a new lead is exported, Refresh from BigQuery, set to every day, adds it as a fifth row" src="gifs/bigquery.gif" width="860">

[Full-quality video](videos/bigquery.webm)

## 16. Export to Snowflake

Connect Snowflake in Settings with a connection and a private key (Settings writes the `ALTER USER` statement that
lets the key in), copy a table into it, then change the table and export again from a script
(`dust export-snowflake`): one transaction updates the changed row and removes the deleted one. Then
the other way: Import from a warehouse runs a read-only Snowflake query into a new table.

<img alt="Settings with a Snowflake connection typed in and the ALTER USER statement Dust writes; Send, Export to Snowflake to SALES.SCORED_LEADS; the stand-in warehouse shows the rows keyed by DUST_ROW_ID; a terminal runs dust export-snowflake after a title changes and a row is deleted, and the warehouse then shows four rows with the new title; back in the app, Import from a warehouse with source Snowflake reads the four rows into a new table" src="gifs/snowflake.gif" width="860">

[Full-quality video](videos/snowflake.webm)

## 17. The command line

The same `dust` binary scripts a running server: import a CSV, have Claude write formulas (`dust formula`),
merge duplicates (`dust dedupe`), run an enrichment waterfall and wait for it (`dust run`), and export to a
Google Sheet (`dust export-sheet`) and a CSV. The app on the right fills in live.

<img alt="A terminal runs dust import, dust formula, dust dedupe, dust run, dust export-sheet and dust export, while the table beside it gains Domain, Work email and Score columns" src="gifs/cli.gif" width="860">

[Full-quality video](videos/cli.webm)

## 18. Agents over MCP

Dust is an MCP server at `/mcp`. An MCP client imports a Google Sheet, asks for a formula with
`suggest_formula`, adds and runs a work-email waterfall, scores the leads and writes them back to the sheet,
while the open table updates live. Any MCP client (Claude Code, Claude Desktop, Cursor…) makes these same calls
when you ask it in plain words.

<img alt="An MCP client calls import_google_sheet, suggest_formula, add_column, run_column and export_to_google_sheet; each call and its answer is shown, and the table beside it fills in" src="gifs/mcp.gif" width="860">

[Full-quality video](videos/mcp.webm)

## 19. Settings and theme

Save provider and Claude keys in Settings (they are never shown again), and switch to the dark theme.

<img alt="Settings: provider keys set on the server are labelled, a key saved in Settings is masked and never shown again; then the dark theme picked from the header" src="gifs/settings.gif" width="860">

[Full-quality video](videos/settings.webm)

## 20. Find people and companies

No list yet: search Apollo with your own key for VPs of Sales in Texas at companies of 50 or more, see what the
search costs first, and get a table of people with their company domains, emails and LinkedIn URLs, ready for the
waterfalls. Then the same for companies, by keyword and location.

<img alt="The Find people or companies dialog: job titles, location and headcount typed, the cost shown, then a table of three people found with Apollo; then a company search for software companies in Texas" src="gifs/find.gif" width="860">

[Full-quality video](videos/find.webm)

## 21. Add leads to a campaign

An enriched table with an AI-written opener per lead goes to a Smartlead campaign: the lead fields are guessed from
the column names, the opener fills one of the campaign's template variables, and leads are matched by email, so
nobody already in a campaign is emailed twice and rows without an email are left out. Then the same leads go to a
Reply.io sequence, to a HeyReach LinkedIn campaign, matched on their LinkedIn profiles, to Meta, LinkedIn and Google
Ads audiences as SHA-256 hashes, and to an Apollo sequence with the Apollo key Dust already has, and a Salesloft cadence, finding or creating each person
by email.

<img alt="Send, Add to a campaign: Smartlead and the Q1 VP outreach campaign picked, lead fields guessed from the columns, the AI opener column mapped to an opener variable, and a toast saying 3 leads were added; then Reply.io and its Q1 VP outreach sequence, and a toast saying 3 leads were added there too; then HeyReach, its LinkedIn VPs campaign and a LinkedIn account to send from, and a toast saying 3 leads were added; then a Meta ad audience, Q1 VPs in the Acme US ad account, and a toast saying 4 people were added, hashed; then a LinkedIn Matched Audience the same way; then Google Ads, with the Google service account Dust already has, and a toast saying 4 people were sent; then Apollo and its Founders sequence, and a toast saying 3 leads were added; then Salesloft and its Q1 VPs team cadence" src="gifs/send.gif" width="860">

[Full-quality video](videos/send.webm)

## 22. Add leads to an Outreach sequence

Outreach has no API key: Settings shows the redirect URI for your Outreach app, and **Connect Outreach** signs in
and comes back connected. The same table then goes to an Outreach sequence, sent from a mailbox you pick, with the
AI opener in one of Outreach's custom fields (`custom1`). Each lead is found or created by email; Hedy was
already in the sequence and is left alone.

<img alt="Settings, Connect Outreach signs in and comes back connected; Send, Add to a campaign with Outreach, the Q1 VP outreach sequence and a mailbox picked and the AI opener mapped to custom1; the toast says 3 leads were added and 1 was already in a sequence" src="gifs/outreach.gif" width="860">

[Full-quality video](videos/outreach.webm)

## 23. Saved columns

A lead score tuned on one table is saved from its column menu. In another table, *Add column → Saved* adds it:
Employees and Email are found by name, and Title is picked as this table's *Job title*. Every row is scored at
once.

<img alt="A lead score saved from the Q1 VPs table with Save for other tables; in Inbound leads, Add column, Saved, the score picked, Title mapped to Job title, and every row scored" src="gifs/saved-columns.gif" width="860">

[Full-quality video](videos/saved-columns.webm)

## 24. Audiences

Combine a CRM table's *Leads* saved view with a table of job changes into one audience, merged on Email. A new lead
then comes in on its own, and a lead who became a customer leaves.

<img alt="New audience from HubSpot contacts narrowed by its Leads view and Job changes, matched on Email; the Hot leads table shows five rows; a new lead appears and a customer drops out on their own" src="gifs/audiences.gif" width="860">

[Full-quality video](videos/audiences.webm)

## 25. Account agents

An Accounts table gets an AI *News* column that remembers what it found and asks before changing a value. Its first
answers wait for review and land in the table once approved. A week later the re-run starts from those answers:
there is news at Acme and Initech to approve, and nothing new at Globex, whose cell stays as it was.

<img alt="An Accounts table gets a News column with Remember what it found and Ask before changing a value; three changes wait for review and are approved; a re-run finds news at Acme and Initech, approved one by one, and nothing new at Globex" src="gifs/agents.gif" width="860">

[Full-quality video](videos/agents.webm)

## 26. Champion tracking

A table of past buyers gets the ready-made job-change signal with champion tracking on. When the weekly check finds
that Katherine moved from Nasa to JPL, she is added as a new row at JPL, with Nasa as her previous company and her
old work email left behind, ready for an email waterfall to find the new one.

<img alt="Add column, Signal, Job change with When they move set to add them at the new company; after a refresh finds Katherine at JPL, a second Katherine row appears with JPL's domain and Nasa as her previous company" src="gifs/champions.gif" width="860">

[Full-quality video](videos/champions.webm)

## 27. Keep in sync with a CRM

A table imported from HubSpot gets an hourly sync that pulls new and changed contacts in by their record ID. A
contact added in HubSpot afterwards shows up as a new row on the next sync, ready for auto-run enrichments.

<img alt="Send, Keep in sync with a CRM: HubSpot contacts, pull ticked, every hour, turned on; after a contact is added in HubSpot, Sync now pulls 1 new contact and it appears in the table" src="gifs/crm-sync.gif" width="860">

[Full-quality video](videos/crm-sync.webm)

## 28. Person from hashed email

A table of site visitors known only by a hashed email gets a *Person from hashed email* column. People Data Labs
finds two of them by their SHA-256 hash, Apollo finds the MD5 one, and the fourth stays unknown. Each cell keeps the
person's name, title and company.

<img alt="Site visitors with SHA-256 and MD5 hashes; an enrichment column Who, Person from hashed email, fills work emails for three of four; the cell panel shows first name, last name, title and company" src="gifs/hashed-email.gif" width="860">

[Full-quality video](videos/hashed-email.webm)

## 29. Ask Dust

*Ask Dust* opens a chat beside the table. Asked what tables there are, it lists them with the *List tables* tool;
asked to merge the duplicate emails in this table, it finds one with *Find duplicate rows* and asks before merging.
After *Approve*, the duplicate row is gone and the table updates in place.

<img alt="The Ask Dust panel beside a Contacts table; it lists the tables, finds one duplicate email, shows an approval card for Merge duplicate rows, and after Approve the table drops to four rows" src="gifs/ask.gif" width="860">

[Full-quality video](videos/ask.webm)

## 30. Team accounts

*People* in the left menu creates the first account, an admin, which turns sign-in on. The admin adds Alan as a
viewer, then signs out; Alan signs in and sees the table, but none of the buttons that would change it. Then
Grace signs in with *Sign in with Acme SSO* and, being at an allowed domain, gets an editor account. Last, Grace keeps Q1 VPs to herself and Alan. Before that, Okta adds Katherine over SCIM and turns her off, and People marks her
*turned off*. Its Activity list below shows what SCIM, Ada and everyone else did.

<img alt="The People dialog: Ada creates the first admin account, then adds alan@acme.example as a viewer; after signing out, Alan signs in and sees the Q1 VPs table with View only in the sidebar and no buttons to edit it; then Grace Hopper signs in with Acme SSO as an editor" src="gifs/team.gif" width="860">

[Full-quality video](videos/team.webm)

## 31. Export to Databricks

Settings takes a SQL warehouse (its HTTP path, with the catalog tables go to) and an access token. Send → Export to
Databricks copies the table into a Delta table, keyed by `dust_row_id`. After a title changes and a row is deleted,
exporting again from a script (`dust export-databricks`) brings it up to date in one MERGE. Then Import from a
warehouse with source Databricks reads the four rows back into a new table.

<img alt="Settings with a Databricks connection and access token typed in; Send, Export to Databricks to sales.scored_leads in the main catalog; the stand-in warehouse shows five rows keyed by dust_row_id; a terminal runs dust export-databricks after a title changes and a row is deleted, and the warehouse then shows four rows with the new title; back in the app, Import from a warehouse with source Databricks reads the four rows into a new table" src="gifs/databricks.gif" width="860">

[Full-quality video](videos/databricks.webm)

## 32. Pipedrive

A table of three leads goes to Pipedrive as people: columns are matched by name, and the Job title column finds the
custom field with that label. The person IDs come back into the table, so pushing again updates the same three people.
Then Import from CRM reads Pipedrive's people back into a new table, with the custom field ticked.

<img alt="Send, Push to Pipedrive: email, first and last name matched, and Job title matched to a custom field; 3 created, with a Pipedrive person ID column filled in; pushing again says 3 updated; Import from CRM with Pipedrive picked and Job title ticked makes a Pipedrive persons table with names, emails and job titles" src="gifs/pipedrive.gif" width="860">

[Full-quality video](videos/pipedrive.webm)

## 33. Automations

An Inbound leads table went to a Smartlead campaign once. An automation named Hot leads to Smartlead says: when Score
is over 70, add the row to that campaign. Ada already scored 92, so she's left alone. When Katherine's score is edited
from 48 to 86, the automation adds her to the campaign within a second, and its log says so. It acts on each row
once, however often the row changes. Above the list, How rows flow shows the table's chain: rows come in, columns
fill themselves in, and the automation sends them out.

<img alt="The Automations dialog: a new automation named Hot leads to Smartlead, when Score is greater than 70, with Add to a campaign picked and the line Add to Smartlead's Q1 VP outreach campaign, with the fields of this table's last send; after Katherine's score is edited to 86, the automation says Acted on 1 row, and its log shows Adding 1 lead to Smartlead's Q1 VP outreach campaign" src="gifs/automations.gif" width="860">

[Full-quality video](videos/automations.webm)

## 34. LeadMagic

A table of four leads gets a Work email column. Hunter goes first and finds Ada and Alan. LeadMagic only sees the
rows Hunter missed and finds Katherine, and the cell's waterfall says so. Nobody has an email at Globex, so Hedy's
cell stays empty and costs nothing. Then a Mobile column finds a number for each LinkedIn profile.

<img alt="Add column: Find work email with LeadMagic ticked after Hunter; Ada's and Alan's emails come from Hunter, Katherine's from LeadMagic, as the cell details show (Hunter no match, Prospeo and Findymail skipped with no key, LeadMagic found); Hedy at Globex has no result; then a Mobile column fills a +1 415 555 number for every LinkedIn profile" src="gifs/leadmagic.gif" width="860">

[Full-quality video](videos/leadmagic.webm)

## 35. Mailshake

A table of four founders, each with an AI-written opener, goes to a Mailshake campaign. The campaign list shows the
live and paused campaigns (an archived one isn't offered), and the opener fills one of the campaign's text fields.
Dust waits for Mailshake's import, then the toast says what happened: two added, one already in the campaign, one
unsubscribed.

<img alt="Add to a campaign with Mailshake picked: campaign Founders in Austin (active), lead fields guessed from the columns, an opener variable filled from the AI opener column; then a toast: Added 2 leads to Mailshake's Founders in Austin campaign, 1 already in a campaign and left alone, 1 refused" src="gifs/mailshake.gif" width="860">

[Full-quality video](videos/mailshake.webm)

## 36. Find people with Prospeo

Find people or companies with Prospeo picked: the dialog says a search costs a credit per page of 25. Prospeo's
place names have commas in them, so the two places are separated with a semicolon. Prospeo finds two VPs of Sales
in Texas, with no emails, as its search never reveals them. A Work email column then runs the email waterfall and
fills both.

<img alt="Find people or companies with Prospeo: job titles VP Sales and Head of Sales, locations Texas, United States; Austin, Texas, United States; a new table of two people with company domains and an empty Email column; a Work email enrichment column then fills riley.park@acme.example and sam.okafor@umbrella.example" src="gifs/prospeo-find.gif" width="860">

[Full-quality video](videos/prospeo-find.webm)

## 37. Social mentions and topic intent

A table of three target accounts. A *Topic intent* signal is added with the topic "warehouse automation": the prompt
follows what's typed, and the weekly check finds a matching job post at Acme and Initech and nothing at Globex.
Then a *Social mentions* signal finds the most notable recent post about each company.

<img alt="Add column, Signal, Topic intent: a Topic field set to warehouse automation, the prompt updated to match; the column fills with Hiring a Head of Warehouse Automation for Acme and Initech and no result for Globex; then a Social mentions column fills with a Reddit thread for Acme and Initech" src="gifs/intent-signals.gif" width="860">

[Full-quality video](videos/intent-signals.webm)

## 38. NeverBounce

Three addresses get an Email check column with NeverBounce as the verifier. Acme's address is valid and Globex's is
a catch-all, which the cell details credit to NeverBounce. NeverBounce can't check the Initech address, so the next
verifier in the waterfall answers for it.

<img alt="Add an Email check column with Use NeverBounce ticked; the column fills: valid for ada@acme.example, accept_all for hedy@globex.example (the cell details name NeverBounce), and valid for alan@initech.example from the next verifier" src="gifs/neverbounce.gif" width="860">

[Full-quality video](videos/neverbounce.webm)

## 39. Bouncer

Two addresses get an Email check column with Bouncer as the verifier. Acme's address is valid, with Bouncer's own
score of 97 as the confidence in the cell details; Globex's domain accepts every address, so it is flagged as a
catch-all.

<img alt="Add an Email check column with Use Bouncer ticked; the column fills: valid for ada@acme.example and accept_all for hedy@globex.example; the cell details show Source Bouncer, confidence 97, 1 credit" src="gifs/bouncer.gif" width="860">

[Full-quality video](videos/bouncer.webm)

## 40. Enrow

Three people get a Work email column. Hunter finds Ada; Enrow searches for the two Hunter missed. Dust starts each
Enrow search, then polls for the answer. Enrow finds Katherine's verified email, which the cell details credit to
Enrow. It finds nothing for Hedy, and that search costs nothing: the table counts 2 credits.

<img alt="Add a Work email column with Use Enrow ticked; the column fills: ada@acme.example from Hunter, katherine.johnson@umbrella.example from Enrow, and no result for Hedy; the header shows 2 credits used" src="gifs/enrow.gif" width="860">

[Full-quality video](videos/enrow.webm)

## 41. RocketReach

Three LinkedIn profiles get a Mobile column with RocketReach as the source. Each lookup comes back still running, so
Dust checks its status until it is complete. Ada and Katherine get mobile numbers, with RocketReach's grade A as
confidence 90; RocketReach doesn't know Hedy, so her cell has no result and costs nothing.

<img alt="Add a Mobile column with Use RocketReach ticked; Ada and Katherine get +1628555 mobile numbers, Hedy gets no result, the header shows 2 credits used, and the cell details show confidence 90" src="gifs/rocketreach.gif" width="860">

[Full-quality video](videos/rocketreach.webm)

## 42. Attio

Three leads are pushed to Attio as people. Columns are matched to Attio attributes, and the first and last name
columns become one Attio name. The record IDs come back into the table, so the second push updates the same three
people. Then **Import from CRM** brings Attio's people back as a new table.

<img alt="Send, Push to Attio: the mapping matches Email, First name, Last name and Job title, and 3 people are created; the Attio person ID column appears and a second push updates 3; Import from CRM with Attio makes an Attio people table with names, emails and job titles" src="gifs/attio.gif" width="860">

[Full-quality video](videos/attio.webm)

## 43. Lookalike companies with Ocean.io

**Find people or companies** with Ocean.io picked switches to companies and asks for companies to find more like:
attio.example and hubspot.example, in the US and UK, up to 500 employees. A new table of lookalike companies appears,
named after the seeds, with domain, industry, headcount, country, founded year and LinkedIn page, ready for the
enrichment waterfalls.

<img alt="Find people or companies with Ocean.io: Similar to attio.example, hubspot.example; Countries us, gb; Most employees 500; a new table Companies like attio.example +1, us +1 lists Northwind Analytics, Contoso CRM and Fabrikam Cloud with their domains, industries, headcounts and countries" src="gifs/ocean.gif" width="860">

[Full-quality video](videos/ocean.webm)

## 44. Companies House

A table of UK accounts gets a **UK company record** column from Companies House, free with a key. Acme Widgets
Limited matches the register's ACME WIDGETS LTD. exactly (Ltd and Limited are the same), so its company number
appears. Acme Holdings has only near matches, so it gets no result rather than a guess. Status, SIC codes and
directors then go in a column each.

<img alt="A UK accounts table: Company number 07654321 for Acme Widgets Limited and no result for Acme Holdings; then Status Active, SIC codes 62012, 62020 and Directors Ada Augusta Lovelace; Grace O'Neil-Smith columns" src="gifs/companies-house.gif" width="860">

[Full-quality video](videos/companies-house.webm)

## 45. Scheduled tasks

From Ask Dust, *Scheduled tasks* sets Ask Dust to work on its own: a task named *Dedupe Inbound* is told to merge
duplicate emails in Inbound every weekday at 07:30. Run now, it finds the duplicate but isn't allowed to merge,
so the step is refused and the run reports it. Ticking *Merge duplicate rows* in the task lets the next run merge
them, with no one there to approve.

<img alt="The Scheduled tasks dialog: a new task Dedupe Inbound, every weekday at 07:30; its first run shows Merge duplicate rows as not allowed, and after allowing it the next run reports Merged: 1 row removed" src="gifs/scheduled-tasks.gif" width="860">

[Full-quality video](videos/scheduled-tasks.webm)

## 46. Find by buying signals

*Find people or companies*, Companies, in Texas, with Apollo's **Buying signals**: uses Salesforce, hiring SDRs,
raised a round in the last 6 months. Of the Texas companies only Acme matches all three: Initech uses Salesforce
but isn't hiring SDRs, and Umbrella is hiring SDRs but doesn't use Salesforce. The new table is named after what it
looked for.

<img alt="The Find dialog with Buying signals filled in (Uses Salesforce, Hiring for SDR, Raised a round in the last 6 months), and the new table with one company, Acme" src="gifs/buying-signals.gif" width="860">

[Full-quality video](videos/buying-signals.webm)

## 47. Buyer intent from G2

*Find people or companies* with **G2** as the source: the product *dust-crm* and a lowest intent score of 70. Acme
(92) and Umbrella (81) are researching it; Globex and Initech score lower and are left out. The new table is named
after the search and has each company's intent score, activity and when it was last seen. No credits are spent.

<img alt="The Find dialog with G2 picked, product dust-crm and lowest intent score 70, then a table with Acme at 92 and Umbrella at 81, their activity and last seen dates" src="gifs/g2-intent.gif" width="860">

[Full-quality video](videos/g2-intent.webm)

## 48. Send to Fivetran

*Send → Send to Fivetran* on a table of five scored leads: the webhook URL of a Fivetran Webhooks connection, a secret
header, Send. The stand-in Fivetran shows the five rows it got, each with the Dust columns plus `_dust_row_id`,
`_dust_table` and `_dust_exported_at`, ready for the warehouse. Then `dust export-fivetran "Scored leads"` sends again
from a terminal, to the remembered connection with the same secret.

<img alt="Send to Fivetran with a webhook URL and a secret header; the stand-in shows the five rows it got; then dust export-fivetran sends again from a terminal" src="gifs/fivetran.gif" width="860">

[Full-quality video](videos/fivetran.webm)

## 49. Kickbox email verification

An *Email check* column with Kickbox on its own (MX check off, since .example domains have no mail server): Ada at
acme.example is valid with confidence 93, Kickbox's Sendex score; Hedy at globex.example is flagged disposable.

<img alt="An Email check column verified by Kickbox: valid for Ada, disposable for Hedy" src="gifs/kickbox.gif" width="860">

[Full-quality video](videos/kickbox.webm)

## 50. Datagma phone numbers

A *Mobile* column from LinkedIn profiles with Datagma in the phone waterfall: Ada's UK mobile, +44 7700 900123, is
picked over her work line, and the cell's details show Datagma found it after the providers without a key were
skipped. Hedy has no number, which costs nothing.

<img alt="A Mobile column filled by Datagma: a UK mobile for Ada, no result for Hedy, and the waterfall in the cell's details" src="gifs/datagma.gif" width="860">

[Full-quality video](videos/datagma.webm)

## 51. Backups

*Download a backup* in Settings saves `dust-backup-<time>.db`, a consistent copy of the whole database made while
Dust keeps running. Then the same from a terminal: `dust backup --dir .` writes a new time-named file, the way a
nightly cron job would, and never overwrites one.

<img alt="Download a backup in Settings saves dust-backup-<time>.db; dust backup in a terminal saves another" src="gifs/backup.gif" width="860">

[Full-quality video](videos/backup.webm)
