import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { defineConfig, devices } from "@playwright/test";
import { dustBin } from "../scripts/dust-bin.mjs";

// Runs against the *built* app (`pnpm build` first: the Go server binary and the web app), on a
// throwaway database.
const port = Number(process.env.E2E_PORT ?? 8799);
const hubspotPort = port - 1;
const salesforcePort = port - 3;
const anthropicPort = port - 5;
const googlePort = port - 7;
const snowflakePort = port + 4;
const providersPort = port + 2;
// A second Dust for team accounts: once it has users everyone signs in, which the main one must not need.
const teamPort = port + 6;
const db = join(mkdtempSync(join(tmpdir(), "dust-e2e-")), "e2e.db");
const teamDb = join(mkdtempSync(join(tmpdir(), "dust-e2e-team-")), "team.db");

export default defineConfig({
  testDir: "tests",
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never", outputFolder: "test-results/html" }]] : "list",
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: "retain-on-failure",
    viewport: { width: 1440, height: 900 },
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], viewport: { width: 1440, height: 900 } } }],
  webServer: [
    {
      // A stand-in HubSpot, so CRM pushes are tested without a real account.
      command: `node fakes/fakeHubspot.ts ${hubspotPort}`,
      url: `http://127.0.0.1:${hubspotPort}/health`,
      reuseExistingServer: false,
      timeout: 20_000,
    },
    {
      // A stand-in Salesforce org, for the same reason.
      command: `node fakes/fakeSalesforce.ts ${salesforcePort}`,
      url: `http://127.0.0.1:${salesforcePort}/health`,
      reuseExistingServer: false,
      timeout: 20_000,
    },
    {
      // A stand-in Claude. The server has no Anthropic key, so AI columns fail unless a test saves one.
      command: `node fakes/fakeAnthropic.ts ${anthropicPort}`,
      url: `http://127.0.0.1:${anthropicPort}/health`,
      reuseExistingServer: false,
      timeout: 20_000,
    },
    {
      // A stand-in Google, for Google Sheets import and export.
      command: `node fakes/fakeGoogle.ts ${googlePort}`,
      url: `http://127.0.0.1:${googlePort}/health`,
      reuseExistingServer: false,
      timeout: 20_000,
    },
    {
      // A stand-in Snowflake SQL API, for Export to Snowflake.
      command: `node fakes/fakeSnowflake.ts ${snowflakePort}`,
      url: `http://127.0.0.1:${snowflakePort}/health`,
      reuseExistingServer: false,
      timeout: 20_000,
    },
    {
      // A stand-in for every enrichment provider and outside API: no test ever reaches a real one.
      command: `node fakes/fakeProviders.ts ${providersPort}`,
      url: `http://127.0.0.1:${providersPort}/health`,
      reuseExistingServer: false,
      timeout: 20_000,
    },
    {
      command: JSON.stringify(dustBin),
      url: `http://127.0.0.1:${port}/api/health`,
      reuseExistingServer: false,
      timeout: 20_000,
      env: {
        PORT: String(port),
        HOST: "127.0.0.1",
        DUST_DB: db,
        DUST_TOKEN: "",
        HUBSPOT_ACCESS_TOKEN: "pat-na1-test",
        DUST_HUBSPOT_API_URL: `http://127.0.0.1:${hubspotPort}`,
        SALESFORCE_DOMAIN: "acme.my.salesforce.com",
        SALESFORCE_CLIENT_ID: "3MVG9test",
        SALESFORCE_CLIENT_SECRET: "test-secret",
        DUST_SALESFORCE_API_URL: `http://127.0.0.1:${salesforcePort}`,
        ANTHROPIC_BASE_URL: `http://127.0.0.1:${anthropicPort}`,
        DUST_GOOGLE_SHEETS_URL: `http://127.0.0.1:${googlePort}/sheets`,
        DUST_GOOGLE_DOCS_URL: `http://127.0.0.1:${googlePort}/docs`,
        DUST_BIGQUERY_URL: `http://127.0.0.1:${googlePort}/bigquery`,
        DUST_SNOWFLAKE_API_URL: `http://127.0.0.1:${snowflakePort}`,
        DUST_DATABRICKS_API_URL: `http://127.0.0.1:${providersPort}/databricks`,
        DUST_PIPEDRIVE_API_URL: `http://127.0.0.1:${providersPort}/pipedrive/api/v2`,
        DUST_ATTIO_API_URL: `http://127.0.0.1:${providersPort}/attio`,
        DUST_STANDIN_URL: `http://127.0.0.1:${providersPort}`,
        // Export to Postgres is tested only where a test database is given (CI starts one).
        ...(process.env.DUST_TEST_POSTGRES_URL ? { DUST_POSTGRES_URL: process.env.DUST_TEST_POSTGRES_URL } : {}),
      },
    },
    {
      command: JSON.stringify(dustBin),
      url: `http://127.0.0.1:${teamPort}/api/health`,
      reuseExistingServer: false,
      timeout: 20_000,
      env: {
        PORT: String(teamPort),
        HOST: "127.0.0.1",
        DUST_DB: teamDb,
        DUST_TOKEN: "team-server-token",
        // Single sign-on through the stand-in provider in fakes/fakeProviders.ts.
        DUST_OIDC_ISSUER: `http://127.0.0.1:${providersPort}/idp`,
        DUST_OIDC_CLIENT_ID: "dust-e2e",
        DUST_OIDC_CLIENT_SECRET: "e2e-secret",
        DUST_OIDC_NAME: "Acme SSO",
        DUST_OIDC_ALLOWED_DOMAINS: "acme.example",
        DUST_OIDC_DEFAULT_ROLE: "editor",
        DUST_SCIM_TOKEN: "e2e-scim-token",
      },
    },
  ],
});
