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
