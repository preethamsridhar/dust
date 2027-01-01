import { snowflakeGrantSQL, snowflakeUser } from "../lib/sfexport.ts";
import { ExternalLink } from "./icons.tsx";
import { useState } from "react";
import { api, downloadBackup, type Meta } from "../lib/api.ts";
import { OUTREACH_RETURN_KEY } from "../lib/outreach.ts";
import { Badge, Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

const sourceBadge = (s: string | null) =>
  s === "free" ? <Badge tone="green">free, no key</Badge> : s === "settings" ? <Badge tone="blue">saved here</Badge> : s === "env" ? <Badge tone="blue">from server env</Badge> : <Badge>not set</Badge>;

export function SettingsDialog({ meta, onClose, onSaved, readOnly = false }: { meta: Meta; onClose: () => void; onSaved: () => void; readOnly?: boolean }) {
  const [keys, setKeys] = useState<Record<string, string>>({});
  const [clear, setClear] = useState<Set<string>>(new Set());
  const [model, setModel] = useState(meta.ai.model);
  const [webhook, setWebhook] = useState("");
  const [clearWebhook, setClearWebhook] = useState(false);
  const sfInfo = meta.crm?.find((c) => c.id === "salesforce");
  const [sfDomain, setSfDomain] = useState(sfInfo?.domain ?? "");
  const [sfClientId, setSfClientId] = useState(sfInfo?.clientId ?? "");
  const orInfo = meta.sending?.find((t) => t.oauth);
  const [orClientId, setOrClientId] = useState(orInfo?.clientId ?? "");
  const [connecting, setConnecting] = useState(false);
  const redirectUri = `${location.origin}/api/oauth/outreach/callback`;
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const persist = async () => {
    const patch: Record<string, string | null> = {};
    for (const [id, v] of Object.entries(keys)) if (v.trim()) patch[id] = v.trim();
    for (const id of clear) patch[id] = null;
    await api.updateSettings({
      keys: patch,
      aiModel: model.trim() === meta.ai.model ? undefined : model.trim() || null,
      signalWebhook: webhook.trim() ? webhook.trim() : clearWebhook ? null : undefined,
      salesforce: {
        domain: sfDomain.trim() === (sfInfo?.domain ?? "") ? undefined : sfDomain.trim() || null,
        clientId: sfClientId.trim() === (sfInfo?.clientId ?? "") ? undefined : sfClientId.trim() || null,
      },
      outreach: { clientId: orClientId.trim() === (orInfo?.clientId ?? "") ? undefined : orClientId.trim() || null },
    });
  };

  // Saves what was typed, then goes to Outreach to sign in; it sends the browser back here.
  const connectOutreach = async () => {
    setConnecting(true);
    setError("");
    try {
      await persist();
      const { url } = await api.outreachStart();
      sessionStorage.setItem(OUTREACH_RETURN_KEY, location.hash);
      location.assign(url);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setConnecting(false);
    }
  };
  const disconnectOutreach = async () => {
    setConnecting(true);
    setError("");
    try {
      await api.outreachDisconnect();
      onSaved();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setConnecting(false);
    }
  };

  const save = async () => {
    setSaving(true);
    setError("");
    try {
      await persist();
      onSaved();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setSaving(false);
    }
  };
  const keyRow = (
    id: string,
    label: string,
    source: string | null,
    envName: string | null,
    signup?: string | null,
    description?: string,
    keyLabel = "API key",
    extra?: React.ReactNode,
    linkText = "get a key",
    /** False for a value with nothing secret in it, shown as typed. */
    secret = true,
  ) => (
    <div key={id} className="mb-3 rounded-lg border border-stone-200 p-3">
      <div className="mb-1 flex items-center gap-2">
        <span className="text-sm font-medium">{label}</span>
        {sourceBadge(clear.has(id) ? null : source)}
        {signup && (
          <a href={signup} target="_blank" rel="noreferrer" className="ml-auto inline-flex items-center gap-1 text-xs text-stone-500 hover:text-stone-800">
            {linkText} <ExternalLink size={11} />
          </a>
        )}
      </div>
      {description && <p className="mb-2 text-xs text-stone-500">{description}</p>}
      <div className="flex gap-2">
        <input
          type={secret ? "password" : "text"}
          autoComplete="off"
          spellCheck={false}
          aria-label={`${label} ${keyLabel}`}
          className={inputClass}
          placeholder={source === "settings" ? (secret ? "•••••••• (saved, type to replace)" : "(saved, type to replace)") : envName ? `or set ${envName} on the server` : "API key"}
          value={keys[id] ?? ""}
          onChange={(e) => setKeys({ ...keys, [id]: e.target.value })}
        />
        {source === "settings" && (
          <Button
            size="sm"
            variant="ghost"
            className="h-8"
            onClick={() => setClear(new Set(clear.has(id) ? [...clear].filter((x) => x !== id) : [...clear, id]))}
          >
            {clear.has(id) ? "Keep" : "Remove"}
          </Button>
        )}
      </div>
      {extra}
    </div>
  );

  return (
    <Dialog
      wide
      title="Settings"
      onClose={onClose}
      footer={
        <>
          {!readOnly && (
            <Button className="mr-auto" onClick={() => downloadBackup().catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)))} title="A consistent copy of the whole database: every table, setting and saved key. Keep it somewhere safe.">
              Download a backup
            </Button>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={save} disabled={saving || readOnly}>
            Save
          </Button>
        </>
      }
    >
      {readOnly && (
        <p role="note" className="mb-3 rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-900">
          Only an admin can change settings and API keys. Ask one to add the key you need.
        </p>
      )}
      <ErrorText>{error}</ErrorText>
      <p className="mb-4 text-sm text-stone-600">
        Bring your own keys. They stay on this server and are only sent to the provider they belong to. Saved keys are stored in the local database; keys set as environment variables never are.
      </p>
      <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">Data providers</h3>
      {meta.providers.filter((p) => p.needsKey).map((p) => keyRow(p.id, p.name, p.keySource, p.keyEnv, p.signupUrl, p.description))}
      <p className="mb-4 text-xs text-stone-500">
        Free sources (no key): {meta.providers.filter((p) => !p.needsKey).map((p) => p.name).join(", ")}.
      </p>
      {(meta.search ?? []).length > 0 && (
        <>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">Find (search only)</h3>
          {(meta.search ?? []).map((s) => keyRow(s.id, s.name, s.keySource, s.keyEnv, s.signupUrl, s.description))}
        </>
      )}
      <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">AI research</h3>
      {keyRow("anthropic", "Anthropic", meta.ai.keySource, "ANTHROPIC_API_KEY", "https://platform.claude.com/", "Used by AI research columns.")}
      <Field label="Default model" hint="Each AI column can override this.">
        <input className={inputClass} value={model} onChange={(e) => setModel(e.target.value)} />
      </Field>
      <h3 className="mt-5 mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">CRM</h3>
      {(meta.crm ?? []).map((c) =>
        c.id === "hubspot"
          ? keyRow(c.id, c.name, c.keySource, c.keyEnv, c.signupUrl, `${c.description} Use a service key (Development → Keys → Service keys).`)
          : c.id === "pipedrive"
          ? keyRow(c.id, c.name, c.keySource, c.keyEnv, c.signupUrl, `${c.description} Use your personal API token (Personal preferences → API).`, "API token")
          : c.id === "attio"
          ? keyRow(c.id, c.name, c.keySource, c.keyEnv, c.signupUrl, `${c.description} Use an access token with record read-write and object configuration read scopes (Workspace settings → Developers).`, "Access token")
          : keyRow(
              c.id,
              c.name,
              c.secretSource ?? null,
              c.keyEnv,
              c.signupUrl,
              `${c.description} Create an External Client App with the client credentials flow and a Run As user; paste its consumer secret here.`,
              "consumer secret",
              <div className="mt-2 grid grid-cols-2 gap-2">
                <input
                  className={inputClass}
                  aria-label="Salesforce My Domain URL"
                  placeholder="https://acme.my.salesforce.com"
                  value={sfDomain}
                  onChange={(e) => setSfDomain(e.target.value)}
                />
                <input
                  className={inputClass}
                  aria-label="Salesforce consumer key"
                  placeholder="Consumer key"
                  autoComplete="off"
                  value={sfClientId}
                  onChange={(e) => setSfClientId(e.target.value)}
                />
              </div>,
            ),
      )}
      <h3 className="mt-5 mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">Sending tools</h3>
      {(meta.sending ?? []).map((t) =>
        t.sharedKey ? (
          <p key={t.id} className="mb-3 text-xs text-stone-500">
            <span className="font-medium text-stone-700">{t.name}</span>: {t.description} Uses the {t.name} key above.
          </p>
        ) : t.id === "googleads" ? (
          keyRow(t.id, t.name, t.keySource, t.keyEnv, t.signupUrl, `${t.description}${meta.google?.email ? ` The service account: ${meta.google.email}.` : ""} Send → Add to a campaign.`, "account id", undefined, "set it up", false)
        ) : !t.oauth
          ? keyRow(t.id, t.name, t.keySource, t.keyEnv, t.signupUrl, `${t.description} Send → Add to a campaign.`)
          : keyRow(
              t.id,
              t.name,
              t.secretSource ?? null,
              t.keyEnv,
              t.signupUrl,
              `${t.description} Register an app in Outreach's developer portal with the redirect URI below, paste its client ID and secret, then connect and sign in.`,
              "client secret",
              <>
                <input
                  className={`${inputClass} mt-2`}
                  aria-label="Outreach client ID"
                  placeholder="Client ID (or set OUTREACH_CLIENT_ID on the server)"
                  autoComplete="off"
                  value={orClientId}
                  onChange={(e) => setOrClientId(e.target.value)}
                />
                <p className="mt-2 text-xs text-stone-500">
                  Redirect URI: <code className="select-all break-all">{redirectUri}</code>
                </p>
                <div className="mt-2 flex items-center gap-2">
                  {t.connected ? (
                    <>
                      <Badge tone="green">connected{t.connectedAt ? ` since ${new Date(t.connectedAt).toLocaleDateString("en", { day: "numeric", month: "short" })}` : ""}</Badge>
                      <Button size="sm" variant="ghost" className="ml-auto" disabled={connecting} onClick={() => void disconnectOutreach()}>
                        Disconnect
                      </Button>
                    </>
                  ) : (
                    <>
                      <Badge>not connected</Badge>
                      <Button
                        size="sm"
                        className="ml-auto"
                        disabled={connecting || !orClientId.trim() || (!(keys[t.id] ?? "").trim() && (!t.secretSource || clear.has(t.id)))}
                        onClick={() => void connectOutreach()}
                      >
                        {connecting ? "Connecting…" : "Connect Outreach"}
                      </Button>
                    </>
                  )}
                </div>
              </>,
              "register an app",
            ),
      )}
      <h3 className="mt-5 mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">Export</h3>
      {keyRow(
        "postgres",
        "Postgres",
        meta.postgres?.source ?? null,
        "DUST_POSTGRES_URL",
        null,
        `Send → Export to Postgres copies a table here. Paste a connection URL such as postgres://user:password@host:5432/database; only the user, host and database are shown again.${meta.postgres?.target ? ` Now: ${meta.postgres.target}.` : ""}`,
        "connection URL",
      )}
      {keyRow(
        "google",
        "Google Sheets",
        meta.google?.source ?? null,
        "DUST_GOOGLE_SERVICE_ACCOUNT",
        "https://console.cloud.google.com/iam-admin/serviceaccounts",
        `Send → Export to Google Sheets writes a table into a sheet shared with this service account (enable the Google Sheets API on its project, add a JSON key, paste the whole file here). It also reads private sheets on import, and exports tables to BigQuery (give it the BigQuery Data Editor and Job User roles).${meta.google?.email ? ` Share sheets with: ${meta.google.email}.` : ""}`,
        "JSON key",
      )}
      {keyRow(
        "snowflake",
        "Snowflake",
        meta.snowflake?.source ?? null,
        "DUST_SNOWFLAKE_URL",
        "https://docs.snowflake.com/en/user-guide/key-pair-auth",
        `Send → Export to Snowflake copies a table here. Paste snowflake://USER@ACCOUNT/DATABASE?warehouse=WAREHOUSE (role= is optional); Dust signs in with the private key below, never a password.${meta.snowflake?.target ? ` Now: ${meta.snowflake.target}.` : ""}`,
        "connection",
        undefined,
        "set up key-pair sign-in",
        false,
      )}
      {keyRow(
        "snowflake_key",
        "Snowflake private key",
        meta.snowflake?.keySource ?? null,
        "DUST_SNOWFLAKE_PRIVATE_KEY",
        null,
        "An unencrypted RSA key in PEM (openssl genrsa 2048 | openssl pkcs8 -topk8 -inform PEM -out rsa_key.p8 -nocrypt). Only its public half is shown again.",
        "PEM",
        meta.snowflake?.publicKey ? (
          <div className="mt-2 text-xs text-stone-500">
            Give the user the public key (as an admin, once):
            <code className="mt-1 block select-all break-all rounded bg-stone-100 px-2 py-1 text-stone-800">
              {snowflakeGrantSQL(snowflakeUser(meta.snowflake.target), meta.snowflake.publicKey)}
            </code>
            <span className="mt-1 block">Fingerprint: {meta.snowflake.fingerprint} (DESC USER shows it as RSA_PUBLIC_KEY_FP)</span>
          </div>
        ) : undefined,
      )}
      {keyRow(
        "databricks",
        "Databricks",
        meta.databricks?.source ?? null,
        "DUST_DATABRICKS_URL",
        "https://docs.databricks.com/aws/en/integrations/compute-details",
        `Send → Export to Databricks copies a table into a Delta table through a SQL warehouse. Paste the warehouse's Server hostname and HTTP path as https://HOST/sql/1.0/warehouses/ID, with ?catalog=NAME for where tables go.${meta.databricks?.target ? ` Now: ${meta.databricks.target}.` : ""}`,
        "connection",
        undefined,
        "find the HTTP path",
        false,
      )}
      {keyRow(
        "databricks_token",
        "Databricks access token",
        meta.databricks?.tokenSource ?? null,
        "DUST_DATABRICKS_TOKEN",
        "https://docs.databricks.com/aws/en/dev-tools/auth/pat",
        "A personal access token (or a service principal's) whose user has CAN USE on the warehouse, USE CATALOG on the catalog and CREATE SCHEMA on it, or CREATE TABLE on the schema.",
        "PAT",
        undefined,
        "make a token",
      )}
      <h3 className="mt-5 mb-2 text-xs font-semibold uppercase tracking-wide text-stone-500">Signals</h3>
      <div className="mb-3 rounded-lg border border-stone-200 p-3">
        <div className="mb-1 flex items-center gap-2">
          <span className="text-sm font-medium">Signal webhook</span>
          {clearWebhook || !meta.signalWebhook ? (
            <Badge>not set</Badge>
          ) : (
            <Badge tone="blue">{meta.signalWebhookSource === "env" ? "from server env" : "saved here"}: {meta.signalWebhook}</Badge>
          )}
          {meta.signalWebhookSource === "settings" && !clearWebhook && (
            <button className="ml-auto text-xs text-stone-500 hover:text-red-700" onClick={() => setClearWebhook(true)}>
              Remove
            </button>
          )}
        </div>
        <p className="mb-2 text-xs text-stone-500">
          Every signal is POSTed here as JSON with a <code>text</code> line, so a Slack incoming webhook works as is (Zapier, Make and n8n too). Only the host is shown again.
          Or set DUST_SIGNAL_WEBHOOK on the server.
        </p>
        <input
          className={inputClass}
          aria-label="Signal webhook URL"
          placeholder={meta.signalWebhook ? "Paste a new URL to replace it" : "https://hooks.slack.com/services/…"}
          value={webhook}
          onChange={(e) => setWebhook(e.target.value)}
        />
      </div>
    </Dialog>
  );
}
