import { useEffect, useState } from "react";
import { api, setToken, type AuditEntry, type TeamUser } from "../lib/api.ts";
import { canAdmin, newUserProblem, passwordProblem, ROLES, roleNote, SSO_ERROR_KEY, type Role, whenAgo } from "../lib/team.ts";
import { Badge, Button, Dialog, ErrorText, Field, inputClass } from "./ui.tsx";

/** People and your own account. With no accounts yet, it creates the first admin, which turns
 * sign-in on for everyone. */
export function TeamDialog({ me, onClose, onChanged }: { me: TeamUser | null; onClose: () => void; onChanged: () => void }) {
  const admin = canAdmin(me?.role);
  const [people, setPeople] = useState<TeamUser[] | null>(null);
  const [error, setError] = useState("");
  const [form, setForm] = useState({ email: "", name: "", role: "editor" as Role, password: "" });
  const [busy, setBusy] = useState(false);
  const [pw, setPw] = useState({ current: "", next: "" });
  const [pwNote, setPwNote] = useState("");

  const load = () =>
    api
      .users()
      .then(setPeople)
      .catch((e: Error) => setError(e.message));
  useEffect(() => {
    if (admin) void load();
  }, [admin]);

  const first = admin && people !== null && people.length === 0;

  const add = async () => {
    const problem = newUserProblem(form);
    if (problem) return setError(problem);
    setBusy(true);
    setError("");
    try {
      await api.addUser({ ...form, email: form.email.trim(), name: form.name.trim() });
      if (first) {
        // Sign-in is on now: sign this browser in as the new admin.
        const { token } = await api.login(form.email.trim(), form.password);
        setToken(token);
        onChanged();
      }
      setForm({ email: "", name: "", role: "editor", password: "" });
      await load();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const change = async (u: TeamUser, patch: { role?: Role }) => {
    setError("");
    try {
      await api.updateUser(u.id, patch);
      await load();
      if (u.id === me?.id) onChanged();
    } catch (e) {
      setError((e as Error).message);
    }
  };

  const remove = async (u: TeamUser) => {
    setError("");
    try {
      await api.removeUser(u.id);
      await load();
    } catch (e) {
      setError((e as Error).message);
    }
  };

  const changePassword = async () => {
    const problem = passwordProblem(pw.next);
    if (problem) return setPwNote(problem);
    try {
      await api.changePassword(pw.current, pw.next);
      setPw({ current: "", next: "" });
      setPwNote("Password changed. You're signed out everywhere else.");
    } catch (e) {
      setPwNote((e as Error).message);
    }
  };

  const signOut = async () => {
    await api.logout().catch(() => undefined);
    setToken("");
    location.reload();
  };

  return (
    <Dialog title="People" onClose={onClose} footer={<Button onClick={onClose}>Done</Button>}>
      <ErrorText>{error}</ErrorText>
      {me && (
        <section aria-label="Your account" className="mb-4 rounded-lg border border-stone-200 p-3">
          <div className="mb-2 flex items-center gap-2 text-sm">
            <span className="font-medium">{me.name}</span>
            <span className="text-stone-500">{me.email}</span>
            <Badge tone="blue">{me.role}</Badge>
            <Button size="sm" variant="ghost" className="ml-auto" onClick={signOut}>
              Sign out
            </Button>
          </div>
          <div className="flex gap-2">
            <input type="password" aria-label="Current password" placeholder="Current password" autoComplete="current-password" className={inputClass} value={pw.current} onChange={(e) => setPw({ ...pw, current: e.target.value })} />
            <input type="password" aria-label="New password" placeholder="New password" autoComplete="new-password" className={inputClass} value={pw.next} onChange={(e) => setPw({ ...pw, next: e.target.value })} />
            <Button size="sm" className="shrink-0 whitespace-nowrap" onClick={changePassword} disabled={!pw.current || !pw.next}>
              Change password
            </Button>
          </div>
          {pwNote && <p role="status" className="mt-1 text-xs text-stone-600">{pwNote}</p>}
        </section>
      )}

      {!admin ? (
        <p className="text-sm text-stone-600">Only an admin can add people or change roles.</p>
      ) : people === null ? (
        <p className="text-sm text-stone-500">Loading…</p>
      ) : (
        <>
          {first ? (
            <p className="mb-3 text-sm text-stone-600">
              Anyone who can reach this Dust can use it now. Add the first account, an admin, and from then on everyone signs in with an email and
              password. The server token (DUST_TOKEN) still works for the CLI and MCP.
            </p>
          ) : (
            <ul aria-label="People" className="mb-4 divide-y divide-stone-200 rounded-lg border border-stone-200">
              {people.map((u) => (
                <li key={u.id} className="flex items-center gap-2 px-3 py-2 text-sm">
                  <span className="max-w-[40%] shrink-0 truncate font-medium">{u.name}</span>
                  <span className="min-w-0 truncate text-stone-500">{u.email}</span>
                  {u.active === false && (
                    <span className="shrink-0 whitespace-nowrap" title="Turned off by your identity provider (SCIM): they can't sign in until it turns them back on.">
                      <Badge tone="amber">turned off</Badge>
                    </span>
                  )}
                  <select aria-label={`Role for ${u.email}`} className="ml-auto h-7 w-24 shrink-0 rounded-md border border-stone-300 bg-white px-1.5 text-[13px] focus:border-stone-500 focus:outline-none" value={u.role} onChange={(e) => change(u, { role: e.target.value as Role })}>
                    {ROLES.map((r) => (
                      <option key={r} value={r}>
                        {r}
                      </option>
                    ))}
                  </select>
                  <Button size="sm" variant="ghost" aria-label={`Remove ${u.email}`} onClick={() => remove(u)} disabled={u.id === me?.id}>
                    Remove
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <fieldset aria-label={first ? "First admin" : "Add a person"} className="rounded-lg border border-stone-200 p-3">
            <legend className="px-1 text-sm font-medium">{first ? "First admin" : "Add a person"}</legend>
            <div className="grid grid-cols-2 gap-2">
              <Field label="Email">
                <input type="email" autoComplete="off" className={inputClass} value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} />
              </Field>
              <Field label="Name">
                <input className={inputClass} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
              </Field>
              <Field label={first ? "Password" : "Starting password"} hint={first ? undefined : "Share it with them; they can change it."}>
                <input type="password" autoComplete="new-password" className={inputClass} value={form.password} onChange={(e) => setForm({ ...form, password: e.target.value })} />
              </Field>
              {!first && (
                <Field label="Role" hint={roleNote(form.role)}>
                  <select className={inputClass} value={form.role} onChange={(e) => setForm({ ...form, role: e.target.value as Role })}>
                    {ROLES.map((r) => (
                      <option key={r} value={r}>
                        {r}
                      </option>
                    ))}
                  </select>
                </Field>
              )}
            </div>
            <Button className="mt-2" onClick={add} disabled={busy || !form.email || !form.password}>
              {first ? "Create admin and turn on sign-in" : "Add person"}
            </Button>
          </fieldset>
          {!first && <ActivityLog />}
        </>
      )}
    </Dialog>
  );
}

/** Who changed, ran or exported what, newest first, for admins: the audit log. */
function ActivityLog() {
  const [entries, setEntries] = useState<AuditEntry[] | null>(null);
  const [next, setNext] = useState<number | null>(null);
  const [error, setError] = useState("");
  const more = (before?: number) =>
    api
      .audit(before)
      .then((r) => {
        setEntries((old) => [...(before ? (old ?? []) : []), ...r.entries]);
        setNext(r.next);
      })
      .catch((e: Error) => setError(e.message));
  useEffect(() => {
    void more();
  }, []);
  return (
    <section aria-label="Activity" className="mt-4">
      <h3 className="mb-1.5 text-sm font-medium">Activity</h3>
      {error && <ErrorText>{error}</ErrorText>}
      {entries?.length === 0 && <p className="text-[13px] text-stone-500">Nothing yet.</p>}
      {entries && entries.length > 0 && (
        <ol className="max-h-56 divide-y divide-stone-100 overflow-y-auto rounded-lg border border-stone-200 text-[13px]">
          {entries.map((x) => (
            <li key={x.id} className="flex items-baseline gap-2 px-3 py-1.5">
              <span className="min-w-0 truncate text-stone-500">{x.actor}</span>
              <span className="min-w-0 flex-1 truncate">{x.action}</span>
              <time dateTime={x.at} title={new Date(x.at).toLocaleString()} className="shrink-0 text-stone-400">
                {whenAgo(x.at)}
              </time>
            </li>
          ))}
        </ol>
      )}
      {next !== null && (
        <Button variant="secondary" className="mt-2" onClick={() => void more(next)}>
          Show older
        </Button>
      )}
    </section>
  );
}

/** The sign-in screen, or the server-token prompt when this Dust has no accounts. */
export function AccessGate() {
  const [mode, setMode] = useState<"signin" | "token" | null>(null);
  const [sso, setSso] = useState<string | null>(null);
  const [email, setEmail] = useState("");
  const [secret, setSecret] = useState("");
  // A problem single sign-on came back with (see main.tsx).
  const [error, setError] = useState(() => {
    const e = sessionStorage.getItem(SSO_ERROR_KEY) ?? "";
    sessionStorage.removeItem(SSO_ERROR_KEY);
    return e;
  });
  useEffect(() => {
    api
      .authStatus()
      .then((s) => {
        setMode(s.users ? "signin" : "token");
        setSso(s.users && s.oidc ? s.oidc.name : null);
      })
      .catch(() => setMode("token"));
  }, []);

  const submit = async () => {
    setError("");
    try {
      if (mode === "signin") {
        const { token } = await api.login(email.trim(), secret);
        setToken(token);
      } else {
        setToken(secret.trim());
        await api.tables();
      }
      location.reload();
    } catch (e) {
      if (mode === "token") setToken("");
      setError(mode === "signin" ? (e as Error).message : "That token didn't work.");
    }
  };

  if (!mode) return null;
  return (
    <Dialog title={mode === "signin" ? "Sign in to Dust" : "Access token required"} onClose={() => undefined}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        {sso && (
          <>
            <a href="/api/auth/oidc/start" className="mb-3 flex h-8 w-full items-center justify-center rounded-md bg-stone-900 text-[13px] font-medium text-white hover:bg-stone-700">
              Sign in with {sso}
            </a>
            <p className="mb-3 text-center text-xs text-stone-500">or with your email and password</p>
          </>
        )}
        <ErrorText>{error}</ErrorText>
        {mode === "signin" ? (
          <Field label="Email">
            <input type="email" autoComplete="username" className={inputClass} value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
        ) : (
          <p className="mb-3 text-sm text-stone-600">This Dust server is protected. Enter the token set in its DUST_TOKEN variable.</p>
        )}
        <Field label={mode === "signin" ? "Password" : "Token"}>
          <input type="password" autoComplete={mode === "signin" ? "current-password" : "off"} className={inputClass} value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
        <Button type="submit" variant={sso ? "secondary" : "primary"}>
          {mode === "signin" ? "Sign in" : "Continue"}
        </Button>
        <p className="mt-2 text-xs text-stone-500">
          {mode === "signin" ? "Ask an admin of this Dust for an account." : "The token is kept in this browser's local storage."}
        </p>
      </form>
    </Dialog>
  );
}
