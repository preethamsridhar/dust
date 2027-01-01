# Moving from Clay to Dust

This guide moves a team's lead tables from Clay to Dust, step by step. It takes an afternoon for a few tables, a
few days for a big workspace.

**In short:** your **data** moves easily (export each Clay table as a CSV, import it into Dust). Your **setup**
(enrichment columns, AI prompts, formulas, CRM connections) doesn't come out of Clay's export, so you rebuild it,
one table at a time. Run both side by side until you trust the results, then cancel Clay.

## Before you start: is Dust a fit?

Dust covers Clay's tables, enrichment waterfalls, AI research columns, formulas, lead scores, lookups, signals, CRM
import and push, webhooks and campaign pushes. It doesn't have:

- **Clay's email sequencer**: Dust pushes leads to Smartlead, Instantly, Lemlist, Reply.io and others instead.
- **Website visitor de-anonymization.**
- **A visual workflow canvas**: Dust has automations and auto-run columns, without the canvas.
- **Clay's data marketplace**: you use your own provider accounts (see step 2).

If your team depends on one of these, keep Clay for that part, or find a replacement first. The full, feature by
feature list is in the [Clay comparison](clay-comparison.md).

## 1. Set up Dust

For a team, follow [Deploy Dust for your team](deploy.md). To try it alone first, [run it on your
computer](../README.md#run-it).

## 2. Open your own provider accounts

Clay resells data with its own credits; Dust never does. You sign up with each provider you use, and Dust calls it
with your key. Unused Clay credits don't carry over.

1. In Clay, list the providers your tables use: open each enrichment column, or look at your credit usage.
2. Sign up with the ones Dust supports (the [provider list](providers.md)); many have a free tier to test with.
3. Add each key in Dust's **Settings** (or in `.env` on the server).

Keep your plan's renewal date in mind: you'll want a week of overlap (step 6).

## 3. Export your tables from Clay

Clay exports one table at a time; there is no "export everything" button.

1. Open the table, then **Actions → Export → Download CSV** (some Clay versions put it under **Tools**).
2. The file appears under **Exports** on your workspace home.
3. Repeat for every table worth keeping.

Check before you export:

- **Every row is shown.** If the table has a row limit or a start row set (the **Rows** button at the top), choose
  **Show all rows** first, or the export has fewer rows than the table.
- **Filters are off**, unless you only want the filtered rows.
- **Object fields** (like a HubSpot import's context) export as text, not their raw values, and cells that never
  ran ("run condition not met") export blank. Neither is lost in Dust: you can re-run those columns there.

Write down, for each table, what each column *does*: its provider, AI prompt, formula or condition. This is the
setup you'll rebuild, and the CSV doesn't carry it. A screenshot of each column's settings works.

Check Clay's terms for data bought with Clay credits before you reuse it outside Clay.

## 4. Import into Dust

**Import CSV** in the sidebar, one file per table. Up to 50,000 rows per file; split a bigger table and import the
parts (a lookup or **Find duplicates** can join and clean them).

Enriched values come across as plain values, so nothing is paid for twice. Many files at once, from a script:

```bash
for f in clay-exports/*.csv; do dust import "$f" --name "$(basename "$f" .csv)"; done
```

## 5. Rebuild the setup, table by table

Start with the table your team uses most. For each Clay column:

| In Clay | In Dust |
| --- | --- |
| Enrichment (one provider) | **+ Column → Enrichment**, same provider, same input column |
| Waterfall | **+ Column → Enrichment**, then add providers in the same order ([waterfalls](../README.md#-enrichment-waterfalls)) |
| Claygent | **AI research column**: paste the prompt |
| Use AI | **AI column** with web search off; presets for summarise, categorise, personalise |
| Formula | **Formula**: describe what it does and Claude writes it ([formula helper](../README.md#-describe-a-formula-and-claude-writes-it)); Clay's formulas are written differently, so don't paste them |
| Lookup, write to table | **Lookup column** ([lookups](../README.md#-lookup-columns)) |
| Scoring | **Lead score** ([scores](../README.md#-lead-scores-explained-cell-by-cell)) |
| Run condition | **Run conditions** on the column ([run conditions](../README.md#-run-conditions-spend-only-where-it-counts)) |
| Auto-update | **Run automatically** on the column |
| HTTP API column | **HTTP request column** ([call any API](../README.md#-call-any-api)) |
| Functions | **Saved columns**: set one up once, add it to any table |
| Signals | **Signals** ([signals](../README.md#-signals-know-when-something-changes)) |
| Webhook source | **Webhook** on the table: point your form or Zapier at the new URL |
| CRM import and update | **Import from CRM**, and **Send** to push back ([CRM](../README.md#-import-from-and-push-to-hubspot-salesforce-pipedrive-or-attio)) |
| Send to a campaign tool | **Send → Add to a campaign** |

A column you only ran once, whose values you have, needs no rebuilding: the values are in the import.
To save credits, try each rebuilt column on a small test table first: import the first 20 rows of the same CSV
under another name, set the column up there, and check what it returns before running it on the whole table.

## 6. Run both side by side

For a week, or one full cycle of your team's work:

- Send new leads to **both** (point a copy of your webhook or form at Dust).
- Compare a sample: do the same rows get the same emails, companies and scores?
- Compare the cost: your providers' bills against Clay's credits for the same rows.

## 7. Switch over

1. Point every form, webhook and Zapier step at Dust only.
2. Reconnect your CRM in Dust and turn off Clay's CRM sync, so the two don't both write to it.
3. Export every Clay table one last time (step 3) and keep the files.
4. Cancel Clay.

## Checklist

- [ ] Dust is running, with accounts for your team and nightly backups
- [ ] A provider account and key for every provider you used in Clay
- [ ] Every table exported, with all rows shown and filters off
- [ ] Each column's setup written down
- [ ] Every table imported, row counts checked against Clay
- [ ] Columns rebuilt and tested on a few rows
- [ ] A week side by side, results and costs compared
- [ ] Webhooks, forms and CRM pointed at Dust
- [ ] A final export of every Clay table kept
- [ ] Clay cancelled
