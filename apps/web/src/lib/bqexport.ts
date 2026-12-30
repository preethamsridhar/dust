const PROJECT = /^[a-z][a-z0-9-]{4,28}[a-z0-9]$/;
const NAME = /^[A-Za-z0-9_]+$/;

export interface BQTarget {
  project?: string;
  dataset: string;
  table: string;
}

/** A BigQuery target as typed: `table` (in the dust dataset), `dataset.table` or `project.dataset.table`. */
export function parseBQTarget(text: string): BQTarget | { error: string } {
  const t = text.trim();
  if (!t) return { error: "Name the BigQuery table, e.g. sales.leads." };
  const parts = t.split(".");
  if (parts.length > 3) return { error: "Write dataset.table, or project.dataset.table." };
  const [project, dataset, table] = parts.length === 3 ? parts : parts.length === 2 ? [undefined, ...parts] : [undefined, "dust", parts[0]];
  if (project !== undefined && !PROJECT.test(project)) {
    return { error: `A project ID is 6 to 30 lowercase letters, digits and hyphens, starting with a letter: ${project} won't do.` };
  }
  for (const p of [dataset!, table!]) {
    if (!NAME.test(p) || p.length > 1024) return { error: `Use letters, digits and _ in dataset and table names: ${p} won't do.` };
  }
  return project ? { project, dataset: dataset!, table: table! } : { dataset: dataset!, table: table! };
}

/** A target as it would be typed. */
export function bqTargetText(t: BQTarget): string {
  return [t.project, t.dataset, t.table].filter(Boolean).join(".");
}
