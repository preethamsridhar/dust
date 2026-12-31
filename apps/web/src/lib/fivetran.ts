/** The form of the Send to Fivetran dialog. */
export interface FivetranForm {
  url: string;
  header: string;
  secret: string;
}

/** What the server remembers of the last send: never the secret itself. */
export interface FivetranLast {
  url: string;
  header: string;
  hasSecret: boolean;
}

export type FivetranBody = { url: string; header?: string; secret?: string };

const HOOK = /^https:\/\/webhooks\.fivetran\.com\/webhooks\/[A-Za-z0-9_-]+$/;

/** The request body, or what is wrong. A blank secret with the saved header keeps the saved secret. */
export function fivetranBody(f: FivetranForm, last?: FivetranLast | null): FivetranBody | { error: string } {
  const url = f.url.trim();
  const header = f.header.trim();
  if (!url) return { error: "Paste the webhook URL from your Fivetran Webhooks connection." };
  if (!HOOK.test(url)) return { error: "A Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>." };
  if (!f.secret) {
    if (header && last?.hasSecret && last.header === header && last.url === url) return { url };
    if (header) return { error: `Give the secret for the ${header} header, or leave both empty.` };
    return { url, header: "" };
  }
  if (!header) return { error: "Name the header the secret goes in, as set in Fivetran." };
  return { url, header, secret: f.secret };
}

/** The toast after a send. */
export function fivetranSummary(r: { rows: number; batches: number }): string {
  return `Sent ${r.rows.toLocaleString("en-US")} ${r.rows === 1 ? "row" : "rows"} to Fivetran: it loads them into your warehouse on its next sync.`;
}
