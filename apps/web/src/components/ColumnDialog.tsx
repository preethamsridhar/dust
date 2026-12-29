import { isRunnable, REFRESH_EVERY, type Column, type ColumnConfig, type FormulaConfig, type RecipeId } from "@dust/core";
import { ArrowDown, ArrowUp, Calculator, Globe, RefreshCw, Sparkles, Type, Wand2, Webhook, Zap } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import { api, type Meta } from "../lib/api.ts";
import { guessColumn } from "../lib/state.ts";
import { EMPTY_HTTP, HttpFields, type HttpDraft } from "./HttpFields.tsx";
import { Badge, Button, cx, Dialog, ErrorText, Field, inputClass, Select } from "./ui.tsx";

type Kind = ColumnConfig["type"];

const KINDS: { kind: Kind; label: string; icon: typeof Type; blurb: string }[] = [
  { kind: "text", label: "Text", icon: Type, blurb: "Type or paste values." },
  { kind: "formula", label: "Formula", icon: Calculator, blurb: "Derive a value from other columns." },
  { kind: "enrich", label: "Enrichment", icon: Wand2, blurb: "Waterfall across data providers." },
  { kind: "ai", label: "AI research", icon: Sparkles, blurb: "Ask Claude per row, with web search." },
  { kind: "http", label: "HTTP request", icon: Webhook, blurb: "Call any API per row and keep a field." },
];

const FORMULAS: { value: FormulaConfig["op"]; label: string }[] = [
  { value: "domain", label: "Domain from URL or email" },
  { value: "first_name", label: "First name from full name" },
  { value: "last_name", label: "Last name from full name" },
  { value: "template", label: "Combine columns (template)" },
  { value: "lower", label: "Lowercase" },
  { value: "trim", label: "Trim spaces" },
];

interface ProviderRow {
  id: string;
  enabled: boolean;
}

export function ColumnDialog({
  tableId,
  columns,
  meta,
  existing,
  onClose,
  onSaved,
  onOpenSettings,
  rowCount = 0,
}: {
  /** Rows in the table, to say what a schedule will cost. */
  rowCount?: number;
  tableId: string;
  columns: Column[];
  meta: Meta;
  existing?: Column;
  onClose: () => void;
  onSaved: (col: Column, runNow: boolean) => void;
  onOpenSettings: () => void;
}) {
  const others = columns.filter((c) => c.id !== existing?.id);
  const colOptions = others.map((c) => ({ value: c.id, label: c.name }));
  const cfg = existing?.config;

  const [kind, setKind] = useState<Kind>(cfg?.type ?? "enrich");
  const [name, setName] = useState(existing?.name ?? "");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [runNow, setRunNow] = useState(!existing);

  // formula
  const [op, setOp] = useState<FormulaConfig["op"]>(cfg?.type === "formula" ? cfg.op : "domain");
  const [source, setSource] = useState(cfg?.type === "formula" ? (cfg.source ?? "") : (guessColumn("domain", others) ?? ""));
  const [template, setTemplate] = useState(cfg?.type === "formula" ? (cfg.template ?? "") : "");

  // enrich
  const [recipeId, setRecipeId] = useState<RecipeId>(cfg?.type === "enrich" ? cfg.recipe : "work_email");
  const recipe = meta.recipes.find((r) => r.id === recipeId)!;
  const [output, setOutput] = useState(cfg?.type === "enrich" ? cfg.output : recipe.outputs[0]!.name);
  const [inputs, setInputs] = useState<Record<string, string>>(() =>
    cfg?.type === "enrich"
      ? cfg.inputs
      : Object.fromEntries(recipe.inputs.map((i) => [i.name, guessColumn(i.name, others) ?? ""])),
  );
  const providerRows = (rid: RecipeId, chosen?: string[]): ProviderRow[] => {
    const r = meta.recipes.find((x) => x.id === rid)!;
    const order = chosen ?? r.defaultProviders;
    const all = meta.providers.filter((p) => p.recipes.includes(rid)).map((p) => p.id);
    return [...order.filter((id) => all.includes(id)).map((id) => ({ id, enabled: true })), ...all.filter((id) => !order.includes(id)).map((id) => ({ id, enabled: false }))];
  };
  const [providers, setProviders] = useState<ProviderRow[]>(() =>
    providerRows(recipeId, cfg?.type === "enrich" ? cfg.providers : undefined),
  );
  const [minConfidence, setMinConfidence] = useState(cfg?.type === "enrich" && cfg.minConfidence !== undefined ? String(cfg.minConfidence) : "");

  // ai
  const [prompt, setPrompt] = useState(cfg?.type === "ai" ? cfg.prompt : "");
  const [webSearch, setWebSearch] = useState(cfg?.type === "ai" ? cfg.webSearch : true);
  const [effort, setEffort] = useState(cfg?.type === "ai" ? (cfg.effort ?? "") : "");
  const [model, setModel] = useState(cfg?.type === "ai" ? (cfg.model ?? "") : "");
  const [autoRun, setAutoRun] = useState(cfg && isRunnable(cfg.type) && "autoRun" in cfg ? Boolean(cfg.autoRun) : false);
  const [refresh, setRefresh] = useState<string>(cfg && "refresh" in cfg && cfg.refresh ? cfg.refresh : "");
  const [http, setHttp] = useState<HttpDraft>(() => {
    if (cfg?.type !== "http") return EMPTY_HTTP;
    const { type: _t, autoRun: _a, refresh: _r, ...rest } = cfg;
    return { ...EMPTY_HTTP, ...rest };
  });
  const promptRef = useRef<HTMLTextAreaElement>(null);

  const changeRecipe = (rid: RecipeId) => {
    const r = meta.recipes.find((x) => x.id === rid)!;
    setRecipeId(rid);
    setOutput(r.outputs[0]!.name);
    setInputs(Object.fromEntries(r.inputs.map((i) => [i.name, inputs[i.name] || guessColumn(i.name, others) || ""])));
    setProviders(providerRows(rid));
  };

  const move = (i: number, d: -1 | 1) => {
    const next = [...providers];
    const j = i + d;
    if (j < 0 || j >= next.length) return;
    [next[i], next[j]] = [next[j]!, next[i]!];
    setProviders(next);
  };

  const insertRef = (colName: string) => {
    const el = promptRef.current;
    const token = `{{${colName}}}`;
    if (!el) return setPrompt((p) => p + token);
    const start = el.selectionStart ?? prompt.length;
    const end = el.selectionEnd ?? prompt.length;
    setPrompt(prompt.slice(0, start) + token + prompt.slice(end));
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(start + token.length, start + token.length);
    });
  };

  const suggestedName = useMemo(() => {
    if (kind === "enrich") return recipe.outputs.find((o) => o.name === output)?.label ?? "Enriched";
    if (kind === "formula") return op === "domain" ? "Domain" : op === "first_name" ? "First name" : op === "last_name" ? "Last name" : "Combined";
    if (kind === "ai") return "AI research";
    if (kind === "http") return http.extract?.split(/[.[]]/).filter(Boolean).pop()?.replace(/^./, (c) => c.toUpperCase()) || "API result";
    return "New column";
  }, [kind, recipe, output, op, http.extract]);

  const schedule = refresh ? { refresh: refresh as "hourly" | "daily" | "weekly" } : {};
  const buildConfig = (): ColumnConfig => {
    switch (kind) {
      case "text":
        return { type: "text" };
      case "formula":
        return op === "template" ? { type: "formula", op, template } : { type: "formula", op, source };
      case "enrich": {
        const min = minConfidence.trim() === "" ? undefined : Number(minConfidence);
        return {
          type: "enrich",
          recipe: recipeId,
          output,
          inputs: Object.fromEntries(Object.entries(inputs).filter(([, v]) => v)),
          providers: providers.filter((p) => p.enabled).map((p) => p.id),
          ...(min !== undefined && !Number.isNaN(min) ? { minConfidence: min } : {}),
          autoRun,
          ...schedule,
        };
      }
      case "ai":
        return {
          type: "ai",
          prompt,
          webSearch,
          autoRun,
          ...schedule,
          ...(model.trim() ? { model: model.trim() } : {}),
          ...(effort ? { effort: effort as "low" | "medium" | "high" } : {}),
        };
      case "http":
        return { type: "http", ...http, autoRun, ...schedule };
    }
  };

  const save = async () => {
    setError("");
    if (kind === "enrich" && !providers.some((p) => p.enabled)) return setError("Turn on at least one provider.");
    setSaving(true);
    try {
      const finalName = name.trim() || suggestedName;
      const config = buildConfig();
      const col = existing
        ? await api.updateColumn(tableId, existing.id, { name: finalName, config })
        : await api.addColumn(tableId, finalName, config);
      onSaved(col, runNow && isRunnable(kind));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setSaving(false);
    }
  };

  const providerInfo = (id: string) => meta.providers.find((p) => p.id === id)!;

  return (
    <Dialog
      wide
      title={existing ? `Edit “${existing.name}”` : "Add column"}
      onClose={onClose}
      footer={
        <>
          {isRunnable(kind) && (
            <label className="mr-auto flex items-center gap-2 text-sm text-stone-600">
              <input type="checkbox" checked={runNow} onChange={(e) => setRunNow(e.target.checked)} />
              Run on empty rows after saving
            </label>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={save} disabled={saving}>
            {existing ? "Save" : "Add column"}
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>

      {!existing && (
        <div className="mb-4 grid grid-cols-2 gap-2 sm:grid-cols-5">
          {KINDS.map(({ kind: k, label, icon: Icon, blurb }) => (
            <button
              key={k}
              onClick={() => setKind(k)}
              className={cx(
                "rounded-lg border p-2.5 text-left transition-colors",
                kind === k ? "border-stone-900 bg-stone-50 ring-1 ring-stone-900" : "border-stone-200 hover:border-stone-400",
              )}
            >
              <Icon size={16} className="mb-1 text-accent" />
              <div className="text-sm font-medium">{label}</div>
              <div className="text-xs leading-snug text-stone-500">{blurb}</div>
            </button>
          ))}
        </div>
      )}

      <Field label="Column name">
        <input className={inputClass} value={name} placeholder={suggestedName} onChange={(e) => setName(e.target.value)} />
      </Field>

      {kind === "formula" && (
        <>
          <Field label="Formula">
            <Select value={op} onChange={(v) => setOp(v as FormulaConfig["op"])} options={FORMULAS} />
          </Field>
          {op === "template" ? (
            <Field label="Template" hint="Use {{Column name}} to insert a value from the same row.">
              <input className={inputClass} value={template} placeholder="{{First name}} {{Last name}}" onChange={(e) => setTemplate(e.target.value)} />
            </Field>
          ) : (
            <Field label="From column">
              <Select value={source} onChange={setSource} options={colOptions} placeholder="Pick a column" />
            </Field>
          )}
        </>
      )}

      {kind === "enrich" && (
        <>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Enrichment">
              <Select
                value={recipeId}
                onChange={(v) => changeRecipe(v as RecipeId)}
                options={meta.recipes.map((r) => ({ value: r.id, label: r.label }))}
              />
            </Field>
            <Field label="Show in this column">
              <Select value={output} onChange={setOutput} options={recipe.outputs.map((o) => ({ value: o.name, label: o.label }))} />
            </Field>
          </div>
          <p className="-mt-1 mb-3 text-xs text-stone-500">{recipe.description}</p>

          <div className="mb-3 rounded-lg border border-stone-200 p-3">
            <div className="mb-2 text-xs font-medium text-stone-600">Inputs</div>
            <div className="grid grid-cols-2 gap-x-3">
              {recipe.inputs.map((i) => (
                <Field key={i.name} label={`${i.label}${i.required ? "" : " (optional)"}`}>
                  <Select
                    value={inputs[i.name] ?? ""}
                    onChange={(v) => setInputs({ ...inputs, [i.name]: v })}
                    options={colOptions}
                    placeholder={i.required ? "Pick a column" : "None"}
                  />
                </Field>
              ))}
            </div>
          </div>

          <div className="mb-3 rounded-lg border border-stone-200 p-3">
            <div className="mb-1 text-xs font-medium text-stone-600">Waterfall</div>
            <p className="mb-2 text-xs text-stone-500">
              Tried top to bottom; the first answer wins, so later providers only see rows the earlier ones missed. Put free and cheap sources first.
            </p>
            <ol className="space-y-1">
              {providers.map((p, i) => {
                const info = providerInfo(p.id);
                const missingKey = info.needsKey && !info.keySource;
                return (
                  <li key={p.id} className={cx("flex items-center gap-2 rounded-md border px-2 py-1.5", p.enabled ? "border-stone-300 bg-white" : "border-dashed border-stone-200 bg-stone-50 text-stone-400")}>
                    <input
                      type="checkbox"
                      aria-label={`Use ${info.name}`}
                      checked={p.enabled}
                      onChange={(e) => setProviders(providers.map((x) => (x.id === p.id ? { ...x, enabled: e.target.checked } : x)))}
                    />
                    <span className="w-5 text-xs tabular-nums text-stone-400">{p.enabled ? providers.filter((x) => x.enabled).indexOf(p) + 1 : ""}</span>
                    <span className="text-sm font-medium">{info.name}</span>
                    {info.keySource === "free" ? <Badge tone="green">free</Badge> : missingKey ? (
                      <button onClick={onOpenSettings} className="text-[11px] font-medium text-amber-700 underline">
                        add key
                      </button>
                    ) : (
                      <Badge tone="blue">key set</Badge>
                    )}
                    <span className="hidden flex-1 truncate text-xs text-stone-500 sm:block">{info.description}</span>
                    <span className="ml-auto flex">
                      <button aria-label="Move up" className="rounded p-0.5 hover:bg-stone-100" onClick={() => move(i, -1)}>
                        <ArrowUp size={14} />
                      </button>
                      <button aria-label="Move down" className="rounded p-0.5 hover:bg-stone-100" onClick={() => move(i, 1)}>
                        <ArrowDown size={14} />
                      </button>
                    </span>
                  </li>
                );
              })}
            </ol>
          </div>

          <Field label="Minimum confidence (0-100)" hint={`Weaker answers are kept only if no provider does better. Default for this enrichment: ${recipe.minConfidence}.`}>
            <input className={inputClass} inputMode="numeric" value={minConfidence} placeholder={String(recipe.minConfidence)} onChange={(e) => setMinConfidence(e.target.value)} />
          </Field>
        </>
      )}

      {kind === "ai" && (
        <>
          <Field label="Prompt" hint="Runs once per row. Click a column to insert it.">
            <textarea
              ref={promptRef}
              className={cx(inputClass, "h-28 py-1.5 font-mono text-[13px] leading-snug")}
              value={prompt}
              placeholder={"What does {{Company domain}} sell, in one sentence? Who are their main competitors?"}
              onChange={(e) => setPrompt(e.target.value)}
            />
          </Field>
          <div className="-mt-1 mb-3 flex flex-wrap gap-1">
            {others.map((c) => (
              <button key={c.id} onClick={() => insertRef(c.name)} className="rounded border border-stone-200 bg-stone-50 px-1.5 py-0.5 font-mono text-[11px] text-stone-700 hover:border-stone-400">
                {`{{${c.name}}}`}
              </button>
            ))}
          </div>
          <label className="mb-3 flex items-center gap-2 text-sm">
            <input type="checkbox" checked={webSearch} onChange={(e) => setWebSearch(e.target.checked)} />
            <Globe size={14} className="text-stone-500" /> Search the web (needed for anything recent)
          </label>
          <div className="grid grid-cols-2 gap-3">
            <Field label="Effort" hint="Lower is faster and cheaper per row.">
              <Select
                value={effort}
                onChange={setEffort}
                placeholder="Model default"
                options={[
                  { value: "low", label: "Low" },
                  { value: "medium", label: "Medium" },
                  { value: "high", label: "High" },
                ]}
              />
            </Field>
            <Field label="Model">
              <input className={inputClass} value={model} placeholder={meta.ai.model} onChange={(e) => setModel(e.target.value)} />
            </Field>
          </div>
          {!meta.ai.keySource && (
            <p className="rounded-md bg-amber-50 px-3 py-2 text-xs text-amber-800">
              No Anthropic API key is set. Add one in{" "}
              <button className="underline" onClick={onOpenSettings}>
                Settings
              </button>{" "}
              or set ANTHROPIC_API_KEY on the server.
            </p>
          )}
        </>
      )}

      {kind === "http" && <HttpFields tableId={tableId} columns={others} secrets={meta.secrets ?? []} value={http} onChange={setHttp} />}

      {isRunnable(kind) && (
        <label className="mt-1 flex items-start gap-2 rounded-md border border-stone-200 bg-stone-50 px-3 py-2.5 text-sm">
          <input type="checkbox" className="mt-0.5" checked={autoRun} onChange={(e) => setAutoRun(e.target.checked)} />
          <span>
            <span className="flex items-center gap-1 font-medium text-stone-800">
              <Zap size={13} className="text-accent" /> Run automatically
            </span>
            <span className="block text-xs text-stone-500">
              Fills new rows as they arrive (typed in, or added through the API), and runs again when a column it reads changes. Values you type in by hand are never
              overwritten. {kind === "enrich" ? "Paid providers use credits each time it runs." : kind === "ai" ? "Each run is a Claude request." : "Each run calls the API once per row."}
            </span>
          </span>
        </label>
      )}

      {isRunnable(kind) && (
        <div className="mt-2 flex items-start gap-3 rounded-md border border-stone-200 bg-stone-50 px-3 py-2.5 text-sm">
          <RefreshCw size={13} className="mt-1 shrink-0 text-sky-600" />
          <div className="flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-stone-800">Re-run on a schedule</span>
              <div className="w-36">
                <Select
                  aria-label="Re-run on a schedule"
                  value={refresh}
                  onChange={setRefresh}
                  options={[{ value: "", label: "Never" }, ...REFRESH_EVERY.map((r) => ({ value: r.id, label: r.label }))]}
                />
              </div>
            </div>
            <span className="mt-1 block text-xs text-stone-500">
              Runs again on every row that has its inputs, and marks values that changed (filter on “changed in the last 7 days” to find them). A failed re-run keeps the old value;
              values you typed in are left alone.{" "}
              {refresh && rowCount > 0 && (
                <span className="text-stone-700">
                  That's up to {rowCount.toLocaleString()} {kind === "enrich" ? "provider lookups" : kind === "ai" ? "Claude requests" : "API calls"} each time
                  {kind === "enrich" ? ", and paid providers charge for each one" : ""}.
                </span>
              )}
            </span>
          </div>
        </div>
      )}
    </Dialog>
  );
}
