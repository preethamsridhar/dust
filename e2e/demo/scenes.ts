// The demo scenes. Each one sets up its own tables on the shared demo server, checks what it shows
// like a test, and is recorded to demos/gifs/<name>.gif and demos/videos/<name>.webm.
import { createHmac, generateKeyPairSync } from "node:crypto";
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page } from "@playwright/test";
import { api, BASE, caption, cell, click, columnIds, csv, importTable, LEADS, McpClient, moveTo, pause, SERVICE_ACCOUNT, HUBSPOT_URL, SHEET, SHEET_VIEW, SNOWFLAKE_URL, STANDIN, Terminal, type, work } from "./harness.ts";

export interface Scene {
  name: string;
  /** Why the scene can't be recorded here, if it can't. */
  needs?: () => string | null;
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
    const out = await term.dust(["import", "prospects.csv", "--name", "Outbound"]);
    const id = out.trim().split("\n")[0]!;
    await term.show(`/#/t/${id}`);
    await expect(cell(term.app, 1, 0)).toHaveText("Ada");

    await caption(page, "Claude writes formulas from plain words, checked before they're added");
    await term.dust(["formula", "Outbound", "the company domain from their website", "--add", "Domain"]);
    await expect(cell(term.app, 1, 5)).toHaveText("acme.example");

    await caption(page, "Find and merge duplicate rows");
    await term.dust(["dedupe", "Outbound", "--by", "Domain"]);
    await term.dust(["dedupe", "Outbound", "--by", "Domain", "--merge"]);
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
    await term.dust(["run", "Outbound", "Work email"]);
    await expect(cell(term.app, 4, 6)).toHaveText("katherine@umbrella.example");

    await caption(page, "A lead score in one line, then out to a Google Sheet and a CSV");
    await term.dust(["formula", "Outbound", "score VPs at big companies higher", "--add", "Score"]);
    await expect(cell(term.app, 1, 7)).toHaveText("50");
    await term.dust(["export-sheet", "Outbound", "--url", SHEET, "--tab", "Scored prospects"]);
    await term.dust(["export", "Outbound", "-o", "prospects-scored.csv"]);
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

/** Imports a CSV the way a person does: the Import CSV button and a file. */
async function importCsvFile(page: Page, name: string, rows: string[][]) {
  await page.goto("/");
  const chooser = page.waitForEvent("filechooser");
  await click(page, page.getByRole("button", { name: "Import CSV" }).first());
  await (await chooser).setFiles({ name: `${name}.csv`, mimeType: "text/csv", buffer: Buffer.from(csv(rows)) });
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
}

const firstTable: Scene = {
  name: "first-table",
  async play(page) {
    await page.goto("/");
    await caption(page, "Import a CSV of leads");
    await pause(page, 1000);
    await importCsvFile(page, "Leads", LEADS);
    await caption(page, "Sort, search and filter");
    await pause(page, 900);
    await click(page, page.getByRole("button", { name: "Last name column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Sort A → Z" }));
    await expect(page.getByRole("columnheader", { name: /Last name/ })).toHaveAttribute("aria-sort", "ascending");
    await pause(page, 800);
    await click(page, page.getByRole("button", { name: "Website column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Hide column" }));
    await expect(page.getByText("1 hidden column")).toBeVisible();
    await type(page, page.getByLabel("Search rows"), "acme");
    await expect(page.getByText("Showing 1 of 5 rows")).toBeVisible();
    await pause(page, 900);
    await page.getByLabel("Search rows").fill("");
    await click(page, page.getByRole("button", { name: /^Filter/ }));
    await page.getByLabel("Filter 1 column").selectOption({ label: "Email" });
    await pause(page, 500);
    await page.getByLabel("Filter 1 condition").selectOption("is_empty");
    await expect(page.getByText("Showing 2 of 5 rows")).toBeVisible();
    await page.keyboard.press("Escape");
    await pause(page, 900);

    await caption(page, "Edit a cell: the filter updates live");
    const grace = page.getByRole("row").filter({ hasText: "Grace" }).getByRole("gridcell").nth(3);
    await click(page, grace);
    await pause(page, 500);
    await grace.dblclick();
    await page.getByLabel("Edit Email").pressSequentially("grace@globex.example", { delay: 45 });
    await page.keyboard.press("Enter");
    await expect(page.getByText("Showing 1 of 5 rows")).toBeVisible();
    await pause(page, 900);
    await click(page, page.getByRole("button", { name: "Close details" }));

    await caption(page, "Save it as a view: its link opens the same rows for anyone on your server");
    await click(page, page.getByRole("button", { name: "Views", exact: true }));
    await click(page, page.getByRole("menuitem", { name: "Save as a new view…" }));
    await type(page, page.getByLabel("View name"), "Missing an email");
    await page.getByLabel("View name").press("Enter");
    await expect(page.getByText("View saved: Missing an email.")).toBeVisible();
    await pause(page, 1500);

    await caption(page, "And export it as CSV whenever you like");
    await click(page, page.getByRole("button", { name: "Send" }));
    await moveTo(page, page.getByRole("menuitem", { name: "Export CSV" }));
    await pause(page, 1200);
    await page.keyboard.press("Escape");
  },
};

const waterfall: Scene = {
  name: "waterfall",
  async play(page) {
    const table = await importTable("People", PEOPLE.slice(0, -1));
    const ids = await columnIds(table.id);
    await api("POST", `/tables/${table.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: ids.Website } });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "People" })).toBeVisible();
    await caption(page, "Find work emails: a waterfall across providers");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
    await dialog.getByLabel("Column name").fill("Work email");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
    await pause(page, 600);
    await dialog.getByLabel("Company domain").selectOption({ label: "Domain" });
    await caption(page, "Tried top to bottom: later providers only see the rows earlier ones missed");
    await moveTo(page, dialog.getByLabel("Use Hunter"));
    await pause(page, 900);
    await moveTo(page, dialog.getByLabel("Use Apollo"));
    await pause(page, 1500);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await caption(page, "Cells fill live as each provider answers");
    await expect(cell(page, 1, 6)).toHaveText("ada@acme.example");
    await expect(cell(page, 4, 6)).toHaveText("katherine@umbrella.example");
    await pause(page, 1200);

    await caption(page, "Every value says where it came from: provider, confidence, and who missed it first");
    await click(page, cell(page, 4, 6));
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("Waterfall")).toBeVisible();
    await expect(panel).toContainText("Apollo");
    await pause(page, 3000);
    await click(page, cell(page, 1, 6));
    await expect(panel).toContainText("Hunter");
    await pause(page, 2000);
    await click(page, panel.getByRole("button", { name: "Close details" }));

    await caption(page, "Then check them before sending: ZeroBounce, right after the free MX check");
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const verify = page.getByRole("dialog");
    await click(page, verify.getByRole("button", { name: /^Enrichment/ }));
    await verify.getByLabel("Column name").fill("Email check");
    await verify.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
    await verify.getByLabel("Show in this column").selectOption("status");
    await verify.getByLabel("Email", { exact: true }).selectOption({ label: "Work email" });
    // .example domains have no mail server, so the demo leaves the MX check out.
    await verify.getByLabel("Use MX check").uncheck();
    await moveTo(page, verify.getByLabel("Use ZeroBounce"));
    await pause(page, 1200);
    await click(page, verify.getByRole("button", { name: "Add column" }));
    await expect(verify).toBeHidden();
    await expect(cell(page, 1, 7)).toHaveText("valid");
    await pause(page, 2000);

    await caption(page, "And what every run cost, provider by provider");
    await click(page, page.getByRole("button", { name: /credits used/ }));
    await expect(page.getByRole("dialog", { name: "Provider credits" })).toBeVisible();
    await pause(page, 2600);
    await page.keyboard.press("Escape");
  },
};

const neverbounceScene: Scene = {
  name: "neverbounce",
  async play(page) {
    await api("PUT", "/settings", { keys: { neverbounce: "demo" } });
    try {
      const table = await importTable("Email checks", [
        ["First name", "Email"],
        ["Ada", "ada@acme.example"],
        ["Hedy", "hedy@globex.example"],
        ["Alan", "alan@initech.example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Email checks" })).toBeVisible();
      await caption(page, "NeverBounce joins the email verification waterfall, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Email check");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
      await dialog.getByLabel("Show in this column").selectOption("status");
      await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
      // .example domains have no mail server, so the demo leaves the MX check out, and shows NeverBounce on its own.
      await dialog.getByLabel("Use MX check").uncheck();
      await dialog.getByLabel("Use ZeroBounce").uncheck();
      await moveTo(page, dialog.getByLabel("Use NeverBounce"));
      await pause(page, 1600);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 2)).toHaveText("valid");
      await expect(cell(page, 2, 2)).toHaveText("accept_all");
      await caption(page, "Valid, invalid, catch-all or disposable; an address it can't check goes to the next verifier");
      await click(page, cell(page, 2, 2));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel.getByText("NeverBounce").first()).toBeVisible();
      await pause(page, 3200);
      await click(page, panel.getByRole("button", { name: "Close details" }));
      await pause(page, 800);
    } finally {
      await api("PUT", "/settings", { keys: { neverbounce: null } });
    }
  },
};


const kickboxScene: Scene = {
  name: "kickbox",
  async play(page) {
    await api("PUT", "/settings", { keys: { kickbox: "demo" } });
    try {
      const table = await importTable("Kickbox checks", [
        ["First name", "Email"],
        ["Ada", "ada@acme.example"],
        ["Hedy", "hedy@globex.example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Kickbox checks" })).toBeVisible();
      await caption(page, "Kickbox joins the email verification waterfall, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Email check");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
      await dialog.getByLabel("Show in this column").selectOption("status");
      await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
      // .example domains have no mail server, so the demo leaves the MX check out, and shows Kickbox on its own.
      await dialog.getByLabel("Use MX check").uncheck();
      await dialog.getByLabel("Use ZeroBounce").uncheck();
      await moveTo(page, dialog.getByLabel("Use Kickbox"));
      await pause(page, 1600);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 2)).toHaveText("valid");
      await expect(cell(page, 2, 2)).toHaveText("disposable");
      await caption(page, "Kickbox's Sendex score becomes the confidence; a disposable address is flagged");
      await click(page, cell(page, 1, 2));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel).toContainText("confidence 93");
      await pause(page, 3200);
      await click(page, panel.getByRole("button", { name: "Close details" }));
      await pause(page, 800);
    } finally {
      await api("PUT", "/settings", { keys: { kickbox: null } });
    }
  },
};

const bouncerScene: Scene = {
  name: "bouncer",
  async play(page) {
    await api("PUT", "/settings", { keys: { bouncer: "demo" } });
    try {
      const table = await importTable("Bouncer checks", [
        ["First name", "Email"],
        ["Ada", "ada@acme.example"],
        ["Hedy", "hedy@globex.example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Bouncer checks" })).toBeVisible();
      await caption(page, "Bouncer joins the email verification waterfall, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Email check");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
      await dialog.getByLabel("Show in this column").selectOption("status");
      await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
      // .example domains have no mail server, so the demo leaves the MX check out, and shows Bouncer on its own.
      await dialog.getByLabel("Use MX check").uncheck();
      await dialog.getByLabel("Use ZeroBounce").uncheck();
      await moveTo(page, dialog.getByLabel("Use Bouncer"));
      await pause(page, 1600);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 2)).toHaveText("valid");
      await expect(cell(page, 2, 2)).toHaveText("accept_all");
      await caption(page, "Bouncer's own score becomes the confidence; a catch-all domain is flagged");
      await click(page, cell(page, 1, 2));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel).toContainText("confidence 97");
      await pause(page, 3200);
      await click(page, panel.getByRole("button", { name: "Close details" }));
      await pause(page, 800);
    } finally {
      await api("PUT", "/settings", { keys: { bouncer: null } });
    }
  },
};

const enrowScene: Scene = {
  name: "enrow",
  async play(page) {
    await api("PUT", "/settings", { keys: { hunter: "demo", enrow: "demo" } });
    try {
      const table = await importTable("Enrow leads", [
        ["First name", "Last name", "Domain"],
        ["Ada", "Lovelace", "acme.example"],
        ["Katherine", "Johnson", "umbrella.example"],
        ["Hedy", "Lamarr", "globex.example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Enrow leads" })).toBeVisible();
      await caption(page, "Enrow joins the work email waterfall, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Work email");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
      await dialog.getByLabel("Company domain").selectOption({ label: "Domain" });
      await dialog.getByLabel("Use Apollo").uncheck();
      await caption(page, "Hunter goes first; Enrow only searches for the rows Hunter missed");
      await moveTo(page, dialog.getByLabel("Use Enrow"));
      await pause(page, 1800);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await caption(page, "Enrow works asynchronously: Dust starts the search, then polls for the answer");
      await expect(cell(page, 2, 3)).toHaveText("katherine.johnson@umbrella.example");
      await expect(cell(page, 1, 3)).toHaveText("ada@acme.example");
      await pause(page, 1000);
      await caption(page, "Katherine's verified email came from Enrow; Hedy's search found nothing, so it was free");
      await click(page, cell(page, 2, 3));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel.getByText("Enrow").first()).toBeVisible();
      await pause(page, 3200);
      await click(page, panel.getByRole("button", { name: "Close details" }));
      await pause(page, 800);
    } finally {
      await api("PUT", "/settings", { keys: { hunter: null, enrow: null } });
    }
  },
};

const companiesHouseScene: Scene = {
  name: "companies-house",
  async play(page) {
    await api("PUT", "/settings", { keys: { companieshouse: "demo" } });
    try {
      const table = await importTable("UK accounts", [
        ["Company", "Website"],
        ["Acme Widgets Limited", "acme.example"],
        ["Acme Holdings", "acme-holdings.example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "UK accounts" })).toBeVisible();
      await caption(page, "Companies House: the UK register, free with a key");
      const add = async (name: string, output: string) => {
        await click(page, page.getByRole("button", { name: "Add column" }).first());
        const dialog = page.getByRole("dialog");
        await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
        await dialog.getByLabel("Column name").fill(name);
        await dialog.getByLabel("Enrichment", { exact: true }).selectOption("uk_company");
        await dialog.getByLabel("Show in this column").selectOption(output);
        return dialog;
      };
      const dialog = await add("Company number", "company_number");
      await moveTo(page, dialog.getByLabel("Use Companies House"));
      await pause(page, 1400);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 2)).toHaveText("07654321");
      await caption(page, "Names must match exactly (Ltd and Limited are the same): a near match is no result, never a guess");
      await expect(cell(page, 2, 2)).toHaveText("no result");
      await pause(page, 2200);
      await caption(page, "One field per column: status, SIC codes and directors here; the address and incorporation date too");
      for (const [name, output] of [["Status", "status"], ["SIC codes", "sic_codes"], ["Directors", "directors"]] as const) {
        await click(page, (await add(name, output)).getByRole("button", { name: "Add column" }));
      }
      await expect(cell(page, 1, 5)).toHaveText("Ada Augusta Lovelace; Grace O'Neil-Smith");
      await pause(page, 3200);
    } finally {
      await api("PUT", "/settings", { keys: { companieshouse: null } });
    }
  },
};

const datagmaScene: Scene = {
  name: "datagma",
  async play(page) {
    await api("PUT", "/settings", { keys: { datagma: "demo" } });
    try {
      const table = await importTable("Datagma leads", [
        ["First name", "LinkedIn"],
        ["Ada", "https://www.linkedin.com/in/ada-example"],
        ["Hedy", "https://www.linkedin.com/in/hedy-example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Datagma leads" })).toBeVisible();
      await caption(page, "Datagma joins the phone number waterfall, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Mobile");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("phone_number");
      await dialog.getByLabel("LinkedIn URL").selectOption({ label: "LinkedIn" });
      await moveTo(page, dialog.getByLabel("Use Datagma"));
      await pause(page, 1600);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 2)).toHaveText("+44 7700 900123");
      await expect(cell(page, 2, 2)).toHaveText("no result");
      await caption(page, "Ada's mobile, picked over her work line; no number for Hedy, and that costs nothing");
      await click(page, cell(page, 1, 2));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel.getByText("Datagma").first()).toBeVisible();
      await pause(page, 3200);
      await click(page, panel.getByRole("button", { name: "Close details" }));
      await pause(page, 800);
    } finally {
      await api("PUT", "/settings", { keys: { datagma: null } });
    }
  },
};

const rocketreachScene: Scene = {
  name: "rocketreach",
  async play(page) {
    await api("PUT", "/settings", { keys: { rocketreach: "demo" } });
    try {
      const table = await importTable("RocketReach leads", [
        ["First name", "LinkedIn"],
        ["Ada", "https://www.linkedin.com/in/ada-example"],
        ["Katherine", "https://www.linkedin.com/in/katherine-example"],
        ["Hedy", "https://www.linkedin.com/in/hedy-example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "RocketReach leads" })).toBeVisible();
      await caption(page, "RocketReach joins the phone number waterfall, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Mobile");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("phone_number");
      await dialog.getByLabel("LinkedIn URL").selectOption({ label: "LinkedIn" });
      await moveTo(page, dialog.getByLabel("Use RocketReach"));
      await pause(page, 1600);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await caption(page, "A lookup may still be running when RocketReach answers; Dust checks back until it is complete");
      await expect(cell(page, 1, 2)).toHaveText(/^\+1628555/);
      await expect(cell(page, 2, 2)).toHaveText(/^\+1628555/);
      await expect(cell(page, 3, 2)).toHaveText("no result");
      await pause(page, 1000);
      await caption(page, "A mobile beats a direct dial, and RocketReach's grade becomes the confidence");
      await click(page, cell(page, 1, 2));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel).toContainText("confidence 90");
      await pause(page, 3200);
      await click(page, panel.getByRole("button", { name: "Close details" }));
      await pause(page, 800);
    } finally {
      await api("PUT", "/settings", { keys: { rocketreach: null } });
    }
  },
};

const aiColumns: Scene = {
  name: "ai-columns",
  async play(page) {
    const table = await importTable("Accounts");
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Accounts" })).toBeVisible();
    await caption(page, "AI research columns: a Claude prompt per row, with web search");
    await pause(page, 1000);
    for (const preset of ["Summarise a company", "Personalised opener"]) {
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^AI research/ }));
      if (preset === "Summarise a company") await caption(page, "Start from a ready-made prompt, filled in with this table's columns");
      await click(page, dialog.getByRole("group", { name: "Presets" }).getByRole("button", { name: preset }));
      await expect(dialog.getByLabel("Prompt")).toHaveValue(/\{\{/);
      await moveTo(page, dialog.getByLabel("Prompt"));
      await pause(page, 1800);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(dialog).toBeHidden();
    }
    await caption(page, "Every row researched in parallel");
    await expect(cell(page, 1, 6)).toHaveText(/warehouse robots/);
    await expect(cell(page, 1, 7)).toHaveText(/Ada/);
    await pause(page, 1600);

    await caption(page, "Open a cell: the answer, the sources it used, and the model's reasoning");
    await click(page, cell(page, 3, 7));
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByLabel("Reasoning")).toBeVisible();
    await expect(panel).toContainText("initech.example/about");
    await pause(page, 3200);

    await caption(page, "Change a prompt, and every earlier version is kept: restore one in a click");
    await click(page, page.getByRole("button", { name: "Opener column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Edit column" }));
    const edit = page.getByRole("dialog");
    await edit.getByLabel("Prompt").fill("Write a two-line opener for {{First name}} at {{Website}}.");
    await pause(page, 900);
    await click(page, edit.getByRole("button", { name: "Save" }));
    await expect(panel.getByText(/the column is on v2 now/)).toBeVisible();
    await pause(page, 1000);
    await click(page, panel.getByRole("button", { name: "Prompt history" }));
    const history = page.getByRole("dialog", { name: "Prompt history for Opener" });
    const versions = history.getByRole("list", { name: "Prompt versions" }).getByRole("listitem");
    await expect(versions).toHaveCount(2);
    await pause(page, 1800);
    await click(page, versions.nth(1).getByRole("button", { name: "Restore v1" }));
    await expect(page.getByText("Opener: prompt v1 restored as v3.")).toBeVisible();
    await pause(page, 2200);
  },
};

const httpColumn: Scene = {
  name: "http-column",
  async play(page) {
    const table = await importTable("Customers");
    const ids = await columnIds(table.id);
    await api("POST", `/tables/${table.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: ids.Website } });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Customers" })).toBeVisible();
    await caption(page, "Call any API, once per row, with the row's values");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^HTTP request/ }));
    await dialog.getByLabel("Column name").fill("Plan");
    await type(page, dialog.getByLabel("URL"), "https://api.pricing.example/v1/accounts?domain=");
    await click(page, dialog.getByRole("button", { name: "{{Domain}}" }));
    await expect(dialog.getByLabel("URL")).toHaveValue("https://api.pricing.example/v1/accounts?domain={{Domain}}");
    await click(page, dialog.getByRole("button", { name: "Add header" }));
    await caption(page, "API keys stay on the server: {{secret:NAME}} reads DUST_SECRET_NAME, never saved in the table");
    await type(page, dialog.getByLabel("Header 1 name"), "Authorization");
    await type(page, dialog.getByLabel("Header 1 value"), "Bearer {{secret:PRICING_KEY}}");
    await caption(page, "Try it on the first row before saving, then pick the value out of the JSON");
    await click(page, dialog.getByRole("button", { name: "Test on first row" }));
    await expect(dialog.getByText("Enterprise").first()).toBeVisible();
    await pause(page, 1800);
    await type(page, dialog.getByLabel("Extract path"), "account.plan");
    await click(page, dialog.getByRole("button", { name: "Test on first row" }));
    await pause(page, 1500);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await caption(page, "Every row asks the API; an account it doesn't know fails clearly instead of filling junk");
    await expect(cell(page, 1, 7)).toHaveText("Enterprise");
    await expect(cell(page, 3, 7)).toHaveText("Team");
    await expect(cell(page, 5, 7)).toContainText(/404|no account/);
    await pause(page, 2500);
  },
};

const signals: Scene = {
  name: "signals",
  async play(page) {
    const table = await importTable("Watchlist");
    const ids = await columnIds(table.id);
    await api("POST", `/tables/${table.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: ids.Website } });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Watchlist" })).toBeVisible();
    await caption(page, "Keep data fresh: re-run a column on a schedule, and get a signal when it changes");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^HTTP request/ }));
    await dialog.getByLabel("Column name").fill("Open roles");
    await dialog.getByLabel("URL").fill("https://api.jobs.example/v1/openings?domain={{Domain}}");
    await dialog.getByLabel("Extract path").fill("openings");
    await caption(page, "Open roles at each company, checked daily; a signal when they grow by 25% or more");
    await moveTo(page, dialog.getByLabel("Re-run on a schedule"));
    await dialog.getByLabel("Re-run on a schedule").selectOption("daily");
    await pause(page, 700);
    await dialog.getByLabel("Signal when").selectOption("increased");
    await dialog.getByLabel("Minimum change in percent").fill("25");
    await pause(page, 1800);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await expect(cell(page, 1, 7)).toHaveText("12");
    await expect(page.getByRole("columnheader", { name: /Open roles/ }).getByLabel("re-runs daily")).toBeVisible();
    await pause(page, 1600);

    // What the next daily run would find: Acme posted more roles.
    await fetch(`${STANDIN}/_bump`);
    await caption(page, "The next check finds Acme hiring (here: Refresh now, instead of waiting a day)");
    await click(page, page.getByRole("button", { name: "Open roles column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Refresh now" }));
    await expect(cell(page, 1, 7)).toHaveText("18");
    await expect(page.getByRole("status")).toContainText("Signal: Ada Lovelace · Open roles: 12 → 18");
    await expect(cell(page, 1, 7).getByLabel("changed recently")).toBeVisible();
    await pause(page, 2600);

    await caption(page, "Every signal lands in the feed (and the webhook set in Settings, for Slack or a CRM)");
    await click(page, page.getByRole("button", { name: /^Signals/ }));
    const feed = page.getByRole("list", { name: "Signals" });
    await expect(feed).toContainText("12 → 18");
    await pause(page, 2000);
    await click(page, feed.getByRole("button").first());
    await expect(page.getByRole("complementary", { name: "Cell details" })).toContainText("It was “12”");
    await pause(page, 2600);
  },
};

const intentSignals: Scene = {
  name: "intent-signals",
  async play(page) {
    const table = await importTable("Target accounts", [
      ["Company", "Website"],
      ["Acme", "acme.example"],
      ["Globex", "globex.example"],
      ["Initech", "initech.example"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Target accounts" })).toBeVisible();
    await caption(page, "Topic intent: which accounts are working on the problem you solve?");
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Signal/ }));
    await click(page, dialog.getByRole("listitem").filter({ hasText: "Topic intent" }));
    await caption(page, "Name the topic; the weekly web search with Claude follows what you type");
    await type(page, dialog.getByLabel("Topic", { exact: true }), "warehouse automation");
    await moveTo(page, dialog.getByLabel("Prompt"));
    await pause(page, 2200);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await expect(cell(page, 1, 2)).toHaveText(/Hiring a Head of Warehouse Automation/);
    await expect(cell(page, 2, 2)).toHaveText("no result");
    await caption(page, "Each week it looks again; a new sign fires a signal");
    await pause(page, 2400);

    await caption(page, "Social mentions: posts about each company on LinkedIn, X, Reddit and forums, daily");
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    await click(page, dialog.getByRole("button", { name: /^Signal/ }));
    await click(page, dialog.getByRole("listitem").filter({ hasText: "Social mentions" }));
    await pause(page, 1400);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await expect(cell(page, 1, 3)).toHaveText(/A Reddit thread/);
    await pause(page, 3000);
  },
};

const runConditions: Scene = {
  name: "run-conditions",
  async play(page) {
    const table = await importTable("Targets", PEOPLE.slice(0, -1));
    const ids = await columnIds(table.id);
    await api("POST", `/tables/${table.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: ids.Website } });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Targets" })).toBeVisible();
    await caption(page, "Spend credits only where it counts");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
    await dialog.getByLabel("Column name").fill("Work email");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
    await dialog.getByLabel("Company domain").selectOption({ label: "Domain" });
    await caption(page, "A run condition: only companies with more than 500 employees");
    const condition = dialog.getByRole("group", { name: "Run condition" });
    await click(page, condition.getByRole("button", { name: "Add a condition" }));
    await condition.getByLabel("Rule 1 column").selectOption({ label: "Employees" });
    await condition.getByLabel("Rule 1 test").selectOption("greater_than");
    await type(page, condition.getByLabel("Rule 1 value"), "500");
    await dialog.getByLabel("Run on empty rows after saving").uncheck();
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await expect(page.getByLabel("runs only on some rows")).toHaveAttribute("title", "Runs only where Employees > 500");

    await caption(page, "And a credit budget: the column stops before it spends more");
    const menu = page.getByRole("button", { name: "Work email column menu" });
    await click(page, menu);
    await click(page, page.getByRole("menuitem", { name: "Credit budget" }));
    const budget = page.getByRole("dialog", { name: "Credit budget for Work email" });
    await type(page, budget.getByLabel("Most credits this column may spend"), "2");
    await click(page, budget.getByRole("button", { name: "Save" }));
    await expect(budget).toBeHidden();

    await caption(page, "Run it: the small companies are skipped for free, and the budget caps the rest");
    await click(page, page.getByRole("button", { name: "Run Work email" }));
    await expect(page.getByText(/skipped by the run condition/).first()).toBeVisible();
    await expect(cell(page, 2, 6)).toHaveText("—");
    await expect(cell(page, 4, 6)).toHaveText("—");
    // The run ends (its toast says so) before the menu is opened, however slow the machine.
    await expect(page.getByText(/Work email(: this run used| stopped at its)/)).toBeVisible({ timeout: 15000 });
    await pause(page, 1500);
    await click(page, menu);
    await expect(page.getByRole("menu")).toContainText("2 of 2 credits spent");
    await pause(page, 2600);
    await page.keyboard.press("Escape");
  },
};

const lookups: Scene = {
  name: "lookups",
  async play(page) {
    await importTable("Accounts", [
      ["Domain", "Owner", "Stage"],
      ["acme.example", "Sam Rivera", "Customer"],
      ["initech.example", "Priya Natarajan", "Trial"],
      ["hooli.example", "Sam Rivera", "Prospect"],
    ]);
    const table = await importTable("New leads", LEADS.map((r) => [r[0]!, r[1]!, r[3]!]));
    const ids = await columnIds(table.id);
    await api("POST", `/tables/${table.id}/columns`, { name: "Domain", config: { type: "formula", op: "domain", source: ids.Website } });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "New leads" })).toBeVisible();
    await caption(page, "Lookup columns: pull a value from another table by a matching key");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Lookup/ }));
    await dialog.getByLabel("Column name").fill("Account owner");
    await dialog.getByLabel("Look up in table").selectOption({ label: "Accounts" });
    await pause(page, 500);
    await dialog.getByLabel("This table's column").selectOption({ label: "Domain" });
    await caption(page, "The other table's column with the same name is picked for you");
    await expect(dialog.getByLabel("Find it in").locator("option:checked")).toHaveText("Domain");
    await pause(page, 900);
    await dialog.getByLabel("Of the column").selectOption({ label: "Owner" });
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await expect(cell(page, 1, 4)).toHaveText("Sam Rivera");
    await expect(cell(page, 3, 4)).toHaveText("Priya Natarajan");
    await expect(cell(page, 2, 4)).toHaveText("no result");
    await caption(page, "Each lead now shows who owns its account; no match says so, and why");
    await pause(page, 1500);
    await click(page, cell(page, 2, 4));
    await expect(page.getByRole("complementary", { name: "Cell details" })).toContainText("no row of Accounts has Domain globex.example");
    await pause(page, 2800);
  },
};

const duplicates: Scene = {
  name: "duplicates",
  async play(page) {
    const table = await importTable("Contacts", [
      ["Name", "Email", "Phone", "Company"],
      ["Ada Lovelace", "ada@acme.example", "", "Acme"],
      ["Grace Hopper", "grace@globex.example", "+1 555 0142", "Globex"],
      ["Ada L.", "ADA@acme.example ", "+1 555 0100", "Acme"],
      ["Alan Turing", "alan@initech.example", "", "Initech"],
      ["Katherine Johnson", "katherine@umbrella.example", "", "Umbrella"],
      ["Alan", "alan@initech.example", "+1 555 0177", ""],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Contacts" })).toBeVisible();
    await caption(page, "Find duplicate rows, ignoring case and extra spaces");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Find duplicates" }));
    const dialog = page.getByRole("dialog", { name: "Find duplicates" });
    await expect(dialog.getByRole("group", { name: "Match on" }).getByLabel("Email")).toBeChecked();
    await expect(dialog).toContainText("2 duplicate rows in 2 groups");
    await caption(page, "See what each merge keeps, fills in and drops, before anything changes");
    await pause(page, 3200);
    await caption(page, "Merge the groups you pick: the first row is kept and its gaps filled");
    await click(page, dialog.getByRole("button", { name: "Merge 2 groups" }));
    await expect(page.getByText(/Merged 2 groups: 2 rows removed/)).toBeVisible();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("gridcell", { name: "Ada L.", exact: true })).toHaveCount(0);
    await expect(cell(page, 1, 2)).toHaveText("+1 555 0100");
    await pause(page, 3000);
  },
};

const ask: Scene = {
  name: "ask",
  async play(page) {
    const table = await importTable("Contacts", [
      ["Name", "Email", "Company"],
      ["Ada Lovelace", "ada@acme.example", "Acme"],
      ["Grace Hopper", "grace@globex.example", "Globex"],
      ["Ada L.", "ada@acme.example", "Acme"],
      ["Alan Turing", "alan@initech.example", "Initech"],
      ["Katherine Johnson", "katherine@umbrella.example", "Umbrella"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Contacts" })).toBeVisible();
    await caption(page, "Ask Dust: say what you want in plain words, and it works through Dust's own tools");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Ask Dust" }));
    const chat = page.getByRole("complementary", { name: "Ask Dust" });
    const message = chat.getByRole("textbox", { name: "Message" });
    await type(page, message, "What tables do I have?");
    await message.press("Enter");
    await expect(chat.getByText(/^You have 1 table/)).toBeVisible();
    await pause(page, 1800);
    await type(page, message, "Merge the duplicate emails in this table");
    await message.press("Enter");
    const approval = chat.getByRole("group", { name: "Approve: Merge duplicate rows" });
    await expect(approval).toBeVisible();
    await caption(page, "Anything that deletes, spends credits or leaves Dust waits for your yes");
    await pause(page, 2600);
    await click(page, approval.getByRole("button", { name: "Approve" }));
    await expect(chat.getByText(/^Merged: 1 row removed/)).toBeVisible();
    await expect(page.getByRole("gridcell", { name: "Ada L.", exact: true })).toHaveCount(0);
    await caption(page, "Done, and the table updates in place");
    await pause(page, 3000);
  },
};

const scheduledTasks: Scene = {
  name: "scheduled-tasks",
  async play(page) {
    const table = await importTable("Inbound", [
      ["Name", "Email", "Company"],
      ["Ada Lovelace", "ada@acme.example", "Acme"],
      ["Grace Hopper", "grace@globex.example", "Globex"],
      ["Ada L.", "ada@acme.example", "Acme"],
      ["Alan Turing", "alan@initech.example", "Initech"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Inbound" })).toBeVisible();
    await caption(page, "Scheduled tasks: Ask Dust works on its own, on a schedule");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Ask Dust" }));
    await click(page, page.getByRole("complementary", { name: "Ask Dust" }).getByRole("button", { name: "Scheduled tasks" }));
    const dialog = page.getByRole("dialog", { name: "Scheduled tasks" });
    await click(page, dialog.getByRole("button", { name: "New task" }));
    const form = dialog.getByRole("group", { name: "New task" });
    await type(page, form.getByLabel("Task name"), "Dedupe Inbound");
    await type(page, form.getByLabel("What should Ask Dust do?"), 'Merge duplicate emails in "Inbound".');
    await form.getByLabel("Repeat").selectOption("weekday");
    await form.getByLabel("Time").fill("07:30");
    await caption(page, "No one is there to approve a step, so you choose what it may do on its own");
    await pause(page, 2400);
    await click(page, form.getByRole("button", { name: "Create task" }));
    const task = dialog.getByRole("group", { name: "Task: Dedupe Inbound" });
    await click(page, task.getByRole("button", { name: "Run now" }));
    await expect(task).toContainText("isn't allowed to merge them");
    await click(page, task.getByRole("button", { name: /Last run/ }));
    await caption(page, "A step it isn't allowed is refused, and the run reports what it would have done");
    await pause(page, 3000);
    await click(page, task.getByRole("button", { name: "Edit Dedupe Inbound" }));
    const edit = dialog.getByRole("group", { name: "Edit task" });
    await click(page, edit.getByLabel("Merge duplicate rows"));
    await click(page, edit.getByRole("button", { name: "Save task" }));
    await click(page, task.getByRole("button", { name: "Run now" }));
    await expect(task).toContainText(/Merged: 1 row removed/);
    await caption(page, "Allowed, it merges them: every weekday at 07:30 from now on");
    await pause(page, 3000);
  },
};

const leadScores: Scene = {
  name: "lead-scores",
  async play(page) {
    const table = await importTable("Pipeline");
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Pipeline" })).toBeVisible();
    await caption(page, "A lead score: points per rule, added up for every row");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Formula/ }));
    await dialog.getByLabel("Column name").fill("Score");
    await dialog.getByLabel("Formula").selectOption({ label: "Lead score: points per rule" });
    const rules = dialog.getByRole("group", { name: "Score rules" });
    for (const [i, column, test, value, points] of [
      [1, "Title", "contains", "VP", "30"],
      [2, "Employees", "greater_than", "500", "20"],
      [3, "Email", "is_empty", "", "-10"],
    ] as const) {
      await click(page, rules.getByRole("button", { name: "Add a rule" }));
      await rules.getByLabel(`Rule ${i} column`).selectOption({ label: column });
      await rules.getByLabel(`Rule ${i} test`).selectOption(test);
      if (value) await type(page, rules.getByLabel(`Rule ${i} value`), value);
      await rules.getByLabel(`Rule ${i} points`).fill("");
      await type(page, rules.getByLabel(`Rule ${i} points`), points);
    }
    await rules.evaluate((el) => el.scrollIntoView({ block: "end" }));
    await pause(page, 2200);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(dialog).toBeHidden();
    await expect(cell(page, 1, 6)).toHaveText("50");
    await expect(cell(page, 2, 6)).toHaveText("-10");
    await caption(page, "Every score explains itself");
    await click(page, cell(page, 1, 6));
    await expect(page.getByLabel("Score breakdown")).toBeVisible();
    await pause(page, 2800);

    await caption(page, "Change a cell and the score follows at once");
    const employees = cell(page, 2, 5);
    await click(page, employees);
    await pause(page, 400);
    await employees.dblclick();
    await page.keyboard.press("Control+A");
    await page.keyboard.type("5000", { delay: 80 });
    await page.keyboard.press("Enter");
    await expect(cell(page, 2, 6)).toHaveText("10");
    await pause(page, 2800);
  },
};

const crm: Scene = {
  name: "crm",
  async play(page) {
    await fetch(`${HUBSPOT_URL}/_seed`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        contacts: [
          { email: "jordan@initech.example", firstname: "Jordan", lastname: "Ellis", jobtitle: "CTO", phone: "+1 555 0100" },
          { email: "morgan@initech.example", firstname: "Morgan", lastname: "Lee", jobtitle: "VP Engineering" },
          { email: "sasha@hooli.example", firstname: "Sasha", lastname: "Novak", jobtitle: "Head of Growth" },
        ],
      }),
    });
    await page.goto("/");
    await caption(page, "Bring records in from HubSpot or Salesforce, with the fields you pick");
    await click(page, page.getByRole("button", { name: "Import from CRM" }));
    const imp = page.getByRole("dialog", { name: "Import from a CRM" });
    await imp.getByLabel("CRM", { exact: true }).selectOption("hubspot");
    await imp.getByLabel("Records", { exact: true }).selectOption("contacts");
    await expect(imp.getByRole("checkbox", { name: "Email" })).toBeChecked();
    await click(page, imp.getByRole("checkbox", { name: "Phone Number" }));
    await pause(page, 900);
    await click(page, imp.getByRole("button", { name: "Import", exact: true }));
    await expect(page.getByRole("grid")).toContainText("jordan@initech.example");
    await pause(page, 2000);

    const table = await importTable("Leads to sync", [
      ["First name", "Last name", "Company", "Email", "Employees"],
      ["Ada", "Lovelace", "Acme", "ada@acme.example", "1200"],
      ["Alan", "Turing", "Initech", "alan@initech.example", "800"],
      ["Grace", "Hopper", "", "grace@globex.example", "40"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Leads to sync" })).toBeVisible();
    await caption(page, "Push rows out: columns are matched to CRM fields by name");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Push to Salesforce" }));
    const push = page.getByRole("dialog", { name: "Push to Salesforce" });
    await expect(push.getByLabel("Salesforce field for Email")).toHaveValue("Email");
    await pause(page, 2400);
    await click(page, push.getByRole("button", { name: "Push all 3 rows" }));
    await expect(push.getByRole("status")).toHaveText("2 created, 1 skipped");
    await caption(page, "Rows Salesforce can't take are listed with the reason, not silently dropped");
    await expect(push.getByRole("list", { name: "Rows not pushed" })).toContainText("no Company");
    await pause(page, 2600);
    await click(page, push.getByRole("button", { name: "Done" }));
    await caption(page, "The record IDs come back into the table: pushing again updates the same records");
    await expect(page.getByRole("columnheader", { name: /Salesforce lead ID/ })).toBeVisible();
    await pause(page, 2600);
  },
};

const leadmagicScene: Scene = {
  name: "leadmagic",
  async play(page) {
    await api("PUT", "/settings", { keys: { hunter: "demo", leadmagic: "demo" } });
    try {
      const table = await importTable("Waterfall leads", [
        ["First name", "Last name", "Domain", "LinkedIn"],
        ["Ada", "Lovelace", "acme.example", "https://www.linkedin.com/in/ada-example"],
        ["Katherine", "Johnson", "umbrella.example", "https://www.linkedin.com/in/katherine-example"],
        ["Alan", "Turing", "initech.example", "https://www.linkedin.com/in/alan-example"],
        ["Hedy", "Lamarr", "globex.example", "https://www.linkedin.com/in/hedy-example"],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Waterfall leads" })).toBeVisible();
      await caption(page, "LeadMagic joins the waterfall: emails, mobile numbers and email checks, with your own key");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const dialog = page.getByRole("dialog");
      await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
      await dialog.getByLabel("Column name").fill("Work email");
      await dialog.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
      await dialog.getByLabel("Company domain").selectOption({ label: "Domain" });
      await dialog.getByLabel("Use Apollo").uncheck();
      await caption(page, "Hunter goes first; LeadMagic only sees the rows Hunter missed, and its misses are free");
      await moveTo(page, dialog.getByLabel("Use LeadMagic"));
      await pause(page, 1800);
      await click(page, dialog.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 2, 4)).toHaveText("katherine.johnson@umbrella.example");
      await expect(cell(page, 1, 4)).toHaveText("ada@acme.example");
      await pause(page, 1000);
      await caption(page, "Each cell says who found it: Hunter for Ada, LeadMagic for Katherine");
      await click(page, cell(page, 2, 4));
      const panel = page.getByRole("complementary", { name: "Cell details" });
      await expect(panel.getByText("LeadMagic").first()).toBeVisible();
      await pause(page, 2800);
      await click(page, panel.getByRole("button", { name: "Close details" }));

      await caption(page, "And mobile numbers from a LinkedIn profile");
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const phone = page.getByRole("dialog");
      await click(page, phone.getByRole("button", { name: /^Enrichment/ }));
      await phone.getByLabel("Column name").fill("Mobile");
      await phone.getByLabel("Enrichment", { exact: true }).selectOption("phone_number");
      await phone.getByLabel("LinkedIn URL").selectOption({ label: "LinkedIn" });
      await moveTo(page, phone.getByLabel("Use LeadMagic"));
      await pause(page, 1200);
      await click(page, phone.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 5)).toHaveText(/^\+1415555/);
      await pause(page, 2600);
    } finally {
      await api("PUT", "/settings", { keys: { hunter: null, leadmagic: null } });
    }
  },
};

const automations: Scene = {
  name: "automations",
  async play(page) {
    const table = await importTable("Inbound leads", [
      ["First name", "Email", "Company", "Score"],
      ["Ada", "ada@acme.example", "Acme", "92"],
      ["Alan", "alan@initech.example", "Initech", "35"],
      ["Katherine", "katherine@umbrella.example", "Umbrella", "48"],
    ]);
    // The table went to a Smartlead campaign once already: an automation keeps adding to it.
    const ids = await columnIds(table.id);
    await api("POST", `/tables/${table.id}/send`, { tool: "smartlead", campaign: "42", campaignName: "Q1 VP outreach", fields: { email: ids.Email, firstName: ids["First name"], company: ids.Company }, custom: {} });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Inbound leads" })).toBeVisible();
    await caption(page, "Automations: when a row comes to match, Dust acts on it, once");
    await click(page, page.getByRole("button", { name: "Automations" }));
    const dialog = page.getByRole("dialog", { name: "Automations" });
    await click(page, dialog.getByRole("button", { name: "New automation" }));
    await type(page, dialog.getByLabel("Automation name"), "Hot leads to Smartlead");
    await click(page, dialog.getByRole("button", { name: "Add a condition" }));
    await dialog.getByLabel("Rule 1 column").selectOption({ label: "Score" });
    await dialog.getByLabel("Rule 1 test").selectOption("greater_than");
    await type(page, dialog.getByLabel("Rule 1 value"), "70");
    await caption(page, "Add it to a campaign, push it to a CRM, or post it to a webhook (Slack, Zapier, n8n)");
    await moveTo(page, dialog.getByRole("radio", { name: "Post to a webhook" }));
    await pause(page, 1200);
    await click(page, dialog.getByRole("radio", { name: "Add to a campaign" }));
    await expect(dialog).toContainText("Add to Smartlead's Q1 VP outreach campaign, with the fields of this table's last send.");
    await pause(page, 1800);
    await click(page, dialog.getByRole("button", { name: "Create automation" }));
    await expect(dialog.getByRole("listitem", { name: "Hot leads to Smartlead" })).toContainText("When Score > 70");
    await caption(page, "Ada already matched, so she's left alone: only rows that come to match from now on");
    await pause(page, 2400);
    await click(page, dialog.getByRole("button", { name: "Close" }));

    await caption(page, "Katherine's score goes up (an edit here, or a run, an import, a webhook, a CRM sync)");
    await cell(page, 3, 3).dblclick();
    await page.getByLabel("Edit Score").fill("");
    await type(page, page.getByLabel("Edit Score"), "86");
    await page.keyboard.press("Enter");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Automations" }));
    const item = dialog.getByRole("listitem", { name: "Hot leads to Smartlead" });
    await expect(item).toContainText("Acted on 1 row. Last: Adding 1 lead to Smartlead's Q1 VP outreach campaign.");
    await caption(page, "She's on her way to the campaign: once, however often her row changes");
    await click(page, item.getByRole("button", { name: "Log" }));
    await pause(page, 3200);
  },
};

const pipedriveScene: Scene = {
  name: "pipedrive",
  async play(page) {
    const table = await importTable("Pipedrive leads", [
      ["First name", "Last name", "Email", "Job title"],
      ["Ada", "Lovelace", "ada@acme.example", "CTO"],
      ["Alan", "Turing", "alan@initech.example", "VP Engineering"],
      ["Katherine", "Johnson", "katherine@umbrella.example", "Head of Ops"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Pipedrive leads" })).toBeVisible();
    await caption(page, "Push rows to Pipedrive as people, with your own API token");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Push to Pipedrive" }));
    const push = page.getByRole("dialog", { name: "Push to Pipedrive" });
    await expect(push.getByLabel("Pipedrive field for Job title")).not.toHaveValue("");
    await caption(page, "Columns are matched by name, custom fields by their label (Job title here)");
    await moveTo(page, push.getByLabel("Pipedrive field for Job title"));
    await pause(page, 2400);
    await click(page, push.getByRole("button", { name: "Push all 3 rows" }));
    await expect(push.getByRole("status")).toHaveText("3 created");
    await pause(page, 1600);
    await click(page, push.getByRole("button", { name: "Done" }));
    await caption(page, "The person IDs come back into the table, so pushing again updates the same people");
    await expect(page.getByRole("columnheader", { name: /Pipedrive person ID/ })).toBeVisible();
    await pause(page, 2200);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Push to Pipedrive" }));
    await click(page, push.getByRole("button", { name: "Push all 3 rows" }));
    await expect(push.getByRole("status")).toHaveText("3 updated");
    await pause(page, 1600);
    await click(page, push.getByRole("button", { name: "Done" }));

    await caption(page, "And back: Pipedrive's people as a new table, with the fields you pick");
    await click(page, page.getByRole("button", { name: "Import from CRM" }));
    const imp = page.getByRole("dialog", { name: "Import from a CRM" });
    await imp.getByLabel("CRM", { exact: true }).selectOption("pipedrive");
    await pause(page, 800);
    await click(page, imp.getByRole("checkbox", { name: "Job title" }));
    await pause(page, 800);
    await click(page, imp.getByRole("button", { name: "Import", exact: true }));
    await expect(page.getByRole("heading", { level: 1, name: "Pipedrive persons" })).toBeVisible();
    await expect(page.getByRole("grid")).toContainText("Head of Ops");
    await pause(page, 3000);
  },
};

const attioScene: Scene = {
  name: "attio",
  async play(page) {
    const table = await importTable("Attio leads", [
      ["First name", "Last name", "Email", "Job title"],
      ["Ada", "Lovelace", "ada@acme.example", "CTO"],
      ["Alan", "Turing", "alan@initech.example", "VP Engineering"],
      ["Katherine", "Johnson", "katherine@umbrella.example", "Head of Ops"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Attio leads" })).toBeVisible();
    await caption(page, "Push rows to Attio as people, with your own access token");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Push to Attio" }));
    const push = page.getByRole("dialog", { name: "Push to Attio" });
    await expect(push.getByLabel("Attio attribute for Job title")).toHaveValue("job_title");
    await caption(page, "Columns are matched to Attio attributes; first and last name become one Attio name");
    await moveTo(page, push.getByLabel("Attio attribute for First name"));
    await pause(page, 2400);
    await click(page, push.getByRole("button", { name: "Push all 3 rows" }));
    await expect(push.getByRole("status")).toHaveText("3 created");
    await pause(page, 1600);
    await click(page, push.getByRole("button", { name: "Done" }));
    await caption(page, "The record IDs come back into the table, so pushing again updates the same people");
    await expect(page.getByRole("columnheader", { name: /Attio person ID/ })).toBeVisible();
    await pause(page, 2200);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Push to Attio" }));
    await click(page, push.getByRole("button", { name: "Push all 3 rows" }));
    await expect(push.getByRole("status")).toHaveText("3 updated");
    await pause(page, 1600);
    await click(page, push.getByRole("button", { name: "Done" }));

    await caption(page, "And back: Attio's people as a new table, ready to enrich");
    await click(page, page.getByRole("button", { name: "Import from CRM" }));
    const imp = page.getByRole("dialog", { name: "Import from a CRM" });
    await imp.getByLabel("CRM", { exact: true }).selectOption("attio");
    await pause(page, 1600);
    await click(page, imp.getByRole("button", { name: "Import", exact: true }));
    await expect(page.getByRole("heading", { level: 1, name: "Attio people" })).toBeVisible();
    await expect(page.getByRole("grid")).toContainText("Head of Ops");
    await pause(page, 3000);
  },
};

const webhooks: Scene = {
  name: "webhooks",
  async play(page) {
    const table = await importTable("Inbound", [["Email", "First name", "Company"], ["ada@acme.example", "Ada", "Acme"]]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Inbound" })).toBeVisible();
    await caption(page, "Feed rows in from anywhere: a form, Zapier, n8n, your own app");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Inbound webhook" }));
    const dialog = page.getByRole("dialog", { name: "Inbound webhook" });
    await click(page, dialog.getByRole("button", { name: "Turn on the webhook" }));
    const url = (await dialog.getByLabel("Webhook URL").textContent())!;
    const secret = (await dialog.getByLabel("Webhook secret").textContent())!;
    await dialog.getByLabel("Match rows on").selectOption({ label: "Update the row with the same Email" });
    await caption(page, "Each table gets its own URL and signing secret; rows can update by a key column");
    await pause(page, 3000);
    await page.keyboard.press("Escape");

    // An outside tool (here, this script) posts signed rows, the way the dialog's snippet shows.
    const send = (rows: unknown, sig?: string) => {
      const body = JSON.stringify(rows);
      const t = Math.floor(Date.now() / 1000);
      const v1 = sig ?? createHmac("sha256", secret).update(`${t}.${body}`).digest("hex");
      return fetch(url, { method: "POST", headers: { "content-type": "application/json", "x-dust-signature": `t=${t},v1=${v1}` }, body });
    };
    await caption(page, "A tool posts rows: new ones appear live, and Ada's row is updated by her email");
    await pause(page, 800);
    expect((await send([
      { email: "grace@globex.example", "First name": "Grace", Company: "Globex" },
      { email: "ada@acme.example", "First name": "Ada", Company: "Acme Robotics" },
    ])).status).toBe(202);
    await expect(cell(page, 2, 0)).toHaveText("grace@globex.example");
    await expect(cell(page, 1, 2)).toHaveText("Acme Robotics");
    await pause(page, 1800);
    expect((await send([{ email: "alan@initech.example", "First name": "Alan", Company: "Initech" }])).status).toBe(202);
    await expect(cell(page, 3, 0)).toHaveText("alan@initech.example");
    await pause(page, 1200);
    expect((await send({}, "00")).status).toBe(401);

    await caption(page, "Every delivery is logged, and a request with a bad signature is refused");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Inbound webhook" }));
    const log = page.getByRole("dialog", { name: "Inbound webhook" }).getByRole("list", { name: "Recent deliveries" });
    await expect(log).toContainText("refused: signature doesn't match");
    await moveTo(page, log);
    await pause(page, 3000);
  },
};

// Recorded only with a throwaway Postgres: DEMO_POSTGRES_URL for Dust, DEMO_POSTGRES_CONTAINER to query it.
const postgres: Scene = {
  name: "postgres",
  needs: () => (process.env.DEMO_POSTGRES_URL && process.env.DEMO_POSTGRES_CONTAINER ? null : "set DEMO_POSTGRES_URL and DEMO_POSTGRES_CONTAINER (a throwaway Postgres)"),
  async play(page) {
    const table = await importTable("Scored leads");
    await addDomainAndScore(table.id);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "Copy a table into your own Postgres, for dashboards, SQL and the rest of your stack");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Export to Postgres" }));
    const dialog = page.getByRole("dialog", { name: "Export to Postgres" });
    await dialog.getByLabel("Postgres table").fill("");
    await type(page, dialog.getByLabel("Postgres table"), "sales.scored_leads");
    await click(page, dialog.getByRole("button", { name: "Export" }));
    await expect(page.getByText(/Exported 5 rows to sales\.scored_leads in [0-9.]+ s: 5 new\./)).toBeVisible();
    await pause(page, 2000);

    const container = process.env.DEMO_POSTGRES_CONTAINER!;
    const term = await Terminal.open(page, "Terminal: the same rows, in Postgres", `/#/t/${table.id}`);
    await caption(page, "The rows are in Postgres, one column per Dust column");
    const psql = (sql: string) => term.run("docker", ["exec", container, "psql", "-U", "postgres", "-d", "leads", "-c", sql]);
    await psql(`select first_name, domain, score from sales.scored_leads order by score::numeric desc`);
    await caption(page, "Change the table and export again (also from cron: dust export-pg): rows are updated in place");
    const snap = await api("GET", `/tables/${table.id}`);
    const grace = (snap.rows as { id: string }[])[1]!.id;
    await api("PATCH", `/tables/${table.id}/rows/${grace}`, { columnId: (await columnIds(table.id)).Title, value: "VP Product" });
    await expect(cell(term.app, 2, 2)).toHaveText("VP Product");
    await term.dust(["export-pg", "Scored leads"]);
    await psql(`select first_name, title, score from sales.scored_leads where first_name = 'Grace'`);
    await pause(page, 2600);

    // And back: a read-only query becomes a new table.
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "And back: any read-only SQL query on your Postgres becomes a new table");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Import from a warehouse" }));
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await type(page, back.getByLabel("Query"), "SELECT first_name, title, domain, score FROM sales.scored_leads ORDER BY score::numeric DESC LIMIT 3");
    await type(page, back.getByLabel("Table name"), "Top leads");
    await click(page, back.getByRole("button", { name: "Import" }));
    await expect(page.getByText("Imported 3 rows from Postgres.")).toBeVisible();
    await expect(page.getByRole("heading", { level: 1, name: "Top leads" })).toBeVisible();
    await pause(page, 2600);
  },
};

const bigquery: Scene = {
  name: "bigquery",
  async play(page) {
    const table = await importTable("Scored leads");
    await addDomainAndScore(table.id);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "Copy a table into BigQuery, with the Google service account Sheets already uses");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Export to BigQuery" }));
    const dialog = page.getByRole("dialog", { name: "Export to BigQuery" });
    await expect(dialog.getByText("acme-analytics")).toBeVisible();
    await pause(page, 1400);
    await dialog.getByLabel("BigQuery table").fill("");
    await type(page, dialog.getByLabel("BigQuery table"), "sales.scored_leads");
    await click(page, dialog.getByRole("button", { name: "Export" }));
    await expect(page.getByText(/Exported 5 rows to acme-analytics.sales.scored_leads in [0-9.]+ s: 5 new./)).toBeVisible();
    await pause(page, 1800);
    await page.goto(`${SHEET_VIEW}?bq=sales.scored_leads`);
    await expect(page.getByText("5 rows")).toBeVisible();
    await caption(page, "In BigQuery (a stand-in here): one column per Dust column, keyed by dust_row_id");
    await pause(page, 3000);

    await page.goto(`/#/t/${table.id}`);
    const term = await Terminal.open(page, "Terminal: export again from a script", `/#/t/${table.id}`);
    await caption(page, "Change the table and export again (from cron too: dust export-bq): one MERGE brings it up to date");
    const snap = await api("GET", `/tables/${table.id}`);
    const rows = snap.rows as { id: string }[];
    await api("PATCH", `/tables/${table.id}/rows/${rows[1]!.id}`, { columnId: (await columnIds(table.id)).Title, value: "VP Product" });
    await api("DELETE", `/tables/${table.id}/rows`, { ids: [rows[4]!.id] });
    await expect(cell(term.app, 2, 2)).toHaveText("VP Product");
    await term.dust(["export-bq", "Scored leads"]);
    await pause(page, 2400);
    await page.goto(`${SHEET_VIEW}?bq=sales.scored_leads`);
    await expect(page.getByText("4 rows")).toBeVisible();
    await caption(page, "Updated in place: the new title is there, and the deleted row is gone");
    await pause(page, 3000);

    // And back: a read-only query in BigQuery becomes a new table.
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "And back: a read-only BigQuery query becomes a new table (checked with a dry run first)");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Import from a warehouse" }));
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await back.getByLabel("Source").selectOption("bigquery");
    await pause(page, 800);
    await type(page, back.getByLabel("Query"), "SELECT * FROM `sales.scored_leads`");
    await type(page, back.getByLabel("Table name"), "From BigQuery");
    await click(page, back.getByRole("button", { name: "Import" }));
    await expect(page.getByText("Imported 4 rows from BigQuery.")).toBeVisible();
    await expect(page.getByRole("heading", { level: 1, name: "From BigQuery" })).toBeVisible();
    await pause(page, 2000);

    // A new lead lands upstream; Refresh runs the query again, now or on a schedule.
    await api("POST", `/tables/${table.id}/rows`, { values: { "First name": "Margaret", "Last name": "Hamilton", Title: "VP Engineering" } });
    await api("POST", `/tables/${table.id}/export/bigquery`, { dataset: "sales", table: "scored_leads" });
    await caption(page, "The table remembers its query: Refresh adds new rows and updates changed ones, now or on a schedule");
    await click(page, page.getByRole("button", { name: "Refresh", exact: true }));
    const refresh = page.getByRole("dialog", { name: "Refresh from BigQuery" });
    await pause(page, 1600);
    await refresh.getByLabel("Schedule").selectOption("daily");
    await pause(page, 800);
    await click(page, refresh.getByRole("button", { name: "Refresh now" }));
    await expect(refresh.getByRole("status")).toContainText("1 new");
    await pause(page, 2200);
    await click(page, refresh.getByRole("button", { name: "Done" }));
    await expect(page.getByRole("gridcell", { name: "Margaret", exact: true })).toBeVisible();
    await pause(page, 2600);
  },
};

const settingsAndTheme: Scene = {
  name: "settings",
  async play(page) {
    const table = await importTable("Leads");
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Leads" })).toBeVisible();
    await caption(page, "Bring your own keys: providers you pay for directly, no markup");
    await click(page, page.getByRole("button", { name: /Settings/ }));
    const dialog = page.getByRole("dialog", { name: "Settings" });
    await pause(page, 1800);
    await caption(page, "Keys set on the server say so; a key saved here is never shown again");
    await type(page, dialog.getByLabel("Prospeo API key"), "pk_demo_not_a_real_key");
    await click(page, dialog.getByRole("button", { name: "Save" }));
    await expect(page.getByText("Settings saved.")).toBeVisible();
    await click(page, page.getByRole("button", { name: /Settings/ }));
    await expect(page.getByLabel("Prospeo API key")).toHaveValue("");
    await moveTo(page, page.getByLabel("Prospeo API key"));
    await pause(page, 2400);
    await page.keyboard.press("Escape");

    await caption(page, "And a dark theme, picked in the header (or following your system)");
    await click(page, page.getByRole("button", { name: "Theme" }));
    await click(page, page.getByRole("menuitemradio", { name: "Dark" }));
    await expect(page.locator("html")).toHaveClass(/\bdark\b/);
    await pause(page, 1200);
    await click(page, cell(page, 1, 3));
    await pause(page, 2600);
  },
};

const find: Scene = {
  name: "find",
  async play(page) {
    await page.goto("/");
    await expect(page.getByRole("button", { name: "New table" })).toBeVisible();
    await caption(page, "No list yet? Build one: search a data provider with your own key");
    await pause(page, 900);
    await click(page, page.getByRole("button", { name: "Find people or companies" }));
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    await expect(dialog.getByLabel("Search with")).toHaveValue("apollo");
    await type(page, dialog.getByLabel("Job titles"), "VP Sales, Head of Sales");
    await type(page, dialog.getByLabel("Locations"), "Texas");
    await type(page, dialog.getByLabel("Fewest employees"), "50");
    await caption(page, "It says what a search costs before you run it");
    await moveTo(page, dialog.getByText("Searching is free; each person revealed"));
    await pause(page, 2200);
    await click(page, dialog.getByRole("button", { name: "Find people" }));
    await expect(page.getByRole("heading", { level: 1, name: "People: VP Sales +1, Texas" })).toBeVisible();
    await caption(page, "A new table, with the names and company domains the email waterfall takes");
    await expect(cell(page, 1, 0)).toHaveText("Jordan");
    await pause(page, 3200);

    await caption(page, "Companies too: by industry or keywords, location and headcount");
    await click(page, page.getByRole("button", { name: "Find people or companies" }));
    await click(page, dialog.getByRole("radio", { name: "Companies" }));
    await type(page, dialog.getByLabel("Industry or keywords"), "software");
    await type(page, dialog.getByLabel("Locations"), "Texas");
    await pause(page, 900);
    await click(page, dialog.getByRole("button", { name: "Find companies" }));
    await expect(page.getByRole("heading", { level: 1, name: "Companies: software, Texas" })).toBeVisible();
    await expect(cell(page, 2, 1)).toHaveText("initech.example");
    await pause(page, 3200);
  },
};

const buyingSignals: Scene = {
  name: "buying-signals",
  async play(page) {
    await page.goto("/");
    await expect(page.getByRole("button", { name: "New table" })).toBeVisible();
    await caption(page, "Find companies showing buying signals, not just the right size and place");
    await pause(page, 900);
    await click(page, page.getByRole("button", { name: "Find people or companies" }));
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    await click(page, dialog.getByRole("radio", { name: "Companies" }));
    await type(page, dialog.getByLabel("Locations"), "Texas");
    const signals = dialog.getByRole("group", { name: "Buying signals" });
    await moveTo(page, signals);
    await caption(page, "With Apollo: the tools they use, the roles they're hiring, a recent round");
    await type(page, signals.getByLabel("Uses", { exact: true }), "Salesforce");
    await type(page, signals.getByLabel("Hiring for"), "SDR");
    await signals.getByLabel("Raised a round").selectOption({ label: "In the last 6 months" });
    await pause(page, 1800);
    await click(page, dialog.getByRole("button", { name: "Find companies" }));
    await expect(page.getByRole("heading", { level: 1, name: /^Companies: Texas, using Salesforce, hiring SDR, funded since/ })).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Acme");
    await caption(page, "Only Acme: it uses Salesforce, is hiring SDRs and raised 3 months ago");
    await pause(page, 3400);
  },
};

const g2Intent: Scene = {
  name: "g2-intent",
  async play(page) {
    await page.goto("/");
    await expect(page.getByRole("button", { name: "New table" })).toBeVisible();
    await caption(page, "Who is researching your product right now? G2 buyer intent, as a list");
    await pause(page, 900);
    await click(page, page.getByRole("button", { name: "Find people or companies" }));
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    await dialog.getByLabel("Search with").selectOption("g2");
    const intent = dialog.getByRole("group", { name: "Buyer intent on G2" });
    await moveTo(page, intent);
    await caption(page, "Name your product on G2: companies looking at it, its category or its competitors");
    await type(page, intent.getByLabel("Your product on G2"), "dust-crm");
    await type(page, intent.getByLabel("Lowest intent score"), "70");
    await pause(page, 1600);
    await click(page, dialog.getByRole("button", { name: "Find companies" }));
    await expect(page.getByRole("heading", { level: 1, name: "Researching dust-crm on G2, intent 70+" })).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Acme");
    await caption(page, "Highest intent first, with their activity and when they were last seen. No credits spent");
    await pause(page, 3400);
  },
};

const prospeoFind: Scene = {
  name: "prospeo-find",
  async play(page) {
    await api("PUT", "/settings", { keys: { prospeo: "demo", leadmagic: "demo" } });
    try {
      await page.goto("/");
      await expect(page.getByRole("button", { name: "New table" })).toBeVisible();
      await caption(page, "Prospeo is a third place to build a list from, with your own key");
      await click(page, page.getByRole("button", { name: "Find people or companies" }));
      const dialog = page.getByRole("dialog", { name: "Find people or companies" });
      await dialog.getByLabel("Search with").selectOption("prospeo");
      await caption(page, "A credit per page of 25 people; a page seen again within 30 days is free");
      await moveTo(page, dialog.getByText("1 Prospeo credit per page"));
      await pause(page, 1600);
      await type(page, dialog.getByLabel("Job titles"), "VP Sales, Head of Sales");
      await caption(page, "Prospeo's place names have commas, so separate places with semicolons");
      await type(page, dialog.getByLabel("Locations"), "Texas, United States; Austin, Texas, United States");
      await pause(page, 1200);
      await click(page, dialog.getByRole("button", { name: "Find people" }));
      await expect(page.getByRole("heading", { level: 1, name: /^People: VP Sales \+1/ })).toBeVisible();
      await expect(cell(page, 1, 0)).toHaveText("Riley");
      await caption(page, "Search never reveals emails: the email waterfall finds them");
      await pause(page, 1800);
      await click(page, page.getByRole("button", { name: "Add column" }).first());
      const col = page.getByRole("dialog");
      await click(page, col.getByRole("button", { name: /^Enrichment/ }));
      await col.getByLabel("Column name").fill("Work email");
      await col.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
      await col.getByLabel("Company domain").selectOption({ label: "Company domain" });
      await pause(page, 900);
      await click(page, col.getByRole("button", { name: "Add column" }));
      await expect(cell(page, 1, 8)).toHaveText(/@acme\.example$/);
      await expect(cell(page, 2, 8)).toHaveText(/@umbrella\.example$/);
      await pause(page, 3000);
    } finally {
      await api("PUT", "/settings", { keys: { prospeo: null, leadmagic: null } });
    }
  },
};

const oceanScene: Scene = {
  name: "ocean",
  async play(page) {
    await api("PUT", "/settings", { keys: { ocean: "demo" } });
    try {
      await page.goto("/");
      await expect(page.getByRole("button", { name: "New table" })).toBeVisible();
      await caption(page, "Name a few companies you sell well to, and Ocean.io finds more like them");
      await click(page, page.getByRole("button", { name: "Find people or companies" }));
      const dialog = page.getByRole("dialog", { name: "Find people or companies" });
      await dialog.getByLabel("Search with").selectOption("ocean");
      await caption(page, "Ocean.io finds companies only, at 0.2 credits each, with your own key");
      await moveTo(page, dialog.getByText("0.2 Ocean.io credits per company found"));
      await pause(page, 1600);
      await type(page, dialog.getByLabel("Similar to (lookalikes)"), "attio.example, hubspot.example");
      await caption(page, "Narrow by country (two-letter codes) and headcount");
      await type(page, dialog.getByLabel("Countries"), "us, gb");
      await type(page, dialog.getByLabel("Most employees"), "500");
      await pause(page, 1000);
      await click(page, dialog.getByRole("button", { name: "Find companies" }));
      await expect(page.getByRole("heading", { level: 1, name: /^Companies like attio\.example \+1/ })).toBeVisible();
      await expect(cell(page, 1, 0)).toHaveText("Northwind Analytics");
      await caption(page, "A new table of lookalikes, ready for the enrichment waterfalls");
      await pause(page, 3000);
    } finally {
      await api("PUT", "/settings", { keys: { ocean: null } });
    }
  },
};

const send: Scene = {
  name: "send",
  async play(page) {
    const table = await importTable("Q1 VPs", [
      ["First name", "Last name", "Company", "Title", "Email", "AI opener", "LinkedIn"],
      ["Ada", "Lovelace", "Acme", "VP Sales", "ada@acme.example", "Saw Acme just opened a Denver office: congrats on the growth.", "https://www.linkedin.com/in/ada-example"],
      ["Alan", "Turing", "Initech", "VP Engineering", "alan@initech.example", "Your post on on-call rotations was spot on.", "https://www.linkedin.com/in/alan-example"],
      ["Katherine", "Johnson", "Umbrella", "Head of Ops", "katherine@umbrella.example", "Loved the Umbrella ops playbook you shared.", ""],
      ["Hedy", "Lamarr", "Globex", "VP Sales", "hedy@globex.example", "Globex's new pricing page reads great.", "https://www.linkedin.com/in/hedy-globex"],
      ["Grace", "Hopper", "Hooli", "Engineer", "", "", "https://www.linkedin.com/in/grace-example"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Q1 VPs" })).toBeVisible();
    await caption(page, "Enriched, with an AI-written opener per lead: now hand them to your sending tool");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await expect(dialog.getByLabel("Sending tool")).toHaveValue("smartlead");
    await caption(page, "Smartlead, Instantly, Lemlist, Reply.io, HeyReach or Apollo, with your own key: pick a campaign");
    await pause(page, 900);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VP outreach (active)" });
    await pause(page, 900);
    await caption(page, "The lead fields are guessed from the column names");
    await moveTo(page, dialog.getByLabel("Email column"));
    await pause(page, 1800);
    await caption(page, "And the AI opener fills one of the campaign's own template variables");
    await click(page, dialog.getByRole("button", { name: "Add variable" }));
    await type(page, dialog.getByLabel("Variable name"), "opener");
    await dialog.getByLabel("Column for opener").selectOption({ label: "AI opener" });
    await pause(page, 1200);
    await caption(page, "Matched by email: each address once, and nobody already in a campaign is emailed twice");
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText("Added 3 leads to Smartlead's Q1 VP outreach campaign.")).toBeVisible();
    await pause(page, 2600);

    // The same leads into a Reply.io sequence: it needs a first name, which the table has.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "Reply.io works the same way: pick one of your sequences");
    await dialog.getByLabel("Sending tool").selectOption("replyio");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VP outreach (active)" });
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Added 3 leads to Reply\.io's Q1 VP outreach sequence\./)).toBeVisible();
    await pause(page, 2600);

    // And to LinkedIn: HeyReach matches people on their profile URL and sends from one of your LinkedIn accounts.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "HeyReach takes them to LinkedIn: matched on the profile URL, sent from one of your LinkedIn accounts");
    await dialog.getByLabel("Sending tool").selectOption("heyreach");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "LinkedIn VPs (active)" });
    await moveTo(page, dialog.getByLabel("Send from"));
    await pause(page, 1600);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Added 3 leads to HeyReach's LinkedIn VPs campaign\./)).toBeVisible();
    await pause(page, 2600);

    // And to ads: a Meta customer-list audience, matched by hashed email and name.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "Or a Meta ad audience, hashed before it leaves Dust");
    await dialog.getByLabel("Sending tool").selectOption("meta");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (Acme US)" });
    await moveTo(page, dialog.getByText("each hashed with SHA-256 before it leaves Dust"));
    await pause(page, 1800);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Added 4 people to the Q1 VPs \(Acme US\) audience in Meta/)).toBeVisible();
    await pause(page, 2600);

    // And LinkedIn's Matched Audiences, the same way.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "Or a LinkedIn Matched Audience");
    await dialog.getByLabel("Sending tool").selectOption("linkedinads");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (Acme US)" });
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Added 4 people to the Q1 VPs \(Acme US\) audience in LinkedIn Ads/)).toBeVisible();
    await pause(page, 2600);

    // And Google Ads, with the Google service account Dust already has.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "Or Google Ads, with the service account Dust already has");
    await dialog.getByLabel("Sending tool").selectOption("googleads");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (123-456-7890)" });
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Sent 4 people to the Q1 VPs \(123-456-7890\) audience in Google Ads/)).toBeVisible();
    await pause(page, 2600);

    // And an Apollo sequence, with the same Apollo key that finds people.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "Or an Apollo sequence, with the Apollo key you already use to find people");
    await dialog.getByLabel("Sending tool").selectOption("apollo");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "Founders (active)" });
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Added 3 leads to Apollo's Founders sequence\./)).toBeVisible();
    await pause(page, 2600);

    // And a Salesloft cadence: each person found by email or created, never overwritten.
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    await caption(page, "Or a Salesloft cadence: each person is found by email or created, never overwritten");
    await dialog.getByLabel("Sending tool").selectOption("salesloft");
    await pause(page, 1000);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (team)" });
    await moveTo(page, dialog.getByText("existing people are never overwritten"));
    await pause(page, 1800);
    await click(page, dialog.getByRole("button", { name: "Add 5 rows" }));
    await expect(page.getByText(/Added \d+ leads? to Salesloft's Q1 VPs cadence\./)).toBeVisible();
    await pause(page, 3600);
  },
};

const mailshakeScene: Scene = {
  name: "mailshake",
  async play(page) {
    await api("PUT", "/settings", { keys: { mailshake: "demo" } });
    try {
      const table = await importTable("Austin founders", [
        ["First name", "Last name", "Company", "Email", "AI opener"],
        ["Ada", "Lovelace", "Acme", "ada@acme.example", "Congrats on the new Austin office."],
        ["Katherine", "Johnson", "Umbrella", "katherine@umbrella.example", "Loved the Umbrella ops playbook you shared."],
        ["Hedy", "Lamarr", "Globex", "hedy@globex.example", "Globex's new pricing page reads great."],
        ["Alan", "Turing", "Initech", "alan@initech.example", "Your post on on-call rotations was spot on."],
      ]);
      await page.goto(`/#/t/${table.id}`);
      await expect(page.getByRole("heading", { level: 1, name: "Austin founders" })).toBeVisible();
      await caption(page, "Mailshake joins the sending tools: add rows to a campaign with your own API key");
      await click(page, page.getByRole("button", { name: "Send" }));
      await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
      const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
      await dialog.getByLabel("Sending tool").selectOption("mailshake");
      await caption(page, "Your live and paused campaigns; archived ones can't take recipients, so they aren't offered");
      await moveTo(page, dialog.getByLabel("Campaign"));
      await pause(page, 1400);
      await dialog.getByLabel("Campaign").selectOption({ label: "Founders in Austin (active)" });
      await caption(page, "The AI opener fills one of the campaign's own text fields");
      await click(page, dialog.getByRole("button", { name: "Add variable" }));
      await type(page, dialog.getByLabel("Variable name"), "opener");
      await dialog.getByLabel("Column for opener").selectOption({ label: "AI opener" });
      await pause(page, 1200);
      await caption(page, "Dust waits for Mailshake's import: who was already in the campaign, who unsubscribed");
      await click(page, dialog.getByRole("button", { name: "Add 4 rows" }));
      await expect(page.getByText(/^Added 2 leads to Mailshake's Founders in Austin campaign/)).toBeVisible();
      await pause(page, 3600);
    } finally {
      await api("PUT", "/settings", { keys: { mailshake: null } });
    }
  },
};

const outreach: Scene = {
  name: "outreach",
  async play(page) {
    const table = await importTable("Q1 VPs", [
      ["First name", "Last name", "Company", "Title", "Email", "AI opener"],
      ["Ada", "Lovelace", "Acme", "VP Sales", "ada@acme.example", "Saw Acme just opened a Denver office: congrats on the growth."],
      ["Alan", "Turing", "Initech", "VP Engineering", "alan@initech.example", "Your post on on-call rotations was spot on."],
      ["Katherine", "Johnson", "Umbrella", "Head of Ops", "katherine@umbrella.example", "Loved the Umbrella ops playbook you shared."],
      ["Hedy", "Lamarr", "Globex", "VP Sales", "hedy@globex.example", "Globex's new pricing page reads great."],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Q1 VPs" })).toBeVisible();
    await caption(page, "Outreach has no API key: you connect it by signing in");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: /Settings/ }));
    const settings = page.getByRole("dialog", { name: "Settings" });
    const connect = settings.getByRole("button", { name: "Connect Outreach" });
    await connect.scrollIntoViewIfNeeded();
    await caption(page, "Register an app in Outreach with this redirect URI, add its client ID and secret, and connect");
    await pause(page, 2400);
    await click(page, connect);
    await expect(page.getByText("Outreach is connected: Send → Add to a campaign can use your sequences.")).toBeVisible();
    await caption(page, "Signed in. The tokens stay on your server and refresh themselves");
    await pause(page, 1800);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Add to a campaign" }));
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("outreach");
    await caption(page, "Pick a sequence, and the mailbox it sends from");
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VP outreach (active)" });
    await pause(page, 700);
    await dialog.getByLabel("Send from").selectOption({ label: "sam@dust-demo.example" });
    await pause(page, 900);
    await caption(page, "The AI opener goes into one of Outreach's custom fields, which your templates read");
    await click(page, dialog.getByRole("button", { name: "Add variable" }));
    await type(page, dialog.getByLabel("Variable name"), "custom1");
    await dialog.getByLabel("Column for custom1").selectOption({ label: "AI opener" });
    await pause(page, 1200);
    await caption(page, "Prospects are found or created by email, and nobody already in a sequence is added twice");
    await click(page, dialog.getByRole("button", { name: "Add 4 rows" }));
    await expect(page.getByText("Added 3 leads to Outreach's Q1 VP outreach sequence. 1 was already in a sequence and left alone.")).toBeVisible();
    await pause(page, 2600);
  },
};

const savedColumns: Scene = {
  name: "saved-columns",
  async play(page) {
    const q1 = await importTable("Q1 VPs", [
      ["First name", "Last name", "Title", "Employees", "Website", "Email"],
      ["Ada", "Lovelace", "VP Sales", "1200", "acme.example", "ada@acme.example"],
      ["Alan", "Turing", "Engineer", "40", "initech.example", ""],
    ]);
    await addDomainAndScore(q1.id);
    const q2 = await importTable("Inbound leads", [
      ["First name", "Last name", "Job title", "Employees", "Email"],
      ["Grace", "Hopper", "VP Engineering", "800", "grace@globex.example"],
      ["Katherine", "Johnson", "Head of Ops", "300", ""],
      ["Hedy", "Lamarr", "VP Sales", "2500", "hedy@hooli.example"],
    ]);
    await page.goto(`/#/t/${q1.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Q1 VPs" })).toBeVisible();
    await caption(page, "A lead score you tuned on one table: save it, like a function");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Score column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Save for other tables" }));
    await expect(page.getByText("Saved “Score”: add it to any table from Add column → Saved.")).toBeVisible();
    await pause(page, 1600);
    await page.goto(`/#/t/${q2.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Inbound leads" })).toBeVisible();
    await caption(page, "In another table, Add column → Saved");
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Saved/ }));
    await click(page, dialog.getByRole("radio", { name: /Score/ }));
    await caption(page, "The columns it reads are found by name; this table calls Title \"Job title\", so pick it");
    await pause(page, 1600);
    await dialog.getByLabel("Column for Title").selectOption({ label: "Job title" });
    await pause(page, 1200);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(page.getByRole("columnheader", { name: /Score/ })).toBeVisible();
    await caption(page, "Same rules, scored right away");
    await pause(page, 3000);
  },
};

const snowflake: Scene = {
  name: "snowflake",
  async play(page) {
    const table = await importTable("Scored leads");
    await addDomainAndScore(table.id);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "Connect Snowflake once, in Settings: a connection and a private key, never a password");
    await click(page, page.getByRole("button", { name: "Settings" }));
    const settings = page.getByRole("dialog", { name: "Settings" });
    await type(page, settings.getByLabel("Snowflake connection"), "snowflake://dust_export@acme-analytics/ANALYTICS?warehouse=EXPORT_WH");
    const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
    await settings.getByLabel("Snowflake private key PEM").fill(privateKey.export({ type: "pkcs8", format: "pem" }).toString());
    await pause(page, 800);
    await click(page, settings.getByRole("button", { name: "Save" }));
    await expect(settings).toHaveCount(0);

    await click(page, page.getByRole("button", { name: "Settings" }));
    const grant = page.getByRole("dialog", { name: "Settings" }).getByText(/^ALTER USER DUST_EXPORT SET RSA_PUBLIC_KEY='/);
    await grant.scrollIntoViewIfNeeded();
    await moveTo(page, grant);
    await caption(page, "Settings writes the one statement an admin runs to let Dust's key in");
    await pause(page, 3000);
    const publicKey = (await grant.textContent())!.match(/RSA_PUBLIC_KEY='([^']+)'/)![1]!;
    await fetch(`${SNOWFLAKE_URL}/debug/alter-user`, { method: "POST", body: JSON.stringify({ user: "DUST_EXPORT", publicKey }) });
    await click(page, page.getByRole("dialog", { name: "Settings" }).getByRole("button", { name: "Cancel" }));

    await caption(page, "Then Send → Export to Snowflake");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Export to Snowflake" }));
    const dialog = page.getByRole("dialog", { name: "Export to Snowflake" });
    await expect(dialog.getByLabel("Snowflake table")).toHaveValue("DUST.SCORED_LEADS");
    await pause(page, 1400);
    await dialog.getByLabel("Snowflake table").fill("");
    await type(page, dialog.getByLabel("Snowflake table"), "SALES.SCORED_LEADS");
    await click(page, dialog.getByRole("button", { name: "Export" }));
    await expect(page.getByText(/Exported 5 rows to ANALYTICS.SALES.SCORED_LEADS in [0-9.]+ s: 5 new./)).toBeVisible();
    await pause(page, 1800);
    await page.goto(`${SNOWFLAKE_URL}/view?table=ANALYTICS.SALES.SCORED_LEADS`);
    await expect(page.getByRole("cell", { name: "Ada", exact: true })).toBeVisible();
    await caption(page, "In Snowflake (a stand-in here): one column per Dust column, keyed by DUST_ROW_ID");
    await pause(page, 3000);

    await page.goto(`/#/t/${table.id}`);
    const term = await Terminal.open(page, "Terminal: export again from a script", `/#/t/${table.id}`);
    await caption(page, "Change the table and export again (from cron too): one transaction brings it up to date");
    const snap = await api("GET", `/tables/${table.id}`);
    const rows = snap.rows as { id: string }[];
    await api("PATCH", `/tables/${table.id}/rows/${rows[1]!.id}`, { columnId: (await columnIds(table.id)).Title, value: "VP Product" });
    await api("DELETE", `/tables/${table.id}/rows`, { ids: [rows[4]!.id] });
    await expect(cell(term.app, 2, 2)).toHaveText("VP Product");
    await term.dust(["export-snowflake", "Scored leads"]);
    await pause(page, 2400);
    await page.goto(`${SNOWFLAKE_URL}/view?table=ANALYTICS.SALES.SCORED_LEADS`);
    await expect(page.getByText("VP Product")).toBeVisible();
    await caption(page, "Updated in place: the new title is there, and the deleted row is gone");
    await pause(page, 3000);

    // And back: a query in Snowflake becomes a new table.
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "And back: a Snowflake query becomes a new table (compiled first, so only a query ever runs)");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Import from a warehouse" }));
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await back.getByLabel("Source").selectOption("snowflake");
    await pause(page, 800);
    await type(page, back.getByLabel("Query"), "SELECT * FROM ANALYTICS.SALES.SCORED_LEADS");
    await type(page, back.getByLabel("Table name"), "From Snowflake");
    await click(page, back.getByRole("button", { name: "Import" }));
    await expect(page.getByText("Imported 4 rows from Snowflake.")).toBeVisible();
    await expect(page.getByRole("heading", { level: 1, name: "From Snowflake" })).toBeVisible();
    await pause(page, 2600);
  },
};

const fivetran: Scene = {
  name: "fivetran",
  async play(page) {
    const table = await importTable("Scored leads");
    await addDomainAndScore(table.id);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "Already load your warehouse with Fivetran? Send a table to a Webhooks connection");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Send to Fivetran" }));
    const dialog = page.getByRole("dialog", { name: "Send to Fivetran" });
    await type(page, dialog.getByLabel("Webhook URL"), "https://webhooks.fivetran.com/webhooks/e2e_dust");
    await caption(page, "Paste its webhook URL, and the secret if the connection checks one");
    await type(page, dialog.getByLabel("Secret header"), "X-Dust-Secret");
    await dialog.getByLabel("Secret", { exact: true }).fill("demo-secret");
    await pause(page, 1000);
    await click(page, dialog.getByRole("button", { name: "Send" }));
    await expect(page.getByText("Sent 5 rows to Fivetran: it loads them into your warehouse on its next sync.")).toBeVisible();
    await pause(page, 2200);
    await page.goto(`${STANDIN}/_fivetran/view`);
    await expect(page.getByRole("cell", { name: "Scored leads" }).first()).toBeVisible();
    await caption(page, "Fivetran (a stand-in here) gets one row per row, with its Dust id and when it was sent");
    await pause(page, 3400);

    await page.goto(`/#/t/${table.id}`);
    const term = await Terminal.open(page, "Terminal: send again from a script", `/#/t/${table.id}`);
    await caption(page, "Again from cron: same connection, same secret");
    await term.dust(["export-fivetran", "Scored leads"]);
    await pause(page, 3000);
  },
};

const databricks: Scene = {
  name: "databricks",
  async play(page) {
    const table = await importTable("Scored leads");
    await addDomainAndScore(table.id);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "Connect Databricks once, in Settings: a SQL warehouse and an access token");
    await click(page, page.getByRole("button", { name: "Settings" }));
    const settings = page.getByRole("dialog", { name: "Settings" });
    await type(page, settings.getByLabel("Databricks connection"), "https://dbc-acme.cloud.databricks.example/sql/1.0/warehouses/e2ewarehouse01?catalog=main");
    await settings.getByLabel("Databricks access token PAT").fill("dapi-e2e-token");
    await pause(page, 800);
    await click(page, settings.getByRole("button", { name: "Save" }));
    await expect(settings).toHaveCount(0);

    await caption(page, "Then Send → Export to Databricks");
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Export to Databricks" }));
    const dialog = page.getByRole("dialog", { name: "Export to Databricks" });
    await expect(dialog.getByLabel("Databricks table")).toHaveValue("dust.scored_leads");
    await pause(page, 1400);
    await dialog.getByLabel("Databricks table").fill("");
    await type(page, dialog.getByLabel("Databricks table"), "sales.scored_leads");
    await click(page, dialog.getByRole("button", { name: "Export" }));
    await expect(page.getByText(/Exported 5 rows to main.sales.scored_leads in [0-9.]+ s: 5 new./)).toBeVisible();
    await pause(page, 1800);
    await page.goto(`${STANDIN}/databricks/view?name=main.sales.scored_leads`);
    await expect(page.getByRole("cell", { name: "Ada", exact: true })).toBeVisible();
    await caption(page, "In Databricks (a stand-in here): a Delta table, one column per Dust column, keyed by dust_row_id");
    await pause(page, 3000);

    await page.goto(`/#/t/${table.id}`);
    const term = await Terminal.open(page, "Terminal: export again from a script", `/#/t/${table.id}`);
    await caption(page, "Change the table and export again (from cron too): one MERGE brings it up to date");
    const snap = await api("GET", `/tables/${table.id}`);
    const rows = snap.rows as { id: string }[];
    await api("PATCH", `/tables/${table.id}/rows/${rows[1]!.id}`, { columnId: (await columnIds(table.id)).Title, value: "VP Product" });
    await api("DELETE", `/tables/${table.id}/rows`, { ids: [rows[4]!.id] });
    await expect(cell(term.app, 2, 2)).toHaveText("VP Product");
    await term.dust(["export-databricks", "Scored leads"]);
    await pause(page, 2400);
    await page.goto(`${STANDIN}/databricks/view?name=main.sales.scored_leads`);
    await expect(page.getByText("VP Product")).toBeVisible();
    await caption(page, "Updated in place: the new title is there, and the deleted row is gone");
    await pause(page, 3000);

    // And back: a query on the warehouse becomes a new table.
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Scored leads" })).toBeVisible();
    await caption(page, "And back: a Databricks query becomes a new table (compiled first, so only a query ever runs)");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "Import from a warehouse" }));
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await back.getByLabel("Source").selectOption("databricks");
    await pause(page, 800);
    await type(page, back.getByLabel("Query"), "SELECT * FROM main.sales.scored_leads");
    await type(page, back.getByLabel("Table name"), "From Databricks");
    await click(page, back.getByRole("button", { name: "Import" }));
    await expect(page.getByText("Imported 4 rows from Databricks.")).toBeVisible();
    await expect(page.getByRole("heading", { level: 1, name: "From Databricks" })).toBeVisible();
    await pause(page, 2600);
  },
};

const audiences: Scene = {
  name: "audiences",
  async play(page) {
    const contacts = await importTable("HubSpot contacts", [
      ["Email", "Name", "Company", "Lifecycle"],
      ["ada@acme.example", "Ada Lovelace", "Acme", "lead"],
      ["grace@globex.example", "Grace Hopper", "Globex", "customer"],
      ["alan@initech.example", "Alan Turing", "Initech", "lead"],
      ["edsger@hooli.example", "Edsger Dijkstra", "Hooli", "lead"],
    ]);
    await importTable("Job changes", [
      ["email", "Name", "Signal"],
      ["grace@globex.example", "Grace Hopper", "New role: CTO at Globex"],
      ["katherine@umbrella.example", "Katherine Johnson", "New role: VP Ops at Umbrella"],
    ]);
    const ids = await columnIds(contacts.id);
    await api("POST", `/tables/${contacts.id}/views`, { name: "Leads", view: { filters: [{ columnId: ids.Lifecycle, op: "equals", value: "lead" }] } });
    await page.goto(`/#/t/${contacts.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "HubSpot contacts" })).toBeVisible();
    await caption(page, "Leads from a CRM import, and people a signal flagged, in two tables");
    await pause(page, 1800);

    await click(page, page.getByRole("button", { name: "New audience" }));
    const dialog = page.getByRole("dialog", { name: "New audience" });
    await type(page, dialog.getByLabel("Audience name"), "Hot leads");
    await caption(page, "An audience combines them: the contacts' Leads view, plus every job change");
    await dialog.getByLabel("Source 1 table").selectOption({ label: "HubSpot contacts" });
    await pause(page, 500);
    await dialog.getByLabel("Source 1 rows").selectOption({ label: "Saved view: Leads" });
    await pause(page, 500);
    await click(page, dialog.getByRole("button", { name: "Add a source" }));
    await dialog.getByLabel("Source 2 table").selectOption({ label: "Job changes" });
    await expect(dialog.getByLabel("Match rows on")).toHaveValue("Email");
    await caption(page, "Rows are merged on Email, the column both tables have");
    await pause(page, 1800);
    await click(page, dialog.getByRole("button", { name: "Make audience" }));
    await expect(page.getByRole("heading", { level: 1, name: "Hot leads" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Audience" })).toContainText("5 rows");
    await caption(page, "One table: the leads, and Grace and Katherine from the job changes");
    await pause(page, 2600);

    // The sources change: a new lead arrives, and Edsger becomes a customer.
    await caption(page, "It stays live: a new lead in the CRM table comes in, a lead who became a customer leaves");
    const snap = await api("GET", `/tables/${contacts.id}`);
    const edsger = (snap.rows as { id: string }[])[3]!.id;
    await api("POST", `/tables/${contacts.id}/rows`, { values: { Email: "hedy@wave.example", Name: "Hedy Lamarr", Company: "Wave", Lifecycle: "lead" } });
    await api("PATCH", `/tables/${contacts.id}/rows/${edsger}`, { columnId: ids.Lifecycle, value: "customer" });
    await expect(page.getByRole("gridcell", { name: "hedy@wave.example" })).toBeVisible();
    await expect(page.getByRole("gridcell", { name: "edsger@hooli.example" })).toHaveCount(0);
    await pause(page, 3200);
    await caption(page, "Push it to a CRM, a campaign or a warehouse like any table");
    await pause(page, 2000);
  },
};

const agents: Scene = {
  name: "agents",
  async play(page) {
    const table = await importTable("Accounts", [
      ["Company", "Website"],
      ["Acme", "acme.example"],
      ["Globex", "globex.example"],
      ["Initech", "initech.example"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Accounts" })).toBeVisible();
    await caption(page, "Target accounts to keep an eye on");
    await pause(page, 1400);

    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^AI research/ }));
    await type(page, dialog.getByLabel("Column name"), "News");
    await type(page, dialog.getByLabel("Prompt"), "What's the latest news about {{Company}}?");
    await caption(page, "An AI column that remembers what it found, and asks before changing anything");
    await click(page, dialog.getByLabel(/Remember what it found/));
    await click(page, dialog.getByLabel(/Ask before changing a value/));
    await moveTo(page, dialog.getByLabel("Re-run on a schedule"));
    await dialog.getByLabel("Re-run on a schedule").selectOption("weekly");
    await pause(page, 1600);
    await click(page, dialog.getByRole("button", { name: "Add column" }));

    const bar = page.getByRole("region", { name: "Changes to review" });
    await expect(bar).toContainText("3 changes to review", { timeout: 10000 });
    await caption(page, "Its answers wait for review: nothing reaches the table, formulas or the CRM yet");
    await pause(page, 2200);
    await click(page, bar.getByRole("button", { name: "Review" }));
    const review = page.getByRole("dialog", { name: "Review changes" });
    await expect(review.getByRole("listitem")).toHaveCount(3);
    await pause(page, 2400);
    await click(page, review.getByRole("button", { name: "Approve all" }));
    await expect(review).toBeHidden();
    await expect(page.getByRole("gridcell", { name: /Acme makes warehouse robots/ })).toBeVisible();
    await caption(page, "Approved: now they're in the table");
    await pause(page, 1800);

    // A week later: the re-run sees what it found last time.
    await caption(page, "A week later it looks again, starting from what it found last time");
    await click(page, page.getByRole("button", { name: "News column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Re-run every row" }));
    await expect(bar).toContainText("2 changes to review", { timeout: 10000 });
    await caption(page, "News at Acme and Initech to review; nothing new at Globex, so its cell stays as it was");
    await pause(page, 2000);
    await click(page, bar.getByRole("button", { name: "Review" }));
    await expect(review.getByRole("listitem")).toHaveCount(2);
    await pause(page, 2600);
    await click(page, review.getByRole("listitem", { name: "Acme · News" }).getByRole("button", { name: "Approve" }));
    await pause(page, 900);
    await click(page, review.getByRole("listitem", { name: "Initech · News" }).getByRole("button", { name: "Approve" }));
    await expect(review).toBeHidden();
    await caption(page, "Keep the table in sync with your CRM, and approved findings flow back to it");
    await pause(page, 2400);
  },
};

const champions: Scene = {
  name: "champions",
  async play(page) {
    const table = await importTable("Customers", [
      ["First name", "Last name", "LinkedIn URL", "Company", "Website", "Email"],
      ["Katherine", "Johnson", "https://www.linkedin.com/in/katherine-johnson", "Nasa", "nasa.example", "katherine@nasa.example"],
      ["Margaret", "Hamilton", "https://www.linkedin.com/in/margaret-hamilton", "Acme", "acme.example", "margaret@acme.example"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Customers" })).toBeVisible();
    await caption(page, "Past buyers: when one changes jobs, reach them where they went");
    await pause(page, 1200);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Signal/ }));
    await click(page, dialog.getByRole("listitem").filter({ hasText: "Job change" }));
    await caption(page, "A weekly job-change check, with champion tracking on");
    await pause(page, 900);
    await dialog.getByLabel("When they move").selectOption("same");
    await moveTo(page, dialog.getByLabel("When they move"));
    await pause(page, 2200);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(page.getByRole("row").filter({ hasText: "katherine@nasa.example" }).getByRole("gridcell").last()).toHaveText("nasa");
    await caption(page, "The first check is the baseline");
    await pause(page, 1600);

    // In the stand-in, Apollo places Katherine at the company of her website: she moves to JPL.
    await page.getByRole("row").filter({ hasText: "katherine@nasa.example" }).getByRole("gridcell").nth(4).dblclick();
    await page.getByLabel("Edit Website").fill("jpl.example");
    await page.keyboard.press("Enter");
    await caption(page, "A week later, Katherine has moved to JPL");
    await click(page, page.getByRole("button", { name: "Current company column menu" }));
    await click(page, page.getByRole("menuitem", { name: "Refresh now" }));
    await expect(page.getByRole("row").filter({ hasText: "katherine-johnson" })).toHaveCount(2);
    await caption(page, "She's added at JPL, with Nasa as her previous company, and no stale email");
    await pause(page, 3600);
  },
};

const hashedEmail: Scene = {
  name: "hashed-email",
  async play(page) {
    const { createHash } = await import("node:crypto");
    const sha = (s: string) => createHash("sha256").update(s).digest("hex");
    const md5 = (s: string) => createHash("md5").update(s).digest("hex");
    const table = await importTable("Site visitors", [
      ["Visit", "Hashed email"],
      ["Pricing page", sha("jordan@acme.example")],
      ["Demo request", md5("riley@umbrella.example")],
      ["Blog", sha("morgan@initech.example")],
      ["Careers", sha("someone@nowhere.example")],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Site visitors" })).toBeVisible();
    await caption(page, "Visitors from a site pixel: only a hashed email for each");
    await pause(page, 1800);
    await click(page, page.getByRole("button", { name: "Add column" }).first());
    const dialog = page.getByRole("dialog");
    await click(page, dialog.getByRole("button", { name: /^Enrichment/ }));
    await type(page, dialog.getByLabel("Column name"), "Who");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("hashed_email");
    await pause(page, 600);
    await dialog.getByLabel("Show in this column").selectOption("email");
    await caption(page, "Person from hashed email: People Data Labs first, then Apollo, with your own keys");
    await pause(page, 2000);
    await click(page, dialog.getByRole("button", { name: "Add column" }));
    await expect(page.getByRole("gridcell", { name: "riley@umbrella.example" })).toBeVisible({ timeout: 10000 });
    await caption(page, "Three of four found; the MD5 one came from Apollo");
    await pause(page, 2000);
    await click(page, page.getByRole("gridcell", { name: "jordan@acme.example" }));
    await expect(page.getByRole("region", { name: "Also found" })).toBeVisible();
    await caption(page, "Name, title and company come with each cell");
    await pause(page, 2800);
  },
};

const crmSync: Scene = {
  name: "crm-sync",
  async play(page) {
    await fetch(`${HUBSPOT_URL}/_seed`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ contacts: [
      { email: "riley@initech.example", firstname: "Riley", lastname: "Park", jobtitle: "CTO" },
      { email: "quinn@hooli.example", firstname: "Quinn", lastname: "Adams", jobtitle: "VP Sales" },
    ] }) });
    const { table } = await api("POST", "/crm/hubspot/contacts/import", { name: "HubSpot contacts, in sync", fields: ["email", "firstname", "lastname", "jobtitle"] });
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "HubSpot contacts, in sync" })).toBeVisible();
    await caption(page, "Imported from HubSpot once: now keep it in step, without importing again");
    await pause(page, 1400);
    await click(page, page.getByRole("button", { name: "Send" }));
    await click(page, page.getByRole("menuitem", { name: "Keep in sync with a CRM" }));
    const dialog = page.getByRole("dialog", { name: "Keep in sync with a CRM" });
    await caption(page, "Pull new and changed contacts in, push the table out, or both");
    await moveTo(page, dialog.getByRole("checkbox", { name: /Pull new and changed contacts/ }));
    await pause(page, 1600);
    await dialog.getByLabel("Sync every").selectOption("hourly");
    await pause(page, 700);
    await click(page, dialog.getByRole("button", { name: "Turn on" }));
    await expect(dialog.getByLabel("Sync status")).toContainText("Pulls from HubSpot contacts every hour.");
    await pause(page, 1600);

    await fetch(`${HUBSPOT_URL}/_seed`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ contacts: [{ email: "avery@umbrella.example", firstname: "Avery", lastname: "Brooks", jobtitle: "Head of Ops" }] }) });
    await caption(page, "A new contact lands in HubSpot; each sync brings it in, ready for auto-run enrichments");
    await click(page, dialog.getByRole("button", { name: "Sync now" }));
    await expect(dialog.getByLabel("Sync status")).toContainText("Pulled 1 new HubSpot contact.");
    await expect(page.getByRole("grid")).toContainText("avery@umbrella.example");
    await pause(page, 3600);
  },
};

// Team accounts. It must stay the last scene: once the demo server has an account, everyone signs in,
// and the scenes before it (and the api() helper) expect an open server.
const team: Scene = {
  name: "team",
  async play(page) {
    await importTable("Q1 VPs");
    await page.goto("/");
    await caption(page, "Share one Dust with your team: people, roles and sign-in");
    await pause(page, 1000);
    await click(page, page.getByRole("button", { name: "People", exact: true }));
    const people = page.getByRole("dialog", { name: "People" });
    const first = people.getByRole("group", { name: "First admin" });
    await type(page, first.getByLabel("Email"), "ada@acme.example");
    await type(page, first.getByLabel("Name"), "Ada");
    await first.getByLabel("Password").fill("correct horse battery");
    await click(page, first.getByRole("button", { name: "Create admin and turn on sign-in" }));
    await expect(page.getByRole("button", { name: "Ada · admin" })).toBeVisible();

    await caption(page, "Add people as viewers, editors or admins");
    const add = people.getByRole("group", { name: "Add a person" });
    await type(page, add.getByLabel("Email"), "alan@acme.example");
    await type(page, add.getByLabel("Name"), "Alan");
    await add.getByLabel("Starting password").fill("a long enough password");
    await add.getByLabel("Role").selectOption("viewer");
    await pause(page, 1200);
    await click(page, add.getByRole("button", { name: "Add person" }));
    await expect(people.getByLabel("Role for alan@acme.example")).toHaveValue("viewer");
    await pause(page, 1500);

    await caption(page, "Or let Okta or Entra ID add and turn off people over SCIM");
    const scim = (method: string, path: string, body: unknown) =>
      fetch(`${BASE}/scim/v2${path}`, { method, body: JSON.stringify(body), headers: { Authorization: "Bearer demo-scim-token", "Content-Type": "application/scim+json" } });
    const katherine = (await (await scim("POST", "/Users", { userName: "katherine@acme.example", name: { givenName: "Katherine", familyName: "Johnson" } })).json()) as { id: string };
    await scim("PATCH", `/Users/${katherine.id}`, { Operations: [{ op: "Replace", path: "active", value: false }] });
    await click(page, people.getByRole("button", { name: "Done" }));
    await click(page, page.getByRole("button", { name: "Ada · admin" }));
    const list = people.getByRole("list", { name: "People" });
    await expect(list.getByRole("listitem").filter({ hasText: "katherine@acme.example" })).toContainText("turned off");
    await moveTo(page, list.getByText("turned off"));
    await pause(page, 2500);
    await caption(page, "And admins see who changed, ran or exported what");
    const activity = page.getByRole("region", { name: "Activity" });
    await moveTo(page, page.getByRole("heading", { name: "Activity" }));
    await page.mouse.wheel(0, 400);
    await pause(page, 800);
    await expect(activity.getByRole("listitem").filter({ hasText: "Turned off katherine@acme.example" })).toBeVisible();
    await moveTo(page, activity.getByRole("listitem").first());
    await pause(page, 3000);
    await click(page, people.getByRole("button", { name: "Sign out" }));

    await caption(page, "Everyone signs in; a viewer sees every table and changes nothing");
    const signin = page.getByRole("dialog", { name: "Sign in to Dust" });
    await type(page, signin.getByLabel("Email"), "alan@acme.example");
    await signin.getByLabel("Password").fill("a long enough password");
    await click(page, signin.getByRole("button", { name: "Sign in" }));
    await click(page, page.getByRole("button", { name: "Q1 VPs" }));
    await expect(page.getByText("View only: ask an admin to make you an editor.")).toBeVisible();
    await moveTo(page, page.getByText("View only: ask an admin to make you an editor."));
    await pause(page, 3000);

    await caption(page, "Or sign in with your company's single sign-on (OpenID Connect)");
    await click(page, page.getByRole("button", { name: "Alan · viewer" }));
    await click(page, page.getByRole("dialog", { name: "People" }).getByRole("button", { name: "Sign out" }));
    await click(page, page.getByRole("link", { name: "Sign in with Acme SSO" }));
    await expect(page.getByRole("button", { name: "Grace Hopper · editor" })).toBeVisible();
    await moveTo(page, page.getByRole("button", { name: "Grace Hopper · editor" }));
    await pause(page, 2500);

    await caption(page, "Keep a table to the people you pick");
    await click(page, page.getByRole("button", { name: "Who can see this table" }));
    const share = page.getByRole("dialog", { name: "Who can see Q1 VPs" });
    await click(page, share.getByLabel("Only people I pick (and admins)"));
    await share.getByLabel("Person to share with").selectOption({ label: "Alan (alan@acme.example)" });
    await click(page, share.getByRole("button", { name: "Add" }));
    await expect(share.getByLabel("Access for alan@acme.example")).toHaveValue("viewer");
    await moveTo(page, share.getByRole("list", { name: "Shared with" }));
    await pause(page, 2500);
    await click(page, share.getByRole("button", { name: "Save" }));
    await pause(page, 1500);
  },
};

const backupScene: Scene = {
  name: "backup",
  async play(page) {
    const table = await importTable("Q1 pipeline", [
      ["First name", "Company"],
      ["Ada", "acme.example"],
      ["Grace", "initech.example"],
    ]);
    await page.goto(`/#/t/${table.id}`);
    await expect(page.getByRole("heading", { level: 1, name: "Q1 pipeline" })).toBeVisible();
    await caption(page, "Back up everything while Dust keeps running: one consistent file");
    await click(page, page.getByRole("button", { name: /Settings/ }));
    const dialog = page.getByRole("dialog", { name: "Settings" });
    await moveTo(page, dialog.getByRole("button", { name: "Download a backup" }));
    await pause(page, 1200);
    const download = page.waitForEvent("download");
    await click(page, dialog.getByRole("button", { name: "Download a backup" }));
    const file = await download;
    await caption(page, `Saved ${file.suggestedFilename()}: every table, setting and saved key (admins only)`);
    await pause(page, 2800);
    await click(page, dialog.getByRole("button", { name: "Cancel" }));

    const term = await Terminal.open(page, "Terminal: a nightly backup from cron", `/#/t/${table.id}`);
    await caption(page, "Or from a script: dust backup writes a new file and never overwrites one");
    await term.dust(["backup", "--dir", "."]);
    await pause(page, 3000);
  },
};

export const scenes: Scene[] = [firstTable, waterfall, aiColumns, httpColumn, signals, intentSignals, runConditions, lookups, duplicates, leadScores, formulaHelper, googleSheets, crm, pipedriveScene, automations, leadmagicScene, neverbounceScene, bouncerScene, kickboxScene, enrowScene, rocketreachScene, datagmaScene, companiesHouseScene, attioScene, webhooks, postgres, bigquery, snowflake, databricks, fivetran, cli, mcp, settingsAndTheme, find, buyingSignals, g2Intent, prospeoFind, oceanScene, send, mailshakeScene, outreach, savedColumns, audiences, agents, champions, crmSync, hashedEmail, ask, scheduledTasks, team, backupScene];


