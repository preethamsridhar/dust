import { useEffect, useState } from "react";
import { api } from "../lib/api.ts";
import { buildFindRequest, findToast, noRowsMessage, type FindForm, type FindKind, type FindProvider } from "../lib/find.ts";
import { Loader2 } from "./icons.tsx";
import { Button, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

const KINDS: { value: FindKind; label: string }[] = [
  { value: "people", label: "People" },
  { value: "companies", label: "Companies" },
];

/** Builds a list from scratch: searches a provider for people or companies into a new table. */
export function FindDialog({
  onFound,
  onClose,
  onOpenSettings,
}: {
  onFound: (tableId: string, message: string) => void;
  onClose: () => void;
  onOpenSettings: () => void;
}) {
  const [providers, setProviders] = useState<FindProvider[] | null>(null);
  const [form, setForm] = useState<FindForm>({
    provider: "apollo",
    kind: "people",
    titles: "",
    keywords: "",
    locations: "",
    domains: "",
    similarTo: "",
    technologies: "",
    hiring: "",
    fundedWithin: "",
    intentProduct: "",
    minIntent: "",
    activeDays: "",
    minEmployees: "",
    maxEmployees: "",
    limit: "100",
    name: "",
  });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<FindForm>) => setForm((f) => ({ ...f, ...patch }));

  useEffect(() => {
    let live = true;
    api
      .findProviders()
      .then((list) => {
        if (!live) return;
        setProviders(list);
        // Start on a provider that has a key.
        const ready = list.find((p) => p.configured);
        if (ready) setForm((f) => ({ ...f, provider: ready.id, kind: ready.cost[f.kind] !== undefined ? f.kind : "companies" }));
      })
      .catch((e: unknown) => live && setError(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, []);

  const provider = providers?.find((p) => p.id === form.provider);
  const people = form.kind === "people";
  const ocean = form.provider === "ocean";
  const g2 = form.provider === "g2";
  // A provider that can't find this kind (Ocean.io finds only companies).
  const canFind = (p: FindProvider | undefined, k: FindKind) => !p || p.cost[k] !== undefined;
  const pick = (id: string) => {
    const p = providers?.find((x) => x.id === id);
    set(canFind(p, form.kind) ? { provider: id } : { provider: id, kind: form.kind === "people" ? "companies" : "people" });
  };

  const submit = async () => {
    const req = buildFindRequest(form);
    if ("error" in req) return setError(req.error);
    setBusy(true);
    setError("");
    try {
      const res = await api.find(req);
      if (!res.table) {
        setError(noRowsMessage(res, form.kind, provider?.name ?? form.provider));
        setBusy(false);
        return;
      }
      onFound(res.table.id, findToast(res, form.kind, provider?.name ?? form.provider));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return (
    <Dialog
      wide
      title="Find people or companies"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          {provider && !provider.configured ? (
            <Button variant="primary" onClick={onOpenSettings}>
              Open Settings
            </Button>
          ) : (
            <Button variant="primary" onClick={() => void submit()} disabled={busy || !providers}>
              {busy && <Loader2 size={13} className="animate-spin" />}
              {people ? "Find people" : "Find companies"}
            </Button>
          )}
        </>
      }
    >
      <ErrorText>{error}</ErrorText>
      <p className="mb-3 text-sm text-stone-600">
        Build a list from scratch. Dust searches a data provider with your own key and puts what it finds in a new table, ready to enrich.
      </p>
      <div className="mb-3 flex flex-wrap items-center gap-3">
        <div role="radiogroup" aria-label="What to find" className="inline-flex rounded-md border border-stone-200 p-0.5">
          {KINDS.map((k) => (
            <button
              key={k.value}
              role="radio"
              aria-checked={form.kind === k.value}
              disabled={!canFind(provider, k.value)}
              title={canFind(provider, k.value) ? undefined : `${provider?.name} finds only ${form.kind}`}
              onClick={() => set({ kind: k.value })}
              className={`rounded px-2.5 py-1 text-xs ${form.kind === k.value ? "bg-stone-900 text-white" : "text-stone-600 hover:bg-stone-100 disabled:cursor-not-allowed disabled:opacity-40"}`}
            >
              {k.label}
            </button>
          ))}
        </div>
        <div className="w-56">
          <Select
            value={form.provider}
            onChange={pick}
            aria-label="Search with"
            options={(providers ?? [{ id: "apollo", name: "Apollo", configured: false }]).map((p) => ({
              value: p.id,
              label: p.configured ? p.name : `${p.name} (no key yet)`,
            }))}
          />
        </div>
      </div>
      {provider && !provider.configured && (
        <p className="mb-3 rounded-md bg-amber-50 px-3 py-2 text-sm text-amber-900">Add your {provider.name} API key in Settings first.</p>
      )}
      {people && (
        <Field label="Job titles" hint="Separate with commas. Similar titles match too.">
          <input className={inputClass} placeholder="VP Sales, Head of Sales" value={form.titles} onChange={(e) => set({ titles: e.target.value })} />
        </Field>
      )}
      {g2 && (
        <fieldset className="mb-3 rounded-lg border border-stone-200 px-3 pt-2">
          <legend className="px-1 text-xs font-medium text-stone-700">Buyer intent on G2</legend>
          <Field label="Your product on G2" hint="Its slug or link, as in g2.com/products/<slug>. Finds companies researching it, its category or its competitors.">
            <input className={inputClass} placeholder="your-product" value={form.intentProduct} onChange={(e) => set({ intentProduct: e.target.value })} />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Lowest intent score" hint="0 to 100, from the last 7 days.">
              <input className={inputClass} inputMode="numeric" placeholder="70" value={form.minIntent} onChange={(e) => set({ minIntent: e.target.value })} />
            </Field>
            <Field label="Active in the last">
              <Select
                value={form.activeDays}
                onChange={(v) => set({ activeDays: v })}
                options={[
                  { value: "7", label: "7 days" },
                  { value: "14", label: "14 days" },
                  { value: "", label: "30 days" },
                  { value: "90", label: "90 days" },
                ]}
              />
            </Field>
          </div>
        </fieldset>
      )}
      {!people && !g2 && (
        <Field label="Similar to (lookalikes)" hint={ocean ? "Companies like these. Separate domains with commas." : "Ocean.io finds lookalikes: pick it under Search with."}>
          <input className={inputClass} placeholder="attio.com, hubspot.com" value={form.similarTo} onChange={(e) => set({ similarTo: e.target.value })} />
        </Field>
      )}
      {!g2 && (
      <div className="grid grid-cols-2 gap-3">
        {!ocean && (
          <Field label={people ? "Company industry or keywords" : "Industry or keywords"}>
            <input className={inputClass} placeholder="software, fintech" value={form.keywords} onChange={(e) => set({ keywords: e.target.value })} />
          </Field>
        )}
        <Field label={ocean ? "Countries" : "Locations"} hint={ocean ? "Two-letter codes." : undefined}>
          <input
            className={inputClass}
            placeholder={ocean ? "us, de, gb" : form.provider === "prospeo" ? "Texas, United States; London, United Kingdom" : "Texas, United Kingdom"}
            title="Separate places with commas, or with semicolons when a place has commas in it"
            value={form.locations} onChange={(e) => set({ locations: e.target.value })} />
        </Field>
        <Field label="Fewest employees">
          <input className={inputClass} inputMode="numeric" placeholder="50" value={form.minEmployees} onChange={(e) => set({ minEmployees: e.target.value })} />
        </Field>
        <Field label="Most employees">
          <input className={inputClass} inputMode="numeric" placeholder="1,000" value={form.maxEmployees} onChange={(e) => set({ maxEmployees: e.target.value })} />
        </Field>
      </div>
      )}
      <Field label={people ? "Only at these companies (domains)" : "Only these domains"} hint="Optional. Separate with commas.">
        <input className={inputClass} placeholder="acme.example, globex.example" value={form.domains} onChange={(e) => set({ domains: e.target.value })} />
      </Field>
      {form.provider === "apollo" && (
        <fieldset className="mb-3 rounded-lg border border-stone-200 px-3 pt-2">
          <legend className="px-1 text-xs font-medium text-stone-700">Buying signals</legend>
          <div className={people ? "" : "grid grid-cols-2 gap-3"}>
            <Field label={people ? "Their company uses" : "Uses"} hint="Tools in use now. Separate with commas.">
              <input className={inputClass} placeholder="Salesforce, HubSpot" value={form.technologies} onChange={(e) => set({ technologies: e.target.value })} />
            </Field>
            {!people && (
              <Field label="Hiring for" hint="Job titles in open postings.">
                <input className={inputClass} placeholder="SDR, Account Executive" value={form.hiring} onChange={(e) => set({ hiring: e.target.value })} />
              </Field>
            )}
          </div>
          {!people && (
            <Field label="Raised a round">
              <Select
                value={form.fundedWithin}
                onChange={(v) => set({ fundedWithin: v })}
                options={[
                  { value: "", label: "Any time, or never" },
                  { value: "3", label: "In the last 3 months" },
                  { value: "6", label: "In the last 6 months" },
                  { value: "12", label: "In the last year" },
                  { value: "24", label: "In the last 2 years" },
                ]}
              />
            </Field>
          )}
        </fieldset>
      )}
      <div className="grid grid-cols-2 gap-3">
        <Field label="Table name" hint="Named after the filters when left blank.">
          <input className={inputClass} value={form.name} onChange={(e) => set({ name: e.target.value })} />
        </Field>
        <Field label={people ? "Most people to find" : "Most companies to find"} hint={provider?.cost[form.kind] ?? "Up to 1,000."}>
          <input className={inputClass} inputMode="numeric" value={form.limit} onChange={(e) => set({ limit: e.target.value })} />
        </Field>
      </div>
    </Dialog>
  );
}
