// Push table rows to Salesforce as Leads, Contacts or Accounts.
//
// Auth: OAuth 2.0 client credentials. An admin creates an External Client App (Setup ->
// External Client Apps Manager), enables the client credentials flow with the `api` scope and
// picks a Run As user; Dust posts the consumer key and secret to <My Domain>/services/oauth2/token
// and gets { access_token, instance_url }. The response has no expiry, so a 401 means "log in
// again", once. (developer.salesforce.com: Agent API "Create a Salesforce App", Connect REST API
// quickstart; API versions: Spring '26 = v66.0, v68.0 newest supported in Winter '27.)
//
// Writes go through sObject Collections (POST/PATCH /composite/sobjects, up to 200 records,
// allOrNone false, one { id, success, errors[] } result per record, in order). The 200 limit and
// the per-record result shape are from the REST API guide's sObject Collections page, which
// refuses automated reads; the result shape matches the documented composite responses.
//
// Leads and Contacts are matched by Email (converted Leads are left alone: Salesforce won't
// update them). Accounts are matched by the record ID from the last push, else by Website domain.

import { getJson, pause } from "../providers/http.ts";
import { ProviderError } from "../providers/types.ts";
import { extractDomain } from "../template.ts";
import { CrmError, type CrmContext, type CrmProperty, type CrmRecord, type PushOutcome } from "./hubspot.ts";

export type SalesforceObject = "leads" | "contacts" | "accounts";
export const SALESFORCE_OBJECTS: SalesforceObject[] = ["leads", "contacts", "accounts"];
export const SOBJECT: Record<SalesforceObject, string> = { leads: "Lead", contacts: "Contact", accounts: "Account" };
/** sObject Collections limit. */
export const SALESFORCE_BATCH = 200;
export const SALESFORCE_VERSION = "v66.0";
const QUERY_CHUNK = 100;
const EMAIL = /^[^@\s]+@[^@\s]+\.[a-z0-9-]{2,}$/i;
const RECORD_ID = /^[a-zA-Z0-9]{15}(?:[a-zA-Z0-9]{3})?$/;
/** Errors that mean "the record we remembered is gone": match it again instead. */
const GONE = new Set(["ENTITY_IS_DELETED", "INVALID_CROSS_REFERENCE_KEY", "INVALID_ID_FIELD", "NOT_FOUND", "MALFORMED_ID"]);

export interface SalesforceCredentials {
  /** My Domain URL, e.g. https://acme.my.salesforce.com */
  domain: string;
  clientId: string;
  clientSecret: string;
}

export interface SalesforceContext extends Omit<CrmContext, "token" | "baseUrl"> {
  credentials: SalesforceCredentials;
  /** Kept between calls by the caller, so a push logs in once. */
  session: { token?: string; instanceUrl?: string };
  /** Tests only: skip the Salesforce-host check (a stand-in on localhost). */
  allowAnyHost?: boolean;
}

/** Salesforce's own hosts. The client secret and token are only ever sent to one of these. */
const SALESFORCE_HOST = /(^|\.)(salesforce\.com|force\.com|salesforce\.mil|sfcrmproducts\.cn)$/i;

/** Normalizes what people paste ("acme.my.salesforce.com/", "https://acme.lightning.force.com"). */
export function salesforceDomain(input: string, allowAnyHost = false): string {
  const raw = input.trim();
  let url: URL;
  try {
    url = new URL(/^https?:\/\//i.test(raw) ? raw : `https://${raw}`);
  } catch {
    throw new CrmError("Enter your Salesforce My Domain URL, like https://acme.my.salesforce.com", true);
  }
  if (allowAnyHost) return url.origin;
  if (url.protocol !== "https:" || !SALESFORCE_HOST.test(url.hostname)) {
    throw new CrmError("Enter your Salesforce My Domain URL, like https://acme.my.salesforce.com", true);
  }
  // The Lightning address people copy from the browser isn't where the API lives.
  const host = url.hostname.replace(/\.lightning\.force\.com$/i, ".my.salesforce.com");
  return `https://${host}`;
}

interface TokenBody {
  access_token?: string;
  instance_url?: string;
  error?: string;
  error_description?: string;
}

async function login(ctx: SalesforceContext): Promise<void> {
  const { domain, clientId, clientSecret } = ctx.credentials;
  if (!domain || !clientId || !clientSecret) throw new CrmError("Add the Salesforce My Domain URL, consumer key and consumer secret in Settings first.", true);
  const base = salesforceDomain(domain, ctx.allowAnyHost);
  const form = new URLSearchParams({ grant_type: "client_credentials", client_id: clientId, client_secret: clientSecret });
  let res: { status: number; body: TokenBody | null };
  try {
    res = await getJson<TokenBody>(
      ctx,
      `${base}/services/oauth2/token`,
      { method: "POST", headers: { "Content-Type": "application/x-www-form-urlencoded" }, body: form.toString() },
      [400, 401, 403, 404],
    );
  } catch (err) {
    throw new CrmError(`Salesforce login: ${err instanceof Error ? err.message : String(err)}`, true);
  }
  const b = res.body;
  if (res.status >= 400 || !b?.access_token || !b.instance_url) {
    const why = b?.error_description || b?.error || `HTTP ${res.status}`;
    if (b?.error === "invalid_client" || b?.error === "invalid_client_id") {
      throw new CrmError(`Salesforce rejected the consumer key or secret (${why}). Check them in Settings.`, true);
    }
    if (/client credentials/i.test(why) || /run.?as/i.test(why)) {
      throw new CrmError(`Salesforce: ${why}. In the External Client App's policies, turn on the client credentials flow and pick a Run As user.`, true);
    }
    if (res.status === 404) throw new CrmError("No Salesforce org at that My Domain URL. Check it in Settings.", true);
    throw new CrmError(`Salesforce login failed: ${why}`, true);
  }
  const instance = salesforceDomain(b.instance_url, ctx.allowAnyHost);
  ctx.session.token = b.access_token;
  ctx.session.instanceUrl = instance;
}

interface ApiError {
  message?: string;
  errorCode?: string;
  fields?: string[];
}
const firstError = (b: unknown): ApiError => (Array.isArray(b) ? ((b[0] as ApiError) ?? {}) : ((b as ApiError) ?? {}));

/** Calls the REST API: logs in when needed (again once on a 401), retries 429/5xx/timeouts. */
async function call<T>(ctx: SalesforceContext, method: string, path: string, payload?: unknown): Promise<{ status: number; body: T | null }> {
  let relogged = false;
  if (!ctx.session.token) await login(ctx);
  for (let attempt = 0; ; attempt++) {
    const url = path.startsWith("/services/") ? `${ctx.session.instanceUrl}${path}` : `${ctx.session.instanceUrl}/services/data/${SALESFORCE_VERSION}${path}`;
    const init: RequestInit = {
      method,
      headers: { Authorization: `Bearer ${ctx.session.token}`, Accept: "application/json", ...(payload ? { "Content-Type": "application/json" } : {}) },
      ...(payload ? { body: JSON.stringify(payload) } : {}),
    };
    let res: { status: number; body: T | null };
    try {
      res = await getJson<T>(ctx, url, init, [400, 401, 403, 404]);
    } catch (err) {
      if (err instanceof ProviderError && err.retryable && attempt < 3 && !ctx.signal?.aborted) {
        await pause(ctx, err.retryAfterMs ?? 1000 * 2 ** attempt);
        continue;
      }
      throw new CrmError(`Salesforce: ${err instanceof Error ? err.message : String(err)}`);
    }
    if (res.status === 401) {
      if (relogged) throw new CrmError("Salesforce keeps rejecting the session. Check the External Client App and its Run As user.", true);
      relogged = true;
      ctx.session.token = undefined;
      await login(ctx);
      continue;
    }
    if (res.status === 403) {
      const e = firstError(res.body);
      if (e.errorCode === "REQUEST_LIMIT_EXCEEDED") throw new CrmError("Your Salesforce org has used its API requests for the day. Try again later.", true);
      throw new CrmError(`Salesforce refused (${e.message || e.errorCode || "forbidden"}). The Run As user needs API access and permission to edit this object.`, true);
    }
    return res;
  }
}

interface DescribeBody {
  fields?: {
    name?: string;
    label?: string;
    type?: string;
    length?: number;
    createable?: boolean;
    updateable?: boolean;
    nillable?: boolean;
    defaultedOnCreate?: boolean;
    calculated?: boolean;
    autoNumber?: boolean;
  }[];
}

const SKIP_TYPES = new Set(["id", "address", "location", "base64", "anyType", "complexvalue", "encryptedstring"]);

/** Fields the Run As user can write, with what's needed to create a record. */
export async function salesforceFields(ctx: SalesforceContext, object: SalesforceObject): Promise<CrmProperty[]> {
  const { status, body } = await call<DescribeBody>(ctx, "GET", `/sobjects/${SOBJECT[object]}/describe`);
  if (status >= 400) throw new CrmError(`Salesforce: ${firstError(body).message || `HTTP ${status}`}`);
  return (body?.fields ?? [])
    .filter((f) => f.name && (f.createable || f.updateable) && !f.calculated && !f.autoNumber && !SKIP_TYPES.has(f.type ?? ""))
    .map((f) => ({
      name: f.name!,
      label: f.label || f.name!,
      type: f.type ?? "string",
      ...(f.length ? { maxLength: f.length } : {}),
      createable: f.createable === true,
      updateable: f.updateable === true,
      requiredOnCreate: f.createable === true && f.nillable === false && f.defaultedOnCreate !== true && f.type !== "boolean",
    }));
}

const NUMBER = (raw: string) => {
  const cleaned = raw.replace(/[\s,$€£¥%]/g, "");
  return /^[-+]?(\d+\.?\d*|\.\d+)(e[-+]?\d+)?$/i.test(cleaned) ? Number(cleaned) : null;
};

/** A cell value as Salesforce takes it for a field, or null to leave the field out. */
export function toSalesforceValue(field: Pick<CrmProperty, "type" | "maxLength">, raw: string): string | number | boolean | null {
  const v = raw.trim();
  if (!v) return null;
  switch (field.type) {
    case "boolean": {
      const s = v.toLowerCase();
      if (["true", "yes", "y", "1"].includes(s)) return true;
      if (["false", "no", "n", "0"].includes(s)) return false;
      return null;
    }
    case "int": {
      const n = NUMBER(v);
      return n === null ? null : Math.round(n);
    }
    case "double":
    case "currency":
    case "percent":
      return NUMBER(v);
    case "date": {
      const m = /^(\d{4}-\d{2}-\d{2})/.exec(v);
      return m ? m[1]! : null;
    }
    case "datetime": {
      if (/^\d{4}-\d{2}-\d{2}$/.test(v)) return `${v}T00:00:00.000Z`;
      const t = Date.parse(v);
      return Number.isNaN(t) ? null : new Date(t).toISOString();
    }
    case "email":
      return EMAIL.test(v) ? v.toLowerCase() : null;
    case "reference":
      return RECORD_ID.test(v) ? v : null;
    default:
      return field.maxLength ? v.slice(0, field.maxLength) : v;
  }
}

/** SOQL string literal. */
const soql = (s: string) => `'${s.replace(/\\/g, "\\\\").replace(/'/g, "\\'")}'`;
/** Inside LIKE, % and _ are wildcards too. */
const soqlLike = (s: string) => soql(s).replace(/%/g, "\\%").replace(/_/g, "\\_");

interface QueryBody {
  records?: { Id?: string; Email?: string | null; Website?: string | null }[];
  done?: boolean;
  nextRecordsUrl?: string;
}

async function query(ctx: SalesforceContext, q: string) {
  const out: NonNullable<QueryBody["records"]> = [];
  let path = `/query?q=${encodeURIComponent(q)}`;
  for (;;) {
    const { status, body } = await call<QueryBody>(ctx, "GET", path);
    if (status >= 400) throw new CrmError(`Salesforce: ${firstError(body).message || `HTTP ${status}`}`);
    out.push(...(body?.records ?? []));
    if (body?.done !== false || !body.nextRecordsUrl) return out;
    path = body.nextRecordsUrl;
  }
}

type Fields = Record<string, string | number | boolean>;
interface Result {
  id?: string;
  success?: boolean;
  errors?: { statusCode?: string; message?: string; fields?: string[] }[];
}

const describeErrors = (errors: Result["errors"]) =>
  (errors ?? [])
    .map((e) =>
      e.statusCode === "DUPLICATES_DETECTED"
        ? `Salesforce's duplicate rules blocked it: ${e.message ?? "duplicate"}`
        : `${e.message ?? e.statusCode ?? "error"}${e.fields?.length ? ` (${e.fields.join(", ")})` : ""}`,
    )
    .join("; ") || "Salesforce didn't say why";

export interface SalesforcePushOptions {
  /** From salesforceFields: which fields can be written on create and update, and which are required. */
  fields: CrmProperty[];
  onProgress?: (done: number) => void;
}

/** Pushes records; one outcome per record. Throws CrmError only when the whole push can't go on. */
export async function salesforcePush(ctx: SalesforceContext, object: SalesforceObject, records: CrmRecord[], opts: SalesforcePushOptions): Promise<PushOutcome[]> {
  const type = SOBJECT[object];
  const byName = new Map(opts.fields.map((f) => [f.name, f]));
  const required = opts.fields.filter((f) => f.requiredOnCreate);
  const outcomes = new Map<string, PushOutcome>();
  let done = 0;
  const progress = (n: number) => {
    done += n;
    opts.onProgress?.(done);
  };
  const finish = (o: PushOutcome) => outcomes.set(o.key, o);

  const writable = (props: CrmRecord["properties"], mode: "create" | "update") => {
    const out: Fields = {};
    for (const [k, v] of Object.entries(props)) {
      const f = byName.get(k);
      if (f && (mode === "create" ? f.createable !== false : f.updateable !== false)) out[k] = v;
    }
    return out;
  };

  const send = async (mode: "create" | "update", batch: { rec: CrmRecord; id?: string; fields: Fields }[]): Promise<{ rec: CrmRecord; codes: string[] }[]> => {
    const gone: { rec: CrmRecord; codes: string[] }[] = [];
    for (let i = 0; i < batch.length; i += SALESFORCE_BATCH) {
      const chunk = batch.slice(i, i + SALESFORCE_BATCH);
      const payload = {
        allOrNone: false,
        records: chunk.map((b) => ({ attributes: { type }, ...(mode === "update" ? { Id: b.id } : {}), ...b.fields })),
      };
      const { status, body } = await call<Result[] | ApiError[]>(ctx, mode === "create" ? "POST" : "PATCH", "/composite/sobjects", payload);
      if (status >= 400 || !Array.isArray(body) || body.length !== chunk.length) {
        const why = `Salesforce: ${firstError(body).message || `HTTP ${status}`}`;
        for (const b of chunk) finish({ key: b.rec.key, status: "failed", error: why });
        progress(chunk.length);
        continue;
      }
      chunk.forEach((b, j) => {
        const r = (body as Result[])[j]!;
        if (r.success && r.id) return finish({ key: b.rec.key, status: mode === "create" ? "created" : "updated", id: r.id });
        const codes = (r.errors ?? []).map((e) => e.statusCode ?? "");
        if (mode === "update" && b.rec.remoteId && codes.some((c) => GONE.has(c))) return gone.push({ rec: b.rec, codes });
        finish({ key: b.rec.key, status: "failed", error: describeErrors(r.errors) });
      });
      progress(chunk.length - gone.filter((g) => chunk.some((b) => b.rec === g.rec)).length);
    }
    return gone;
  };

  // 1. Rows pushed before: update the same record.
  const linked = records.filter((r) => r.remoteId && RECORD_ID.test(r.remoteId));
  const gone = await send(
    "update",
    linked.map((rec) => ({ rec, id: rec.remoteId!, fields: writable(rec.properties, "update") })),
  );
  // A remembered record that's gone gets matched again by its key.
  const rest = [...records.filter((r) => !linked.includes(r)), ...gone.map((g) => ({ ...g.rec, remoteId: undefined }))];

  // 2. Everyone else: find by Email (Website domain for Accounts), then update or create.
  const keyField = object === "accounts" ? "Website" : "Email";
  const keyOf = (r: CrmRecord): string | null => {
    const v = r.properties[keyField];
    if (typeof v !== "string") return null;
    if (object === "accounts") return extractDomain(v) || null;
    const e = v.trim().toLowerCase();
    return EMAIL.test(e) ? e : null;
  };
  const what = object === "accounts" ? "website" : "email";
  const keyed = new Map<string, CrmRecord>();
  for (const r of rest) {
    const k = keyOf(r);
    if (!k) finish({ key: r.key, status: "skipped", error: `no ${what}` });
    else if (keyed.has(k)) finish({ key: r.key, status: "skipped", error: `same ${what} as another row in this push` });
    else keyed.set(k, r);
  }
  progress(rest.length - keyed.size);

  const found = new Map<string, string>();
  const keys = [...keyed.keys()];
  const chunkSize = object === "accounts" ? 50 : QUERY_CHUNK;
  for (let i = 0; i < keys.length; i += chunkSize) {
    const part = keys.slice(i, i + chunkSize);
    const q =
      object === "accounts"
        ? `SELECT Id, Website FROM Account WHERE ${part.map((d) => `Website LIKE ${soqlLike(d).replace(/^'/, "'%").replace(/'$/, "%'")}`).join(" OR ")} ORDER BY CreatedDate ASC`
        : `SELECT Id, Email FROM ${type} WHERE ${object === "leads" ? "IsConverted = false AND " : ""}Email IN (${part.map(soql).join(", ")}) ORDER BY CreatedDate ASC`;
    for (const rec of await query(ctx, q)) {
      const k = object === "accounts" ? extractDomain(rec.Website ?? "") : (rec.Email ?? "").trim().toLowerCase();
      // The LIKE is loose (acme.example also matches notacme.example): keep exact domains only, oldest first.
      if (rec.Id && k && keyed.has(k) && !found.has(k)) found.set(k, rec.Id);
    }
  }

  const updates: { rec: CrmRecord; id: string; fields: Fields }[] = [];
  const creates: { rec: CrmRecord; fields: Fields }[] = [];
  for (const [k, rec] of keyed) {
    const id = found.get(k);
    if (id) {
      updates.push({ rec, id, fields: writable(rec.properties, "update") });
      continue;
    }
    const missing = required.filter((f) => rec.properties[f.name] === undefined);
    if (missing.length) {
      finish({ key: rec.key, status: "skipped", error: `no ${missing.map((f) => f.label).join(", ")} (needed to create a ${type})` });
      progress(1);
      continue;
    }
    creates.push({ rec, fields: writable(rec.properties, "create") });
  }
  await send("update", updates);
  await send("create", creates);

  return records.map((r) => outcomes.get(r.key) ?? { key: r.key, status: "failed", error: "not pushed" });
}
