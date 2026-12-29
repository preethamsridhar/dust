// Pushes table rows to a CRM (HubSpot or Salesforce) in the background, one push per table
// at a time. Progress goes out as "push" events on the table's event stream and is saved, so
// the UI can show it and a later push knows which CRM record each row went to.

import { createHash } from "node:crypto";
import {
  CRM_OBJECTS,
  CrmError,
  hubspotProperties,
  hubspotPush,
  SALESFORCE_OBJECTS,
  salesforceFields,
  salesforcePush,
  toHubspotValue,
  toSalesforceValue,
  type CrmContext,
  type CrmProperty,
  type CrmPushSummary,
  type CrmRecord,
  type PushOutcome,
  type SalesforceContext,
  type SalesforceObject,
} from "@dust/core";
import { newId, type Store } from "./db.ts";
import type { EventBus } from "./runner.ts";
import type { Settings } from "./settings.ts";

export type CrmId = CrmPushSummary["crm"];
export type CrmObjectName = CrmPushSummary["object"];
export const CRM_IDS: CrmId[] = ["hubspot", "salesforce"];

export interface PushRequest {
  /** Column id -> CRM field name. */
  mapping: Record<string, string>;
  /** Only these rows; all rows when absent. */
  rowIds?: string[];
  /** Save each row's CRM record ID in a column. */
  writeBack?: boolean;
}

export interface CrmConfig {
  mapping: Record<string, string>;
  writeBack: boolean;
  lastPush: CrmPushSummary | null;
}

/** A mistake in the request, shown to the user as is (HTTP 400/409). */
export class PushRequestError extends Error {
  constructor(
    message: string,
    readonly status: 400 | 409 = 400,
  ) {
    super(message);
  }
}

/** What differs between CRMs; everything else (queueing, validation, write-back) is shared. */
interface CrmKind {
  name: string;
  /** The field records are matched by; it has to be mapped. */
  key: Partial<Record<CrmObjectName, { field: string; label: string }>>;
  idColumn: Partial<Record<CrmObjectName, string>>;
  /** Fields a push can write. Throws CrmError when the CRM says no. */
  fields(object: CrmObjectName): Promise<CrmProperty[]>;
  value(field: CrmProperty, raw: string): string | number | boolean | null;
  push(object: CrmObjectName, records: CrmRecord[], fields: CrmProperty[], onProgress: (done: number) => void): Promise<PushOutcome[]>;
  /** Identifies the account, for the field cache. */
  account: string;
}

const PROPERTY_TTL_MS = 5 * 60_000;
const MAX_PROBLEMS = 200;
const fingerprint = (...parts: string[]) => createHash("sha256").update(parts.join("\0")).digest("hex").slice(0, 16);

export const isCrmId = (v: string): v is CrmId => (CRM_IDS as string[]).includes(v);

export class CrmPusher {
  private running = new Set<string>();
  private fieldCache = new Map<string, { at: number; fields: CrmProperty[] }>();
  /** Salesforce sessions, per org + app, so a push logs in once. */
  private sessions = new Map<string, SalesforceContext["session"]>();

  constructor(
    private o: {
      store: Store;
      settings: Settings;
      bus: EventBus;
      fetch?: typeof fetch;
      /** HubSpot's API, or a stand-in for tests (DUST_HUBSPOT_API_URL). */
      baseUrl?: string;
      /** A stand-in Salesforce for tests (DUST_SALESFORCE_API_URL); replaces the My Domain URL. */
      salesforceUrl?: string;
      sleep?: (ms: number) => Promise<void>;
    },
  ) {}

  private kind(crm: CrmId): CrmKind {
    const base = { fetch: this.o.fetch ?? fetch, sleep: this.o.sleep, timeoutMs: 30_000 };
    if (crm === "hubspot") {
      const token = this.o.settings.crmToken("hubspot");
      if (!token) throw new PushRequestError("Add a HubSpot key in Settings first.");
      const ctx: CrmContext = { ...base, token, baseUrl: this.o.baseUrl };
      return {
        name: "HubSpot",
        key: { contacts: { field: "email", label: "Email" }, companies: { field: "domain", label: "Company domain" } },
        idColumn: { contacts: "HubSpot contact ID", companies: "HubSpot company ID" },
        fields: (object) => hubspotProperties(ctx, object as "contacts"),
        value: (field, raw) => toHubspotValue(field.type, raw),
        push: (object, records, _fields, onProgress) => hubspotPush(ctx, object as "contacts", records, onProgress),
        account: fingerprint("hubspot", token),
      };
    }
    const creds = this.o.settings.salesforceCredentials();
    if (!creds) throw new PushRequestError("Add the Salesforce My Domain URL, consumer key and consumer secret in Settings first.");
    const account = fingerprint("salesforce", creds.domain, creds.clientId, creds.clientSecret);
    let session = this.sessions.get(account);
    if (!session) this.sessions.set(account, (session = {}));
    const ctx: SalesforceContext = {
      ...base,
      credentials: this.o.salesforceUrl ? { ...creds, domain: this.o.salesforceUrl } : creds,
      allowAnyHost: Boolean(this.o.salesforceUrl),
      session,
    };
    return {
      name: "Salesforce",
      key: { leads: { field: "Email", label: "Email" }, contacts: { field: "Email", label: "Email" }, accounts: { field: "Website", label: "Website" } },
      idColumn: { leads: "Salesforce lead ID", contacts: "Salesforce contact ID", accounts: "Salesforce account ID" },
      fields: (object) => salesforceFields(ctx, object as SalesforceObject),
      value: (field, raw) => toSalesforceValue(field, raw),
      push: (object, records, fields, onProgress) => salesforcePush(ctx, object as SalesforceObject, records, { fields, onProgress }),
      account,
    };
  }

  /** The CRM and object from a URL, or a 400. */
  resolve(crm: string, object: string): { crm: CrmId; object: CrmObjectName } {
    if (!isCrmId(crm)) throw new PushRequestError("CRM must be hubspot or salesforce");
    const objects: readonly string[] = crm === "hubspot" ? CRM_OBJECTS : SALESFORCE_OBJECTS;
    if (!objects.includes(object)) throw new PushRequestError(`object must be ${objects.join(", ")}`);
    return { crm, object: object as CrmObjectName };
  }

  /** Writable fields, cached for five minutes per account. Throws CrmError when the CRM says no. */
  async listProperties(crm: CrmId, object: CrmObjectName): Promise<CrmProperty[]> {
    return this.fields(this.kind(crm), object);
  }

  private async fields(kind: CrmKind, object: CrmObjectName): Promise<CrmProperty[]> {
    const cacheKey = `${kind.account}:${object}`;
    const hit = this.fieldCache.get(cacheKey);
    if (hit && Date.now() - hit.at < PROPERTY_TTL_MS) return hit.fields;
    const fields = await kind.fields(object);
    this.fieldCache.set(cacheKey, { at: Date.now(), fields });
    return fields;
  }

  config(tableId: string, crm: CrmId, object: CrmObjectName): CrmConfig {
    const saved = this.o.store.getSetting(`crm_mapping:${tableId}:${crm}:${object}`);
    const parsed = saved ? (JSON.parse(saved) as { mapping: Record<string, string>; writeBack: boolean }) : null;
    // Columns deleted since are dropped from the saved mapping.
    const columns = new Set(this.o.store.listColumns(tableId).map((c) => c.id));
    const mapping = Object.fromEntries(Object.entries(parsed?.mapping ?? {}).filter(([col]) => columns.has(col)));
    return { mapping, writeBack: parsed?.writeBack ?? true, lastPush: this.o.store.lastPush(tableId, crm, object) ?? null };
  }

  getPush(id: string): CrmPushSummary | undefined {
    return this.o.store.getPush(id);
  }

  /** Checks the request, then pushes in the background. Returns the push as it starts. */
  async start(tableId: string, crm: CrmId, object: CrmObjectName, req: PushRequest): Promise<{ push: CrmPushSummary; finished: Promise<void> }> {
    if (this.running.has(tableId)) throw new PushRequestError("A push is already running for this table.", 409);
    // Hold the table while checking, so two pushes started at once can't both get through.
    this.running.add(tableId);
    try {
      return await this.begin(tableId, crm, object, req);
    } catch (err) {
      this.running.delete(tableId);
      throw err;
    }
  }

  private async begin(tableId: string, crm: CrmId, object: CrmObjectName, req: PushRequest): Promise<{ push: CrmPushSummary; finished: Promise<void> }> {
    const kind = this.kind(crm);
    const what = crm === "hubspot" ? "property" : "field";
    const columns = this.o.store.listColumns(tableId);
    const mapping = req.mapping && typeof req.mapping === "object" ? req.mapping : {};
    const entries = Object.entries(mapping).filter(([, p]) => typeof p === "string" && p.trim());
    if (!entries.length) throw new PushRequestError(`Map at least one column to a ${kind.name} ${what}.`);
    if (entries.length > 200) throw new PushRequestError("Too many mapped columns (max 200).");

    const byId = new Map(columns.map((c) => [c.id, c]));
    const seen = new Set<string>();
    for (const [colId, prop] of entries) {
      if (!byId.has(colId)) throw new PushRequestError(`Unknown column: ${colId}`);
      if (seen.has(prop)) throw new PushRequestError(`The ${kind.name} ${what} "${prop}" is mapped twice.`);
      seen.add(prop);
    }
    const need = kind.key[object]!;
    if (!seen.has(need.field)) throw new PushRequestError(`Map a column to ${need.label} (${need.field}): ${kind.name} matches ${object} by it.`);

    let fields: CrmProperty[];
    try {
      fields = await this.fields(kind, object);
    } catch (err) {
      throw new PushRequestError(err instanceof Error ? err.message : String(err));
    }
    const byName = new Map(fields.map((p) => [p.name, p]));
    for (const prop of seen) {
      if (!byName.has(prop)) throw new PushRequestError(`${kind.name} has no writable ${object} ${what} "${prop}".`);
    }
    const unmapped = fields.filter((f) => f.requiredOnCreate && !seen.has(f.name));
    if (unmapped.length) {
      throw new PushRequestError(`Map a column to ${unmapped.map((f) => `${f.label} (${f.name})`).join(" and ")}: ${kind.name} needs it to create new ${object}.`);
    }

    const allRows = this.o.store.listRows(tableId);
    const wanted = req.rowIds ? new Set(req.rowIds) : null;
    const rows = wanted ? allRows.filter((r) => wanted.has(r.id)) : allRows;
    const writeBack = req.writeBack === true;
    this.o.store.setSetting(`crm_mapping:${tableId}:${crm}:${object}`, JSON.stringify({ mapping: Object.fromEntries(entries), writeBack }));

    const push: CrmPushSummary = {
      id: newId("push"),
      tableId,
      crm,
      object,
      status: "running",
      total: rows.length,
      done: 0,
      created: 0,
      updated: 0,
      failed: 0,
      skipped: 0,
      problems: [],
      startedAt: new Date().toISOString(),
    };
    this.o.store.savePush(push);

    const links = this.o.store.crmLinks(tableId, crm, object);
    const records: CrmRecord[] = rows.map((row) => {
      const properties: CrmRecord["properties"] = {};
      for (const [colId, prop] of entries) {
        const v = kind.value(byName.get(prop)!, row.cells[colId]?.value ?? "");
        if (v !== null) properties[prop] = v;
      }
      return { key: row.id, properties, remoteId: links.get(row.id) };
    });

    const emit = () => {
      this.o.store.savePush(push);
      this.o.bus.emit(tableId, { type: "push", push: { ...push } });
    };

    const finished = (async () => {
      try {
        const outcomes = await kind.push(object, records, fields, (done) => {
          push.done = done;
          emit();
        });
        const labels = new Map(rows.map((r) => [r.id, this.o.store.rowLabel(columns, r)]));
        const ok: { rowId: string; remoteId: string }[] = [];
        for (const o of outcomes) {
          push[o.status]++;
          if (o.id && (o.status === "created" || o.status === "updated")) ok.push({ rowId: o.key, remoteId: o.id });
          else if ((o.status === "failed" || o.status === "skipped") && push.problems.length < MAX_PROBLEMS) {
            push.problems.push({ rowId: o.key, rowLabel: labels.get(o.key) ?? "Untitled row", status: o.status, error: o.error ?? o.status });
          }
        }
        this.o.store.setCrmLinks(crm, object, ok);
        if (writeBack && ok.length) this.writeBack(tableId, crm, kind.idColumn[object]!, object, ok);
        push.done = push.total;
        push.status = "done";
      } catch (err) {
        push.status = "failed";
        push.error = err instanceof CrmError || err instanceof Error ? err.message : String(err);
      } finally {
        push.finishedAt = new Date().toISOString();
        this.running.delete(tableId);
        emit();
      }
    })();
    return { push: { ...push }, finished };
  }

  /** Puts each row's record ID in a column like "HubSpot contact ID", making it if needed. */
  private writeBack(tableId: string, crm: CrmId, columnName: string, object: CrmObjectName, ok: { rowId: string; remoteId: string }[]) {
    const settingKey = `crm_writeback:${tableId}:${crm}:${object}`;
    const columns = this.o.store.listColumns(tableId);
    let col = columns.find((c) => c.id === this.o.store.getSetting(settingKey));
    if (!col) {
      const taken = new Set(columns.map((c) => c.name.toLowerCase()));
      let name = columnName;
      for (let n = 2; taken.has(name.toLowerCase()); n++) name = `${columnName} ${n}`;
      col = this.o.store.addColumn(tableId, name, { type: "text" });
      this.o.store.setSetting(settingKey, col.id);
    }
    const at = new Date().toISOString();
    this.o.store.transaction(() => {
      for (const l of ok) this.o.store.setCell(l.rowId, col!.id, { value: l.remoteId, status: "done", meta: { provider: crm, updatedAt: at } });
    });
    this.o.bus.emit(tableId, { type: "reload", reason: "crm push" });
  }
}
