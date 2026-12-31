import { expect, test, type Page } from "@playwright/test";

// Runs against its own Dust (see playwright.config.ts): once accounts exist, everyone signs in.
const TEAM = `http://127.0.0.1:${Number(process.env.E2E_PORT ?? 8799) + 6}`;
const TOKEN = "team-server-token";

async function signIn(page: Page, email: string, password: string) {
  const dialog = page.getByRole("dialog", { name: "Sign in to Dust" });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel("Email").fill(email);
  await dialog.getByLabel("Password").fill(password);
  const started = Date.now();
  await dialog.getByRole("button", { name: "Sign in" }).click();
  await expect(dialog).toBeHidden();
  // Hashing the password is slow on purpose; the whole sign-in still lands in under 2 seconds.
  expect(Date.now() - started, "sign in -> app on screen").toBeLessThan(2000);
}

test("team accounts: the first admin turns on sign-in, adds a viewer, and the viewer only reads", async ({ browser }) => {
  // Before any account: the server token opens it, as it always did.
  const admin = await browser.newPage({ baseURL: TEAM });
  await admin.goto("/");
  const gate = admin.getByRole("dialog", { name: "Access token required" });
  await gate.getByLabel("Token").fill(TOKEN);
  await gate.getByRole("button", { name: "Continue" }).click();
  await admin.getByRole("button", { name: "New table" }).click();
  await expect(admin.getByRole("heading", { level: 1, name: "Untitled table" })).toBeVisible();

  // The first account is an admin, and this browser signs in as it.
  await admin.getByRole("button", { name: "People", exact: true }).click();
  let people = admin.getByRole("dialog", { name: "People" });
  const first = people.getByRole("group", { name: "First admin" });
  await first.getByLabel("Email").fill("ada@acme.example");
  await first.getByLabel("Name").fill("Ada");
  await first.getByLabel("Password").fill("correct horse battery");
  await first.getByRole("button", { name: "Create admin and turn on sign-in" }).click();
  await expect(people.getByRole("list", { name: "People" })).toContainText("ada@acme.example");
  await expect(admin.getByRole("button", { name: "Ada · admin" })).toBeVisible();

  // Add a viewer.
  const add = people.getByRole("group", { name: "Add a person" });
  await add.getByLabel("Email").fill("alan@acme.example");
  await add.getByLabel("Name").fill("Alan");
  await add.getByLabel("Starting password").fill("a long enough password");
  await add.getByLabel("Role").selectOption("viewer");
  await expect(add).toContainText("Sees every table; changes nothing.");
  await add.getByRole("button", { name: "Add person" }).click();
  await expect(people.getByLabel("Role for alan@acme.example")).toHaveValue("viewer");
  // The last admin can't be demoted.
  await people.getByLabel("Role for ada@acme.example").selectOption("editor");
  await expect(people.getByText("Dust needs at least one admin: make someone else an admin first.")).toBeVisible();
  await expect(people.getByLabel("Role for ada@acme.example")).toHaveValue("admin");
  await people.getByRole("button", { name: "Done" }).click();

  // A fresh browser has to sign in now; a wrong password says so.
  const viewer = await browser.newPage({ baseURL: TEAM });
  await viewer.goto("/");
  const signin = viewer.getByRole("dialog", { name: "Sign in to Dust" });
  await signin.getByLabel("Email").fill("alan@acme.example");
  await signin.getByLabel("Password").fill("not the password");
  await signin.getByRole("button", { name: "Sign in" }).click();
  await expect(signin.getByText("Wrong email or password.")).toBeVisible();
  await signIn(viewer, "alan@acme.example", "a long enough password");

  // The viewer sees the table, but nothing that would change it.
  await viewer.getByRole("button", { name: "Untitled table" }).click();
  await expect(viewer.getByRole("heading", { level: 1, name: "Untitled table" })).toBeVisible();
  await expect(viewer.getByText("View only: ask an admin to make you an editor.")).toBeVisible();
  await expect(viewer.getByRole("button", { name: "New table", exact: true })).toHaveCount(0);
  await expect(viewer.getByRole("button", { name: "Column", exact: true })).toHaveCount(0);
  await expect(viewer.getByRole("button", { name: "Delete table" })).toHaveCount(0);
  await expect(viewer.getByRole("button", { name: "Add row" })).toHaveCount(0);
  await expect(viewer.getByRole("button", { name: "Add column" })).toHaveCount(0);
  await viewer.getByRole("button", { name: /Settings/ }).click();
  const settings = viewer.getByRole("dialog", { name: "Settings" });
  await expect(settings.getByRole("note")).toHaveText("Only an admin can change settings and API keys. Ask one to add the key you need.");
  await expect(settings.getByRole("button", { name: "Save" })).toBeDisabled();
  await settings.getByRole("button", { name: "Cancel" }).click();

  // And signs out.
  await viewer.getByRole("button", { name: "Alan · viewer" }).click();
  people = viewer.getByRole("dialog", { name: "People" });
  await expect(people).toContainText("Only an admin can add people or change roles.");
  await people.getByRole("button", { name: "Sign out" }).click();
  await expect(viewer.getByRole("dialog", { name: "Sign in to Dust" })).toBeVisible();
});

// Runs after the test above has turned accounts on (one worker, in file order).
test("single sign-on: someone at an allowed domain signs in through the provider and gets the default role", async ({ browser }) => {
  const page = await browser.newPage({ baseURL: TEAM });
  await page.goto("/");
  const signin = page.getByRole("dialog", { name: "Sign in to Dust" });
  await expect(signin.getByText("or with your email and password")).toBeVisible();
  const started = Date.now();
  await signin.getByRole("link", { name: "Sign in with Acme SSO" }).click();
  // Back from the provider: signed in, and the one-time code is gone from the address bar.
  await expect(page.getByRole("button", { name: "Grace Hopper · editor" })).toBeVisible();
  expect(Date.now() - started, "click -> provider -> signed in").toBeLessThan(2000);
  expect(page.url()).not.toContain("sso");
  await expect(page.getByRole("button", { name: "New table", exact: true })).toBeVisible();

  // An admin sees Grace in People, with her role, and could change it.
  const admin = await browser.newPage({ baseURL: TEAM });
  await admin.goto("/");
  await signIn(admin, "ada@acme.example", "correct horse battery");
  await admin.getByRole("button", { name: "Ada · admin" }).click();
  await expect(admin.getByRole("dialog", { name: "People" }).getByLabel("Role for grace@acme.example")).toHaveValue("editor");
});

test("SCIM: the identity provider adds someone and turns them off, and People shows it", async ({ browser, request }) => {
  const scim = (method: string, path: string, data?: unknown) =>
    request.fetch(`${TEAM}/scim/v2${path}`, { method, data, headers: { Authorization: "Bearer e2e-scim-token", "Content-Type": "application/scim+json" } });
  const started = Date.now();
  const created = await scim("POST", "/Users", {
    schemas: ["urn:ietf:params:scim:schemas:core:2.0:User"],
    userName: "katherine@acme.example",
    name: { givenName: "Katherine", familyName: "Johnson" },
    active: true,
  });
  expect(created.status()).toBe(201);
  const id = (await created.json()).id as string;
  const off = await scim("PATCH", `/Users/${id}`, { schemas: ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], Operations: [{ op: "Replace", path: "active", value: false }] });
  expect(off.status()).toBe(200);
  expect(Date.now() - started, "create and turn off over SCIM").toBeLessThan(1000);

  const admin = await browser.newPage({ baseURL: TEAM });
  await admin.goto("/");
  await signIn(admin, "ada@acme.example", "correct horse battery");
  await admin.getByRole("button", { name: "Ada · admin" }).click();
  const people = admin.getByRole("list", { name: "People" });
  await expect(people.getByRole("listitem").filter({ hasText: "katherine@acme.example" })).toContainText("turned off");
  await expect(people.getByRole("listitem").filter({ hasText: "Katherine Johnson" })).toHaveCount(1);
});

test("activity: an admin sees who changed what, including the identity provider", async ({ browser }) => {
  const admin = await browser.newPage({ baseURL: TEAM });
  await admin.goto("/");
  await signIn(admin, "ada@acme.example", "correct horse battery");
  const started = Date.now();
  await admin.getByRole("button", { name: "Ada · admin" }).click();
  const activity = admin.getByRole("region", { name: "Activity" });
  await expect(activity.getByRole("listitem").first()).toBeVisible({ timeout: 2000 });
  expect(Date.now() - started, "activity on screen").toBeLessThan(2000);
  await expect(activity.getByRole("listitem").filter({ hasText: "Turned off katherine@acme.example" })).toContainText("SCIM");
  await expect(activity.getByRole("listitem").filter({ hasText: "Signed in with single sign-on" }).first()).toContainText("grace@acme.example");
  await expect(activity.getByRole("listitem").filter({ hasText: "Wrong password" }).first()).toBeVisible();
});

test("per-table sharing: an admin keeps a table to one viewer; another editor doesn't see it, and Ask Dust is off for them", async ({ browser, request }) => {
  const login = await request.post(`${TEAM}/api/auth/login`, { data: { email: "ada@acme.example", password: "correct horse battery" } });
  const ada = { Authorization: `Bearer ${(await login.json()).token}` };
  await request.post(`${TEAM}/api/users`, { headers: ada, data: { email: "edsger@acme.example", name: "Edsger", role: "editor", password: "a long enough password" } });
  await request.post(`${TEAM}/api/tables`, { headers: ada, data: { name: "Board shortlist" } });

  const admin = await browser.newPage({ baseURL: TEAM });
  await admin.goto("/");
  await signIn(admin, "ada@acme.example", "correct horse battery");
  await admin.getByRole("button", { name: "Board shortlist" }).click();
  await admin.getByRole("button", { name: "Who can see this table" }).click();
  const share = admin.getByRole("dialog", { name: "Who can see Board shortlist" });
  await share.getByLabel("Only people I pick (and admins)").check();
  await share.getByLabel("Person to share with").selectOption({ label: "Alan (alan@acme.example)" });
  await share.getByRole("button", { name: "Add" }).click();
  await expect(share.getByLabel("Access for alan@acme.example")).toHaveValue("viewer");
  const started = Date.now();
  await share.getByRole("button", { name: "Save" }).click();
  await expect(share).toBeHidden();
  expect(Date.now() - started, "saving who can see a table").toBeLessThan(1000);

  const other = await browser.newPage({ baseURL: TEAM });
  await other.goto("/");
  await signIn(other, "edsger@acme.example", "a long enough password");
  await expect(other.getByRole("button", { name: "Edsger · editor" })).toBeVisible();
  await expect(other.getByRole("button", { name: "Board shortlist" })).toHaveCount(0);
  await expect(other.getByRole("button", { name: "Ask Dust" })).toHaveCount(0);

  const alan = await browser.newPage({ baseURL: TEAM });
  await alan.goto("/");
  await signIn(alan, "alan@acme.example", "a long enough password");
  await alan.getByRole("button", { name: "Board shortlist" }).click();
  await alan.getByRole("button", { name: "Who can see this table" }).click();
  await expect(alan.getByRole("dialog", { name: "Who can see Board shortlist" })).toContainText("Only Ada, you and admins can see it.");
});
