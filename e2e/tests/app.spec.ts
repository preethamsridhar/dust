import { createHmac, generateKeyPairSync } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";

// Fictional people; .example and .invalid domains never resolve, so nothing
// here reaches a real company or a paid provider.
const CSV = [
  "First name,Last name,Website,Email",
  "Ada,Lovelace,https://www.acme.example/about,not-an-email",
  "Grace,Hopper,globex.example,grace@@globex.example",
  "Alan,,initech.example,",
].join("\n");

async function importCsv(page: Page, name: string, csv: string) {
  await page.goto("/");
  await page.getByLabel("CSV file", { exact: true }).setInputFiles({ name: `${name}.csv`, mimeType: "text/csv", buffer: Buffer.from(csv) });
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
}

const cell = (page: Page, row: number, col: number) => page.getByRole("row").nth(row).getByRole("gridcell").nth(col);

async function addColumn(page: Page, kind: string, name: string) {
  await page.getByRole("button", { name: "Add column" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: new RegExp(`^${kind}`) }).click();
  await dialog.getByLabel("Column name").fill(name);
  return dialog;
}

test("import a CSV, derive a column, edit a cell and export the result", async ({ page }) => {
  await importCsv(page, "Leads", CSV);
  await expect(cell(page, 1, 0)).toHaveText("Ada");
  await expect(page.getByText("3 rows · 4 columns")).toBeVisible();

  const dialog = await addColumn(page, "Formula", "Domain");
  await dialog.getByLabel("Formula").selectOption("domain");
  await dialog.getByLabel("From column").selectOption({ label: "Website" });
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(cell(page, 1, 4)).toHaveText("acme.example");
  await expect(cell(page, 2, 4)).toHaveText("globex.example");

  // Editing the source updates the formula live.
  await cell(page, 3, 2).dblclick();
  const started = Date.now();
  await page.getByLabel("Edit Website").fill("https://hooli.example/jobs");
  await page.keyboard.press("Enter");
  await expect(cell(page, 3, 4)).toHaveText("hooli.example");
  expect(Date.now() - started, "edit -> recomputed formula on screen").toBeLessThan(1500);

  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export CSV" }).click();
  const file = await download;
  const text = await (await file.createReadStream()).toArray().then((c) => Buffer.concat(c).toString("utf8"));
  expect(text.split("\r\n")[0]).toBe("First name,Last name,Website,Email,Domain");
  expect(text).toContain("Alan,,https://hooli.example/jobs,,hooli.example");
});

test("verify-email enrichment runs live and explains each cell", async ({ page }) => {
  await importCsv(page, "Verify", CSV);
  const dialog = await addColumn(page, "Enrichment", "Email check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Show in this column").selectOption("status");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  // Only the free MX check, so the test never calls a paid API.
  await dialog.getByLabel("Use Hunter").uncheck();
  const started = Date.now();
  await dialog.getByRole("button", { name: "Add column" }).click();

  await expect(cell(page, 1, 4)).toHaveText("invalid");
  await expect(cell(page, 2, 4)).toHaveText("invalid");
  expect(Date.now() - started, "save -> first enriched cells on screen").toBeLessThan(3000);
  await expect(cell(page, 3, 4)).toHaveText("missing input");

  await cell(page, 1, 4).click();
  const panel = page.getByRole("complementary", { name: "Cell details" });
  await expect(panel.getByText("MX check").first()).toBeVisible();
  await expect(panel.getByText("found")).toBeVisible();
});

test("each run is listed with the provider credits it spent, and a free source costs nothing", async ({ page }) => {
  await importCsv(page, "Credits", CSV);
  const dialog = await addColumn(page, "Enrichment", "Email check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck(); // free MX check only
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(cell(page, 1, 4)).not.toHaveText(/queued|working|^$/);

  const started = Date.now();
  await page.getByRole("button", { name: "0 credits used" }).click();
  const credits = page.getByRole("dialog", { name: "Provider credits" });
  const runs = credits.getByRole("list", { name: "Recent runs" });
  await expect(runs.getByRole("listitem")).toHaveCount(1);
  expect(Date.now() - started, "credits dialog with the run on screen").toBeLessThan(1000);
  await expect(runs).toContainText("Email check");
  await expect(runs).toContainText("Run · 3 rows");
  await expect(runs).toContainText("0 credits");
  await page.keyboard.press("Escape");

  await page.getByRole("button", { name: "Email check column menu" }).click();
  await expect(page.getByRole("menu")).toContainText("0 credits spent so far");
});

test("a column's credit budget is set and removed from its menu", async ({ page }) => {
  await importCsv(page, "Budget", CSV);
  const dialog = await addColumn(page, "Enrichment", "Email check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck();
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(cell(page, 1, 4)).not.toHaveText(/queued|working|^$/);

  const menu = page.getByRole("button", { name: "Email check column menu" });
  await menu.click();
  await page.getByRole("menuitem", { name: "Credit budget" }).click();
  const budget = page.getByRole("dialog", { name: "Credit budget for Email check" });
  await budget.getByLabel("Most credits this column may spend").fill("0");
  await budget.getByRole("button", { name: "Save" }).click();
  await expect(budget).toContainText("Enter a number of credits above 0");

  await budget.getByLabel("Most credits this column may spend").fill("25");
  const started = Date.now();
  await budget.getByRole("button", { name: "Save" }).click();
  await expect(budget).toBeHidden();
  await menu.click();
  await expect(page.getByRole("menu")).toContainText("0 of 25 credits spent");
  expect(Date.now() - started, "budget saved and shown in the menu").toBeLessThan(1000);

  await page.getByRole("menuitem", { name: "Credit budget" }).click();
  await expect(budget.getByLabel("Most credits this column may spend")).toHaveValue("25");
  await budget.getByRole("button", { name: "Remove budget" }).click();
  await expect(budget).toBeHidden();
  await menu.click();
  await expect(page.getByRole("menu")).toContainText("0 credits spent so far");
});

test("an AI column without an API key fails clearly instead of hanging", async ({ page }) => {
  await importCsv(page, "AI", CSV);
  const dialog = await addColumn(page, "AI research", "Summary");
  await dialog.getByLabel("Prompt").fill("What does {{Website}} do?");
  await expect(dialog.getByText("No Anthropic API key is set")).toBeVisible();
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(cell(page, 1, 4)).toContainText("No Anthropic API key", { timeout: 5000 });
});

test("settings save a key without ever showing it again", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: /Settings/ }).click();
  const dialog = page.getByRole("dialog", { name: "Settings" });
  await dialog.getByLabel("Hunter API key").fill("hunter-secret-123");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Settings saved.")).toBeVisible();

  await page.getByRole("button", { name: /Settings/ }).click();
  await expect(page.getByRole("dialog").getByText("saved here").first()).toBeVisible();
  await expect(page.getByLabel("Hunter API key")).toHaveValue("");
  const meta = await page.request.get("/api/meta");
  expect(await meta.text()).not.toContain("hunter-secret-123");

  // Clean up so other tests see no key.
  await page.getByRole("dialog").getByRole("button", { name: "Remove" }).first().click();
  await page.getByRole("dialog").getByRole("button", { name: "Save" }).click();
});

test("large tables stay fast: 2,000 rows render virtualized", async ({ page }) => {
  const rows = Array.from({ length: 2000 }, (_, i) => `Person${i},Test,company${i}.example,`);
  const started = Date.now();
  await importCsv(page, "Big", ["First name,Last name,Website,Email", ...rows].join("\n"));
  await expect(cell(page, 1, 0)).toHaveText("Person0");
  expect(Date.now() - started, "import 2,000 rows -> first rows on screen").toBeLessThan(5000);
  // Only the visible window is in the DOM.
  expect(await page.getByRole("row").count()).toBeLessThan(80);

  await page.getByRole("grid").evaluate((el) => (el.scrollTop = el.scrollHeight));
  await expect(page.getByRole("gridcell", { name: "Person1999" })).toBeVisible();
});

test("an open tab picks up columns added elsewhere (API or another tab)", async ({ page }) => {
  await importCsv(page, "Shared", CSV);
  const tableId = new URL(page.url()).hash.split("/").pop()!;
  const snap = await (await page.request.get(`/api/tables/${tableId}`)).json();
  const website = snap.columns.find((c: { name: string }) => c.name === "Website").id;
  const started = Date.now();
  const res = await page.request.post(`/api/tables/${tableId}/columns`, {
    data: { name: "Domain", config: { type: "formula", op: "domain", source: website } },
  });
  expect(res.status()).toBe(201);
  await expect(page.getByRole("columnheader", { name: "Domain" })).toBeVisible();
  await expect(cell(page, 1, 4)).toHaveText("acme.example");
  expect(Date.now() - started, "API change -> visible in the open tab").toBeLessThan(1500);
});

test("sort, filter and search, and the view survives a reload", async ({ page }) => {
  await importCsv(page, "Views", CSV);
  const names = () => page.getByRole("row").filter({ has: page.getByRole("gridcell") }).evaluateAll((rows) => rows.map((r) => r.querySelector("[role=gridcell]")?.textContent ?? ""));
  const firstNames = () => expect.poll(names, { timeout: 2000 });

  await page.getByRole("button", { name: "First name column menu" }).click();
  await page.getByRole("menuitem", { name: "Sort Z → A" }).click();
  await firstNames().toEqual(["Grace", "Alan", "Ada"]);
  await expect(page.getByRole("columnheader", { name: /First name/ })).toHaveAttribute("aria-sort", "descending");

  // Search narrows as you type, fast.
  const started = Date.now();
  await page.getByLabel("Search rows").fill("globex");
  await expect(page.getByText("Showing 1 of 3 rows")).toBeVisible();
  expect(Date.now() - started, "keystroke -> filtered grid").toBeLessThan(500);
  await firstNames().toEqual(["Grace"]);
  await page.getByLabel("Search rows").fill("");

  await page.getByRole("button", { name: /^Filter/ }).click();
  await page.getByLabel("Filter 1 column").selectOption({ label: "Last name" });
  await page.getByLabel("Filter 1 condition").selectOption("is_empty");
  await expect(page.getByText("Showing 1 of 3 rows")).toBeVisible();
  await firstNames().toEqual(["Alan"]);
  await page.keyboard.press("Escape");

  await page.reload();
  await expect(page.getByText("Showing 1 of 3 rows")).toBeVisible();
  await expect(page.getByText("Sorted by First name")).toBeVisible();

  await page.getByRole("button", { name: "Reset view" }).click();
  await firstNames().toEqual(["Ada", "Grace", "Alan"]);
  await page.getByLabel("Search rows").fill("nobody-matches-this");
  await expect(page.getByText("No rows match your search and filters.")).toBeVisible();
});

test("with a filter on, running a column only touches the visible rows", async ({ page }) => {
  await importCsv(page, "Scoped run", CSV);
  const dialog = await addColumn(page, "Enrichment", "Check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Show in this column").selectOption("status");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck();
  await dialog.getByLabel("Run on empty rows after saving").uncheck();
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(page.getByRole("columnheader", { name: /Check/ })).toBeVisible();

  await page.getByLabel("Search rows").fill("grace");
  await expect(page.getByText("Showing 1 of 3 rows")).toBeVisible();
  await page.getByRole("button", { name: "Run Check" }).click();
  await expect(page.getByText("Running on 1 of the 1 visible rows.")).toBeVisible();
  await expect(cell(page, 1, 4)).toHaveText("invalid");

  await page.getByLabel("Search rows").fill("");
  await expect(cell(page, 1, 0)).toHaveText("Ada");
  await expect(cell(page, 1, 4)).toHaveText("—"); // never run
});

test("an auto-run column fills a new row as soon as its input is typed", async ({ page }) => {
  await importCsv(page, "Auto", CSV);
  const dialog = await addColumn(page, "Enrichment", "Check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Show in this column").selectOption("status");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck();
  await dialog.getByLabel("Run on empty rows after saving").uncheck();
  await dialog.getByLabel(/Run automatically/).check();
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(page.getByRole("columnheader", { name: /Check/ }).getByLabel("runs automatically")).toBeVisible();
  await expect(cell(page, 1, 4)).toHaveText("—"); // existing rows weren't run

  await page.getByRole("button", { name: "Add row" }).click();
  await expect(cell(page, 4, 0)).toBeVisible();
  await expect(cell(page, 4, 4)).toHaveText("—"); // blank row: nothing to check yet
  await cell(page, 4, 3).dblclick();
  await page.getByLabel("Edit Email").fill("new@@lead.example");
  const started = Date.now();
  await page.keyboard.press("Enter");
  await expect(cell(page, 4, 4)).toHaveText("invalid");
  expect(Date.now() - started, "input typed -> auto-run result on screen").toBeLessThan(2000);
});

test("HTTP request column: build a request, test it, and the server refuses local addresses", async ({ page }) => {
  await importCsv(page, "Http", CSV);
  const dialog = await addColumn(page, "HTTP request", "Lookup");
  await dialog.getByLabel("URL").fill("http://127.0.0.1:8799/api/meta?site=");
  await dialog.getByRole("button", { name: "{{Website}}" }).click();
  await expect(dialog.getByLabel("URL")).toHaveValue("http://127.0.0.1:8799/api/meta?site={{Website}}");
  await dialog.getByRole("button", { name: "Add header" }).click();
  await dialog.getByLabel("Header 1 name").fill("Accept");
  await dialog.getByLabel("Header 1 value").fill("application/json");
  await dialog.getByLabel("Extract path").fill("auth");

  const started = Date.now();
  await dialog.getByRole("button", { name: "Test on first row" }).click();
  await expect(dialog.getByText("refusing to call a private or local address")).toBeVisible();
  expect(Date.now() - started, "test request -> answer shown").toBeLessThan(1500);
  await expect(dialog.getByText("Row 1")).toBeVisible();

  await dialog.getByLabel("Run on empty rows after saving").uncheck();
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(page.getByRole("columnheader", { name: /Lookup/ })).toBeVisible();
  await page.getByRole("button", { name: "Run Lookup" }).click();
  await expect(cell(page, 1, 4)).toContainText("private or local");

  // The saved column opens again with everything filled in.
  await page.getByRole("button", { name: "Lookup column menu" }).click();
  await page.getByRole("menuitem", { name: "Edit column" }).click();
  await expect(page.getByRole("dialog").getByLabel("Header 1 value")).toHaveValue("application/json");
  await expect(page.getByRole("dialog").getByLabel("Extract path")).toHaveValue("auth");
});

test("a column can re-run on a schedule, and says what that costs", async ({ page }) => {
  await importCsv(page, "Scheduled", CSV);
  const dialog = await addColumn(page, "Enrichment", "Checked");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Show in this column").selectOption("status");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck();
  await dialog.getByLabel("Run on empty rows after saving").uncheck();
  await dialog.getByLabel("Re-run on a schedule").selectOption("weekly");
  await expect(dialog.getByText("up to 3 provider lookups each time")).toBeVisible();
  const started = Date.now();
  await dialog.getByRole("button", { name: "Add column" }).click();
  const icon = page.getByRole("columnheader", { name: /Checked/ }).getByLabel("re-runs weekly");
  await expect(icon).toBeVisible();
  expect(Date.now() - started, "save -> schedule shown in the header").toBeLessThan(1500);
  await expect(icon).toHaveAttribute("title", /Next: /);

  // It opens again with the schedule, and turning it off removes the marker.
  await page.getByRole("button", { name: "Checked column menu" }).click();
  await page.getByRole("menuitem", { name: "Edit column" }).click();
  const edit = page.getByRole("dialog");
  await expect(edit.getByLabel("Re-run on a schedule")).toHaveValue("weekly");
  await edit.getByLabel("Re-run on a schedule").selectOption("");
  await edit.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("columnheader", { name: /Checked/ }).getByLabel("re-runs weekly")).toHaveCount(0);
});

test("a signal fires when a re-run finds a change, and shows in the feed", async ({ page }) => {
  await importCsv(page, "Watchlist", CSV);
  const dialog = await addColumn(page, "Enrichment", "Deliverable");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Show in this column").selectOption("status");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck();
  await dialog.getByLabel("Use Findymail").uncheck();
  await dialog.getByLabel("Re-run on a schedule").selectOption("weekly");
  await dialog.getByLabel("Signal when").selectOption("changed");
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(page.getByRole("columnheader", { name: /Deliverable/ }).getByLabel("signal")).toBeVisible();
  await expect(cell(page, 1, 4)).toHaveText("invalid"); // the baseline

  // The input changes, but the column doesn't auto-run: the old answer stays until the next check.
  // (Globex takes no mail in the providers stand-in, so the check finds no mail server.)
  await cell(page, 1, 3).dblclick();
  await page.getByLabel("Edit Email").fill("ada@globex.example");
  await page.keyboard.press("Enter");
  await expect(cell(page, 1, 4)).toHaveText("invalid");

  await page.getByRole("button", { name: "Deliverable column menu" }).click();
  const started = Date.now();
  await page.getByRole("menuitem", { name: "Refresh now" }).click();
  await expect(cell(page, 1, 4)).toHaveText("no_mail_server");
  await expect(page.getByRole("status")).toContainText("Signal: Ada Lovelace · Deliverable: invalid → no_mail_server");
  expect(Date.now() - started, "refresh -> signal on screen").toBeLessThan(3000);
  await expect(page.getByLabel("1 signals this week")).toBeVisible();
  await expect(cell(page, 1, 4).getByLabel("changed recently")).toBeVisible();

  await page.getByRole("button", { name: /^Signals/ }).click();
  const feed = page.getByRole("list", { name: "Signals" });
  await expect(feed.getByRole("listitem")).toHaveCount(1);
  await expect(feed).toContainText("Ada Lovelace");
  await expect(feed).toContainText("invalid → no_mail_server");
  await feed.getByRole("button").first().click();
  await expect(page.getByRole("complementary", { name: "Cell details" })).toContainText("It was “invalid”");
});

test("ready-made signals fill in the column for you", async ({ page }) => {
  await importCsv(page, "Presets", CSV);
  await page.getByRole("button", { name: "Add column" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: /^Signal/ }).click();
  await expect(dialog.getByRole("list", { name: "Ready-made signals" }).getByRole("listitem")).toHaveCount(8);
  await expect(dialog.getByRole("button", { name: "Add column" })).toBeDisabled();
  await dialog.getByRole("listitem").filter({ hasText: "Tech stack change" }).click();
  await expect(dialog.getByLabel("Column name")).toHaveValue("Tech stack");
  await expect(dialog.getByLabel("Enrichment", { exact: true })).toHaveValue("tech_stack");
  await expect(dialog.getByLabel("Re-run on a schedule")).toHaveValue("weekly");
  await expect(dialog.getByLabel("Signal when")).toHaveValue("changed");
  await dialog.getByRole("button", { name: /^Signal/ }).click();
  await dialog.getByRole("listitem").filter({ hasText: "Headcount growth" }).click();
  await expect(dialog.getByLabel("Signal when")).toHaveValue("increased");
  await expect(dialog.getByLabel("Minimum change in percent")).toHaveValue("10");
});

test("champion tracking adds a past buyer who moved as a new row at their new company", async ({ page }) => {
  // Apollo here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { apollo: "e2e-apollo" } } })).ok()).toBe(true);
  try {
    const customers = ["First name,Last name,LinkedIn URL,Company,Website,Email", "Katherine,Johnson,https://www.linkedin.com/in/katherine-johnson,Nasa,nasa.example,katherine@nasa.example", ""].join("\n");
    await importCsv(page, "Customers", customers);
    await page.getByRole("button", { name: "Add column" }).first().click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: /^Signal/ }).click();
    await dialog.getByRole("listitem").filter({ hasText: "Job change" }).click();
    await expect(dialog.getByLabel("When they move")).toHaveValue("");
    await dialog.getByLabel("When they move").selectOption("same");
    await expect(dialog).toContainText("Their old email stays behind");
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(page.getByRole("columnheader", { name: /Current company/ }).getByLabel("signal")).toBeVisible();
    const rows = page.getByRole("row");
    await expect(rows.filter({ hasText: "katherine@nasa.example" }).getByRole("gridcell").last()).toHaveText("nasa"); // the baseline

    // She moves: the provider now places her at JPL.
    await rows.filter({ hasText: "katherine@nasa.example" }).getByRole("gridcell").nth(4).dblclick();
    await page.getByLabel("Edit Website").fill("jpl.example");
    await page.keyboard.press("Enter");
    await page.getByRole("button", { name: "Current company column menu" }).click();
    const started = Date.now();
    await page.getByRole("menuitem", { name: "Refresh now" }).click();
    const champion = rows.filter({ hasText: "katherine-johnson" }).filter({ hasNotText: "katherine@nasa.example" });
    await expect(champion).toHaveCount(1);
    expect(Date.now() - started, "refresh -> champion row on screen").toBeLessThan(3000);
    await expect(champion).toContainText("Katherine");
    await expect(champion).toContainText("jpl.example");
    await expect(champion).toContainText("nasa");
    await expect(champion).not.toContainText("@");
    await expect(page.getByRole("columnheader", { name: /Previous company/ })).toBeVisible();

    // The next check finds nothing new, so nothing more is added.
    await page.getByRole("button", { name: "Current company column menu" }).click();
    await page.getByRole("menuitem", { name: "Refresh now" }).click();
    await page.waitForTimeout(500);
    await expect(rows.filter({ hasText: "katherine-johnson" })).toHaveCount(2);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { apollo: null } } });
  }
});

test("delete rows and columns", async ({ page }) => {
  await importCsv(page, "Cleanup", CSV);
  await page.getByRole("checkbox", { name: "Select row 1" }).check();
  page.once("dialog", (d) => d.accept());
  await page.getByRole("button", { name: "Delete 1" }).click();
  await expect(cell(page, 1, 0)).toHaveText("Grace");

  await page.getByRole("button", { name: "Email column menu" }).click();
  page.once("dialog", (d) => d.accept());
  await page.getByRole("menuitem", { name: "Delete column" }).click();
  await expect(page.getByRole("columnheader", { name: "Email" })).toHaveCount(0);
});

test("push rows to HubSpot, then push again to update them", async ({ page, request }) => {
  // The stand-in HubSpot from playwright.config.ts; fictional people only.
  const hubspot = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 1}`;
  await importCsv(page, "Pipeline", "First name,Last name,Email,Title\nAda,Lovelace,ada@acme.example,CTO\nGrace,Hopper,,Admiral\n");

  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Push to HubSpot" }).click();
  const dialog = page.getByRole("dialog", { name: "Push to HubSpot" });
  // Columns are matched to HubSpot properties by name.
  await expect(dialog.getByLabel("HubSpot property for Email")).toHaveValue("email");
  await expect(dialog.getByLabel("HubSpot property for Title")).toHaveValue("jobtitle");
  await expect(dialog.getByLabel("HubSpot property for First name")).toHaveValue("firstname");

  const started = Date.now();
  await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
  await expect(dialog.getByRole("status")).toHaveText("1 created, 1 skipped");
  expect(Date.now() - started, "push click -> result on screen").toBeLessThan(3000);
  await expect(dialog.getByRole("list", { name: "Rows not pushed" })).toContainText("Grace Hopper");
  await expect(dialog.getByRole("list", { name: "Rows not pushed" })).toContainText("no email");
  await dialog.getByRole("button", { name: "Done" }).click();

  const contacts = (await (await request.get(`${hubspot}/_contacts`)).json()) as Record<string, { id: string; properties: Record<string, string> }>;
  expect(contacts["ada@acme.example"]!.properties).toEqual({ email: "ada@acme.example", firstname: "Ada", lastname: "Lovelace", jobtitle: "CTO" });
  // The record ID comes back into the table.
  await expect(page.getByRole("columnheader", { name: /HubSpot contact ID/ })).toBeVisible();
  await expect(cell(page, 1, 4)).toHaveText(contacts["ada@acme.example"]!.id);

  // The mapping is remembered; pushing again updates the same contact.
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Push to HubSpot" }).click();
  await expect(dialog.getByLabel("HubSpot property for Title")).toHaveValue("jobtitle");
  await expect(dialog).toContainText("Last push: 1 created, 1 skipped");
  await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
  await expect(dialog.getByRole("status")).toHaveText("1 updated, 1 skipped");
});

test("import HubSpot contacts into a new table, with the fields picked", async ({ page, request }) => {
  const hubspot = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 1}`;
  await request.post(`${hubspot}/_seed`, {
    data: {
      contacts: [
        { email: "linus@initech.example", firstname: "Linus", lastname: "Example", jobtitle: "CTO", phone: "+1 555 0100" },
        { email: "margaret@initech.example", firstname: "Margaret", lastname: "Example", jobtitle: "VP Engineering" },
      ],
    },
  });
  await page.goto("/");
  await page.getByRole("button", { name: "Import from CRM" }).click();
  const dialog = page.getByRole("dialog", { name: "Import from a CRM" });
  await dialog.getByLabel("CRM", { exact: true }).selectOption("hubspot");
  await dialog.getByLabel("Records", { exact: true }).selectOption("contacts");
  // The usual fields start ticked; untick the phone number.
  await expect(dialog.getByRole("checkbox", { name: "Email" })).toBeChecked();
  await expect(dialog.getByRole("checkbox", { name: "Job Title" })).toBeChecked();
  await dialog.getByRole("checkbox", { name: "Phone Number" }).uncheck();
  await expect(dialog.getByLabel("Table name")).toHaveValue("HubSpot contacts");

  const started = Date.now();
  await dialog.getByRole("button", { name: "Import", exact: true }).click();
  await expect(page.getByRole("columnheader", { name: /HubSpot contact ID/ })).toBeVisible();
  await expect(page.getByRole("grid")).toContainText("linus@initech.example");
  expect(Date.now() - started, "import click -> new table on screen").toBeLessThan(2000);
  await expect(page.getByRole("grid")).toContainText("VP Engineering");
  await expect(page.getByRole("columnheader", { name: /Phone Number/ })).toHaveCount(0);
});

test("keep a table in sync with HubSpot: new contacts come in on the next sync", async ({ page, request }) => {
  const hubspot = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 1}`;
  await request.post(`${hubspot}/_seed`, { data: { contacts: [{ email: "hedy@umbrella.example", firstname: "Hedy", lastname: "Example", jobtitle: "CTO" }] } });
  const imported = await request.post("/api/crm/hubspot/contacts/import", { data: { name: "Synced contacts", fields: ["email", "firstname", "jobtitle"] } });
  expect(imported.ok()).toBe(true);
  const { table } = (await imported.json()) as { table: { id: string } };
  await page.goto(`/#/t/${table.id}`);
  await expect(page.getByRole("heading", { level: 1, name: "Synced contacts" })).toBeVisible();

  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Keep in sync with a CRM" }).click();
  const dialog = page.getByRole("dialog", { name: "Keep in sync with a CRM" });
  // Imported from HubSpot contacts, so that's the guess, pulling by the record ID column.
  await expect(dialog.getByLabel("CRM", { exact: true })).toHaveValue("hubspot");
  await expect(dialog.getByLabel("CRM object")).toHaveValue("contacts");
  await expect(dialog.getByRole("checkbox", { name: /Pull new and changed contacts/ })).toBeChecked();
  await dialog.getByLabel("Sync every").selectOption("hourly");
  await dialog.getByRole("button", { name: "Turn on" }).click();
  await expect(dialog.getByLabel("Sync status")).toContainText("Pulls from HubSpot contacts every hour.");

  // Someone adds a contact in HubSpot; the next sync brings it in.
  await request.post(`${hubspot}/_seed`, { data: { contacts: [{ email: "joan@umbrella.example", firstname: "Joan", lastname: "Example", jobtitle: "VP Sales" }] } });
  const started = Date.now();
  await dialog.getByRole("button", { name: "Sync now" }).click();
  await expect(dialog.getByLabel("Sync status")).toContainText("Pulled 1 new HubSpot contact.");
  await expect(page.getByRole("grid")).toContainText("joan@umbrella.example");
  expect(Date.now() - started, "sync now -> new contact on screen").toBeLessThan(2000);

  await dialog.getByRole("button", { name: "Turn off" }).click();
  await expect(page.getByRole("status")).toContainText("CRM sync off.");
});

test("an outside tool posts signed rows to the table's webhook and they appear live", async ({ page, request }) => {
  await importCsv(page, "Inbound", "Email,First name\nada@acme.example,Ada\n");
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Inbound webhook" }).click();
  const dialog = page.getByRole("dialog", { name: "Inbound webhook" });
  await dialog.getByRole("button", { name: "Turn on the webhook" }).click();
  const url = (await dialog.getByLabel("Webhook URL").textContent())!;
  const secret = (await dialog.getByLabel("Webhook secret").textContent())!;
  expect(url).toMatch(/\/hooks\/hk_[a-f0-9]{32}$/);
  expect(secret).toMatch(/^whsec_/);
  await dialog.getByLabel("Match rows on").selectOption({ label: "Update the row with the same Email" });

  // Signed the way the dialog's snippet does, with no Dust token.
  const send = (rows: unknown) => {
    const body = JSON.stringify(rows);
    const t = Math.floor(Date.now() / 1000);
    const sig = createHmac("sha256", secret).update(`${t}.${body}`).digest("hex");
    return request.post(url, { headers: { "Content-Type": "application/json", "X-Dust-Signature": `t=${t},v1=${sig}` }, data: body });
  };
  const started = Date.now();
  const res = await send([{ email: "grace@navy.example", "First name": "Grace", company: { name: "Navy" } }, { email: "ada@acme.example", "First name": "Augusta" }]);
  expect(res.status()).toBe(202);
  await expect(cell(page, 2, 0)).toHaveText("grace@navy.example");
  expect(Date.now() - started, "delivery -> row on screen").toBeLessThan(1500);
  await expect(cell(page, 1, 1)).toHaveText("Augusta");
  await expect(page.getByRole("columnheader", { name: /company\.name/ })).toBeVisible();
  await expect(dialog.getByRole("list", { name: "Recent deliveries" })).toContainText("1 added, 1 updated");

  // A forged request is refused and shows in the log.
  const forged = await request.post(url, { headers: { "X-Dust-Signature": `t=${Math.floor(Date.now() / 1000)},v1=00` }, data: "{}" });
  expect(forged.status()).toBe(401);
  await expect(dialog.getByRole("list", { name: "Recent deliveries" })).toContainText("refused: signature doesn't match");
});

test("push rows to Pipedrive as people, push again to update them, and import them back", async ({ page, request }) => {
  // Pipedrive here is the providers stand-in (fakes/fakePipedrive.ts); fictional people only.
  const providers = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 2}`;
  expect((await request.put("/api/settings", { data: { keys: { pipedrive: "pd-e2e-token" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Pipedrive leads", "First name,Last name,Email,Job title\nAda,Lovelace,ada@acme.example,CTO\nGrace,Hopper,,Admiral\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Push to Pipedrive" }).click();
    const dialog = page.getByRole("dialog", { name: "Push to Pipedrive" });
    // Columns are matched to Pipedrive fields by name, custom fields by their label.
    await expect(dialog.getByLabel("Pipedrive field for Email")).toHaveValue("email");
    await expect(dialog.getByLabel("Pipedrive field for First name")).toHaveValue("first_name");
    await expect(dialog.getByLabel("Pipedrive field for Job title")).toHaveValue("8f3c2a1b9d7e6f5a4c3b2a1d0e9f8a7b6c5d4e3f");

    const started = Date.now();
    await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
    await expect(dialog.getByRole("status")).toHaveText("1 created, 1 skipped");
    expect(Date.now() - started, "push click -> result on screen").toBeLessThan(3000);
    await expect(dialog.getByRole("list", { name: "Rows not pushed" })).toContainText("no email");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("columnheader", { name: /Pipedrive person ID/ })).toBeVisible();
    const persons = (await (await request.get(`${providers}/pipedrive/debug/persons`)).json()) as { first_name?: string; emails: { value: string }[] }[];
    expect(persons.map((p) => [p.first_name, p.emails[0]!.value])).toEqual([["Ada", "ada@acme.example"]]);

    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Push to Pipedrive" }).click();
    await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
    await expect(dialog.getByRole("status")).toHaveText("1 updated, 1 skipped");
    await dialog.getByRole("button", { name: "Done" }).click();

    // And back: Pipedrive's people as a new table.
    await page.getByRole("button", { name: "Import from CRM" }).click();
    const imp = page.getByRole("dialog", { name: "Import from a CRM" });
    await imp.getByLabel("CRM", { exact: true }).selectOption("pipedrive");
    await expect(imp.getByLabel("Table name")).toHaveValue("Pipedrive persons");
    await imp.getByRole("checkbox", { name: "Job title" }).check();
    const asked = Date.now();
    await imp.getByRole("button", { name: "Import", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Pipedrive persons" })).toBeVisible();
    await expect(page.getByRole("grid")).toContainText("ada@acme.example");
    expect(Date.now() - asked, "import click -> new table on screen").toBeLessThan(2000);
    await expect(page.getByRole("grid")).toContainText("CTO");
  } finally {
    await request.put("/api/settings", { data: { keys: { pipedrive: null } } });
  }
});

test("push rows to Salesforce as leads, then push again to update them", async ({ page, request }) => {
  // The stand-in Salesforce org from playwright.config.ts; fictional people only.
  const salesforce = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 3}`;
  await importCsv(page, "Leads to sync", "First name,Last name,Company,Email,Employees\nAda,Lovelace,Acme,ada@acme.example,\"1,200\"\nGrace,Hopper,,grace@navy.example,\n");

  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Push to Salesforce" }).click();
  const dialog = page.getByRole("dialog", { name: "Push to Salesforce" });
  await expect(dialog.getByRole("radio", { name: "Leads" })).toHaveAttribute("aria-checked", "true");
  await expect(dialog.getByLabel("Salesforce field for Email")).toHaveValue("Email");
  await expect(dialog.getByLabel("Salesforce field for Last name")).toHaveValue("LastName");
  await expect(dialog.getByLabel("Salesforce field for Company")).toHaveValue("Company");
  await expect(dialog.getByLabel("Salesforce field for Employees")).toHaveValue("NumberOfEmployees");

  // Without Company, Salesforce can't create a Lead: the dialog says so before pushing.
  await dialog.getByLabel("Salesforce field for Company").selectOption("");
  await expect(dialog).toContainText("Map a column to Company");
  await expect(dialog.getByRole("button", { name: "Push all 2 rows" })).toBeDisabled();
  await dialog.getByLabel("Salesforce field for Company").selectOption("Company");

  const started = Date.now();
  await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
  await expect(dialog.getByRole("status")).toHaveText("1 created, 1 skipped");
  expect(Date.now() - started, "push click -> result on screen").toBeLessThan(3000);
  await expect(dialog.getByRole("list", { name: "Rows not pushed" })).toContainText("no Company (needed to create a Lead)");
  await dialog.getByRole("button", { name: "Done" }).click();

  const leads = (await (await request.get(`${salesforce}/_leads`)).json()) as { Id: string; Email: string; NumberOfEmployees: number }[];
  expect(leads).toHaveLength(1);
  expect(leads[0]).toMatchObject({ Email: "ada@acme.example", NumberOfEmployees: 1200 });
  await expect(page.getByRole("columnheader", { name: /Salesforce lead ID/ })).toBeVisible();
  await expect(cell(page, 1, 5)).toHaveText(leads[0]!.Id);

  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Push to Salesforce" }).click();
  await expect(dialog).toContainText("Last push: 1 created, 1 skipped");
  await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
  await expect(dialog.getByRole("status")).toHaveText("1 updated, 1 skipped");
});

test("the left menu collapses to an icon rail, stays that way, and Ctrl+B brings it back", async ({ page }) => {
  await importCsv(page, "Rail", CSV);
  const nav = page.getByRole("navigation", { name: "Tables" });
  const width = async () => (await nav.boundingBox())!.width;
  expect(await width()).toBeGreaterThan(200);
  const gridBefore = (await page.getByRole("grid").boundingBox())!.width;

  const started = Date.now();
  await nav.getByRole("button", { name: "Collapse sidebar" }).click();
  await expect.poll(width).toBeLessThan(64);
  expect(Date.now() - started, "click -> menu collapsed").toBeLessThan(500);
  expect((await page.getByRole("grid").boundingBox())!.width, "the table gets the room").toBeGreaterThan(gridBefore + 150);

  // Everything is still one click away, by name.
  await expect(nav.getByRole("button", { name: "New table" })).toBeVisible();
  await expect(nav.getByRole("button", { name: "Settings & API keys" })).toBeVisible();
  await expect(nav.getByRole("button", { name: /^Rail/ })).toHaveAttribute("aria-current", "page");
  await expect(nav.getByText("Settings & API keys")).toBeHidden();

  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Rail" })).toBeVisible();
  expect(await width(), "remembered after a reload").toBeLessThan(64);

  const again = Date.now();
  await page.keyboard.press("Control+b");
  await expect(nav.getByRole("button", { name: "Collapse sidebar" })).toBeVisible();
  await expect.poll(width).toBeGreaterThan(200);
  expect(Date.now() - again, "Ctrl+B -> menu back").toBeLessThan(500);
});

test("dark theme: pick it in the header, it sticks, and System follows the OS", async ({ page }) => {
  await importCsv(page, "Night", CSV);
  const html = page.locator("html");
  const bodyBg = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
  const isDark = (rgb: string) => rgb.match(/\d+/g)!.slice(0, 3).map(Number).reduce((a, b) => a + b, 0) < 3 * 80;
  expect(isDark(await bodyBg())).toBe(false);

  const menu = page.getByRole("button", { name: "Theme" });
  await expect(menu).toBeVisible();
  await menu.click();
  const started = Date.now();
  await page.getByRole("menuitemradio", { name: "Dark" }).click();
  await expect(html).toHaveClass(/\bdark\b/);
  await expect.poll(async () => isDark(await bodyBg())).toBe(true);
  expect(Date.now() - started, "pick Dark -> page dark").toBeLessThan(300);
  // The grid and dialogs come along: a cell is dark, its text light.
  const cellColors = await cell(page, 1, 0).evaluate((el) => [getComputedStyle(el).color, getComputedStyle(el.closest("[role=row]")!).backgroundColor]);
  expect(isDark(cellColors[0]!)).toBe(false);

  // Applied before the app even renders, so a reload never flashes white.
  await page.reload({ waitUntil: "commit" });
  await page.waitForFunction(() => document.readyState !== "loading");
  expect(await page.evaluate(() => document.documentElement.classList.contains("dark"))).toBe(true);

  await menu.click();
  await expect(page.getByRole("menuitemradio", { name: "Dark" })).toHaveAttribute("aria-checked", "true");
  await page.getByRole("menuitemradio", { name: "System" }).click();
  await page.emulateMedia({ colorScheme: "light" });
  await expect(html).not.toHaveClass(/\bdark\b/);
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(html).toHaveClass(/\bdark\b/);
  await page.emulateMedia({ colorScheme: "light" });
  await expect(html).not.toHaveClass(/\bdark\b/);
});

test("typing in a dialog keeps its focus while the table updates behind it", async ({ page }) => {
  await importCsv(page, "Busy", CSV);
  const tableId = new URL(page.url()).hash.split("/").pop()!;
  const dialog = await addColumn(page, "AI research", "Angle");
  const prompt = dialog.getByLabel("Prompt");
  await prompt.click();
  await page.keyboard.type("Who is ");

  // Another tool adds a row: the app re-renders behind the open dialog.
  const res = await page.request.post(`/api/tables/${tableId}/rows`, { data: { values: { "First name": "Edsger" } } });
  expect(res.ok()).toBe(true);
  const started = Date.now();
  await expect(page.getByText("4 rows · 4 columns")).toBeVisible();
  expect(Date.now() - started, "API change -> visible behind the dialog").toBeLessThan(1500);

  await page.keyboard.type("{{First name}}?");
  await expect(prompt).toBeFocused();
  await expect(prompt).toHaveValue("Who is {{First name}}?");
  await expect(dialog.getByLabel("Column name")).toHaveValue("Angle");
});

test("an agent writes rows over MCP and the open table shows them live", async ({ page, request, baseURL }) => {
  await importCsv(page, "Agent leads", CSV);
  const tableId = page.url().split("/t/")[1]!;
  const mcp = (id: number, method: string, params: unknown) =>
    request.post(`${baseURL}/mcp`, {
      headers: { accept: "application/json, text/event-stream", "mcp-protocol-version": "2025-06-18" },
      data: { jsonrpc: "2.0", id, method, params },
    });
  expect((await mcp(1, "initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "e2e", version: "1" } })).ok()).toBe(true);

  const started = Date.now();
  const res = await mcp(2, "tools/call", {
    name: "write_rows",
    arguments: { table: tableId, match_on: "Website", rows: [{ Website: "globex.example", Title: "Rear Admiral" }, { "First name": "Margaret", Website: "hamilton.example" }] },
  });
  const body = (await res.json()) as { result: { structuredContent: { added: number; updated: number; columnsAdded: string[] } } };
  expect(body.result.structuredContent).toMatchObject({ added: 1, updated: 1, columnsAdded: ["Title"] });
  // The open tab updates by itself: new row, new column, updated cell.
  await expect(page.getByText("4 rows · 5 columns")).toBeVisible();
  await expect(cell(page, 4, 0)).toHaveText("Margaret");
  await expect(cell(page, 2, 4)).toHaveText("Rear Admiral");
  expect(Date.now() - started, "MCP write to visible in the browser").toBeLessThan(1500);
});

test("an AI preset fills the prompt from the table's columns, and the cell panel keeps each run", async ({ page }) => {
  await importCsv(page, "Presets", CSV);
  await page.getByRole("button", { name: "Add column" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: /^AI research/ }).click();
  const started = Date.now();
  await dialog.getByRole("group", { name: "Presets" }).getByRole("button", { name: "Summarise a company" }).click();
  await expect(dialog.getByLabel("Prompt")).toHaveValue(/\{\{Website\}\}/);
  expect(Date.now() - started, "preset applied").toBeLessThan(500);
  await expect(dialog.getByLabel("Column name")).toHaveValue("Summary");
  await dialog.getByRole("group", { name: "Presets" }).getByRole("button", { name: "Categorise" }).click();
  await expect(dialog.getByLabel("Column name")).toHaveValue("Category");
  await expect(dialog.getByText("Replace the parts in <angle brackets>")).toBeVisible();
  await dialog.getByRole("button", { name: "Add column" }).click();
  // No Anthropic key in this server: each run fails, and each failure is kept.
  await expect(cell(page, 1, 4)).toContainText("No Anthropic API key", { timeout: 5000 });

  await cell(page, 1, 4).click();
  const panel = page.getByRole("complementary", { name: "Cell details" });
  const history = panel.getByRole("list", { name: "Run history" });
  await expect(history.getByRole("listitem")).toHaveCount(1);
  await expect(history).toContainText("Run failed");
  const rerun = Date.now();
  await panel.getByRole("button", { name: "Re-run this cell" }).click();
  await expect(history.getByRole("listitem")).toHaveCount(2);
  expect(Date.now() - rerun, "re-run shows up in the history").toBeLessThan(1500);
});

test("an AI cell shows the model's reasoning, and a column's earlier prompt can be restored", async ({ page }) => {
  // A key for the stand-in Claude (ANTHROPIC_BASE_URL); removed again so other tests see none.
  expect((await page.request.put("/api/settings", { data: { keys: { anthropic: "sk-ant-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Reasoning", CSV);
    const dialog = await addColumn(page, "AI research", "Founded");
    await dialog.getByLabel("Prompt").fill("Founding year of {{Website}}");
    await expect(dialog.getByLabel("Keep the model's reasoning with each cell")).toBeChecked();
    const added = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 4)).toHaveText("Answer: Founding year of https://www.acme.example/about", { timeout: 5000 });
    expect(Date.now() - added, "AI column added -> first answer on screen").toBeLessThan(2000);

    await cell(page, 1, 4).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByLabel("Reasoning")).toContainText("The company's About page gives the year it was founded.");
    await expect(panel.getByText("Filled with the current prompt (v1)")).toBeVisible();

    // A new prompt: the cell now says it came from an older one.
    await page.getByRole("button", { name: "Founded column menu" }).click();
    await page.getByRole("menuitem", { name: "Edit column" }).click();
    const edit = page.getByRole("dialog");
    await edit.getByLabel("Prompt").fill("Year {{Website}} was started");
    await edit.getByRole("button", { name: "Save" }).click();
    await expect(panel.getByText("Filled with prompt v1; the column is on v2 now.")).toBeVisible();

    await panel.getByRole("button", { name: "Prompt history" }).click();
    const history = page.getByRole("dialog", { name: "Prompt history for Founded" });
    const versions = history.getByRole("list", { name: "Prompt versions" }).getByRole("listitem");
    await expect(versions).toHaveCount(2);
    await expect(versions.first()).toContainText("Year {{Website}} was started");
    await expect(versions.first()).toContainText("prompt changed");
    await expect(versions.nth(1)).toContainText("3 cells filled with it");
    const restoring = Date.now();
    await versions.nth(1).getByRole("button", { name: "Restore v1" }).click();
    await expect(page.getByText("Founded: prompt v1 restored as v3.")).toBeVisible();
    expect(Date.now() - restoring, "restore -> confirmed on screen").toBeLessThan(1500);
    await expect(history).toBeHidden();
    await expect(panel.getByText("Filled with prompt v1; the column is on v3 now.")).toBeVisible();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { anthropic: null } } });
  }
});

test("a saved view keeps filters, sort and hidden columns, and its link opens it for someone else", async ({ page, browser }) => {
  await importCsv(page, "Shared views", CSV);
  await page.getByRole("button", { name: "Website column menu" }).click();
  await page.getByRole("menuitem", { name: "Hide column" }).click();
  await expect(page.getByRole("columnheader", { name: /Website/ })).toHaveCount(0);
  await expect(page.getByText("1 hidden column")).toBeVisible();
  await page.getByRole("button", { name: /^Filter/ }).click();
  await page.getByLabel("Filter 1 column").selectOption({ label: "Last name" });
  await page.getByLabel("Filter 1 condition").selectOption("not_empty");
  await page.keyboard.press("Escape");
  await expect(page.getByText("Showing 2 of 3 rows")).toBeVisible();

  await page.getByRole("button", { name: "Views", exact: true }).click();
  await page.getByRole("menuitem", { name: "Save as a new view…" }).click();
  await page.getByLabel("View name").fill("Has a last name");
  const saving = Date.now();
  await page.getByLabel("View name").press("Enter");
  await expect(page.getByText("View saved: Has a last name.")).toBeVisible();
  expect(Date.now() - saving, "save view -> confirmed").toBeLessThan(1500);
  await expect(page).toHaveURL(/#\/t\/tbl_\w+\/v\/view_\w+$/);
  const link = page.url();

  // Someone else opens the link in a fresh browser: same rows, same hidden column.
  const other = await browser.newContext();
  const theirs = await other.newPage();
  const opening = Date.now();
  await theirs.goto(link);
  await expect(theirs.getByText("Showing 2 of 3 rows")).toBeVisible();
  expect(Date.now() - opening, "view link -> rows on screen").toBeLessThan(3000);
  await expect(theirs.getByRole("columnheader", { name: /Website/ })).toHaveCount(0);
  await expect(theirs.getByRole("button", { name: /Has a last name/ })).toBeVisible();

  // A change marks the view edited until it is saved into it.
  await page.getByLabel("Search rows").fill("globex");
  await expect(page.getByRole("button", { name: /Has a last name \(edited\)/ })).toBeVisible();
  await page.getByRole("button", { name: /Has a last name/ }).click();
  await page.getByRole("menuitem", { name: "Save changes to Has a last name" }).click();
  await expect(page.getByText("Has a last name updated.")).toBeVisible();
  await expect(page.getByRole("button", { name: /\(edited\)/ })).toHaveCount(0);
  // The other browser picks the change up live.
  await theirs.getByRole("button", { name: /Has a last name/ }).click();
  await expect(theirs.getByRole("menu", { name: "Saved views" })).toContainText('search "globex"');
  await other.close();

  await page.getByRole("button", { name: /Has a last name/ }).click();
  await page.getByRole("menuitem", { name: "Delete Has a last name" }).click();
  await expect(page.getByText("Has a last name deleted.")).toBeVisible();
  await expect(page).toHaveURL(/#\/t\/tbl_\w+$/);
  await page.goto(link);
  await expect(page.getByText("That saved view no longer exists")).toBeVisible();
});

test("export a table to Postgres, then again to the same table", async ({ page }) => {
  test.skip(!process.env.DUST_TEST_POSTGRES_URL, "needs DUST_TEST_POSTGRES_URL");
  await importCsv(page, "Pg export", CSV);
  const target = `e2e_${Date.now()}.leads`;
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export to Postgres" }).click();
  const dialog = page.getByRole("dialog", { name: "Export to Postgres" });
  await expect(dialog.getByLabel("Postgres table")).toHaveValue("pg_export");
  await dialog.getByLabel("Postgres table").fill(target);
  const exporting = Date.now();
  await dialog.getByRole("button", { name: "Export" }).click();
  await expect(page.getByText(new RegExp(`Exported 3 rows to ${target.replace(".", "\.")} in [0-9.]+ s: 3 new\.`))).toBeVisible();
  expect(Date.now() - exporting, "export 3 rows -> confirmed").toBeLessThan(2000);

  // The dialog remembers where the table went.
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export to Postgres" }).click();
  await expect(dialog.getByLabel("Postgres table")).toHaveValue(target);
  await expect(dialog.getByText("3 rows.")).toBeVisible();
  await dialog.getByRole("button", { name: "Export" }).click();
  await expect(page.getByText(/: 3 updated\./)).toBeVisible();

  // And back: a query's rows become a new table.
  await page.getByRole("button", { name: "Import from a warehouse" }).click();
  const back = page.getByRole("dialog", { name: "Import from a warehouse" });
  await back.getByLabel("Query").fill(`SELECT * FROM ${target} WHERE dust_row_id IS NOT NULL;`);
  await back.getByLabel("Table name").fill("Back from Postgres");
  const importing = Date.now();
  await back.getByRole("button", { name: "Import" }).click();
  await expect(page.getByText("Imported 3 rows from Postgres.")).toBeVisible();
  expect(Date.now() - importing, "import 3 rows -> confirmed").toBeLessThan(2000);
  await expect(page.getByRole("heading", { name: "Back from Postgres" })).toBeVisible();

  // A write is refused, in the dialog.
  await page.getByRole("button", { name: "Import from a warehouse" }).click();
  await back.getByLabel("Query").fill(`DELETE FROM ${target}`);
  await back.getByRole("button", { name: "Import" }).click();
  await expect(back.getByText("an import only reads")).toBeVisible();
});

test("a run condition limits a column to matching rows, and editing the column keeps its budget", async ({ page }) => {
  await importCsv(page, "Conditions", CSV);
  const dialog = await addColumn(page, "Enrichment", "Email check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  await dialog.getByLabel("Use Hunter").uncheck();
  const condition = dialog.getByRole("group", { name: "Run condition" });
  await condition.getByRole("button", { name: "Add a condition" }).click();
  await condition.getByLabel("Rule 1 column").selectOption({ label: "Website" });
  await condition.getByLabel("Rule 1 test").selectOption("contains");
  // An empty value is caught before saving.
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(dialog).toContainText("Rule 1 of the run condition: fill in a value.");
  await condition.getByLabel("Rule 1 value").fill("GLOBEX");
  const started = Date.now();
  await dialog.getByRole("button", { name: "Add column" }).click();

  // Only Grace's row (globex.example) runs; the other two are skipped, not "missing input".
  await expect(cell(page, 2, 4)).toHaveText("invalid");
  expect(Date.now() - started, "save -> the matching row enriched").toBeLessThan(3000);
  await expect(page.getByText("Running on 1 row; 2 skipped by the run condition.")).toBeVisible();
  await expect(cell(page, 1, 4)).toHaveText("—");
  await expect(cell(page, 3, 4)).toHaveText("—");
  await expect(page.getByLabel("runs only on some rows")).toHaveAttribute("title", "Runs only where Website contains “GLOBEX”");

  // A budget set from the menu survives editing the column in its dialog.
  const menu = page.getByRole("button", { name: "Email check column menu" });
  await menu.click();
  await page.getByRole("menuitem", { name: "Credit budget" }).click();
  const budget = page.getByRole("dialog", { name: "Credit budget for Email check" });
  await budget.getByLabel("Most credits this column may spend").fill("25");
  await budget.getByRole("button", { name: "Save" }).click();
  await expect(budget).toBeHidden();
  await menu.click();
  await page.getByRole("menuitem", { name: "Edit column" }).click();
  const edit = page.getByRole("dialog");
  await expect(edit.getByLabel("Rule 1 value")).toHaveValue("GLOBEX");
  await edit.getByLabel("Rule 1 test").selectOption("not_contains");
  await edit.getByRole("button", { name: "Save" }).click();
  await expect(edit).toBeHidden();
  await expect(page.getByLabel("runs only on some rows")).toHaveAttribute("title", "Runs only where Website doesn't contain “GLOBEX”");
  await menu.click();
  await page.getByRole("menuitem", { name: "Credit budget" }).click();
  await expect(budget.getByLabel("Most credits this column may spend")).toHaveValue("25");
});

test("a lookup column pulls a value from another table by a matching key", async ({ page }) => {
  await importCsv(page, "Owners", "First name,Owner\nada,Team A\n GRACE ,Team B\n");
  await importCsv(page, "Lookups", CSV);
  const dialog = await addColumn(page, "Lookup", "Owner");
  await dialog.getByLabel("Look up in table").selectOption({ label: "Owners" });
  await dialog.getByLabel("This table's column").selectOption({ label: "First name" });
  // The other table's column with the same name is picked for you.
  await expect(dialog.getByLabel("Find it in")).toHaveValue(/.+/);
  await expect(dialog.getByLabel("Find it in").locator("option:checked")).toHaveText("First name");
  // Nothing to show yet: the dialog says what's missing.
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(dialog).toContainText("Pick the table to look in, the columns to match and the column to show.");
  await dialog.getByLabel("Of the column").selectOption({ label: "Owner" });
  const started = Date.now();
  await dialog.getByRole("button", { name: "Add column" }).click();

  await expect(cell(page, 1, 4)).toHaveText("Team A");
  await expect(cell(page, 2, 4)).toHaveText("Team B");
  expect(Date.now() - started, "save -> looked up values on screen").toBeLessThan(2000);
  await expect(cell(page, 3, 4)).toHaveText("no result");
  await cell(page, 3, 4).click();
  const panel = page.getByRole("complementary", { name: "Cell details" });
  await expect(panel).toContainText("no row of Owners has First name Alan");
  await cell(page, 1, 4).click();
  await expect(panel).toContainText("Another table (lookup)");
});

test("finds duplicate rows, shows what a merge keeps and drops, and merges them", async ({ page }) => {
  await importCsv(
    page,
    "Dupes",
    "Name,Email,Phone\nAda Lovelace,ada@acme.example,\nAda L.,ADA@acme.example ,+1 555 0100\nGrace Hopper,grace@globex.example,\nAlan Turing,alan@initech.example,\nAlan,alan@initech.example,\n",
  );
  const started = Date.now();
  await page.getByRole("button", { name: "Find duplicates" }).click();
  const dialog = page.getByRole("dialog", { name: "Find duplicates" });
  // Email is picked for you.
  await expect(dialog.getByRole("group", { name: "Match on" }).getByLabel("Email")).toBeChecked();
  await expect(dialog).toContainText("2 duplicate rows in 2 groups");
  expect(Date.now() - started, "open -> preview on screen").toBeLessThan(1500);
  await expect(dialog).toContainText("Name: keeps “Ada Lovelace”, drops “Ada L.”");
  // Leave Alan's rows alone.
  await dialog.getByLabel("Merge group 2").uncheck();
  await dialog.getByRole("button", { name: "Merge 1 group" }).click();
  await expect(page.getByText("Merged 1 group: 1 row removed, 1 cell filled, 1 value in conflict dropped.")).toBeVisible();
  await expect(dialog).toBeHidden();
  await expect(cell(page, 1, 2)).toHaveText("+1 555 0100");
  await expect(page.getByRole("gridcell", { name: "Ada L.", exact: true })).toHaveCount(0);
  await expect(page.getByRole("gridcell", { name: "Alan", exact: true })).toHaveCount(1);
});

test("a lead score adds up points per rule, explains each cell, and updates when a cell changes", async ({ page }) => {
  await importCsv(page, "Prospects", 'First name,Employees,Title\nAda,"1,200",VP Sales\nGrace,40,Engineer\n');
  const dialog = await addColumn(page, "Formula", "Fit");
  await dialog.getByLabel("Formula").selectOption({ label: "Lead score: points per rule" });
  const rules = dialog.getByRole("group", { name: "Score rules" });
  // Saving with no rules says what's missing.
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(dialog).toContainText("Add at least one rule to score rows by.");
  await rules.getByRole("button", { name: "Add a rule" }).click();
  await rules.getByLabel("Rule 1 column").selectOption({ label: "Employees" });
  await rules.getByLabel("Rule 1 test").selectOption({ label: ">" });
  await rules.getByLabel("Rule 1 value").fill("1000");
  await rules.getByLabel("Rule 1 points").fill("30");
  // A rule fits the dialog: a readable value box, and points that don't run off its edge.
  const frame = (await dialog.boundingBox())!;
  const value = (await rules.getByLabel("Rule 1 value").boundingBox())!;
  const points = (await rules.getByLabel("Rule 1 points").boundingBox())!;
  expect(value.width, "the value box").toBeGreaterThan(100);
  expect(points.x + points.width, "the points box's right edge").toBeLessThanOrEqual(frame.x + frame.width);
  await rules.getByRole("button", { name: "Add a rule" }).click();
  await rules.getByLabel("Rule 2 column").selectOption({ label: "Title" });
  await rules.getByLabel("Rule 2 test").selectOption({ label: "contains" });
  await rules.getByLabel("Rule 2 value").fill("vp");
  await rules.getByLabel("Rule 2 points").fill("20");
  const started = Date.now();
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(cell(page, 1, 3)).toHaveText("50");
  await expect(cell(page, 2, 3)).toHaveText("0");
  expect(Date.now() - started, "save -> scores on screen").toBeLessThan(1500);

  await cell(page, 1, 3).click();
  const panel = page.getByRole("complementary", { name: "Cell details" });
  await expect(panel.getByRole("list", { name: "Score breakdown" })).toContainText('Employees > 1000+30Title contains "vp"+20');
  await expect(panel).toContainText("Lead score rules");

  // Grace grows: her score follows at once.
  await cell(page, 2, 1).dblclick();
  await page.keyboard.press("Control+A");
  await page.keyboard.type("5000");
  const edited = Date.now();
  await page.keyboard.press("Enter");
  await expect(cell(page, 2, 3)).toHaveText("30");
  expect(Date.now() - edited, "edit -> new score on screen").toBeLessThan(1000);
});

test("the formula helper writes a formula from plain words, shows what it gives, and fills the dialog", async ({ page }) => {
  expect((await page.request.put("/api/settings", { data: { keys: { anthropic: "sk-ant-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Helper", CSV);
    const dialog = await addColumn(page, "Formula", "Full name");
    const helper = dialog.getByRole("group", { name: "Write it for me" });
    await helper.getByLabel("Describe what it should give").fill("full name");
    const asked = Date.now();
    await helper.getByRole("button", { name: "Write it" }).click();
    await expect(helper).toContainText("Joins the first and last name.");
    expect(Date.now() - asked, "description -> checked formula on screen (fake Claude)").toBeLessThan(1500);
    await expect(helper).toContainText("On the first rows: Ada Lovelace · Grace Hopper · Alan");
    await helper.getByRole("button", { name: "Use this formula" }).click();
    await expect(dialog.getByLabel("Formula")).toHaveValue("template");
    await expect(dialog.getByLabel("Template")).toHaveValue("{{First name}} {{Last name}}");
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 4)).toHaveText("Ada Lovelace");

    // Something it can't turn into a formula: it says so, and nothing is filled in.
    const again = await addColumn(page, "Formula", "Weather");
    const h2 = again.getByRole("group", { name: "Write it for me" });
    await h2.getByLabel("Describe what it should give").fill("the weather in Paris");
    await h2.getByRole("button", { name: "Write it" }).click();
    await expect(h2).toContainText("Couldn't turn that into a formula");
    await expect(h2.getByRole("button", { name: "Use this formula" })).toHaveCount(0);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { anthropic: null } } });
  }
});

test("imports a Google Sheet as a table, and writes a table back into a tab", async ({ page }) => {
  const google = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 7}`;
  const link = "https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1";
  const name = `From Sheets ${Date.now()}`; // its own tab in the fake on every run
  await page.goto("/");
  await page.getByRole("button", { name: "Import from Google Sheets" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Google Sheet link").fill("not a link");
  await dialog.getByRole("button", { name: "Import" }).click();
  await expect(dialog.getByText("Paste the Google Sheet's link")).toBeVisible();
  await dialog.getByLabel("Google Sheet link").fill(link);
  await dialog.getByLabel("Table name").fill(name);
  const asked = Date.now();
  await dialog.getByRole("button", { name: "Import" }).click();
  await expect(page.getByText("Imported 2 rows from Google Sheets.")).toBeVisible();
  expect(Date.now() - asked, "import -> table on screen").toBeLessThan(1500);
  await expect(cell(page, 1, 0)).toHaveText("Ada Lovelace");
  await expect(cell(page, 2, 1)).toHaveText("Compilers Inc");

  // Writing needs a service account: without one, the dialog says so.
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export to Google Sheets" }).click();
  await expect(page.getByRole("dialog").getByText("needs a Google service account")).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();

  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const key = JSON.stringify({
    type: "service_account",
    client_email: "dust-e2e@proj.iam.gserviceaccount.example",
    private_key: privateKey.export({ type: "pkcs8", format: "pem" }),
    token_uri: `${google}/token`,
  });
  expect((await page.request.put("/api/settings", { data: { keys: { google: key } } })).ok()).toBe(true);
  try {
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Google Sheets" }).click();
    const exp = page.getByRole("dialog");
    await expect(exp.getByText("dust-e2e@proj.iam.gserviceaccount.example")).toBeVisible();
    await expect(exp.getByLabel("Tab")).toHaveValue(name);
    await exp.getByLabel("Google Sheet link").fill(link);
    const sent = Date.now();
    await exp.getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(`Wrote 2 rows to a new tab, ${name}.`)).toBeVisible();
    expect(Date.now() - sent, "export -> confirmed on screen").toBeLessThan(1500);
    const written = (await (await page.request.get(`${google}/debug/tab?title=${encodeURIComponent(name)}`)).json()) as string[][];
    expect(written).toEqual([["Name", "Company"], ["Ada Lovelace", "Analytical Engines"], ["Grace Hopper", "Compilers Inc"]]);

    // The next export remembers the sheet and the tab.
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Google Sheets" }).click();
    await expect(page.getByRole("dialog").getByLabel("Google Sheet link")).toHaveValue(link);
    await page.getByRole("dialog").getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(`Wrote 2 rows to the tab ${name}, replacing what was there.`)).toBeVisible();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { google: null } } });
  }
});

test("exports a table to BigQuery, and a second export mirrors deletions", async ({ page }) => {
  const google = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 7}`;
  const dataset = `e2e_${Date.now()}`; // its own dataset in the fake on every run
  await page.goto("/");
  await page.getByRole("button", { name: "Import from Google Sheets" }).click();
  const imp = page.getByRole("dialog");
  await imp.getByLabel("Google Sheet link").fill("https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1");
  await imp.getByLabel("Table name").fill("Warehouse leads");
  await imp.getByRole("button", { name: "Import" }).click();
  await expect(cell(page, 2, 1)).toHaveText("Compilers Inc");

  // Without a key, the dialog says how to add one.
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export to BigQuery" }).click();
  await expect(page.getByRole("dialog").getByText("Add a Google service account key in Settings")).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();

  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const key = JSON.stringify({
    type: "service_account",
    client_email: "dust-e2e@proj.iam.gserviceaccount.example",
    project_id: "proj-e2e",
    private_key: privateKey.export({ type: "pkcs8", format: "pem" }),
    token_uri: `${google}/token`,
  });
  expect((await page.request.put("/api/settings", { data: { keys: { google: key } } })).ok()).toBe(true);
  try {
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to BigQuery" }).click();
    const exp = page.getByRole("dialog");
    await expect(exp.getByText("dust-e2e@proj.iam.gserviceaccount.example")).toBeVisible();
    await expect(exp.getByLabel("BigQuery table")).toHaveValue("dust.warehouse_leads");
    await exp.getByLabel("BigQuery table").fill("has space");
    await exp.getByRole("button", { name: "Export" }).click();
    await expect(exp.getByText("Use letters, digits and _ in dataset and table names")).toBeVisible();
    await exp.getByLabel("BigQuery table").fill(`${dataset}.leads`);
    const sent = Date.now();
    await exp.getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(new RegExp(`Exported 2 rows to proj-e2e\.${dataset}\.leads in [0-9.]+ s: 2 new\.`))).toBeVisible();
    expect(Date.now() - sent, "export -> confirmed on screen").toBeLessThan(2500);
    const rows = async () => (await (await page.request.get(`${google}/debug/bq?table=${dataset}.leads`)).json()) as Record<string, string>[];
    expect((await rows()).map((r) => r.company).sort()).toEqual(["Analytical Engines", "Compilers Inc"]);

    // Delete a row: the next export (to the remembered table) removes it there too.
    await page.getByRole("checkbox", { name: "Select row 1" }).check();
    page.once("dialog", (d) => d.accept());
    await page.getByRole("button", { name: "Delete 1" }).click();
    await expect(cell(page, 1, 0)).toHaveText("Grace Hopper");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to BigQuery" }).click();
    await expect(page.getByRole("dialog").getByLabel("BigQuery table")).toHaveValue(`proj-e2e.${dataset}.leads`);
    await page.getByRole("dialog").getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(/Exported 1 row to .* 1 updated, 1 removed\./)).toBeVisible();
    expect((await rows()).map((r) => r.name)).toEqual(["Grace Hopper"]);

    const originId = new URL(page.url()).hash.split("/").pop()!;
    // And back: a query in BigQuery becomes a new table; a write is refused before it runs.
    await page.getByRole("button", { name: "Import from a warehouse" }).click();
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await back.getByLabel("Source").selectOption("bigquery");
    await back.getByLabel("Query").fill(`DELETE FROM \`${dataset}.leads\` WHERE true`);
    await back.getByRole("button", { name: "Import" }).click();
    await expect(back.getByText("an import only reads")).toBeVisible();
    await back.getByLabel("Query").fill(`SELECT * FROM \`${dataset}.leads\``);
    await back.getByLabel("Table name").fill("Back from BigQuery");
    const importing = Date.now();
    await back.getByRole("button", { name: "Import" }).click();
    await expect(page.getByText("Imported 1 row from BigQuery.")).toBeVisible();
    expect(Date.now() - importing, "import -> confirmed on screen").toBeLessThan(2500);
    await expect(page.getByRole("heading", { level: 1, name: "Back from BigQuery" })).toBeVisible();
    await expect(page.getByText("Grace Hopper")).toBeVisible();

    // A new row upstream: Refresh runs the query again and adds it, matched on the row id.
    const backUrl = page.url();
    expect((await page.request.post(`/api/tables/${originId}/rows`, { data: { values: { Name: "Edsger Dijkstra", Company: "Structured Ltd" } } })).ok()).toBe(true);
    await page.goto(`/#/t/${originId}`);
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to BigQuery" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(/Exported 2 rows to .*: 1 new/)).toBeVisible();
    await page.goto(backUrl);
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    const refresh = page.getByRole("dialog", { name: "Refresh from BigQuery" });
    await expect(refresh.getByLabel("Query")).toHaveText(`SELECT * FROM \`${dataset}.leads\``);
    await expect(refresh.getByLabel("Match rows on")).toHaveValue("dust_row_id");
    await refresh.getByLabel("Schedule").selectOption("daily");
    await refresh.getByRole("button", { name: "Save" }).click();
    await expect(refresh.getByText("Refreshes daily: next in 24 hours.")).toBeVisible();
    const refreshing = Date.now();
    await refresh.getByRole("button", { name: "Refresh now" }).click();
    // The export stamped dust_exported_at on every row, so the other row changed too.
    await expect(refresh.getByRole("status")).toHaveText("1 new and 1 changed rows from BigQuery.");
    await expect(page.getByRole("gridcell", { name: "Edsger Dijkstra" })).toBeVisible();
    expect(Date.now() - refreshing, "refresh -> new row on screen").toBeLessThan(2500);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { google: null } } });
  }
});

test("sends a table to a Fivetran Webhooks connection, with its secret, then again to the same place", async ({ page }) => {
  // Fivetran here is the providers stand-in (fakes/fakeProviders.ts). Fictional people only.
  const providers = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 2}`;
  const got = async () => (await (await page.request.get(`${providers}/_fivetran`)).json()) as { rows: Record<string, string>[]; secrets: string[] };
  const name = `Fivetran leads ${Date.now()}`;
  await importCsv(page, name, "Name,Company\nAda Lovelace,Analytical Engines\nGrace Hopper,Compilers Inc\n");
  const before = (await got()).rows.length;

  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Send to Fivetran" }).click();
  const dialog = page.getByRole("dialog", { name: "Send to Fivetran" });
  await dialog.getByLabel("Webhook URL").fill("https://hooks.example/webhooks/e2e_dust");
  await dialog.getByRole("button", { name: "Send" }).click();
  await expect(dialog).toContainText("A Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>.");
  await dialog.getByLabel("Webhook URL").fill("https://webhooks.fivetran.com/webhooks/e2e_dust");
  await dialog.getByLabel("Secret header").fill("X-Dust-Secret");
  await dialog.getByLabel("Secret", { exact: true }).fill("e2e-secret");
  const sent = Date.now();
  await dialog.getByRole("button", { name: "Send" }).click();
  await expect(page.getByText("Sent 2 rows to Fivetran: it loads them into your warehouse on its next sync.")).toBeVisible();
  expect(Date.now() - sent, "send -> confirmed on screen").toBeLessThan(2000);
  let now = await got();
  const mine = now.rows.slice(before);
  expect(mine.map((r) => r.Company).sort()).toEqual(["Analytical Engines", "Compilers Inc"]);
  expect(mine.every((r) => r._dust_table === name && r._dust_row_id?.startsWith("row_") && r._dust_exported_at)).toBe(true);
  expect(now.secrets.at(-1)).toBe("e2e-secret");

  // Again: the URL and header come back, the secret stays on the server and is used again.
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Send to Fivetran" }).click();
  await expect(dialog.getByLabel("Webhook URL")).toHaveValue("https://webhooks.fivetran.com/webhooks/e2e_dust");
  await expect(dialog.getByLabel("Secret", { exact: true })).toHaveValue("");
  await expect(dialog).toContainText("Saved: leave empty to keep it.");
  await expect(dialog).toContainText("Last sent");
  await dialog.getByRole("button", { name: "Send" }).click();
  await expect(dialog).toHaveCount(0);
  now = await got();
  expect(now.rows.length - before).toBe(4);
  expect(now.secrets.at(-1)).toBe("e2e-secret");
});

test("connects a Databricks SQL warehouse in Settings, then mirrors a table into it", async ({ page }) => {
  // Databricks here is a stand-in (fakes/fakeDatabricks.ts, served by the providers stand-in). Fictional people only.
  const providers = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 2}/databricks`;
  const name = `Dbx leads ${Date.now()}`;
  const table = name.toLowerCase().replaceAll(" ", "_");
  await importCsv(page, name, "Name,Company\nAda Lovelace,Analytical Engines\nGrace Hopper,Compilers Inc\n");

  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export to Databricks" }).click();
  await expect(page.getByRole("dialog").getByText("Add a Databricks SQL warehouse and an access token in Settings")).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Open Settings" }).click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  await settings.getByLabel("Databricks connection").fill("https://dbc-e2e.cloud.databricks.example/sql/1.0/warehouses/e2ewarehouse01?catalog=Main");
  await settings.getByLabel("Databricks access token PAT").fill("dapi-e2e-token");
  await settings.getByRole("button", { name: "Save" }).click();
  await expect(settings).toHaveCount(0);
  try {
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Databricks" }).click();
    const exp = page.getByRole("dialog", { name: "Export to Databricks" });
    await expect(exp.getByText("main", { exact: true })).toBeVisible();
    await expect(exp.getByLabel("Databricks table")).toHaveValue(`dust.${table}`);
    const sent = Date.now();
    await exp.getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(new RegExp(`Exported 2 rows to main\\.dust\\.${table} in [0-9.]+ s: 2 new\\.`))).toBeVisible();
    expect(Date.now() - sent, "export -> confirmed on screen").toBeLessThan(2500);
    const rows = async () => ((await (await page.request.get(`${providers}/debug/table?name=main.dust.${table}`)).json()) as { cols: string[]; rows: (string | null)[][] });
    const got = await rows();
    expect(got.rows.map((r) => r[got.cols.indexOf("company")]).sort()).toEqual(["Analytical Engines", "Compilers Inc"]);

    // Delete a row: the next export, to the remembered table, removes it there too.
    await page.getByRole("checkbox", { name: "Select row 1" }).check();
    page.once("dialog", (d) => d.accept());
    await page.getByRole("button", { name: "Delete 1" }).click();
    await expect(cell(page, 1, 0)).toHaveText("Grace Hopper");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Databricks" }).click();
    await expect(page.getByRole("dialog").getByLabel("Databricks table")).toHaveValue(`main.dust.${table}`);
    await page.getByRole("dialog").getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(/Exported 1 row to .*: 1 removed\./)).toBeVisible();
    expect((await rows()).rows).toHaveLength(1);

    // And back: a query on the warehouse becomes a new table.
    await page.getByRole("button", { name: "Import from a warehouse" }).click();
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await back.getByLabel("Source").selectOption("databricks");
    await back.getByLabel("Query").fill("DELETE FROM main.dust.x");
    await back.getByRole("button", { name: "Import" }).click();
    await expect(back.getByText("an import only reads")).toBeVisible();
    await back.getByLabel("Query").fill(`SELECT * FROM main.dust.${table}`);
    await back.getByLabel("Table name").fill(`${name} back`);
    const asked = Date.now();
    await back.getByRole("button", { name: "Import" }).click();
    await expect(page.getByRole("heading", { level: 1, name: `${name} back` })).toBeVisible();
    expect(Date.now() - asked, "import -> new table on screen").toBeLessThan(2500);
    await expect(page.getByText("Imported 1 row from Databricks.")).toBeVisible();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { databricks: null, databricks_token: null } } });
  }
});

test("connects Snowflake with a key pair in Settings, then mirrors a table into it", async ({ page }) => {
  const snowflake = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 4}`;
  const name = `Snow leads ${Date.now()}`;
  const table = name.toUpperCase().replaceAll(" ", "_"); // its own table in the stand-in on every run
  await importCsv(page, name, "Name,Company\nAda Lovelace,Analytical Engines\nGrace Hopper,Compilers Inc\n");

  // Not set up: the dialog sends you to Settings.
  await page.getByRole("button", { name: "Send" }).click();
  await page.getByRole("menuitem", { name: "Export to Snowflake" }).click();
  await expect(page.getByRole("dialog").getByText("Add a Snowflake connection and a private key in Settings")).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Open Settings" }).click();

  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const settings = page.getByRole("dialog", { name: "Settings" });
  await settings.getByLabel("Snowflake connection").fill("snowflake://dust_export@acme-analytics/ANALYTICS?warehouse=EXPORT_WH");
  // A one-line field: the key's line breaks are lost on the way, as they are when pasted.
  await settings.getByLabel("Snowflake private key PEM").fill(privateKey.export({ type: "pkcs8", format: "pem" }).toString());
  await settings.getByRole("button", { name: "Save" }).click();
  await expect(settings).toHaveCount(0);
  try {
    // The key isn't on the user yet: Snowflake refuses, and Dust says what to run.
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Snowflake" }).click();
    const exp = page.getByRole("dialog", { name: "Export to Snowflake" });
    await expect(exp.getByText("ANALYTICS", { exact: true })).toBeVisible();
    await expect(exp.getByLabel("Snowflake table")).toHaveValue(`DUST.${table}`);
    await exp.getByRole("button", { name: "Export" }).click();
    await expect(exp.getByText(/Snowflake didn't accept the key: give the user its public key \(ALTER USER DUST_EXPORT SET RSA_PUBLIC_KEY=/)).toBeVisible();
    await exp.getByRole("button", { name: "Cancel" }).click();

    // Settings shows the statement to run; running it (here, on the stand-in) lets Dust in.
    await page.getByRole("button", { name: "Settings" }).click();
    const grant = (await page.getByRole("dialog", { name: "Settings" }).getByText(/^ALTER USER DUST_EXPORT SET RSA_PUBLIC_KEY='/).textContent())!;
    const publicKey = grant.match(/RSA_PUBLIC_KEY='([^']+)'/)![1]!;
    expect((await page.request.post(`${snowflake}/debug/alter-user`, { data: { user: "DUST_EXPORT", publicKey } })).ok()).toBe(true);
    await page.getByRole("dialog", { name: "Settings" }).getByRole("button", { name: "Cancel" }).click();

    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Snowflake" }).click();
    const sent = Date.now();
    await page.getByRole("dialog", { name: "Export to Snowflake" }).getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(new RegExp(`Exported 2 rows to ANALYTICS\.DUST\.${table} in [0-9.]+ s: 2 new\.`))).toBeVisible();
    expect(Date.now() - sent, "export -> confirmed on screen").toBeLessThan(2500);
    const rows = async () => (await (await page.request.get(`${snowflake}/debug/table?name=ANALYTICS.DUST.${table}`)).json()) as Record<string, string>[];
    expect((await rows()).map((r) => r.COMPANY).sort()).toEqual(["Analytical Engines", "Compilers Inc"]);

    // Delete a row: the next export (to the remembered table) removes it there too, and leaves the other be.
    await page.getByRole("checkbox", { name: "Select row 1" }).check();
    page.once("dialog", (d) => d.accept());
    await page.getByRole("button", { name: "Delete 1" }).click();
    await expect(cell(page, 1, 0)).toHaveText("Grace Hopper");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Export to Snowflake" }).click();
    await expect(page.getByRole("dialog").getByLabel("Snowflake table")).toHaveValue(`ANALYTICS.DUST.${table}`);
    await page.getByRole("dialog").getByRole("button", { name: "Export" }).click();
    await expect(page.getByText(/Exported 1 row to .*: 1 removed\./)).toBeVisible();
    expect((await rows()).map((r) => r.NAME)).toEqual(["Grace Hopper"]);

    // And back: a query in Snowflake becomes a new table; a write is refused and never runs.
    await page.getByRole("button", { name: "Import from a warehouse" }).click();
    const back = page.getByRole("dialog", { name: "Import from a warehouse" });
    await back.getByLabel("Source").selectOption("snowflake");
    await back.getByLabel("Query").fill(`DELETE FROM ANALYTICS.DUST.${table}`);
    await back.getByRole("button", { name: "Import" }).click();
    await expect(back.getByText("an import only reads")).toBeVisible();
    expect((await rows()).map((r) => r.NAME)).toEqual(["Grace Hopper"]);
    await back.getByLabel("Query").fill(`SELECT * FROM ANALYTICS.DUST.${table}`);
    await back.getByLabel("Table name").fill("Back from Snowflake");
    const importing = Date.now();
    await back.getByRole("button", { name: "Import" }).click();
    await expect(page.getByText("Imported 1 row from Snowflake.")).toBeVisible();
    expect(Date.now() - importing, "import -> confirmed on screen").toBeLessThan(2500);
    await expect(page.getByRole("heading", { level: 1, name: "Back from Snowflake" })).toBeVisible();
    await expect(page.getByRole("gridcell", { name: "Grace Hopper" })).toBeVisible();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { snowflake: null, snowflake_key: null } } });
  }
});

test("make an audience from two tables, one narrowed by a saved view, and watch it follow them", async ({ page }) => {
  const stamp = Date.now();
  const contactsName = `Contacts ${stamp}`;
  const signalsName = `Signals ${stamp}`;
  await importCsv(page, signalsName, "email,Name,Job change\ngrace@globex.example,G. Hopper,New role: CTO\n");
  await importCsv(page, contactsName, "Email,Name,Lifecycle\nada@acme.example,Ada Lovelace,lead\ngrace@globex.example,Grace Hopper,customer\n");
  const contactsId = new URL(page.url()).hash.split("/")[2]!;
  const cols = (await (await page.request.get(`/api/tables/${contactsId}/columns`)).json()) as { id: string; name: string }[];
  const col = (n: string) => cols.find((c) => c.name === n)!.id;
  const made = await page.request.post(`/api/tables/${contactsId}/views`, {
    data: { name: "Leads", view: { filters: [{ columnId: col("Lifecycle"), op: "equals", value: "lead" }] } },
  });
  expect(made.ok()).toBe(true);

  await page.getByRole("button", { name: "New audience" }).click();
  const dialog = page.getByRole("dialog", { name: "New audience" });
  await dialog.getByRole("button", { name: "Make audience" }).click();
  await expect(dialog.getByText("Name the audience.")).toBeVisible();
  await dialog.getByLabel("Audience name").fill(`Hot leads ${stamp}`);
  await dialog.getByLabel("Source 1 table").selectOption({ label: contactsName });
  await dialog.getByLabel("Source 1 rows").selectOption({ label: "Saved view: Leads" });
  await dialog.getByRole("button", { name: "Add a source" }).click();
  await dialog.getByLabel("Source 2 table").selectOption({ label: signalsName });
  await expect(dialog.getByLabel("Match rows on")).toHaveValue("Email"); // guessed: the column both have
  const asked = Date.now();
  await dialog.getByRole("button", { name: "Make audience" }).click();
  await expect(page.getByText(`Made the audience Hot leads ${stamp}: 2 rows.`)).toBeVisible();
  expect(Date.now() - asked, "audience made -> on screen").toBeLessThan(1500);
  await expect(page.getByRole("heading", { level: 1, name: `Hot leads ${stamp}` })).toBeVisible();
  await expect(page.getByRole("region", { name: "Audience" })).toContainText(`${contactsName} (Leads) and ${signalsName}, matched on Email · 2 rows`);
  await expect(cell(page, 1, 0)).toHaveText("ada@acme.example");
  await expect(cell(page, 2, 1)).toHaveText("G. Hopper");

  // A new lead in Contacts shows up in the audience on its own, in about a second.
  const changed = Date.now();
  expect(
    (await page.request.post(`/api/tables/${contactsId}/rows`, { data: { values: { Email: "hedy@wave.example", Name: "Hedy Lamarr", Lifecycle: "lead" } } })).ok(),
  ).toBe(true);
  await expect(page.getByRole("gridcell", { name: "hedy@wave.example" })).toBeVisible();
  expect(Date.now() - changed, "source change -> audience on screen").toBeLessThan(2500);
  await expect(page.getByRole("region", { name: "Audience" })).toContainText("3 rows");

  // Stopped, it is a plain table that keeps its rows.
  page.once("dialog", (d) => d.accept());
  await page.getByRole("region", { name: "Audience" }).getByRole("button", { name: "Stop" }).click();
  await expect(page.getByText(`Hot leads ${stamp} is a plain table now.`)).toBeVisible();
  await expect(page.getByRole("region", { name: "Audience" })).toHaveCount(0);
  await expect(page.getByRole("row")).toHaveCount(4);
});

test("find people with Apollo into a new table, ready to enrich", async ({ page }) => {
  // Apollo here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { apollo: "e2e-apollo" } } })).ok()).toBe(true);
  try {
    await page.goto("/");
    await page.getByRole("button", { name: "Find people or companies" }).click();
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    await expect(dialog.getByLabel("Search with")).toHaveValue("apollo");
    await expect(dialog).toContainText("Searching is free; each person revealed");

    // Nothing to search on yet: the dialog says so without calling Apollo.
    await dialog.getByRole("button", { name: "Find people" }).click();
    await expect(dialog).toContainText("Add at least one filter, like a job title or a location.");

    await dialog.getByLabel("Job titles").fill("VP Sales, Head of Sales");
    await dialog.getByLabel("Locations").fill("Texas");
    await dialog.getByLabel("Fewest employees").fill("50");
    const started = Date.now();
    await dialog.getByRole("button", { name: "Find people" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "People: VP Sales +1, Texas" })).toBeVisible();
    expect(Date.now() - started, "find click -> new table on screen").toBeLessThan(2000);
    // Jordan, Morgan and Taylor match; Casey is found but Apollo can't reveal them, so they're left out.
    await expect(page.getByText("Found 3 people with Apollo · 3 credits · 1 that Apollo couldn't reveal were left out.")).toBeVisible();
    await expect(page.getByRole("columnheader", { name: /Company domain/ })).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Jordan");
    await expect(cell(page, 1, 1)).toHaveText("Ellis");
    await expect(cell(page, 1, 4)).toHaveText("acme.example");

    // Companies: titles don't apply, and nothing matching says so in the dialog.
    await page.getByRole("button", { name: "Find people or companies" }).click();
    await dialog.getByRole("radio", { name: "Companies" }).click();
    await expect(dialog.getByLabel("Job titles")).toHaveCount(0);
    await dialog.getByLabel("Industry or keywords").fill("quantum");
    await dialog.getByRole("button", { name: "Find companies" }).click();
    await expect(dialog).toContainText("Nothing matched. Try fewer or broader filters.");
    await dialog.getByLabel("Industry or keywords").fill("software");
    await dialog.getByLabel("Locations").fill("Texas");
    await dialog.getByRole("button", { name: "Find companies" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Companies: software, Texas" })).toBeVisible();
    await expect(page.getByText("Found 2 companies with Apollo · 1 credit.")).toBeVisible();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { apollo: null } } });
  }
});

test("add a table's rows to a Smartlead campaign, matched by email", async ({ page }) => {
  // Smartlead here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { smartlead: "e2e-smartlead" } } })).ok()).toBe(true);
  try {
    await importCsv(
      page,
      "Campaign leads",
      "Work email,First name,Company,Opener\nada@acme.example,Ada,Acme,Loved the launch\ngrace@globex.example,Grace,Globex,\nada@acme.example,Ada,Acme,\n,Nobody,,\n",
    );
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await expect(dialog.getByLabel("Sending tool")).toHaveValue("smartlead");
    // Lead fields are guessed from the column names.
    await expect(dialog.getByLabel("Email column")).toHaveValue(/.+/);
    await expect(dialog.getByLabel("Email column").locator("option:checked")).toHaveText("Work email");
    await expect(dialog.getByLabel("First name column").locator("option:checked")).toHaveText("First name");

    // No campaign picked yet: the dialog says so without calling Smartlead.
    await dialog.getByRole("button", { name: "Add 4 rows" }).click();
    await expect(dialog).toContainText("Pick a campaign.");
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VP outreach (active)" });
    await dialog.getByRole("button", { name: "Add variable" }).click();
    await dialog.getByLabel("Variable name").fill("opener");
    await dialog.getByLabel("Column for opener").selectOption({ label: "Opener" });
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add 4 rows" }).click();
    await expect(page.getByText("Added 1 lead to Smartlead's Q1 VP outreach campaign. 1 was already in a campaign and left alone.")).toBeVisible();
    expect(Date.now() - started, "add click -> outcome on screen").toBeLessThan(2000);
    await expect(page.getByText("1 row without an email was left out. 1 row repeated an email and was sent once.")).toBeVisible();

    // Next time the dialog remembers the campaign and the variables.
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    await expect(dialog.getByLabel("Campaign")).toHaveValue("42");
    await expect(dialog.getByLabel("Variable name")).toHaveValue("opener");
  } finally {
    await page.request.put("/api/settings", { data: { keys: { smartlead: null } } });
  }
});

test("add a table's rows to a Reply.io sequence, which needs a first name", async ({ page }) => {
  // Reply.io here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { replyio: "e2e-replyio" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Reply leads", "Email,First name,Company\nada@acme.example,Ada,Acme\ngrace@globex.example,Grace,Globex\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("replyio");
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VP outreach (active)" });
    // Without a first name Reply.io makes no contact: the dialog says so before sending.
    await dialog.getByLabel("First name column").selectOption("");
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(dialog).toContainText("Map a column to First name: Reply.io needs one for every lead.");
    await dialog.getByLabel("First name column").selectOption({ label: "First name" });
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(page.getByText("Added 1 lead to Reply.io's Q1 VP outreach sequence. 1 was already in a sequence and left alone.")).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { replyio: null } } });
  }
});

test("add a table's rows to a HeyReach LinkedIn campaign, matched by profile URL", async ({ page }) => {
  // HeyReach here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { heyreach: "e2e-heyreach" } } })).ok()).toBe(true);
  try {
    await importCsv(
      page,
      "LinkedIn leads",
      "First name,LinkedIn,Company\nAda,https://www.linkedin.com/in/ada-example,Acme\nGrace,https://www.linkedin.com/in/grace-globex,Globex\nNobody,,\n",
    );
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("heyreach");
    await dialog.getByLabel("Campaign").selectOption({ label: "LinkedIn VPs (active)" });
    // The only account that can send is picked; the signed-out one isn't offered.
    await expect(dialog.getByLabel("Send from").locator("option:checked")).toHaveText("sam@dust-demo.example");
    await expect(dialog.getByLabel("Send from").locator("option")).toHaveCount(2);
    await expect(dialog.getByLabel("LinkedIn URL column").locator("option:checked")).toHaveText("LinkedIn");
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 3 rows" }).click();
    await expect(
      page.getByText("Added 1 lead to HeyReach's LinkedIn VPs campaign. 1 was already in a campaign and left alone. 1 row without a LinkedIn profile URL was left out."),
    ).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { heyreach: null } } });
  }
});

test("add a table's people to a Meta ad audience, as hashed emails and names", async ({ page }) => {
  // Meta here is the providers stand-in (fakes/fakeProviders.ts), which refuses anything not hashed; fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { meta: "e2e-meta-token" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Ad audience", "First name,Last name,Email\nAda,Lovelace,ada@acme.example\nGrace,Hopper,grace@globex.example\nNobody,,\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("meta");
    // Only the customer list is offered: a lookalike takes no uploads.
    await expect(dialog.getByLabel("Campaign").locator("option")).toHaveText(["Pick an audience", "Q1 VPs (Acme US)"]);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (Acme US)" });
    await expect(dialog).toContainText("each hashed with SHA-256 before it leaves Dust");
    await expect(dialog.getByRole("button", { name: "Add variable" })).toHaveCount(0);
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 3 rows" }).click();
    await expect(page.getByText("Added 2 people to the Q1 VPs (Acme US) audience in Meta (it takes up to 24 hours to update). 1 row without an email was left out.")).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { meta: null } } });
  }
});

test("add a table's people to a LinkedIn Matched Audience, as hashed emails", async ({ page }) => {
  // LinkedIn here is the providers stand-in (fakes/fakeProviders.ts), which refuses anything not hashed; fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { linkedinads: "e2e-li-token" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "LinkedIn audience", "First name,Last name,Email\nAda,Lovelace,ada@acme.example\nGrace,Hopper,grace@globex.example\nNobody,,\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("linkedinads");
    await expect(dialog.getByLabel("Campaign").locator("option")).toHaveText(["Pick an audience", "Q1 VPs (Acme US)"]);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (Acme US)" });
    await expect(dialog).toContainText("hashed with SHA-256 before it leaves Dust");
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 3 rows" }).click();
    await expect(page.getByText(/Added 2 people to the Q1 VPs \(Acme US\) audience in LinkedIn Ads\. 1 row without an email was left out\./)).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { linkedinads: null } } });
  }
});

test("add a table's people to a Salesloft cadence, finding or creating each person", async ({ page }) => {
  // Salesloft here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { salesloft: "e2e-sl-key" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Salesloft cadence", "First name,Last name,Email\nAda,Lovelace,ada@acme.example\nGrace,Hopper,grace@globex.example\nNobody,,\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("salesloft");
    await expect(dialog.getByLabel("Campaign").locator("option")).toHaveText(["Pick a cadence", "Q1 VPs (team)"]);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (team)" });
    await expect(dialog).toContainText("existing people are never overwritten");
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 3 rows" }).click();
    await expect(page.getByText("Added 1 lead to Salesloft's Q1 VPs cadence. 1 was already in a cadence and left alone. 1 row without an email was left out.")).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { salesloft: null } } });
  }
});

test("add a table's people to a Google Ads audience with the Google service account", async ({ page }) => {
  // Google here is two stand-ins: fakes/fakeGoogle.ts signs the service account in, fakes/fakeProviders.ts is Data Manager,
  // which refuses anything not hashed. Fictional people only.
  const google = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) - 7}`;
  const { privateKey } = generateKeyPairSync("rsa", { modulusLength: 2048 });
  const key = JSON.stringify({ type: "service_account", client_email: "dust-e2e@proj.iam.gserviceaccount.example", private_key: privateKey.export({ type: "pkcs8", format: "pem" }), token_uri: `${google}/token` });
  expect((await page.request.put("/api/settings", { data: { keys: { google: key, googleads: "123-456-7890" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Google audience", "First name,Email\nAda,Ada.Lovelace+ads@gmail.example\nGrace,grace@globex.example\nNobody,\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("googleads");
    await expect(dialog.getByLabel("Campaign").locator("option")).toHaveText(["Pick an audience", "Q1 VPs (123-456-7890)"]);
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VPs (123-456-7890)" });
    await expect(dialog).toContainText("Customer Match terms");
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 3 rows" }).click();
    await expect(page.getByText("Sent 2 people to the Q1 VPs (123-456-7890) audience in Google Ads (Google can take up to a day to match them). 1 row without an email was left out.")).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { google: null, googleads: null } } });
  }
});

test("add a table's rows to an Apollo sequence with the Apollo key Find people uses", async ({ page }) => {
  // Apollo here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { apollo: "e2e-apollo" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Apollo leads", "Email,First name,Company,Opener\nada@acme.example,Ada,Acme,Hi\ngrace@globex.example,Grace,Globex,\n");
    // One key serves both: Settings has one Apollo key field.
    await page.getByRole("button", { name: /Settings/ }).click();
    const settings = page.getByRole("dialog", { name: "Settings" });
    await expect(settings.getByLabel(/^Apollo API key$/)).toHaveCount(1);
    await expect(settings.getByText("Uses the Apollo key above.")).toBeVisible();
    await settings.getByRole("button", { name: "Close" }).first().click();

    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("apollo");
    await dialog.getByLabel("Campaign").selectOption({ label: "Founders (active)" });
    await expect(dialog.getByLabel("Send from").locator("option:checked")).toHaveText("sam@dust-demo.example");
    await expect(dialog.getByRole("button", { name: "Add variable" })).toHaveCount(0);
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(page.getByText("Added 1 lead to Apollo's Founders sequence. 1 was already in a sequence and left alone.")).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { apollo: null } } });
  }
});

test("connect Outreach by signing in, then add rows to a sequence from a mailbox", async ({ page }) => {
  // Outreach here is the providers stand-in: its sign-in page signs straight in. Fictional people only.
  try {
    await importCsv(page, "Sequence leads", "Email,First name,Company,Opener\nada@acme.example,Ada,Acme,Loved the launch\ngrace@globex.example,Grace,Globex,\n");
    const tableHash = await page.evaluate(() => location.hash);
    await page.getByRole("button", { name: /Settings/ }).click();
    const settings = page.getByRole("dialog", { name: "Settings" });
    await expect(settings.getByText("/api/oauth/outreach/callback", { exact: false })).toBeVisible();
    await expect(settings.getByRole("button", { name: "Connect Outreach" })).toBeDisabled();
    await settings.getByLabel("Outreach client ID").fill("e2e-client");
    await settings.getByLabel("Outreach client secret").fill("e2e-secret");
    const started = Date.now();
    await settings.getByRole("button", { name: "Connect Outreach" }).click();
    // Back from the sign-in, on the same table.
    await expect(page.getByText("Outreach is connected: Send → Add to a campaign can use your sequences.")).toBeVisible();
    expect(Date.now() - started, "connect click -> connected, through the sign-in").toBeLessThan(3000);
    expect(await page.evaluate(() => location.hash)).toBe(tableHash);
    await expect(page.getByRole("heading", { level: 1, name: "Sequence leads" })).toBeVisible();
    expect(await (await page.request.get("/api/settings")).text()).not.toContain("standin-outreach");

    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("outreach");
    await dialog.getByLabel("Campaign").selectOption({ label: "Q1 VP outreach (active)" });
    await dialog.getByRole("button", { name: "Add variable" }).click();
    await dialog.getByLabel("Variable name").fill("opener");
    await dialog.getByLabel("Column for opener").selectOption({ label: "Opener" });
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(dialog).toContainText("Pick a mailbox to send from.");
    await dialog.getByLabel("Send from").selectOption({ label: "team@dust-demo.example" });
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(dialog).toContainText("Outreach fills its own custom fields: name the variable custom1 to custom150, not opener.");
    await dialog.getByLabel("Variable name").fill("custom1");
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(page.getByText("Added 1 lead to Outreach's Q1 VP outreach sequence. 1 was already in a sequence and left alone.")).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(3000);

    // Again: both are in Outreach and in the sequence now (their custom fields are updated), so nobody is added twice.
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    await expect(dialog.getByLabel("Send from")).toHaveValue("4");
    await dialog.getByRole("button", { name: "Add 2 rows" }).click();
    await expect(page.getByText("Added 0 leads to Outreach's Q1 VP outreach sequence. 2 were already in a sequence and left alone.")).toBeVisible();

    // Disconnect.
    await page.getByRole("button", { name: /Settings/ }).click();
    await settings.getByRole("button", { name: "Disconnect" }).click();
    await page.getByRole("button", { name: /Settings/ }).click();
    await expect(settings.getByText("not connected")).toBeVisible();
  } finally {
    await page.request.delete("/api/oauth/outreach");
    await page.request.put("/api/settings", { data: { keys: { outreach: null }, outreach: { clientId: null } } });
  }
});

test("save a column and add it to another table, its inputs matched by name or picked", async ({ page }) => {
  await importCsv(page, "Saved source", "First name,Title,Employees\nAda,VP Sales,1200\n");
  const src = (await page.evaluate(() => location.hash)).split("/")[2]!;
  const cols = (await (await page.request.get(`/api/tables/${src}`)).json()).columns as { id: string; name: string }[];
  const id = (n: string) => cols.find((c) => c.name === n)!.id;
  expect(
    (
      await page.request.post(`/api/tables/${src}/columns`, {
        data: { name: "Fit score", config: { type: "formula", op: "score", rules: [{ columnId: id("Title"), op: "contains", value: "VP", points: 30 }, { columnId: id("Employees"), op: "greater_than", value: "500", points: 20 }] } },
      })
    ).ok(),
  ).toBe(true);
  try {
    await page.reload();
    await page.getByRole("button", { name: "Fit score column menu" }).click();
    await page.getByRole("menuitem", { name: "Save for other tables" }).click();
    await expect(page.getByText("Saved “Fit score”: add it to any table from Add column → Saved.")).toBeVisible();

    await importCsv(page, "Saved target", "First name,Job title,Employees\nGrace,VP Engineering,800\n");
    await page.getByRole("button", { name: "Add column" }).first().click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: /^Saved/ }).click();
    await dialog.getByRole("radio", { name: /Fit score/ }).check();
    await expect(dialog.getByText("Formula · reads Title, Employees")).toBeVisible();
    // Employees is found by name; Title isn't here.
    await expect(dialog.getByLabel("Column for Employees").locator("option:checked")).toHaveText("Employees");
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(dialog).toContainText("Pick a column for Title.");
    await dialog.getByLabel("Column for Title").selectOption({ label: "Job title" });
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(page.getByRole("columnheader", { name: /Fit score/ })).toBeVisible();
    await expect(cell(page, 1, 3)).toHaveText("50");
    expect(Date.now() - started, "add click -> scored cell on screen").toBeLessThan(2000);

    // Delete it from the list.
    await page.getByRole("button", { name: "Add column" }).first().click();
    await dialog.getByRole("button", { name: /^Saved/ }).click();
    await dialog.getByRole("button", { name: "Delete saved column Fit score" }).click();
    await expect(dialog.getByText("No saved columns yet", { exact: false })).toBeVisible();
  } finally {
    for (const s of (await (await page.request.get("/api/saved-columns")).json()) as { id: string }[]) await page.request.delete(`/api/saved-columns/${s.id}`);
  }
});

test("the sidebar sits on the page with no divider; the table is a rounded panel", async ({ page }) => {
  const started = Date.now();
  await importCsv(page, "Layout", CSV);
  await expect(page.getByRole("grid")).toBeVisible();
  expect(Date.now() - started, "open the app -> table on screen").toBeLessThan(3000);
  const style = await page.evaluate(() => {
    const nav = document.querySelector('nav[aria-label="Tables"]')!;
    const main = document.querySelector("main")!;
    const shell = nav.parentElement!;
    const css = (el: Element) => getComputedStyle(el);
    const bg = (el: Element) => {
      // The first non-transparent background up the tree.
      for (let e: Element | null = el; e; e = e.parentElement) {
        const c = css(e).backgroundColor;
        if (c !== "rgba(0, 0, 0, 0)" && c !== "transparent") return c;
      }
      return "";
    };
    const box = main.getBoundingClientRect();
    return {
      navBorder: css(nav).borderRightWidth,
      navBg: bg(nav),
      shellBg: bg(shell),
      mainBg: bg(main),
      mainRadius: parseFloat(css(main).borderTopLeftRadius),
      mainBorder: css(main).borderTopWidth,
      inset: { top: box.top, right: innerWidth - box.right, bottom: innerHeight - box.bottom },
    };
  });
  // No line between the sidebar and the page: they share a background.
  expect(style.navBorder).toBe("0px");
  expect(style.navBg).toBe(style.shellBg);
  // The page sits in a rounded, lightly bordered panel, set in from the window's edges.
  expect(style.mainRadius).toBeGreaterThanOrEqual(8);
  expect(style.mainBorder).toBe("1px");
  expect(style.mainBg).not.toBe(style.shellBg);
  expect(style.inset.top).toBeGreaterThan(0);
  expect(style.inset.right).toBeGreaterThan(0);
  expect(style.inset.bottom).toBeGreaterThan(0);
});

test("menus and popovers fit inside the rounded panel, scrolling when they're long", async ({ page }) => {
  await page.setViewportSize({ width: 1100, height: 700 });
  await importCsv(page, "Fit", CSV);
  const tableId = page.url().match(/tbl_\w+/)![0];
  for (let i = 1; i <= 14; i++) {
    const res = await page.request.post(`/api/tables/${tableId}/views`, { data: { name: `View ${i}`, state: {} } });
    expect(res.ok(), await res.text()).toBe(true);
  }
  await page.reload();
  const main = await page.locator("main").boundingBox();
  const inside = async (name: string, box: { x: number; y: number; width: number; height: number } | null) => {
    expect(box, name).not.toBeNull();
    expect(box!.x + box!.width, `${name}: right edge`).toBeLessThanOrEqual(main!.x + main!.width);
    expect(box!.y + box!.height, `${name}: bottom edge`).toBeLessThanOrEqual(main!.y + main!.height);
  };

  // 14 saved views: the menu scrolls, and its last action can be reached.
  let opened = Date.now();
  await page.getByRole("button", { name: "Views", exact: true }).click();
  const menu = page.getByRole("menu", { name: "Saved views" });
  await expect(menu).toBeVisible();
  expect(Date.now() - opened, "click -> views menu").toBeLessThan(500);
  await inside("views menu", await menu.boundingBox());
  const last = menu.getByRole("menuitem").last();
  await last.scrollIntoViewIfNeeded();
  await inside("its last item", await last.boundingBox());
  await page.keyboard.press("Escape");

  // A narrow window: the Filters popover narrows to the panel rather than being cut off.
  opened = Date.now();
  await page.getByRole("button", { name: /^Filter/ }).click();
  const filters = page.getByRole("dialog", { name: "Filters" });
  await expect(filters).toBeVisible();
  expect(Date.now() - opened, "click -> filters").toBeLessThan(500);
  await inside("filters", await filters.boundingBox());
});

test("an AI column that asks first: new answers wait for review, and a re-run that finds nothing new changes nothing", async ({ page }) => {
  expect((await page.request.put("/api/settings", { data: { keys: { anthropic: "sk-ant-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Agents", CSV);
    const dialog = await addColumn(page, "AI research", "News");
    await dialog.getByLabel("Prompt").fill("News about {{Website}}");
    await dialog.getByLabel(/Remember what it found/).check();
    await dialog.getByLabel(/Ask before changing a value/).check();
    const added = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();

    // Nothing lands in the table until it is approved.
    const bar = page.getByRole("region", { name: "Changes to review" });
    await expect(bar).toContainText("3 changes to review", { timeout: 5000 });
    expect(Date.now() - added, "AI column added -> changes to review on screen").toBeLessThan(2000);
    await expect(cell(page, 1, 4)).toHaveText("to review");

    await bar.getByRole("button", { name: "Review" }).click();
    const review = page.getByRole("dialog", { name: "Review changes" });
    await expect(review.getByRole("listitem")).toHaveCount(3);
    const ada = review.getByRole("listitem", { name: "Ada · News" });
    await expect(ada).toContainText("Answer: News about https://www.acme.example/about");
    const approving = Date.now();
    await ada.getByRole("button", { name: "Approve" }).click();
    await expect(page.getByText("1 change approved.")).toBeVisible();
    expect(Date.now() - approving, "approve -> confirmed on screen").toBeLessThan(1500);
    await expect(cell(page, 1, 4)).toHaveText("Answer: News about https://www.acme.example/about");
    await review.getByRole("listitem", { name: "Grace · News" }).getByRole("button", { name: "Reject" }).click();
    await expect(review.getByRole("listitem")).toHaveCount(1);
    await review.getByRole("button", { name: "Approve all" }).click();
    await expect(review).toBeHidden();
    await expect(bar).toBeHidden();
    await expect(cell(page, 2, 4)).toHaveText("no result"); // rejected: Grace's cell stays empty
    await expect(cell(page, 3, 4)).toHaveText("Answer: News about initech.example");

    // A re-run sees what it found: nothing new keeps the approved answers, and Grace's rejected
    // answer isn't proposed again, so there's nothing to review.
    const tableId = new URL(page.url()).hash.replace("#/t/", "");
    const snap = await (await page.request.get(`/api/tables/${tableId}`)).json();
    const news = snap.columns.find((c: { name: string }) => c.name === "News").id;
    const runsOf = async (row: number) =>
      (await (await page.request.get(`/api/tables/${tableId}/rows/${snap.rows[row].id}/history?column=${news}`)).json()).runs.length;
    const before = [await runsOf(0), await runsOf(1)];
    await page.getByRole("button", { name: "News column menu" }).click();
    await page.getByRole("menuitem", { name: "Re-run every row" }).click();
    await expect.poll(async () => [await runsOf(0), await runsOf(1)], { timeout: 5000 }).toEqual([before[0]! + 1, before[1]! + 1]);
    await expect(cell(page, 1, 4)).toHaveText("Answer: News about https://www.acme.example/about");
    await expect(cell(page, 2, 4)).toHaveText("no result");
    await expect(cell(page, 3, 4)).toHaveText("Answer: News about initech.example");
    await expect(bar).toBeHidden();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { anthropic: null } } });
  }
});

test("find companies by buying signals with Apollo: the tools they use, the roles they're hiring, a recent round", async ({ page }) => {
  expect((await page.request.put("/api/settings", { data: { keys: { apollo: "e2e-apollo" } } })).ok()).toBe(true);
  try {
    await page.goto("/");
    await page.getByRole("button", { name: "Find people or companies" }).click();
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    await dialog.getByRole("radio", { name: "Companies" }).click();
    const signals = dialog.getByRole("group", { name: "Buying signals" });
    await signals.getByLabel("Uses", { exact: true }).fill("Salesforce");
    await signals.getByLabel("Hiring for").fill("SDR");
    await signals.getByLabel("Raised a round").selectOption({ label: "In the last 6 months" });
    const started = Date.now();
    await dialog.getByRole("button", { name: "Find companies" }).click();
    // Acme uses Salesforce, is hiring SDRs and raised 3 months ago. Initech uses Salesforce but isn't hiring SDRs,
    // and Umbrella is hiring SDRs but doesn't use Salesforce.
    await expect(page.getByRole("heading", { level: 1, name: /^Companies: using Salesforce, hiring SDR, funded since \d{4}-\d\d-\d\d$/ })).toBeVisible();
    expect(Date.now() - started, "find click -> new table on screen").toBeLessThan(2000);
    await expect(page.getByText("Found 1 company with Apollo · 1 credit.")).toBeVisible();
    await expect(page.getByText("1 row · 7 columns", { exact: true })).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Acme");

    // Only Apollo filters on these: picking another provider hides them.
    await page.getByRole("button", { name: "Find people or companies" }).click();
    await expect(dialog.getByRole("group", { name: "Buying signals" })).toBeVisible();
    await dialog.getByLabel("Search with").selectOption("pdl");
    await expect(dialog.getByRole("group", { name: "Buying signals" })).toHaveCount(0);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { apollo: null } } });
  }
});

test("find companies researching your product on G2, highest buyer intent first, at no credit cost", async ({ page }) => {
  // G2 here is the providers stand-in (fakes/fakeProviders.ts); fictional companies only.
  expect((await page.request.put("/api/settings", { data: { keys: { g2: "e2e-g2" } } })).ok()).toBe(true);
  try {
    await page.goto("/");
    await page.getByRole("button", { name: "Find people or companies" }).click();
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    // G2 finds companies only: picking it switches the search over.
    await dialog.getByLabel("Search with").selectOption("g2");
    await expect(dialog.getByRole("radio", { name: "Companies" })).toBeChecked();
    await expect(dialog).toContainText("Part of your G2 Buyer Intent plan: no credits per company.");
    const intent = dialog.getByRole("group", { name: "Buyer intent on G2" });
    await expect(dialog.getByLabel("Industry or keywords")).toHaveCount(0);

    await dialog.getByRole("button", { name: "Find companies" }).click();
    await expect(dialog).toContainText("Name your product on G2");
    // A G2 link works as well as the slug.
    await intent.getByLabel("Your product on G2").fill("https://www.g2.com/products/dust-crm/reviews");
    await intent.getByLabel("Lowest intent score").fill("70");
    const started = Date.now();
    await dialog.getByRole("button", { name: "Find companies" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Researching dust-crm on G2, intent 70+" })).toBeVisible();
    expect(Date.now() - started, "find click -> new table on screen").toBeLessThan(2000);
    await expect(page.getByText("Found 2 companies with G2.")).toBeVisible();
    await expect(page.getByRole("columnheader", { name: /Intent score/ })).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Acme");
    await expect(cell(page, 1, 2)).toHaveText("92");
    await expect(cell(page, 2, 0)).toHaveText("Umbrella");
  } finally {
    await page.request.put("/api/settings", { data: { keys: { g2: null } } });
  }
});

test("find who is behind a hashed email: PDL first, then Apollo, and a non-hash costs nothing", async ({ page }) => {
  // PDL and Apollo here are the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { pdl: "e2e-pdl", apollo: "e2e-apollo" } } })).ok()).toBe(true);
  try {
    const { createHash } = await import("node:crypto");
    const sha = (s: string) => createHash("sha256").update(s).digest("hex");
    const md5 = (s: string) => createHash("md5").update(s).digest("hex");
    const csv = ["Visitor,Hashed email", `1,${sha("jordan@acme.example")}`, `2,MD5:${md5("riley@umbrella.example").toUpperCase()}`, `3,${sha("nobody@nowhere.example")}`, "4,ada@acme.example"].join("\n");
    await importCsv(page, "Site visitors", csv);
    const dialog = await addColumn(page, "Enrichment", "Who");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("hashed_email");
    await expect(dialog.getByLabel("Email hash")).toHaveValue(/.+/); // found "Hashed email" by itself
    await dialog.getByLabel("Show in this column").selectOption("email");
    await expect(dialog.getByRole("listitem").filter({ hasText: "People Data Labs" })).toBeVisible();
    const added = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText("jordan@acme.example", { timeout: 5000 });
    await expect(cell(page, 2, 2)).toHaveText("riley@umbrella.example");
    expect(Date.now() - added, "column added -> hashes resolved on screen").toBeLessThan(2000);
    await expect(cell(page, 3, 2)).toHaveText("no result");
    await expect(cell(page, 4, 2)).toContainText("isn't an MD5 or SHA-256 email hash");

    // The rest of the answer is kept with the cell: name, title and company.
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    const found = panel.getByRole("region", { name: "Also found" });
    await expect(found).toContainText("First nameJordan");
    await expect(found).toContainText("Job titlevp sales");
    await expect(found).toContainText("Company domainacme.example");
  } finally {
    await page.request.put("/api/settings", { data: { keys: { pdl: null, apollo: null } } });
  }
});

test("Ask Dust works through Dust's tools and asks before merging; a declined step changes nothing", async ({ page }) => {
  await importCsv(page, "Agent leads", "Name,Email\nAda,ada@acme.example\nAda L,ada@acme.example\nGrace,grace@globex.example");
  await page.getByRole("button", { name: "Ask Dust" }).click();
  const chat = page.getByRole("complementary", { name: "Ask Dust" });
  const message = chat.getByRole("textbox", { name: "Message" });

  // Without a key it says how to add one.
  await message.fill("What tables do I have?");
  await message.press("Enter");
  await expect(chat.getByRole("alert")).toContainText("No Anthropic API key");

  expect((await page.request.put("/api/settings", { data: { keys: { anthropic: "sk-ant-e2e" } } })).ok()).toBe(true);
  try {
    await chat.getByRole("button", { name: "New chat" }).click();
    await message.fill("Merge the duplicate emails in this table");
    const asked = Date.now();
    await message.press("Enter");
    const approval = chat.getByRole("group", { name: "Approve: Merge duplicate rows" });
    await expect(approval).toContainText("table: Agent leads · columns: Email");
    expect(Date.now() - asked, "message -> approval asked on screen").toBeLessThan(2500);
    await expect(chat.getByText("Agent leads has 1 duplicate row by email.", { exact: false })).toBeVisible();
    await expect(page.getByRole("row")).toHaveCount(4);

    await approval.getByRole("button", { name: "Decline" }).click();
    await expect(chat.getByText("OK, I left the table as it was.")).toBeVisible();
    await expect(page.getByRole("row")).toHaveCount(4);

    await message.fill("Merge the duplicate emails in this table");
    await message.press("Enter");
    const again = chat.getByRole("group", { name: "Approve: Merge duplicate rows" }).last();
    await again.getByRole("button", { name: "Approve" }).click();
    const approved = Date.now();
    await expect(chat.getByText(/^Merged: 1 row removed/)).toBeVisible();
    await expect(page.getByRole("row")).toHaveCount(3);
    expect(Date.now() - approved, "approve -> merged rows on screen").toBeLessThan(2500);

    // Closing the panel keeps the chat.
    await chat.getByRole("button", { name: "Close Ask Dust" }).click();
    await expect(chat).toBeHidden();
    await page.getByRole("button", { name: "Ask Dust" }).click();
    await expect(chat.getByText(/^Merged: 1 row removed/)).toBeVisible();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { anthropic: null } } });
  }
});

test("a scheduled task runs Ask Dust on its own: a step it isn't allowed is refused, and allowed it runs", async ({ page }) => {
  await importCsv(page, "Inbound", "Name,Email\nAda,ada@acme.example\nAda L,ada@acme.example\nGrace,grace@globex.example");
  expect((await page.request.put("/api/settings", { data: { keys: { anthropic: "sk-ant-e2e" } } })).ok()).toBe(true);
  try {
    await page.getByRole("button", { name: "Ask Dust" }).click();
    await page.getByRole("complementary", { name: "Ask Dust" }).getByRole("button", { name: "Scheduled tasks" }).click();
    const dialog = page.getByRole("dialog", { name: "Scheduled tasks" });
    await dialog.getByRole("button", { name: "New task" }).click();
    const form = dialog.getByRole("group", { name: "New task" });
    await form.getByLabel("Task name").fill("Dedupe Inbound");
    await form.getByLabel("What should Ask Dust do?").fill('Merge duplicate emails in "Inbound".');
    await form.getByLabel("Repeat").selectOption("day");
    await form.getByLabel("Time").fill("07:30");
    await expect(form.getByLabel("Merge duplicate rows")).not.toBeChecked();
    await form.getByRole("button", { name: "Create task" }).click();
    const task = dialog.getByRole("group", { name: "Task: Dedupe Inbound" });
    await expect(task).toContainText(/Every day at 07:30 · next in \d+ (min|h)/);

    // Run now: merging needs a yes, which no one is there to give, so it is refused and reported.
    let started = Date.now();
    await task.getByRole("button", { name: "Run now" }).click();
    await expect(task).toContainText("Inbound has duplicate emails, but this task isn't allowed to merge them");
    expect(Date.now() - started, "run now -> its report on screen").toBeLessThan(3000);
    await task.getByRole("button", { name: /Last run/ }).click();
    await expect(task.getByRole("list", { name: "Run steps" })).toContainText("not allowed");
    await expect(task.getByRole("list", { name: "Run steps" })).toContainText("Merge duplicate rows");
    await expect(page.getByRole("row")).toHaveCount(4);

    // Allowed, the same task merges them.
    await task.getByRole("button", { name: "Edit Dedupe Inbound" }).click();
    const edit = dialog.getByRole("group", { name: "Edit task" });
    await edit.getByLabel("Merge duplicate rows").check();
    await edit.getByRole("button", { name: "Save task" }).click();
    started = Date.now();
    await task.getByRole("button", { name: "Run now" }).click();
    await expect(task).toContainText(/Merged: 1 row removed/);
    expect(Date.now() - started, "run now -> merged report on screen").toBeLessThan(3000);
    await dialog.getByRole("button", { name: "Close" }).last().click();
    await expect(page.getByRole("row")).toHaveCount(3);

    await page.getByRole("complementary", { name: "Ask Dust" }).getByRole("button", { name: "Scheduled tasks" }).click();
    await dialog.getByRole("button", { name: "Delete Dedupe Inbound" }).click();
    await expect(dialog).toContainText("No tasks yet.");
  } finally {
    await page.request.put("/api/settings", { data: { keys: { anthropic: null } } });
  }
});

test("verify emails with ZeroBounce, and an address it can't check is left for the next verifier", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: /Settings/ }).click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  await settings.getByLabel("ZeroBounce API key").fill("zb-test-key");
  await settings.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Settings saved.")).toBeVisible();

  await importCsv(page, "ZeroBounce", ["First name,Email", "Ada,ada@acme.example", "Hedy,hedy@globex.example", "Alan,alan@initech.example"].join("\n"));
  const dialog = await addColumn(page, "Enrichment", "Email check");
  await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
  await dialog.getByLabel("Show in this column").selectOption("status");
  await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
  // ZeroBounce is the first paid verifier, right after the free MX check; .example has no mail server, so skip MX here.
  await dialog.getByLabel("Use MX check").uncheck();
  await expect(dialog.getByLabel("Use ZeroBounce")).toBeChecked();
  const started = Date.now();
  await dialog.getByRole("button", { name: "Add column" }).click();

  await expect(cell(page, 1, 2)).toHaveText("valid");
  expect(Date.now() - started, "save -> first verified cell on screen").toBeLessThan(3000);
  await expect(cell(page, 2, 2)).toHaveText("accept_all");
  await cell(page, 3, 2).click();
  const panel = page.getByRole("complementary", { name: "Cell details" });
  await expect(panel.getByText("ZeroBounce").first()).toBeVisible();
  await panel.getByRole("button", { name: "Close details" }).click();

  // Clean up so other tests see no key.
  await page.getByRole("button", { name: /Settings/ }).click();
  const again = page.getByRole("dialog", { name: "Settings" });
  await again.locator("div").filter({ has: page.getByLabel("ZeroBounce API key") }).last().getByRole("button", { name: "Remove" }).click();
  await again.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Settings saved.")).toBeVisible();
  const meta = await (await page.request.get("/api/meta")).json();
  expect(meta.providers.find((p: { id: string }) => p.id === "zerobounce").keySource).toBeNull();
});

test("an automation posts a row to a webhook once, when an edit makes it match", async ({ page }) => {
  // The webhook here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  const providers = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 2}`;
  const seen = async () => ((await (await page.request.get(`${providers}/hooks.example/_seen`)).json()) as { text: string }[]).filter((p) => p.text.startsWith("Hot leads to Slack:"));
  await importCsv(page, "Hot leads", "Email,Name,Score\nada@acme.example,Ada,90\ngrace@globex.example,Grace,40\n");
  await page.getByRole("button", { name: "Automations" }).click();
  const dialog = page.getByRole("dialog", { name: "Automations" });
  await expect(dialog).toContainText("No automations yet.");
  await dialog.getByRole("button", { name: "New automation" }).click();
  await dialog.getByLabel("Automation name").fill("Hot leads to Slack");
  await dialog.getByRole("button", { name: "Add a condition" }).click();
  await dialog.getByLabel("Rule 1 column").selectOption({ label: "Score" });
  await dialog.getByLabel("Rule 1 test").selectOption("greater_than");
  await dialog.getByLabel("Rule 1 value").fill("70");
  await dialog.getByRole("radio", { name: "Post to a webhook" }).click();
  await dialog.getByLabel("Webhook URL").fill("https://hooks.example/services/dust");
  await dialog.getByRole("button", { name: "Create automation" }).click();
  const item = dialog.getByRole("listitem", { name: "Hot leads to Slack" });
  await expect(item).toContainText("When Score > 70 → Post to hooks.example");
  await expect(item).toContainText("Hasn't acted on a row yet.");
  const flow = dialog.getByRole("region", { name: "How rows flow" });
  await expect(flow.getByRole("group", { name: "Rows go out" })).toContainText('Hot leads to Slack: when Score > "70" → Post to hooks.example');
  await expect(flow.getByRole("group", { name: "Rows come in" })).toContainText("Imports and rows added by hand");
  await dialog.getByRole("button", { name: "Close" }).click();

  // Ada already matched, so only Grace goes, once she comes to match.
  await cell(page, 2, 2).dblclick();
  const edited = Date.now();
  await page.getByLabel("Edit Score").fill("85");
  await page.keyboard.press("Enter");
  await expect.poll(async () => (await seen()).length, { timeout: 3000 }).toBe(1);
  expect(Date.now() - edited, "edit -> webhook posted").toBeLessThan(1500);
  expect((await seen())[0]).toMatchObject({ text: "Hot leads to Slack: 1 row of Hot leads (grace@globex.example Grace)", rows: [{ values: { Score: "85" } }] });

  await page.getByRole("button", { name: "Automations" }).click();
  await expect(item).toContainText("Acted on 1 row. Last: Posted 1 row to hooks.example.");
  await item.getByRole("button", { name: "Log" }).click();
  await expect(item.getByRole("list", { name: "Automation log" })).toContainText("Posted 1 row to hooks.example.");
  await item.getByRole("button", { name: "Turn off" }).click();
  await expect(item).toContainText("Off");
});

test("LeadMagic finds the work emails Hunter missed, as the next step of the waterfall", async ({ page }) => {
  // LeadMagic here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { hunter: "hunter-e2e", leadmagic: "lm_e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "LeadMagic", ["First name,Last name,Domain", "Ada,Lovelace,acme.example", "Katherine,Johnson,umbrella.example", "Hedy,Lamarr,globex.example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Work email");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
    await dialog.getByLabel("Company domain").selectOption({ label: "Domain" });
    await expect(dialog.getByLabel("Use LeadMagic")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 2, 3)).toHaveText("katherine.johnson@umbrella.example");
    expect(Date.now() - started, "save -> LeadMagic's email on screen").toBeLessThan(3000);
    await expect(cell(page, 1, 3)).toHaveText("ada@acme.example");
    await cell(page, 2, 3).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("LeadMagic").first()).toBeVisible();
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { hunter: null, leadmagic: null } } });
  }
});

test("add a table's rows to a Mailshake campaign: people already in it or unsubscribed are left alone", async ({ page }) => {
  // Mailshake here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { mailshake: "e2e-mailshake" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Mailshake leads", "Email,First name,Last name,Company\nada@acme.example,Ada,Lovelace,Acme\ngrace@globex.example,Grace,Hopper,Globex\nalan@initech.example,Alan,Turing,Initech\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Add to a campaign" }).click();
    const dialog = page.getByRole("dialog", { name: "Add to a campaign" });
    await dialog.getByLabel("Sending tool").selectOption("mailshake");
    const campaign = dialog.getByLabel("Campaign");
    await expect(campaign.getByRole("option", { name: "Webinar invites (paused)" })).toBeAttached();
    // An archived campaign can't take recipients, so it isn't offered.
    await expect(campaign.getByRole("option", { name: /Last year/ })).toHaveCount(0);
    await campaign.selectOption({ label: "Founders in Austin (active)" });
    const pushed = Date.now();
    await dialog.getByRole("button", { name: "Add 3 rows" }).click();
    await expect(page.getByText(/^Added 1 lead to Mailshake's Founders in Austin campaign\. 1 was already in a campaign and left alone/)).toBeVisible();
    expect(Date.now() - pushed, "add click -> outcome on screen").toBeLessThan(2000);
  } finally {
    await page.request.put("/api/settings", { data: { keys: { mailshake: null } } });
  }
});

test("find people with Prospeo: its own place names, a credit a page, emails left for the waterfall", async ({ page }) => {
  // Prospeo here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { prospeo: "e2e-prospeo" } } })).ok()).toBe(true);
  try {
    await page.goto("/");
    await page.getByRole("button", { name: "Find people or companies" }).click();
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    await dialog.getByLabel("Search with").selectOption("prospeo");
    await expect(dialog).toContainText("1 Prospeo credit per page of up to 25 people");
    await dialog.getByLabel("Job titles").fill("VP Sales, Head of Sales");
    // Prospeo only takes its own place names: it says which one it doesn't know.
    await dialog.getByLabel("Locations").fill("Texas");
    await dialog.getByRole("button", { name: "Find people" }).click();
    await expect(dialog).toContainText("Prospeo: Invalid location(s) in include list: ['Texas']");
    // A place keeps its commas when places are separated with semicolons.
    await expect(dialog.getByLabel("Locations")).toHaveAttribute("placeholder", "Texas, United States; London, United Kingdom");
    await dialog.getByLabel("Locations").fill("Texas, United States; Austin, Texas, United States");
    const started = Date.now();
    await dialog.getByRole("button", { name: "Find people" }).click();
    await expect(page.getByRole("heading", { level: 1, name: /^People: VP Sales \+1/ })).toBeVisible();
    expect(Date.now() - started, "find click -> new table on screen").toBeLessThan(2000);
    await expect(page.getByText("Found 2 people with Prospeo · 1 credit.")).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Riley");
    await expect(cell(page, 1, 4)).toHaveText("acme.example");
    await expect(cell(page, 1, 5)).toHaveText("");
    await expect(cell(page, 2, 7)).toHaveText("Dallas, Texas, United States");
  } finally {
    await page.request.put("/api/settings", { data: { keys: { prospeo: null } } });
  }
});

test("find lookalike companies with Ocean.io: companies like the ones you name, 0.2 credits each", async ({ page }) => {
  // Ocean.io here is the providers stand-in (fakes/fakeProviders.ts); fictional companies only.
  expect((await page.request.put("/api/settings", { data: { keys: { ocean: "e2e-ocean" } } })).ok()).toBe(true);
  try {
    await page.goto("/");
    await page.getByRole("button", { name: "Find people or companies" }).click();
    const dialog = page.getByRole("dialog", { name: "Find people or companies" });
    // Ocean.io finds companies only: picking it switches to companies and hides what it can't filter on.
    await dialog.getByLabel("Search with").selectOption("ocean");
    await expect(dialog.getByRole("radio", { name: "Companies" })).toHaveAttribute("aria-checked", "true");
    await expect(dialog.getByRole("radio", { name: "People" })).toBeDisabled();
    await expect(dialog.getByLabel("Industry or keywords")).toHaveCount(0);
    await expect(dialog).toContainText("0.2 Ocean.io credits per company found");
    await dialog.getByLabel("Similar to (lookalikes)").fill("https://www.attio.example/, hubspot.example");
    await dialog.getByLabel("Countries").fill("United States");
    await dialog.getByRole("button", { name: "Find companies" }).click();
    await expect(dialog).toContainText("Ocean.io takes countries as two-letter codes, like us, de or gb.");
    await dialog.getByLabel("Countries").fill("us, gb");
    const started = Date.now();
    await dialog.getByRole("button", { name: "Find companies" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Companies like attio.example +1, us +1" })).toBeVisible();
    expect(Date.now() - started, "find click -> new table on screen").toBeLessThan(2000);
    await expect(page.getByText("Found 3 companies with Ocean.io (of 1,240 matches) · 0.6 credits.")).toBeVisible();
    await expect(cell(page, 1, 0)).toHaveText("Northwind Analytics");
    await expect(cell(page, 1, 1)).toHaveText("northwind.example");
    await expect(cell(page, 1, 3)).toHaveText("140");
    await expect(cell(page, 3, 6)).toHaveText("https://www.linkedin.com/company/fabrikam-example");
  } finally {
    await page.request.put("/api/settings", { data: { keys: { ocean: null } } });
  }
});

test("topic intent asks for the topic, and the prompt follows what you type", async ({ page }) => {
  await importCsv(page, "Intent", "Company,Website\nAcme,acme.example\nGlobex,globex.example\n");
  await page.getByRole("button", { name: "Add column" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: /^Signal/ }).click();
  await dialog.getByRole("listitem").filter({ hasText: "Topic intent" }).click();
  await expect(dialog.getByLabel("Column name")).toHaveValue("Topic intent");
  await expect(dialog.getByLabel("Re-run on a schedule")).toHaveValue("weekly");
  const prompt = dialog.getByLabel("Prompt");
  await expect(prompt).toHaveValue(/that \{\{Company\}\} \(\{\{Website\}\}\) is working on \[the topic\]:/);
  // No topic yet: saving says so instead of searching for nothing.
  await dialog.getByRole("button", { name: "Add column" }).click();
  await expect(dialog).toContainText("Name the topic to watch.");
  const typed = Date.now();
  await dialog.getByLabel("Topic", { exact: true }).fill("SOC 2 compliance");
  await expect(prompt).toHaveValue(/is working on SOC 2 compliance: job posts/);
  expect(Date.now() - typed, "topic typed -> prompt updated").toBeLessThan(500);
  // Another ready-made signal drops the topic field.
  await dialog.getByRole("button", { name: /^Signal/ }).click();
  await dialog.getByRole("listitem").filter({ hasText: "Social mentions" }).click();
  await expect(dialog.getByLabel("Topic", { exact: true })).toHaveCount(0);
  await expect(prompt).toHaveValue(/^Search LinkedIn, X \(Twitter\), Reddit, Hacker News/);
  await expect(dialog.getByLabel("Re-run on a schedule")).toHaveValue("daily");
});

test("verify emails with NeverBounce after ZeroBounce; what it can't check is left for the next verifier", async ({ page }) => {
  // NeverBounce here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { neverbounce: "nb-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "NeverBounce", ["First name,Email", "Ada,ada@acme.example", "Hedy,hedy@globex.example", "Alan,alan@initech.example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Email check");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
    await dialog.getByLabel("Show in this column").selectOption("status");
    await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
    await dialog.getByLabel("Use MX check").uncheck();
    await expect(dialog.getByLabel("Use NeverBounce")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText("valid");
    expect(Date.now() - started, "save -> first verified cell on screen").toBeLessThan(3000);
    await expect(cell(page, 2, 2)).toHaveText("accept_all");
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("NeverBounce").first()).toBeVisible();
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { neverbounce: null } } });
  }
});

test("verify emails with Bouncer: its score is the confidence, and a catch-all is flagged", async ({ page }) => {
  // Bouncer here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { bouncer: "bn-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Bouncer", ["First name,Email", "Ada,ada@acme.example", "Hedy,hedy@globex.example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Email check");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
    await dialog.getByLabel("Show in this column").selectOption("status");
    await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
    await dialog.getByLabel("Use MX check").uncheck();
    await expect(dialog.getByLabel("Use Bouncer")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText("valid");
    expect(Date.now() - started, "save -> first verified cell on screen").toBeLessThan(3000);
    await expect(cell(page, 2, 2)).toHaveText("accept_all");
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("Bouncer").first()).toBeVisible();
    await expect(panel).toContainText("confidence 97");
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { bouncer: null } } });
  }
});

test("verify emails with Kickbox: its Sendex score is the confidence, and a disposable address is flagged", async ({ page }) => {
  // Kickbox here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { kickbox: "kb-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Kickbox", ["First name,Email", "Ada,ada@acme.example", "Hedy,hedy@globex.example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Email check");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("verify_email");
    await dialog.getByLabel("Show in this column").selectOption("status");
    await dialog.getByLabel("Email", { exact: true }).selectOption({ label: "Email" });
    await dialog.getByLabel("Use MX check").uncheck();
    await expect(dialog.getByLabel("Use Kickbox")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText("valid");
    expect(Date.now() - started, "save -> first verified cell on screen").toBeLessThan(3000);
    await expect(cell(page, 2, 2)).toHaveText("disposable");
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("Kickbox").first()).toBeVisible();
    await expect(panel).toContainText("confidence 93");
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { kickbox: null } } });
  }
});

test("Enrow finds the work emails Hunter missed: it starts a search, then polls for the answer", async ({ page }) => {
  // Enrow here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { hunter: "hunter-e2e", enrow: "en_e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Enrow", ["First name,Last name,Domain", "Ada,Lovelace,acme.example", "Katherine,Johnson,umbrella.example", "Hedy,Lamarr,globex.example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Work email");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("work_email");
    await dialog.getByLabel("Company domain").selectOption({ label: "Domain" });
    await expect(dialog.getByLabel("Use Enrow")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 2, 3)).toHaveText("katherine.johnson@umbrella.example");
    // Enrow answers asynchronously, and Dust waits 2 s before its first poll.
    expect(Date.now() - started, "save -> Enrow's email on screen").toBeLessThan(4500);
    await expect(cell(page, 1, 3)).toHaveText("ada@acme.example");
    await cell(page, 2, 3).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("Enrow").first()).toBeVisible();
    await expect(panel).toContainText("1 credit");
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { hunter: null, enrow: null } } });
  }
});

test("RocketReach finds a mobile from a LinkedIn profile, polling until its lookup is complete", async ({ page }) => {
  // RocketReach here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { rocketreach: "rr_e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "RocketReach", ["First name,LinkedIn", "Ada,https://www.linkedin.com/in/ada-example", "Hedy,https://www.linkedin.com/in/hedy-example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Mobile");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("phone_number");
    await dialog.getByLabel("LinkedIn URL").selectOption({ label: "LinkedIn" });
    await expect(dialog.getByLabel("Use RocketReach")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText(/^\+1628555\d{4}$/);
    // The lookup comes back "searching", and Dust waits 2 s before checking its status.
    expect(Date.now() - started, "save -> RocketReach's mobile on screen").toBeLessThan(4500);
    await expect(cell(page, 2, 2)).toHaveText("no result");
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("RocketReach").first()).toBeVisible();
    await expect(panel).toContainText("confidence 90");
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { rocketreach: null } } });
  }
});

test("Datagma finds a mobile from a LinkedIn profile, mobile before work line, and a miss is free", async ({ page }) => {
  // Datagma here is the providers stand-in (fakes/fakeProviders.ts); fictional people only.
  expect((await page.request.put("/api/settings", { data: { keys: { datagma: "dg-e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Datagma", ["First name,LinkedIn", "Ada,https://www.linkedin.com/in/ada-example", "Hedy,https://www.linkedin.com/in/hedy-example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Mobile");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("phone_number");
    await dialog.getByLabel("LinkedIn URL").selectOption({ label: "LinkedIn" });
    await expect(dialog.getByLabel("Use Datagma")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText("+44 7700 900123");
    expect(Date.now() - started, "save -> Datagma's mobile on screen").toBeLessThan(3000);
    await expect(cell(page, 2, 2)).toHaveText("no result");
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("Datagma").first()).toBeVisible();
    await expect(panel).toContainText("30 credits");
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { datagma: null } } });
  }
});

test("Companies House finds a UK company's record by its exact name, never a near match", async ({ page }) => {
  // Companies House here is the providers stand-in (fakes/fakeProviders.ts); fictional companies only.
  expect((await page.request.put("/api/settings", { data: { keys: { companieshouse: "ch_e2e" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "UK accounts", ["Company,Website", "Acme Widgets Limited,acme.example", "Acme Holdings,acme-holdings.example"].join("\n"));
    const dialog = await addColumn(page, "Enrichment", "Directors");
    await dialog.getByLabel("Enrichment", { exact: true }).selectOption("uk_company");
    await dialog.getByLabel("Show in this column").selectOption("directors");
    // "Company" is guessed for the company name, never "Website".
    await expect(dialog.getByLabel("Company name")).toHaveValue(await dialog.getByLabel("Company name").locator("option", { hasText: /^Company$/ }).getAttribute("value") ?? "");
    await expect(dialog.getByLabel("Use Companies House")).toBeChecked();
    const started = Date.now();
    await dialog.getByRole("button", { name: "Add column" }).click();
    await expect(cell(page, 1, 2)).toHaveText("Ada Augusta Lovelace; Grace O'Neil-Smith");
    expect(Date.now() - started, "save -> the directors on screen").toBeLessThan(2000);
    // No "Acme Holdings" is registered: the search's near matches are no result, not a guess.
    await expect(cell(page, 2, 2)).toHaveText("no result");
    await cell(page, 1, 2).click();
    const panel = page.getByRole("complementary", { name: "Cell details" });
    await expect(panel.getByText("Companies House").first()).toBeVisible();
    await expect(panel).toContainText("confidence 90");
    await panel.getByRole("button", { name: "Close details" }).click();
  } finally {
    await page.request.put("/api/settings", { data: { keys: { companieshouse: null } } });
  }
});

test("push rows to Attio as people, push again to update them, and import them back", async ({ page, request }) => {
  // Attio here is the providers stand-in (fakes/fakeAttio.ts); fictional people only.
  const providers = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 2}`;
  expect((await request.put("/api/settings", { data: { keys: { attio: "attio-e2e-token" } } })).ok()).toBe(true);
  try {
    await importCsv(page, "Attio leads", "First name,Last name,Email,Job title\nAda,Lovelace,ada@acme.example,CTO\nGrace,Hopper,,Admiral\n");
    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Push to Attio" }).click();
    const dialog = page.getByRole("dialog", { name: "Push to Attio" });
    // Columns are matched to Attio attributes by name; a person's first and last name are offered on their own.
    await expect(dialog.getByLabel("Attio attribute for Email")).toHaveValue("email_addresses");
    await expect(dialog.getByLabel("Attio attribute for First name")).toHaveValue("first_name");
    await expect(dialog.getByLabel("Attio attribute for Job title")).toHaveValue("job_title");

    const started = Date.now();
    await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
    await expect(dialog.getByRole("status")).toHaveText("1 created, 1 skipped");
    expect(Date.now() - started, "push click -> result on screen").toBeLessThan(3000);
    await expect(dialog.getByRole("list", { name: "Rows not pushed" })).toContainText("no email");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("columnheader", { name: /Attio person ID/ })).toBeVisible();
    type Person = { values: { name: { full_name: string }[]; email_addresses: { email_address: string }[]; job_title: { value: string }[] } };
    const people = (await (await request.get(`${providers}/attio/debug/people`)).json()) as Person[];
    expect(people.map((p) => [p.values.name[0]!.full_name, p.values.email_addresses[0]!.email_address, p.values.job_title[0]!.value])).toEqual([["Ada Lovelace", "ada@acme.example", "CTO"]]);

    await page.getByRole("button", { name: "Send" }).click();
    await page.getByRole("menuitem", { name: "Push to Attio" }).click();
    await dialog.getByRole("button", { name: "Push all 2 rows" }).click();
    await expect(dialog.getByRole("status")).toHaveText("1 updated, 1 skipped");
    await dialog.getByRole("button", { name: "Done" }).click();

    // And back: Attio's people as a new table.
    await page.getByRole("button", { name: "Import from CRM" }).click();
    const imp = page.getByRole("dialog", { name: "Import from a CRM" });
    await imp.getByLabel("CRM", { exact: true }).selectOption("attio");
    await expect(imp.getByLabel("Table name")).toHaveValue("Attio people");
    const asked = Date.now();
    await imp.getByRole("button", { name: "Import", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Attio people" })).toBeVisible();
    await expect(page.getByRole("grid")).toContainText("ada@acme.example");
    expect(Date.now() - asked, "import click -> new table on screen").toBeLessThan(2000);
    await expect(page.getByRole("grid")).toContainText("Ada Lovelace");
    await expect(page.getByRole("grid")).toContainText("CTO");
  } finally {
    await request.put("/api/settings", { data: { keys: { attio: null } } });
  }
});

test("settings download a consistent backup of the whole database", async ({ page }) => {
  await importCsv(page, "Backed up", CSV);
  await page.getByRole("button", { name: /Settings/ }).click();
  const dialog = page.getByRole("dialog", { name: "Settings" });
  const started = Date.now();
  const download = page.waitForEvent("download");
  await dialog.getByRole("button", { name: "Download a backup" }).click();
  const file = await download;
  expect(Date.now() - started, "click -> backup downloaded").toBeLessThan(2000);
  expect(file.suggestedFilename()).toMatch(/^dust-backup-\d{8}-\d{6}\.db$/);
  const bytes = await (await file.createReadStream()).toArray().then((c) => Buffer.concat(c));
  expect(bytes.subarray(0, 16).toString("latin1")).toBe("SQLite format 3\u0000");
  expect(bytes.includes(Buffer.from("Backed up"))).toBe(true);
});

test("focus looks neutral: no accent outline on a clicked field or button, a grey ring from the keyboard", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: /Settings/ }).click();
  const dialog = page.getByRole("dialog", { name: "Settings" });
  const field = dialog.getByLabel("Hunter API key");
  const started = Date.now();
  await field.click();
  const style = (el: Element) => {
    const s = getComputedStyle(el);
    return { outline: s.outlineStyle === "none" ? "none" : s.outlineColor, shadow: s.boxShadow, border: s.borderColor };
  };
  const f = await field.evaluate(style);
  expect(Date.now() - started, "click -> focused").toBeLessThan(1000);
  expect(f.outline).toBe("none");
  expect(f.shadow).not.toBe("none");
  const accent = "rgb(183, 121, 31)";
  expect(JSON.stringify(f)).not.toContain(accent);
  // The keyboard still shows where focus is, in grey.
  await page.keyboard.press("Tab");
  const next = await page.evaluate(() => {
    const s = getComputedStyle(document.activeElement!);
    return { style: s.outlineStyle, color: s.outlineColor, shadow: s.boxShadow };
  });
  expect(next.style === "solid" || next.shadow !== "none").toBe(true);
  expect(JSON.stringify(next)).not.toContain(accent);
});
