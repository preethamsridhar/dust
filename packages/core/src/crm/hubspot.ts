// Push table rows to HubSpot as contacts or companies.
// Docs: developers.hubspot.com/docs/api-reference/latest/crm (objects/contacts/batch/upsert,
// objects/companies/batch/{create,update}, companies/search, properties/get-properties),
// /docs/api-reference/error-handling, and authentication/account-service-keys.
//
// Contacts are upserted by email, HubSpot's identity for a contact. Companies are matched by
// domain: a company Dust pushed before is updated by its record ID; otherwise Dust searches
// for the domain and updates the match or creates a new company.

import { getJson, pause } from "../providers/http.ts";
import { ProviderError, type ProviderContext } from "../providers/types.ts";
import { extractDomain } from "../template.ts";

export type CrmObject = "contacts" | "companies";
export const CRM_OBJECTS: CrmObject[] = ["contacts", "companies"];

export interface CrmContext extends Pick<ProviderContext, "fetch" | "signal" | "timeoutMs" | "sleep"> {
  token: string;
  /** Override for tests and proxies; defaults to HubSpot's API. */
  baseUrl?: string;
}

export interface CrmProperty {
  name: string;
  label: string;
  /** The CRM's type (HubSpot: string, number, bool, date…; Salesforce: string, email, int, double…). */
  type: string;
  /** Salesforce: longest text the field takes. */
  maxLength?: number;
  /** Salesforce: whether a create / an update may set it (HubSpot lists only writable ones). */
  createable?: boolean;
  updateable?: boolean;
  /** Salesforce: a new record can't be made without it. */
  requiredOnCreate?: boolean;
}

export interface CrmRecord {
  /** Our row id; comes back on the outcome. */
  key: string;
  /** HubSpot takes text; Salesforce takes typed values. */
  properties: Record<string, string | number | boolean>;
  /** The HubSpot record this row was pushed to before, if any. */
  remoteId?: string;
}

export interface PushOutcome {
  key: string;
  status: "created" | "updated" | "failed" | "skipped";
  id?: string;
  error?: string;
}

/** HubSpot's limit for batch endpoints. */
export const HUBSPOT_BATCH = 100;
const VERSION = "2026-09";
const MAX_STRING = 65_536;
const EMAIL = /^[^@\s]+@[^@\s]+\.[a-z0-9-]{2,}$/i;

/** A failure that ends the whole push (bad token, missing scope). */
export class CrmError extends Error {
  constructor(
    message: string,
    readonly fatal = false,
  ) {
    super(message);
    this.name = "CrmError";
  }
}

interface ErrorBody {
  message?: string;
  category?: string;
  errors?: { message?: string }[];
}

const messageOf = (b: unknown, fallback: string) => {
  const e = b as ErrorBody | null;
  return e?.errors?.[0]?.message || e?.message || fallback;
};

async function call<T>(ctx: CrmContext, method: string, path: string, payload?: unknown): Promise<{ status: number; body: T | null }> {
  const url = `${ctx.baseUrl ?? "https://api.hubapi.com"}${path}`;
  const init: RequestInit = {
    method,
    headers: { Authorization: `Bearer ${ctx.token}`, ...(payload ? { "Content-Type": "application/json" } : {}) },
    ...(payload ? { body: JSON.stringify(payload) } : {}),
  };
  for (let attempt = 0; ; attempt++) {
    let res: { status: number; body: T | null };
    try {
      res = await getJson<T>(ctx, url, init, [400, 401, 403, 404, 409, 423]);
    } catch (err) {
      // 429, 5xx and timeouts: wait (as told, or 1 s, 2 s, 4 s) and try again.
      if (err instanceof ProviderError && err.retryable && attempt < 3 && !ctx.signal?.aborted) {
        await pause(ctx, err.retryAfterMs ?? 1000 * 2 ** attempt);
        continue;
      }
      throw new CrmError(`HubSpot: ${err instanceof Error ? err.message : String(err)}`);
    }
    if (res.status === 401) throw new CrmError("HubSpot rejected the token. Check the HubSpot key in Settings.", true);
    if (res.status === 403) {
      throw new CrmError(
        `The HubSpot key is missing a scope (${messageOf(res.body, "forbidden")}). It needs crm.objects.contacts.write, ` +
          "crm.objects.companies.write and crm.schemas.contacts.read / crm.schemas.companies.read.",
        true,
      );
    }
    // 423: HubSpot is busy with a large upsert; it asks for at least 2 s.
    if (res.status === 423 && attempt < 3) {
      await pause(ctx, 2000);
      continue;
    }
    return res;
  }
}

interface PropertyBody {
  results?: {
    name?: string;
    label?: string;
    type?: string;
    fieldType?: string;
    hidden?: boolean;
    calculated?: boolean;
    modificationMetadata?: { readOnlyValue?: boolean };
  }[];
}

/** The properties a push can write: not read-only, hidden or calculated. */
export async function hubspotProperties(ctx: CrmContext, object: CrmObject): Promise<CrmProperty[]> {
  const { status, body } = await call<PropertyBody>(ctx, "GET", `/crm/properties/${VERSION}/${object}`);
  if (status >= 400) throw new CrmError(`HubSpot: ${messageOf(body, `HTTP ${status}`)}`);
  return (body?.results ?? [])
    .filter(
      (p) =>
        p.name &&
        !p.hidden &&
        !p.calculated &&
        p.fieldType !== "calculation_equation" &&
        p.modificationMetadata?.readOnlyValue !== true &&
        !["object_coordinates", "json"].includes(p.type ?? ""),
    )
    .map((p) => ({ name: p.name!, label: p.label || p.name!, type: p.type ?? "string" }));
}

/** A cell value as HubSpot accepts it for a property type, or null to leave the property out. */
export function toHubspotValue(type: string, raw: string): string | null {
  const v = raw.trim();
  if (!v) return null;
  switch (type) {
    case "number": {
      const n = v.replace(/[$€£¥,\s]/g, "");
      return /^-?\d+(\.\d+)?$/.test(n) ? n : null;
    }
    case "bool": {
      const b = v.toLowerCase();
      if (["true", "yes", "y", "1"].includes(b)) return "true";
      if (["false", "no", "n", "0"].includes(b)) return "false";
      return null;
    }
    case "date":
    case "datetime": {
      const m = /^(\d{4}-\d{2}-\d{2})/.exec(v);
      if (!m || Number.isNaN(Date.parse(m[1]!))) return null;
      return type === "date" ? m[1]! : new Date(v).toISOString();
    }
    default:
      return v.slice(0, MAX_STRING);
  }
}

// ------------------------------------------------------------------ batches

interface BatchItem {
  index: number;
  key: string;
  /** What HubSpot echoes back that identifies the record when objectWriteTraceId isn't echoed. */
  match: string;
  input: Record<string, unknown>;
}

interface BatchResult {
  id?: string;
  new?: boolean;
  objectWriteTraceId?: string;
  properties?: Record<string, string | null>;
}
interface BatchBody {
  results?: BatchResult[];
  errors?: { message?: string; context?: { objectWriteTraceId?: string[] } }[];
  message?: string;
}

/**
 * Sends items in batches of 100. Per-record errors (207) land on their rows. When HubSpot rejects a
 * whole batch (400), each row is sent alone so only the bad ones fail.
 */
async function sendBatches(
  ctx: CrmContext,
  path: string,
  items: BatchItem[],
  matchOf: (r: BatchResult) => string | undefined,
  statusOf: (r: BatchResult) => "created" | "updated",
  out: PushOutcome[],
  tick: (n: number) => void,
) {
  const send = async (batch: BatchItem[]): Promise<void> => {
    let res: { status: number; body: BatchBody | null };
    try {
      res = await call<BatchBody>(ctx, "POST", path, { inputs: batch.map((b) => b.input) });
    } catch (err) {
      if (err instanceof CrmError && err.fatal) throw err;
      for (const b of batch) out[b.index] = { key: b.key, status: "failed", error: err instanceof Error ? err.message : String(err) };
      return;
    }
    if (res.status >= 400) {
      if (batch.length > 1) {
        for (const b of batch) await send([b]);
        return;
      }
      out[batch[0]!.index] = { key: batch[0]!.key, status: "failed", error: messageOf(res.body, `HTTP ${res.status}`) };
      return;
    }
    const byTrace = new Map(batch.map((b) => [b.key, b]));
    const byMatch = new Map(batch.map((b) => [b.match, b]));
    for (const r of res.body?.results ?? []) {
      const b = (r.objectWriteTraceId && byTrace.get(r.objectWriteTraceId)) || byMatch.get(matchOf(r) ?? "");
      if (b && r.id) out[b.index] = { key: b.key, status: statusOf(r), id: String(r.id) };
    }
    for (const e of res.body?.errors ?? []) {
      for (const trace of e.context?.objectWriteTraceId ?? []) {
        const b = byTrace.get(trace);
        if (b) out[b.index] = { key: b.key, status: "failed", error: e.message || "rejected by HubSpot" };
      }
    }
    for (const b of batch) out[b.index] ??= { key: b.key, status: "failed", error: "HubSpot didn't report on this row" };
  };

  for (let i = 0; i < items.length; i += HUBSPOT_BATCH) {
    if (ctx.signal?.aborted) throw new CrmError("push cancelled", true);
    const batch = items.slice(i, i + HUBSPOT_BATCH);
    await send(batch);
    tick(batch.length);
  }
}

// ------------------------------------------------------------------ push

/**
 * Pushes records and returns one outcome per record, in order. Empty properties are never sent, so a
 * push never clears a value in HubSpot. Throws CrmError only when the whole push can't go on.
 */
export async function hubspotPush(
  ctx: CrmContext,
  object: CrmObject,
  records: CrmRecord[],
  onProgress?: (done: number, total: number) => void,
): Promise<PushOutcome[]> {
  const out: PushOutcome[] = new Array(records.length);
  let done = 0;
  const tick = (n: number) => {
    done += n;
    onProgress?.(done, records.length);
  };
  const skip = (i: number, error: string) => {
    out[i] = { key: records[i]!.key, status: "skipped", error };
    done++;
  };

  if (object === "contacts") {
    const seen = new Set<string>();
    const items: BatchItem[] = [];
    records.forEach((r, i) => {
      const email = String(r.properties.email ?? "").trim().toLowerCase();
      if (!EMAIL.test(email)) return skip(i, "no email");
      if (seen.has(email)) return skip(i, "same email as another row in this push");
      seen.add(email);
      items.push({
        index: i,
        key: r.key,
        match: email,
        input: { id: email, idProperty: "email", objectWriteTraceId: r.key, properties: { ...r.properties, email } },
      });
    });
    await sendBatches(
      ctx,
      `/crm/objects/${VERSION}/contacts/batch/upsert`,
      items,
      (r) => r.properties?.email?.toLowerCase(),
      (r) => (r.new ? "created" : "updated"),
      out,
      tick,
    );
    return out;
  }

  // Companies.
  const seen = new Set<string>();
  const valid: { i: number; r: CrmRecord; domain: string }[] = [];
  records.forEach((r, i) => {
    const domain = extractDomain(String(r.properties.domain ?? ""));
    if (!domain) return skip(i, "no domain");
    if (seen.has(domain)) return skip(i, "same domain as another row in this push");
    seen.add(domain);
    valid.push({ i, r, domain });
  });

  const found = await searchDomains(ctx, valid.filter((v) => !v.r.remoteId).map((v) => v.domain));
  const updates: BatchItem[] = [];
  const creates: BatchItem[] = [];
  for (const { i, r, domain } of valid) {
    const properties = { ...r.properties, domain };
    const id = r.remoteId ?? found.get(domain);
    if (id) updates.push({ index: i, key: r.key, match: id, input: { id, objectWriteTraceId: r.key, properties } });
    else creates.push({ index: i, key: r.key, match: domain, input: { associations: [], objectWriteTraceId: r.key, properties } });
  }
  await sendBatches(ctx, `/crm/objects/${VERSION}/companies/batch/update`, updates, (r) => r.id, () => "updated", out, tick);
  await sendBatches(ctx, `/crm/objects/${VERSION}/companies/batch/create`, creates, (r) => extractDomain(r.properties?.domain ?? ""), () => "created", out, tick);
  return out;
}

interface SearchBody {
  results?: { id?: string; properties?: { domain?: string | null } }[];
  paging?: { next?: { after?: string } };
}

/** Domain → company id for the domains HubSpot already has. Search allows 5 requests a second. */
async function searchDomains(ctx: CrmContext, domains: string[]): Promise<Map<string, string>> {
  const found = new Map<string, string>();
  let first = true;
  for (let i = 0; i < domains.length; i += HUBSPOT_BATCH) {
    const values = domains.slice(i, i + HUBSPOT_BATCH);
    let after: string | undefined;
    do {
      if (!first) await pause(ctx, 250);
      first = false;
      const { status, body } = await call<SearchBody>(ctx, "POST", `/crm/objects/${VERSION}/companies/search`, {
        filterGroups: [{ filters: [{ propertyName: "domain", operator: "IN", values }] }],
        properties: ["domain"],
        limit: 200,
        ...(after ? { after } : {}),
      });
      if (status >= 400) throw new CrmError(`HubSpot search failed: ${messageOf(body, `HTTP ${status}`)}`);
      for (const c of body?.results ?? []) {
        const d = extractDomain(c.properties?.domain ?? "");
        if (d && c.id && !found.has(d)) found.set(d, String(c.id));
      }
      after = body?.paging?.next?.after;
    } while (after);
  }
  return found;
}
