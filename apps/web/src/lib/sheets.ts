// Google Sheets import and export: checking a link before it's sent, and what an export did.

/** What writing a table into a tab did (POST /api/tables/:id/sheets/export). */
export interface SheetExportResult {
  tab: string;
  rows: number;
  created: boolean;
}

/** GET /api/tables/:id/sheets */
export interface SheetsInfo {
  configured: boolean;
  /** The service account's address: share a sheet with it so Dust can write to it. */
  email: string | null;
  defaultTab: string;
  last: { url: string; tab: string; rows: number; at: string } | null;
}

const BARE_ID = /^[A-Za-z0-9_-]{25,}$/;
const PATH_ID = /^\/spreadsheets(?:\/u\/\d+)?\/d\/[A-Za-z0-9_-]+(?:\/|$)/;

/** null when the text is a Google Sheets link (or a bare spreadsheet id), else what to do. */
export function checkSheetLink(text: string): string | null {
  const t = text.trim();
  if (BARE_ID.test(t)) return null;
  try {
    const u = new URL(t);
    if ((u.protocol === "https:" || u.protocol === "http:") && u.hostname === "docs.google.com" && PATH_ID.test(u.pathname)) return null;
  } catch {
    // not a URL
  }
  return "Paste the Google Sheet's link, like https://docs.google.com/spreadsheets/d/…/edit";
}

export function sheetExportToast(r: SheetExportResult): string {
  const rows = `${r.rows.toLocaleString("en")} row${r.rows === 1 ? "" : "s"}`;
  return r.created ? `Wrote ${rows} to a new tab, ${r.tab}.` : `Wrote ${rows} to the tab ${r.tab}, replacing what was there.`;
}
