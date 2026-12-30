/** The rest of a provider's answer kept with a cell, labelled, in the recipe's order: the column's own value left out. */
export function alsoFound(
  fields: Record<string, string> | undefined,
  outputs: { name: string; label: string }[],
  shown: string,
): { label: string; value: string }[] {
  if (!fields) return [];
  const known = outputs.filter((o) => o.name !== shown && fields[o.name]).map((o) => ({ label: o.label, value: fields[o.name]! }));
  const rest = Object.keys(fields)
    .filter((k) => k !== shown && fields[k] && !outputs.some((o) => o.name === k))
    .map((k) => ({ label: k, value: fields[k]! }));
  return [...known, ...rest];
}
