import type { Column, FormulaConfig, Row } from "./types.ts";

/** Row values keyed by column name, for filling {{Column name}} placeholders. */
export function rowValuesByName(columns: Column[], row: Row): Record<string, string> {
  const out: Record<string, string> = {};
  for (const col of columns) out[col.name] = row.cells[col.id]?.value ?? "";
  return out;
}

const PLACEHOLDER = /\{\{\s*([^{}]+?)\s*\}\}/g;

/** Column names a template refers to, in order, without duplicates. */
export function templateRefs(template: string): string[] {
  const seen = new Set<string>();
  for (const m of template.matchAll(PLACEHOLDER)) seen.add(m[1]!);
  return [...seen];
}

export function renderTemplate(template: string, values: Record<string, string>): string {
  // Names are matched case-insensitively so "{{company}}" finds "Company".
  const lower = new Map(Object.entries(values).map(([k, v]) => [k.toLowerCase(), v]));
  return template.replace(PLACEHOLDER, (_, name: string) => lower.get(name.toLowerCase()) ?? "");
}

/** Domain from a URL, an email address or a bare domain. Empty when none. */
export function extractDomain(input: string): string {
  let s = input.trim().toLowerCase();
  if (!s) return "";
  const at = s.lastIndexOf("@");
  if (at >= 0) s = s.slice(at + 1);
  s = s.replace(/^[a-z][a-z0-9+.-]*:\/\//, "");
  s = s.split(/[/?#:]/, 1)[0] ?? "";
  s = s.replace(/^www\./, "").replace(/\.$/, "");
  return /^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(s) ? s : "";
}

function splitName(full: string): [string, string] {
  const parts = full.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return ["", ""];
  if (parts.length === 1) return [parts[0]!, ""];
  return [parts[0]!, parts[parts.length - 1]!];
}

export function evaluateFormula(config: FormulaConfig, columns: Column[], row: Row): string {
  if (config.op === "template") return renderTemplate(config.template ?? "", rowValuesByName(columns, row)).trim();
  const src = config.source ? (row.cells[config.source]?.value ?? "") : "";
  switch (config.op) {
    case "domain":
      return extractDomain(src);
    case "first_name":
      return splitName(src)[0];
    case "last_name":
      return splitName(src)[1];
    case "lower":
      return src.toLowerCase();
    case "trim":
      return src.trim();
    case "score":
      return ""; // worked out by the server, with its breakdown
  }
}
