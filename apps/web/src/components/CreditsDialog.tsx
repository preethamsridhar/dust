import type { Column, TableCredits } from "@dust/core";
import { Coins } from "./icons.tsx";
import { describeColumnRun, formatCredits, spendLine } from "../lib/credits.ts";
import { timeAgo } from "../lib/signals.ts";
import { Dialog } from "./ui.tsx";

const TONE = { stone: "bg-stone-300", amber: "bg-amber-500", accent: "bg-accent" } as const;

/** Provider credits this table has spent: totals by provider and column, and the last runs. */
export function CreditsDialog({
  credits,
  columns,
  providers,
  onClose,
}: {
  credits: TableCredits | null;
  columns: Column[];
  providers: { id: string; name: string }[];
  onClose: () => void;
}) {
  const spent = columns.filter((c) => credits?.columns[c.id]);
  return (
    <Dialog wide title="Provider credits" onClose={onClose}>
      {!credits && <p className="py-6 text-center text-sm text-stone-400">Loading…</p>}
      {credits && (
        <>
          <p className="mb-3 text-sm text-stone-600">
            <b className="text-stone-900 tabular-nums">{formatCredits(credits.total)}</b> spent by this table's columns
            {credits.total > 0 && <> · {spendLine(credits.byProvider, providers)}</>}. Answers reused from the 30-day cache cost nothing; AI and HTTP
            columns spend no provider credits.
          </p>
          {spent.length > 0 && (
            <table className="mb-4 w-full text-sm" aria-label="Credits by column">
              <thead>
                <tr className="text-left text-[11px] tracking-wide text-stone-500 uppercase">
                  <th className="py-1 font-medium">Column</th>
                  <th className="py-1 text-right font-medium">Credits</th>
                  <th className="py-1 pl-4 font-medium">By provider</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-stone-100">
                {spent.map((c) => (
                  <tr key={c.id}>
                    <td className="py-1.5">{c.name}</td>
                    <td className="py-1.5 text-right tabular-nums">{formatCredits(credits.columns[c.id]!.credits)}</td>
                    <td className="py-1.5 pl-4 text-stone-600">{spendLine(credits.columns[c.id]!.byProvider, providers)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <h3 className="mb-1.5 text-xs font-medium text-stone-500">Recent runs</h3>
          {credits.runs.length === 0 ? (
            <div className="rounded-lg border border-dashed border-stone-300 p-6 text-center text-sm text-stone-500">
              <Coins size={18} className="mx-auto mb-2 text-stone-400" />
              No runs yet. Each run of an enrichment, AI or HTTP column shows here with what it spent.
            </div>
          ) : (
            <ul className="divide-y divide-stone-100 rounded-lg border border-stone-200" aria-label="Recent runs">
              {credits.runs.map((r) => {
                const line = describeColumnRun(r, providers);
                return (
                  <li key={r.id} className="flex items-start gap-3 px-3 py-2">
                    <span className={`mt-1.5 h-2 w-2 shrink-0 rounded-full ${TONE[line.tone]}`} />
                    <span className="min-w-0 flex-1">
                      <span className="block text-sm">
                        <span className="font-medium">{line.title}</span> <span className="text-stone-500">· {line.kind}</span>
                      </span>
                      <span className="text-[11px] text-stone-400">
                        {timeAgo(r.startedAt)}
                        {line.by && ` · ${line.by}`}
                      </span>
                    </span>
                    <span className="shrink-0 text-sm tabular-nums">{line.spent}</span>
                  </li>
                );
              })}
            </ul>
          )}
        </>
      )}
    </Dialog>
  );
}
