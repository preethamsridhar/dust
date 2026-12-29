// Pushes table rows to HubSpot in the background, one push per table at a time.
// Progress goes out as "push" events on the table's event stream and is saved, so the
// UI can show it and a later push knows which HubSpot record each row went to.

import {
  CRM_OBJECTS,
  CrmError,
  hubspotProperties,
  hubspotPush,
  toHubspotValue,
  type CrmContext,
  type CrmObject,
  type CrmProperty,
  type CrmPushSummary,
  type CrmRecord,
} from "@dust/core";
import { newId, type Store } from "./db.ts";
import type { EventBus } from "./runner.ts";
import type { Settings } from "./settings.ts";

export interface PushRequest {
  /** Column id -> HubSpot property name. */
  mapping: Record<string, string>;
  /** Only these rows; all rows when absent. */
  rowIds?: string[];
  /** Save each row's HubSpot record ID in a column. */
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

const REQUIRED: Record<CrmObject, { property: string; label: string }> = {
  contacts: { property: "email", label: "Email" },
  companies: { property: "domain", label: "Company domain" },
};
const ID_COLUMN: Record<CrmObject, string> = { contacts: "HubSpot contact ID", companies: "HubSpot company ID" };
const PROPERTY_TTL_MS = 5 * 60_000;
const MAX_PROBLEMS = 200;

export function isCrmObject(v: string): v is CrmObject {
  return (CRM_OBJECTS as string[]).includes(v);
}

export class CrmPusher {
  private running = new Set<string>();
  private properties = new Map<string, { at: number; props: CrmProperty[] }>();

  constructor(
    private o: {
      store: Store;
      settings: Settings;
      bus: EventBus;
      fetch?: typeof fetch;
      /** HubSpot's API, or a stand-in for tests (DUST_HUBSPOT_API_URL). */
      baseUrl?: string;
      sleep?: (ms: number) => Promise<void>;
    },
  ) {}

  private ctx(): CrmContext {
    const token = this.o.settings.crmToken("hubspot");
    if (!token) throw new PushRequestError("Add a HubSpot key in Settings first.");
    return { token, fetch: this.o.fetch ?? fetch, baseUrl: this.o.baseUrl, sleep: this.o.sleep, timeoutMs: 30_000 };
  }

  /** Writable properties, cached for five minutes per key. Throws CrmError when HubSpot says no. */
  async listProperties(object: CrmObject): Promise<CrmProperty[]> {
    const ctx = this.ctx();
    const cacheKey = `${ctx.token.slice(-8)}:${object}`;
    const hit = this.properties.get(cacheKey);
    if (hit && Date.now() - hit.at < PROPERTY_TTL_MS) return hit.props;
    const props = await hubspotProperties(ctx, object);
    this.properties.set(cacheKey, { at: Date.now(), props });
    return props;
  }

  config(tableId: string, object: CrmObject): CrmConfig {
    const saved = this.o.store.getSetting(`crm_mapping:${tableId}:hubspot:${object}`);
    const parsed = saved ? (JSON.parse(saved) as { mapping: Record<string, string>; writeBack: boolean }) : null;
    // Columns deleted since are dropped from the saved mapping.
    const columns = new Set(this.o.store.listColumns(tableId).map((c) => c.id));
    const mapping = Object.fromEntries(Object.entries(parsed?.mapping ?? {}).filter(([col]) => columns.has(col)));
    return { mapping, writeBack: parsed?.writeBack ?? true, lastPush: this.o.store.lastPush(tableId, "hubspot", object) ?? null };
  }

  getPush(id: string): CrmPushSummary | undefined {
    return this.o.store.getPush(id);
  }

  /** Checks the request, then pushes in the background. Returns the push as it starts. */
  async start(tableId: string, object: CrmObject, req: PushRequest): Promise<{ push: CrmPushSummary; finished: Promise<void> }> {
    if (this.running.has(tableId)) throw new PushRequestError("A push is already running for this table.", 409);
    // Hold the table while checking, so two pushes started at once can't both get through.
    this.running.add(tableId);
    try {
      return await this.begin(tableId, object, req);
    } catch (err) {
      this.running.delete(tableId);
      throw err;
    }
  }

  private async begin(tableId: string, object: CrmObject, req: PushRequest): Promise<{ push: CrmPushSummary; finished: Promise<void> }> {
    const ctx = this.ctx();
    const columns = this.o.store.listColumns(tableId);
    const mapping = req.mapping && typeof req.mapping === "object" ? req.mapping : {};
    const entries = Object.entries(mapping).filter(([, p]) => typeof p === "string" && p.trim());
    if (!entries.length) throw new PushRequestError("Map at least one column to a HubSpot property.");
    if (entries.length > 200) throw new PushRequestError("Too many mapped columns (max 200).");

    const byId = new Map(columns.map((c) => [c.id, c]));
    const seen = new Set<string>();
    for (const [colId, prop] of entries) {
      if (!byId.has(colId)) throw new PushRequestError(`Unknown column: ${colId}`);
      if (seen.has(prop)) throw new PushRequestError(`The HubSpot property "${prop}" is mapped twice.`);
      seen.add(prop);
    }
    const need = REQUIRED[object];
    if (!seen.has(need.property)) throw new PushRequestError(`Map a column to ${need.label} (${need.property}): HubSpot matches ${object} by it.`);

    let props: CrmProperty[];
    try {
      props = await this.listProperties(object);
    } catch (err) {
      throw new PushRequestError(err instanceof Error ? err.message : String(err));
    }
    const types = new Map(props.map((p) => [p.name, p.type]));
    for (const prop of seen) {
      if (!types.has(prop)) throw new PushRequestError(`HubSpot has no writable ${object} property "${prop}".`);
    }

    const allRows = this.o.store.listRows(tableId);
    const wanted = req.rowIds ? new Set(req.rowIds) : null;
    const rows = wanted ? allRows.filter((r) => wanted.has(r.id)) : allRows;
    const writeBack = req.writeBack === true;
    this.o.store.setSetting(`crm_mapping:${tableId}:hubspot:${object}`, JSON.stringify({ mapping: Object.fromEntries(entries), writeBack }));

    const push: CrmPushSummary = {
      id: newId("push"),
      tableId,
      crm: "hubspot",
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

    const links = this.o.store.crmLinks(tableId, "hubspot", object);
    const records: CrmRecord[] = rows.map((row) => {
      const properties: Record<string, string> = {};
      for (const [colId, prop] of entries) {
        const v = toHubspotValue(types.get(prop) ?? "string", row.cells[colId]?.value ?? "");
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
        const outcomes = await hubspotPush(ctx, object, records, (done) => {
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
        this.o.store.setCrmLinks("hubspot", object, ok);
        if (writeBack && ok.length) this.writeBack(tableId, object, ok);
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

  /** Puts each row's HubSpot record ID in the "HubSpot contact ID" (or company) column, making it if needed. */
  private writeBack(tableId: string, object: CrmObject, ok: { rowId: string; remoteId: string }[]) {
    const settingKey = `crm_writeback:${tableId}:hubspot:${object}`;
    const columns = this.o.store.listColumns(tableId);
    let col = columns.find((c) => c.id === this.o.store.getSetting(settingKey));
    if (!col) {
      const taken = new Set(columns.map((c) => c.name.toLowerCase()));
      let name = ID_COLUMN[object];
      for (let n = 2; taken.has(name.toLowerCase()); n++) name = `${ID_COLUMN[object]} ${n}`;
      col = this.o.store.addColumn(tableId, name, { type: "text" });
      this.o.store.setSetting(settingKey, col.id);
    }
    const at = new Date().toISOString();
    this.o.store.transaction(() => {
      for (const l of ok) this.o.store.setCell(l.rowId, col!.id, { value: l.remoteId, status: "done", meta: { provider: "hubspot", updatedAt: at } });
    });
    this.o.bus.emit(tableId, { type: "reload", reason: "crm push" });
  }
}
