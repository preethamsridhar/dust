// Helpers for the inbound webhook dialog.

export interface HookDeliveryInfo {
  at: string;
  status: number;
  added: number;
  updated: number;
  error: string | null;
  deliveryId: string | null;
}

export const hookUrl = (origin: string, path: string) => origin.replace(/\/+$/, "") + path;

const sh = (s: string) => `'${s.replace(/'/g, `'\''`)}'`;
const EXAMPLE = JSON.stringify({ email: "ada@acme.example", "First name": "Ada" });

/** For tools that can't sign: the secret goes in a header. */
export const secretCurl = (url: string, secret: string) =>
  `curl -X POST ${sh(url)} -H 'Content-Type: application/json' -H ${sh(`X-Dust-Secret: ${secret}`)} --data ${sh(EXAMPLE)}`;

/** Signing in Node: HMAC-SHA256 of "<unix seconds>.<raw body>". */
export const signingSnippet = (url: string) =>
  [
    `import { createHmac } from "node:crypto";`,
    ``,
    `const body = JSON.stringify(${EXAMPLE});`,
    `const t = Math.floor(Date.now() / 1000);`,
    `const sig = createHmac("sha256", process.env.DUST_HOOK_SECRET).update(\`\${t}.\${body}\`).digest("hex");`,
    `await fetch(${JSON.stringify(url)}, {`,
    `  method: "POST",`,
    `  headers: { "Content-Type": "application/json", "X-Dust-Signature": \`t=\${t},v1=\${sig}\` },`,
    `  body,`,
    `});`,
  ].join("\n");

export function deliveryLine(d: HookDeliveryInfo): string {
  if (d.status >= 400) return `refused: ${d.error ?? `HTTP ${d.status}`}`;
  if (d.error) return d.error;
  const parts = [d.added && `${d.added} added`, d.updated && `${d.updated} updated`].filter(Boolean);
  return parts.length ? parts.join(", ") : "nothing to add";
}
