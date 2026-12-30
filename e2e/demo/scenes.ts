// The demo scenes. Each one sets up its own tables on the shared demo server, checks what it shows
// like a test, and is recorded to demos/gifs/<name>.gif and demos/videos/<name>.webm.
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page } from "@playwright/test";
import { api, caption, cell, click, columnIds, csv, importTable, McpClient, moveTo, pause, SERVICE_ACCOUNT, SHEET, SHEET_VIEW, Terminal, type, work } from "./harness.ts";

export interface Scene {
  name: string;
  play: (page: Page) => Promise<void>;
}

/** A lead score over Title, Employees and Email, as the formula helper writes it. */
async function addDomainAndScore(tableId: string) {
  const ids = await columnIds(tableId);
  await api("POST", `/tables/${tableId}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: ids.Website } });
  await api("POST", `/tables/${tableId}/columns`, {
    name: "Score",
    config: {
      type: "formula", op: "score", rules: [
        { columnId: ids.Title, op: "contains", value: "VP", points: 30 },
        { columnId: ids.Employees, op: "greater_than", value: "500", points: 20 },
        { columnId: ids.Email, op: "is_empty", points: -10 },
      ],
    },
  });
}

const formulaHelper: Scene = {
  name: "formula-helper",
  async play(page) {
    const table = await importTable("Prospects");
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Prospects" })).toBeVisible();
    await caption(page, "Describe a formula in plain words…");
    await pause(page, 1200);
    for (const [name, words] of [
      ["Domain", "the company domain from their website"],
      ["Score", "score VPs at big companies higher"],
    ] as const) {
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Formula/ }));
      await dialog.getByLabel("Column name").fill(name);
      const helper = dialog.getByRole("group", { name: "Write it for me" });
      await type(page, helper.getByLabel("Describe what it should give"), words);
      await click(page, helper.getByRole("button", { name: "Write it" }));
      await caption(page, "…Claude writes it, and Dust checks it and tries it on your first rows");
      await expect(helper.getByRole("button", { name: "Use this formula" })).toBeVisible();
      await expect(helper).toContainText("On the first rows:");
      await pause(page, 2600);
      await click(page, helper.getByRole("button", { name: "Use this formula" }));
      await caption(page, "Use it, look it over, and save: nothing is saved before you say so");
      if (name === "Score") {
        const rules = dialog.getByRole("group", { name: "Score rules" });
        await expect(rules.getByLabel("Rule 3 points")).toHaveValue("-10");
        await moveTo(page, rules.getByLabel("Rule 1 value"));
        await pause(page, 900);
        await moveTo(page, rules.getByLabel("Rule 3 points"));
      }
      await pause(page, name === "Score" ? 2200 : 1400);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(dialog).toBeHidden();
      await pause(page, 1200);
    }
    await expect(cell(page, 1, 6)).toHaveText("acme.example");
    await expect(cell(page, 1, 7)).toHaveText("50");
    await caption(page, "Every lead score explains itself");
    await click(page, cell(page, 1, 7));
    await expect(page.getByLabel("Score breakdown")).toBeVisible();
    await pause(page, 2800);
  },
};

const googleSheets: Scene = {
  name: "google-sheets",
  async play(page) {
    const table = await importTable("Prospects");
    await addDomainAndScore(table.id);
    await page.goto(`${SHEET_VIEW}?tab=${encodeURIComponent("Prospects Q1")}`);
    await caption(page, "A Google Sheet of leads (a stand-in here, for the demo)");
    await pause(page, 2200);
    await page.goto("/");
    await caption(page, "Import it with its link");
    await click(page, page.getByRole("button", { name: "Import from Google Sheets" }));
    const dialog = page.getByRole("dialog");
    await type(page, dialog.getByLabel("Google Sheet link"), SHEET);
    await click(page, dialog.getByRole("button", { name: "Import" }));
    await expect(page.getByText("Imported 5 rows from Google Sheets.")).toBeVisible();
    await expect(page.getByRole("heading", { level: 1, name: "Prospects Q1" })).toBeVisible();
    await pause(page, 1800);

    // Back to the table with its domain and score, and out to a new tab of the same sheet.
    await page.goto(`/#/t/${table.id}`);
    await expect(cell(page, 1, 7)).toHaveText("50");
    await caption(page, "Send a table back, enriched, into a tab of the sheet");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Export to Google Sheets" }));
    const exp = page.getByRole("dialog");
    await expect(exp.getByText(SERVICE_ACCOUNT)).toBeVisible();
    await type(page, exp.getByLabel("Google Sheet link"), SHEET);
    await exp.getByLabel("Tab").fill("");
    await type(page, exp.getByLabel("Tab"), "Scored leads");
    await click(page, exp.getByRole("button", { name: "Export" }));
    await expect(page.getByText("Wrote 5 rows to a new tab, Scored leads.")).toBeVisible();
    await pause(page, 1800);
    await page.goto(`${SHEET_VIEW}?tab=${encodeURIComponent("Scored leads")}`);
    await expect(page.getByText("acme.example", { exact: true })).toBeVisible();
    await caption(page, "In the sheet: every column, Domain and Score included, written as plain values");
    await pause(page, 3200);
  },
};

// The CLI and MCP demos start from people without emails, so the waterfall has work to do.
const PEOPLE = [
  ["First name", "Last name", "Title", "Website", "Employees"],
  ["Ada", "Lovelace", "VP Sales", "https://www.acme.example/about", "1200"],
  ["Grace", "Hopper", "Engineer", "https://globex.example", "40"],
  ["Alan", "Turing", "VP Engineering", "https://initech.example/team", "800"],
  ["Katherine", "Johnson", "Head of Ops", "https://umbrella.example", "300"],
  ["Edsger", "Dijkstra", "CTO", "https://hooli.example", "2500"],
  ["Ada", "Lovelace", "VP Sales", "acme.example", "1200"],
];

const cli: Scene = {
  name: "cli",
  async play(page) {
    writeFileSync(join(work, "prospects.csv"), csv(PEOPLE));
    const term = await Terminal.open(page, "Terminal: the dust command line");
    await caption(page, "The same dust binary is a command line, for scripts and cron");
    await term.note("a CSV of prospects, into a new table");
    const out = await term.dust(["import", "prospects.csv", "--name", "Prospects"]);
    const id = out.trim().split("\n")[0]!;
    await term.show(`/#/t/${id}`);
    await expect(cell(term.app, 1, 0)).toHaveText("Ada");

    await caption(page, "Claude writes formulas from plain words, checked before they're added");
    await term.dust(["formula", "Prospects", "the company domain from their website", "--add", "Domain"]);
    await expect(cell(term.app, 1, 5)).toHaveText("acme.example");

    await caption(page, "Find and merge duplicate rows");
    await term.dust(["dedupe", "Prospects", "--by", "Domain"]);
    await term.dust(["dedupe", "Prospects", "--by", "Domain", "--merge"]);
    await expect(term.app.getByRole("row")).toHaveCount(6);

    // A waterfall column set up in the app: Hunter first, then Apollo.
    const ids = await columnIds(id);
    await api("POST", `/tables/${id}/columns`, {
      name: "Work email",
      config: { type: "enrich", recipe: "work_email", output: "email", providers: ["hunter", "apollo"], inputs: { first_name: ids["First name"], last_name: ids["Last name"], domain: ids.Domain } },
    });
    await caption(page, "Run an enrichment waterfall and wait for it: cells fill live in the app");
    await term.note("a Work email column (Hunter, then Apollo), set up in the app");
    await expect(term.app.getByRole("columnheader", { name: /Work email/ })).toBeVisible();
    await term.scrollRight();
    await term.dust(["run", "Prospects", "Work email"]);
    await expect(cell(term.app, 4, 6)).toHaveText("katherine@umbrella.example");

    await caption(page, "A lead score in one line, then out to a Google Sheet and a CSV");
    await term.dust(["formula", "Prospects", "score VPs at big companies higher", "--add", "Score"]);
    await expect(cell(term.app, 1, 7)).toHaveText("50");
    await term.dust(["export-sheet", "Prospects", "--url", SHEET, "--tab", "Scored prospects"]);
    await term.dust(["export", "Prospects", "-o", "prospects-scored.csv"]);
    await term.dust(["tables"]);
    await pause(page, 2500);
  },
};

const mcp: Scene = {
  name: "mcp",
  async play(page) {
    const term = await Terminal.open(page, "An MCP client calling Dust's tools at /mcp");
    await caption(page, "Dust is an MCP server: an agent can do all of this for you");
    const client = new McpClient();
    const info = await client.connect();
    const tools = await client.listTools();
    await term.note(`connected to ${info.serverInfo.name}: ${tools.length} tools`);
    await term.line("res", tools.map((t) => t.name).join(", "));
    await pause(page, 1800);

    await caption(page, "\"Import my prospects sheet…\"");
    const imported = await term.tool(client, "import_google_sheet", { url: SHEET, name: "Sheet prospects" });
    await term.show(`/#/t/${imported.table_id}`);
    await expect(cell(term.app, 1, 0)).toHaveText("Ada");

    await caption(page, "\"…find their work emails…\"");
    const domain = await term.tool(client, "suggest_formula", { table: "Sheet prospects", description: "the company domain from their website" });
    await term.tool(client, "add_column", { table: "Sheet prospects", name: "Domain", type: "formula", formula: domain.formula });
    await term.tool(client, "add_column", {
      table: "Sheet prospects", name: "Work email", type: "enrichment",
      enrichment: { recipe: "work_email", output: "email", inputs: { first_name: "First name", last_name: "Last name", domain: "Domain" }, providers: ["hunter", "apollo"] },
    }, { lines: 3 });
    await term.tool(client, "run_column", { table: "Sheet prospects", column: "Work email" });
    await expect(cell(term.app, 4, 7)).toHaveText("katherine@umbrella.example");

    await caption(page, "\"…score them, and put the result back in the sheet\"");
    const score = await term.tool(client, "suggest_formula", { table: "Sheet prospects", description: "score VPs at big companies higher" });
    await term.tool(client, "add_column", { table: "Sheet prospects", name: "Score", type: "formula", formula: score.formula }, { lines: 3 });
    await expect(cell(term.app, 1, 8)).toHaveText(/\d/);
    await term.tool(client, "export_to_google_sheet", { table: "Sheet prospects", url: SHEET, tab: "From the agent" });
    await caption(page, "Every change goes through the same code as the app, so the open table updates live");
    await pause(page, 3000);
  },
};

export const scenes: Scene[] = [formulaHelper, googleSheets, cli, mcp];

