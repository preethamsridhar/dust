import { safeHref } from "../lib/links.ts";
import { useEffect, useState } from "react";
import { api, type ProposalItem } from "../lib/api.ts";
import { proposalsText } from "../lib/proposals.ts";
import { Button, Dialog, ErrorText } from "./ui.tsx";

/** The changes AI columns that ask first have found, to approve or reject one by one or all at once. */
export function ProposalsDialog({
  tableId,
  onDone,
  onClose,
}: {
  tableId: string;
  onDone: (message: string) => void;
  onClose: () => void;
}) {
  const [items, setItems] = useState<ProposalItem[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api.proposals(tableId).then(
      (r) => setItems(r.proposals),
      (e: unknown) => setError(e instanceof Error ? e.message : String(e)),
    );
  }, [tableId]);

  const decide = async (
    action: "approve" | "reject",
    picks?: ProposalItem[],
  ) => {
    setBusy(true);
    setError(null);
    try {
      const res = await api.decideProposals(
        tableId,
        action,
        picks?.map((p) => ({ rowId: p.rowId, columnId: p.columnId })),
      );
      const n = res.approved ?? res.rejected ?? 0;
      const left = (items ?? []).filter(
        (p) => !(picks ?? items ?? []).includes(p),
      );
      setItems(left);
      onDone(
        `${n.toLocaleString("en-US")} ${n === 1 ? "change" : "changes"} ${action === "approve" ? "approved" : "rejected"}.`,
      );
      if (left.length === 0) onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const count = items?.length ?? 0;
  return (
    <Dialog
      wide
      title="Review changes"
      onClose={onClose}
      footer={
        <>
          <Button
            className="mr-auto"
            onClick={() => void decide("reject")}
            disabled={busy || count === 0}
          >
            Reject all
          </Button>
          <Button onClick={onClose}>Close</Button>
          <Button
            variant="primary"
            onClick={() => void decide("approve")}
            disabled={busy || count === 0}
          >
            Approve all
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        {items === null
          ? "Loading…"
          : count === 0
            ? "Nothing waits for approval."
            : `${proposalsText(count)}. Nothing changes in the table, its formulas or a CRM push until you approve it.`}
      </p>
      <ul className="max-h-[55vh] space-y-2 overflow-y-auto">
        {(items ?? []).map((p) => (
          <li
            key={`${p.rowId}:${p.columnId}`}
            aria-label={`${p.row || "Row"} · ${p.column}`}
            className="rounded-lg border border-stone-200 p-3 text-sm"
          >
            <div className="mb-1.5 flex items-center gap-2">
              <span className="font-medium text-stone-900">
                {p.row || "Untitled row"}
              </span>
              <span className="text-xs text-stone-500">{p.column}</span>
              <span className="ml-auto flex gap-1">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => void decide("reject", [p])}
                  disabled={busy}
                >
                  Reject
                </Button>
                <Button
                  size="sm"
                  onClick={() => void decide("approve", [p])}
                  disabled={busy}
                >
                  Approve
                </Button>
              </span>
            </div>
            {p.current && (
              <p className="mb-1 text-xs text-stone-500 line-through decoration-stone-300">
                {p.current}
              </p>
            )}
            <p className="whitespace-pre-wrap text-stone-800">{p.proposed}</p>
            {p.sources.length > 0 && (
              <p className="mt-1 truncate text-xs text-stone-500">
                {p.sources.map((s) => (
                  <a
                    key={s}
                    href={safeHref(s) ?? undefined}
                    target="_blank"
                    rel="noreferrer"
                    className="mr-2 underline"
                  >
                    {hostOf(s)}
                  </a>
                ))}
              </p>
            )}
          </li>
        ))}
      </ul>
    </Dialog>
  );
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}
