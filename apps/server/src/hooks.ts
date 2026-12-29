// Inbound webhooks: each table can have a URL that other tools POST rows to.
//
// The URL's own secret authenticates the sender, so the tool never needs DUST_TOKEN.
// Preferred: X-Dust-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<raw body>">,
// checked in constant time and refused when more than 5 minutes off (replays).
// For tools that can't sign, X-Dust-Secret: <secret> also works (weaker: the secret travels
// with every request, so anyone who sees one request can send more).

import { createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import { webhookRows } from "@dust/core";
import type { Store, TableHook } from "./db.ts";
import { OpsError, upsertRows } from "./ops.ts";
import type { EventBus, Runner } from "./runner.ts";

export const HOOK_MAX_BYTES = 1024 * 1024;
const TOLERANCE_MS = 5 * 60_000;
const OLD_SECRET_MS = 24 * 3600_000;

export class HookError extends Error {
  constructor(
    readonly status: 400 | 401 | 404 | 413,
    message: string,
  ) {
    super(message);
  }
}

export interface DeliveryResult {
  added: number;
  updated: number;
  columnsAdded: string[];
  ignored: string[];
}

const newSecret = () => `whsec_${randomBytes(32).toString("base64url")}`;
const newHookId = () => `hk_${randomBytes(16).toString("hex")}`;
const equal = (a: string, b: string) => {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
};

export class InboundHooks {
  private now: () => number;

  constructor(private o: { store: Store; runner: Runner; bus: EventBus; now?: () => number }) {
    this.now = o.now ?? Date.now;
  }

  /** What the settings dialog shows. Never includes the secret. */
  describe(tableId: string) {
    const h = this.o.store.getHook(tableId);
    if (!h) return { enabled: false as const };
    const now = this.now();
    return {
      enabled: true as const,
      hookId: h.hookId,
      path: `/hooks/${h.hookId}`,
      secretHint: `whsec_…${h.secret.slice(-4)}`,
      previousSecretUntil: h.oldSecretUntil && h.oldSecretUntil > now ? new Date(h.oldSecretUntil).toISOString() : null,
      matchColumnId: h.matchColumnId,
      addColumns: h.addColumns,
      createdAt: h.createdAt,
      deliveries: this.o.store.listDeliveries(tableId).map((d) => ({ ...d, at: new Date(d.at).toISOString() })),
    };
  }

  /** Turns the hook on. Returns the secret only when it was just made. */
  enable(tableId: string, opts: { matchColumnId?: string | null; addColumns?: boolean }) {
    const existing = this.o.store.getHook(tableId);
    if (existing) return { created: false, ...this.describe(tableId) };
    const h: TableHook = {
      tableId,
      hookId: newHookId(),
      secret: newSecret(),
      oldSecret: null,
      oldSecretUntil: null,
      matchColumnId: this.checkMatch(tableId, opts.matchColumnId ?? null),
      addColumns: opts.addColumns ?? true,
      createdAt: new Date(this.now()).toISOString(),
    };
    this.o.store.saveHook(h);
    return { created: true, ...this.describe(tableId), secret: h.secret };
  }

  update(tableId: string, patch: { matchColumnId?: string | null; addColumns?: boolean }) {
    const h = this.require(tableId);
    if (patch.matchColumnId !== undefined) h.matchColumnId = this.checkMatch(tableId, patch.matchColumnId);
    if (patch.addColumns !== undefined) h.addColumns = Boolean(patch.addColumns);
    this.o.store.saveHook(h);
    return this.describe(tableId);
  }

  /** New secret now; the old one keeps working for 24 hours so senders can switch over. */
  rotate(tableId: string) {
    const h = this.require(tableId);
    h.oldSecret = h.secret;
    h.oldSecretUntil = this.now() + OLD_SECRET_MS;
    h.secret = newSecret();
    this.o.store.saveHook(h);
    return { ...this.describe(tableId), secret: h.secret };
  }

  disable(tableId: string) {
    this.o.store.deleteHook(tableId);
  }

  /** Looks up the hook for a delivery, before the body is read. */
  find(hookId: string): TableHook {
    const h = /^hk_[a-f0-9]{32}$/.test(hookId) ? this.o.store.findHook(hookId) : undefined;
    if (!h) throw new HookError(404, "no such webhook (it may have been turned off)");
    return h;
  }

  /**
   * Checks and applies one delivery. Every outcome, refused ones included, goes in the
   * table's delivery log so people can see why a sender isn't getting through.
   */
  deliver(h: TableHook, raw: string, headers: { signature?: string; secret?: string; deliveryId?: string }): { duplicate: true } | DeliveryResult {
    const at = this.now();
    const deliveryId = headers.deliveryId?.trim().slice(0, 200) || null;
    const log = (status: number, r: Partial<DeliveryResult> = {}, error: string | null = null) =>
      this.o.store.logDelivery(h.tableId, { at, status, added: r.added ?? 0, updated: r.updated ?? 0, error, deliveryId });
    try {
      this.authenticate(h, raw, headers, at);
      let payload: unknown;
      try {
        payload = JSON.parse(raw);
      } catch {
        throw new HookError(400, "the body is not valid JSON");
      }
      let rows: Record<string, string>[];
      try {
        rows = webhookRows(payload);
      } catch (err) {
        throw new HookError(400, err instanceof Error ? err.message : String(err));
      }
      if (deliveryId && !this.o.store.markDelivery(h.tableId, deliveryId, at)) {
        log(200, {}, "duplicate delivery, skipped");
        return { duplicate: true };
      }
      const result = this.apply(h, rows);
      log(202, result);
      return result;
    } catch (err) {
      if (err instanceof HookError) log(err.status, {}, err.message);
      throw err;
    }
  }

  /** Logs a delivery refused before it could be read (too large). */
  refuse(h: TableHook, status: 413, error: string, deliveryId?: string) {
    this.o.store.logDelivery(h.tableId, { at: this.now(), status, added: 0, updated: 0, error, deliveryId: deliveryId?.slice(0, 200) || null });
  }

  private authenticate(h: TableHook, raw: string, headers: { signature?: string; secret?: string }, now: number) {
    const secrets = [h.secret];
    if (h.oldSecret && h.oldSecretUntil && h.oldSecretUntil > now) secrets.push(h.oldSecret);
    if (headers.signature) {
      const parts = new Map<string, string[]>();
      for (const piece of headers.signature.split(",")) {
        const [k, ...v] = piece.trim().split("=");
        if (k && v.length) parts.set(k, [...(parts.get(k) ?? []), v.join("=")]);
      }
      const t = Number(parts.get("t")?.[0]);
      const sigs = parts.get("v1") ?? [];
      if (!Number.isInteger(t) || !sigs.length) throw new HookError(401, "X-Dust-Signature must look like t=<unix seconds>,v1=<hex>");
      if (Math.abs(now - t * 1000) > TOLERANCE_MS) throw new HookError(401, "signature timestamp is too old (or too far ahead); allowed: 5 minutes");
      const ok = secrets.some((s) => {
        const want = createHmac("sha256", s).update(`${t}.${raw}`).digest("hex");
        return sigs.some((sig) => equal(sig, want));
      });
      if (!ok) throw new HookError(401, "signature doesn't match the body (wrong secret, or the body changed on the way)");
      return;
    }
    if (headers.secret) {
      if (!secrets.some((s) => equal(headers.secret!, s))) throw new HookError(401, "X-Dust-Secret doesn't match this webhook's secret");
      return;
    }
    throw new HookError(401, "no signature: send X-Dust-Signature (or X-Dust-Secret)");
  }

  private apply(h: TableHook, rows: Record<string, string>[]): DeliveryResult {
    try {
      const { rowIds: _ids, ...result } = upsertRows(this.o, h.tableId, rows, {
        matchColumnId: h.matchColumnId,
        addColumns: h.addColumns,
        provider: "webhook",
        reason: "webhook",
      });
      return result;
    } catch (err) {
      if (err instanceof OpsError) throw new HookError(400, err.message);
      throw err;
    }
  }

  private require(tableId: string): TableHook {
    const h = this.o.store.getHook(tableId);
    if (!h) throw new HookError(404, "the webhook is off for this table");
    return h;
  }

  private checkMatch(tableId: string, colId: string | null): string | null {
    if (colId === null) return null;
    const col = this.o.store.getColumn(colId);
    if (!col || col.tableId !== tableId) throw new HookError(400, "match column not found in this table");
    if (col.config.type === "formula") throw new HookError(400, `${col.name} is a formula column: its values are computed, so rows can't be matched on it`);
    return col.id;
  }
}
