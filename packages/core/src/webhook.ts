// Turns an inbound webhook's JSON into table rows: field name -> text value.

export const WEBHOOK_MAX_ROWS = 1000;
const MAX_KEY = 100;
const MAX_DEPTH = 3;

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

function flatten(obj: Record<string, unknown>, prefix: string, depth: number, out: Record<string, string>) {
  for (const [k, v] of Object.entries(obj)) {
    const key = prefix ? `${prefix}.${k}` : k;
    if (isObject(v) && depth < MAX_DEPTH) {
      flatten(v, key, depth + 1, out);
      continue;
    }
    if (key.length > MAX_KEY) throw new Error(`field name too long (max ${MAX_KEY} characters): ${key.slice(0, 40)}…`);
    out[key] = v === null || v === undefined ? "" : typeof v === "object" ? JSON.stringify(v) : String(v);
  }
}

/**
 * Accepts one object, an array of objects, or `{ "rows": [...] }`. Nested objects become dotted
 * names (company.name) up to three levels; arrays and anything deeper are kept as JSON text.
 */
export function webhookRows(body: unknown): Record<string, string>[] {
  const list = Array.isArray(body) ? body : isObject(body) && Array.isArray(body.rows) ? body.rows : isObject(body) ? [body] : null;
  if (!list) throw new Error("send a JSON object, an array of objects, or { \"rows\": [...] }");
  if (!list.length) throw new Error("no rows in the request");
  if (list.length > WEBHOOK_MAX_ROWS) throw new Error(`too many rows in one request (max 1,000)`);
  return list.map((item, i) => {
    if (!isObject(item)) throw new Error(`row ${i + 1} is not a JSON object`);
    const out: Record<string, string> = {};
    flatten(item, "", 1, out);
    return out;
  });
}
