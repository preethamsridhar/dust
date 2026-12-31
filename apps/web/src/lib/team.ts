// Team accounts in the app: who may do what, and the checks the server makes, in its words.

export type Role = "viewer" | "editor" | "admin";

export const ROLES: Role[] = ["viewer", "editor", "admin"];

const NOTES: Record<Role, string> = {
  viewer: "Sees every table; changes nothing.",
  editor: "Edits and runs tables, which spends provider credits.",
  admin: "Also changes settings and API keys, and manages people.",
};

export const roleNote = (r: Role) => NOTES[r];

/** No role means this Dust has no accounts: whoever reaches it can do everything. */
export const canEdit = (r: Role | undefined) => r !== "viewer";
export const canAdmin = (r: Role | undefined) => r === undefined || r === "admin";

export const MIN_PASSWORD = 10;

export function passwordProblem(p: string): string {
  return [...p].length < MIN_PASSWORD ? `A password needs at least ${MIN_PASSWORD} characters.` : "";
}

/** "" when the server would take this new person, or why not. */
export function newUserProblem(f: { email: string; password: string }): string {
  if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(f.email.trim())) return "That isn't an email address.";
  return passwordProblem(f.password);
}

/** What single sign-on sent the browser back with, in the URL fragment: a one-time code to trade
 * for a session, or a problem to show; null when the fragment is anything else (a table's route). */
export function ssoReturn(hash: string): { code: string } | { error: string } | null {
  const params = new URLSearchParams(hash.replace(/^#/, ""));
  const code = params.get("sso");
  if (code) return { code };
  const error = params.get("sso-error");
  return error ? { error } : null;
}

export const SSO_ERROR_KEY = "dust.ssoError";

/** When an activity entry happened: "just now", "48 min ago", "6 h ago", then "Dec 29" (with the year if not this one). */
export function whenAgo(iso: string, now = new Date()): string {
  const at = new Date(iso);
  const secs = (now.getTime() - at.getTime()) / 1000;
  if (secs < 60) return "just now";
  if (secs < 3600) return `${Math.floor(secs / 60)} min ago`;
  if (secs < 86400) return `${Math.floor(secs / 3600)} h ago`;
  const sameYear = at.getUTCFullYear() === now.getUTCFullYear();
  return at.toLocaleDateString("en-US", { month: "short", day: "numeric", year: sameYear ? undefined : "numeric", timeZone: "UTC" });
}

export interface SharePerson {
  id: string;
  email: string;
  name: string;
  level?: "viewer" | "editor";
}

/** Who can see a table, as GET /tables/{id}/access gives it. */
export interface TableAccess {
  restricted: boolean;
  owner: SharePerson | null;
  people: SharePerson[];
  canChange?: boolean;
  /** Everyone in this Dust, to pick from: only for someone who can change it. */
  everyone?: SharePerson[];
}

/** A line saying who can see a table, with "you" for the signed-in person. */
export function shareSummary(access: Pick<TableAccess, "restricted" | "owner" | "people">, meId?: string): string {
  if (!access.restricted) return "Everyone in this Dust can see it.";
  const names = [access.owner, ...access.people].filter((p): p is SharePerson => p !== null).map((p) => (p.id === meId ? "you" : p.name || p.email));
  if (names.length === 0) return "Only admins can see it.";
  const shown = names.slice(0, 3);
  if (names.length > 3) return `Only ${shown.join(", ")} and ${names.length - 3} more, plus admins, can see it.`;
  return `Only ${shown.join(", ")} and admins can see it.`;
}
