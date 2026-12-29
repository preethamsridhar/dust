import type { SignalItem } from "@dust/core";
import { Bell, CircleAlert, Send } from "lucide-react";
import { useEffect, useState } from "react";
import { api } from "../lib/api.ts";
import { describeChange, timeAgo } from "../lib/signals.ts";
import { Badge, Dialog } from "./ui.tsx";

/** The feed of changes that matched a column's signal rule, newest first. */
export function SignalsDialog({
  tableId,
  webhook,
  onClose,
  onOpen,
  onLoaded,
}: {
  tableId: string | null;
  webhook: string | null;
  onClose: () => void;
  onOpen: (s: SignalItem) => void;
  onLoaded: (items: SignalItem[]) => void;
}) {
  const [scope, setScope] = useState<"table" | "all">(tableId ? "table" : "all");
  const [items, setItems] = useState<SignalItem[] | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    setItems(null);
    api
      .signals(scope === "table" && tableId ? tableId : undefined)
      .then((list) => {
        setItems(list);
        if (scope === "all") onLoaded(list);
      })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : String(e)));
  }, [scope, tableId, onLoaded]);

  return (
    <Dialog wide title="Signals" onClose={onClose}>
      <div className="mb-3 flex items-center gap-2 text-sm">
        <div role="tablist" className="inline-flex rounded-md border border-stone-200 p-0.5">
          {(["table", "all"] as const).map((s) => (
            <button
              key={s}
              role="tab"
              aria-selected={scope === s}
              disabled={s === "table" && !tableId}
              onClick={() => setScope(s)}
              className={`rounded px-2.5 py-1 text-xs ${scope === s ? "bg-stone-900 text-white" : "text-stone-600 hover:bg-stone-100"}`}
            >
              {s === "table" ? "This table" : "All tables"}
            </button>
          ))}
        </div>
        <span className="ml-auto flex items-center gap-1 text-xs text-stone-500">
          <Send size={12} /> {webhook ? `Sent to ${webhook}` : "No webhook set (Settings)"}
        </span>
      </div>
      {error && <p className="text-sm text-red-700">{error}</p>}
      {items === null && !error && <p className="py-6 text-center text-sm text-stone-400">Loading…</p>}
      {items?.length === 0 && (
        <div className="rounded-lg border border-dashed border-stone-300 p-6 text-center text-sm text-stone-500">
          <Bell size={18} className="mx-auto mb-2 text-stone-400" />
          No signals yet. Add a column from <b>Add column → Signal</b> (job change, headcount growth, funding, tech stack, news). Its first run is the baseline; changes
          found by later scheduled runs show up here.
        </div>
      )}
      {items && items.length > 0 && (
        <ul className="divide-y divide-stone-100 rounded-lg border border-stone-200" aria-label="Signals">
          {items.map((s) => (
            <li key={s.id}>
              <button onClick={() => onOpen(s)} className="flex w-full items-start gap-3 px-3 py-2.5 text-left hover:bg-stone-50">
                <span className="mt-1.5 h-2 w-2 shrink-0 rounded-full bg-sky-500" />
                <span className="min-w-0 flex-1">
                  <span className="block text-sm">
                    <span className="font-medium">{s.rowLabel}</span> <span className="text-stone-500">· {s.columnName}</span>
                  </span>
                  <span className="block truncate font-mono text-[12px] text-stone-700">{describeChange(s.previous, s.value)}</span>
                  <span className="text-[11px] text-stone-400">
                    {s.tableName} · {timeAgo(s.at)}
                  </span>
                </span>
                {s.delivery?.startsWith("failed") && (
                  <Badge tone="red">
                    <CircleAlert size={11} className="mr-0.5 inline" />
                    <span title={s.delivery}>webhook failed</span>
                  </Badge>
                )}
              </button>
            </li>
          ))}
        </ul>
      )}
    </Dialog>
  );
}
