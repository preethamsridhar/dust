// Signals: a scheduled re-run changed a value in a way the column's rule cares
// about. Each one is stored for the feed, sent live to open tabs, and posted to
// the signal webhook (Slack, Zapier, a CRM...) when one is set.

import { lookup as dnsLookup } from "node:dns/promises";
import { isSafeHost, type ProviderContext, type SignalItem } from "@dust/core";
import type { Store } from "./db.ts";
import type { EventBus } from "./runner.ts";
import type { Settings } from "./settings.ts";

export interface SignalInput {
  tableId: string;
  columnId: string;
  rowId: string;
  previous: string;
  value: string;
  at: string;
}

export interface SignalHubOptions {
  store: Store;
  bus: EventBus;
  settings: Settings;
  fetch?: typeof fetch;
  resolveHost?: ProviderContext["resolveHost"];
  timeoutMs?: number;
}

export class SignalHub {
  /** Deliveries go out one at a time, in order, so a big re-run can't flood the webhook. */
  private queue: Promise<void> = Promise.resolve();

  constructor(private o: SignalHubOptions) {}

  record(input: SignalInput): void {
    const id = this.o.store.addSignal(input);
    const [item] = this.o.store.listSignals({ id });
    if (!item) return;
    this.o.bus.emit(input.tableId, { type: "signal", signal: item });
    const url = this.o.settings.signalWebhook();
    if (!url) return;
    this.queue = this.queue.then(async () => {
      const outcome = await this.deliver(url, item);
      this.o.store.setSignalDelivery(id, outcome);
    });
  }

  /** Waits for every queued webhook delivery (tests and shutdown). */
  async flush() {
    await this.queue;
  }

  private async deliver(url: string, s: SignalItem): Promise<string> {
    try {
      const target = new URL(url);
      if (target.protocol !== "https:" && target.protocol !== "http:") return "failed: webhook must be http(s)";
      const resolveHost = this.o.resolveHost ?? (async (h: string) => (await dnsLookup(h, { all: true })).map((a) => a.address));
      if (!(await isSafeHost({ resolveHost }, target.hostname))) return "failed: refusing to call a private or local address";
      const change = s.previous ? `${s.previous} → ${s.value}` : `now ${s.value}`;
      const payload = {
        // "text" makes Slack, Discord-compatible and Teams-style incoming webhooks work as-is.
        text: `Signal: ${s.rowLabel}. ${s.columnName}: ${change} (${s.tableName})`,
        signal: { id: s.id, table: s.tableName, tableId: s.tableId, column: s.columnName, columnId: s.columnId, row: s.rowLabel, rowId: s.rowId, previous: s.previous, value: s.value, at: s.at },
      };
      const res = await (this.o.fetch ?? fetch)(target.toString(), {
        method: "POST",
        headers: { "Content-Type": "application/json", "User-Agent": "dust-signals/0.1" },
        body: JSON.stringify(payload),
        redirect: "manual", // a redirect could point anywhere; don't follow it
        signal: AbortSignal.timeout(this.o.timeoutMs ?? 10_000),
      });
      await res.body?.cancel().catch(() => undefined);
      return res.ok ? "sent" : `failed: HTTP ${res.status}`;
    } catch (err) {
      return `failed: ${err instanceof Error ? err.message : String(err)}`;
    }
  }
}
