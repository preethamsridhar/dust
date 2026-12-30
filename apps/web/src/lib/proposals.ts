import type { Row } from "@dust/core";

/** How many cells of these rows hold a change waiting for approval. */
export function countProposals(rows: Row[]): number {
  let n = 0;
  for (const r of rows)
    for (const id in r.cells) if (r.cells[id]?.meta?.proposal) n++;
  return n;
}

/** "3 changes to review", or nothing when there are none. */
export function proposalsText(n: number): string {
  if (n === 0) return "";
  return `${n.toLocaleString("en-US")} ${n === 1 ? "change" : "changes"} to review`;
}
