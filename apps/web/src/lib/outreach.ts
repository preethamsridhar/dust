/** Outreach is connected by signing in: the server sends the browser back to /#outreach=<result>. */

/** Where the app was before the sign-in, kept across the trip to Outreach. */
export const OUTREACH_RETURN_KEY = "dust:outreach-return";

/** What to say on coming back from Outreach, and the table link to go back to; null for any other link. */
export function outreachReturn(hash: string, saved: string | null): { text: string; tone: "info" | "error"; hash: string } | null {
  const m = hash.match(/^#outreach=(.*)$/s);
  if (!m) return null;
  let result = m[1] ?? "";
  try {
    result = decodeURIComponent(result);
  } catch {
    // Shown as it came.
  }
  // Only a table link is a way back.
  const back = saved && /^#\/t\/[\w-]+(\/v\/[\w-]+)?$/.test(saved) ? saved : "";
  if (result === "connected") return { text: "Outreach is connected: Send → Add to a campaign can use your sequences.", tone: "info", hash: back };
  return { text: `Outreach isn't connected: ${result.slice(0, 300)}`, tone: "error", hash: back };
}
