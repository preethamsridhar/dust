import { AI_PRESETS, fillAiPreset, isRunnable, REFRESH_EVERY, SIGNAL_PRESETS, SIGNAL_WHEN, type AiPreset, type SignalPreset, type SignalRule, type Column, type ColumnConfig, type FormulaConfig, type RecipeId, type Table } from "@dust/core";
import { buildSignal, championChoice, tracksChampions } from "../lib/signals.ts";
import { ArrowDown, ArrowUp, Bell, Bookmark, Calculator, Globe, History, Lightbulb, ShieldCheck, LinkIcon, RefreshCw, Sparkles, Type, Wand2, Webhook, Zap } from "./icons.tsx";
import { EMPTY_LOOKUP, LookupFields, type LookupDraft } from "./LookupFields.tsx";
import { useMemo, useRef, useState } from "react";
import { SavedColumnFields } from "./SavedColumnFields.tsx";
import { matchInputs, savedRequest, type SavedColumn } from "../lib/savedColumns.ts";
import { api, type Meta } from "../lib/api.ts";
import { checkCondition, toDraft, type ConditionDraft } from "../lib/condition.ts";
import { checkScore, toScoreDraft, type ScoreRuleDraft } from "../lib/score.ts";
import { ScoreFields } from "./ScoreFields.tsx";
import { FormulaHelper } from "./FormulaHelper.tsx";
import { formFromSuggestion } from "../lib/formulaHelper.ts";
import { ConditionFields } from "./ConditionFields.tsx";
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
  { kind: "lookup", label: "Lookup", icon: LinkIcon, blurb: "Pull a value from another table." },
];

const FORMULAS: { value: FormulaConfig["op"]; label: string }[] = [
  { value: "domain", label: "Domain from URL or email" },
  { value: "first_name", label: "First name from full name" },
  { value: "last_name", label: "Last name from full name" },
  { value: "template", label: "Combine columns (template)" },
  { value: "lower", label: "Lowercase" },
  { value: "trim", label: "Trim spaces" },
  { value: "score", label: "Lead score: points per rule" },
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
  tables = [],
  rowCount = 0,
}: {
  /** Every table, for a lookup column to pick the one it reads. */
  tables?: Table[];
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
  const [scoreRules, setScoreRules] = useState<ScoreRuleDraft[]>(() => toScoreDraft(cfg?.type === "formula" ? cfg.rules : undefined));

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
  const [reasoning, setReasoning] = useState(cfg?.type === "ai" ? cfg.reasoning !== false : true);
  const [memory, setMemory] = useState(cfg?.type === "ai" ? Boolean(cfg.memory) : false);
  const [approve, setApprove] = useState(cfg?.type === "ai" ? Boolean(cfg.approve) : false);
  const [autoRun, setAutoRun] = useState(cfg && isRunnable(cfg.type) && "autoRun" in cfg ? Boolean(cfg.autoRun) : false);
  const [refresh, setRefresh] = useState<string>(cfg && "refresh" in cfg && cfg.refresh ? cfg.refresh : "");
  const [signalWhen, setSignalWhen] = useState<string>(cfg && "signal" in cfg && cfg.signal ? cfg.signal.when : "");
  const [lookup, setLookup] = useState<LookupDraft>(() =>
    cfg?.type === "lookup" ? { table: cfg.table, key: cfg.key, match: cfg.match, return: cfg.return ?? "", output: cfg.output } : EMPTY_LOOKUP,
  );
  const [condition, setCondition] = useState<ConditionDraft>(() => toDraft(cfg && "when" in cfg ? cfg.when : undefined));
  const [signalPct, setSignalPct] = useState(cfg && "signal" in cfg && cfg.signal?.minChangePct ? String(cfg.signal.minChangePct) : "");
  /** Champion tracking: "" off, "same" this table, or another table's id. */
  const [champions, setChampions] = useState(() =>
    championChoice(cfg && "signal" in cfg ? cfg.signal?.champions : undefined, tableId, tables.map((t) => t.id)),
  );
  /** Picking a ready-made signal (a preset fills in an enrichment or AI column). */
  const [pickSignal, setPickSignal] = useState(false);
  // A saved column: set up once, added to any table.
  const [pickSaved, setPickSaved] = useState(false);
  const [savedList, setSavedList] = useState<SavedColumn[] | null>(null);
  const [savedChoice, setSavedChoice] = useState<SavedColumn | null>(null);
  const [savedPicks, setSavedPicks] = useState<Record<string, string>>({});
  const openSaved = () => {
    setPickSaved(true);
    setPickSignal(false);
    setError("");
    api.savedColumns().then(setSavedList, (e: unknown) => setError(e instanceof Error ? e.message : String(e)));
  };
  const chooseSaved = (s: SavedColumn) => {
    setSavedChoice(s);
    setSavedPicks(matchInputs(s.needs, others));
    setError("");
  };
  const deleteSaved = (s: SavedColumn) => {
    api.deleteSavedColumn(s.id).then(
      () => {
        setSavedList((l) => (l ?? []).filter((x) => x.id !== s.id));
        if (savedChoice?.id === s.id) setSavedChoice(null);
      },
      (e: unknown) => setError(e instanceof Error ? e.message : String(e)),
    );
  };
  const runKind = pickSaved ? (savedChoice?.type ?? "text") : kind;
  const [http, setHttp] = useState<HttpDraft>(() => {
    if (cfg?.type !== "http") return EMPTY_HTTP;
    const { type: _t, autoRun: _a, refresh: _r, signal: _s, ...rest } = cfg;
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
    if (kind === "formula") return op === "score" ? "Score" : op === "domain" ? "Domain" : op === "first_name" ? "First name" : op === "last_name" ? "Last name" : "Combined";
    if (kind === "ai") return "AI research";
    if (kind === "lookup") return "Lookup";
    if (kind === "http") return http.extract?.split(/[.[]]/).filter(Boolean).pop()?.replace(/^./, (c) => c.toUpperCase()) || "API result";
    return "New column";
  }, [kind, recipe, output, op, http.extract]);

  const canTrackChampions = tracksChampions({ kind, recipe: recipe.id, output });
  const signal: SignalRule | undefined = refresh
    ? buildSignal({ when: signalWhen, pct: signalPct, champions: canTrackChampions ? champions : "" })
    : undefined;
  const schedule = refresh ? { refresh: refresh as "hourly" | "daily" | "weekly", ...(signal ? { signal } : {}) } : {};
  // Settings made elsewhere (the budget dialog) and the run condition, kept with the rest.
  const checked = checkCondition(condition);
  const keep = {
    ...(cfg && "budget" in cfg && cfg.budget !== undefined && cfg.type === kind ? { budget: cfg.budget } : {}),
    ...("condition" in checked && checked.condition ? { when: checked.condition } : {}),
  };

  /** A ready-made AI prompt, filled with this table's columns. */
  const [aiPreset, setAiPreset] = useState("");
  const applyAiPreset = (p: AiPreset) => {
    setAiPreset(p.id);
    setTopicPreset(null);
    setPrompt(fillAiPreset(p, others));
    setWebSearch(p.webSearch);
    setEffort(p.effort ?? "");
    if (!name.trim() || AI_PRESETS.some((x) => x.name === name)) setName(p.name);
  };

  // A signal preset that asks for a topic, with the columns its prompt was filled in from.
  const [topicPreset, setTopicPreset] = useState<{ preset: Extract<SignalPreset, { kind: "ai" }>; company: string; domain?: string } | null>(null);
  const [topic, setTopic] = useState("");
  const applyPreset = (p: SignalPreset) => {
    setPickSignal(false);
    setTopicPreset(null);
    setName(p.name);
    setRefresh(p.refresh);
    setSignalWhen(p.signal.when);
    setSignalPct(p.signal.minChangePct ? String(p.signal.minChangePct) : "");
    setRunNow(true); // the first run is the baseline later runs compare against
    if (p.kind === "enrich") {
      setKind("enrich");
      changeRecipe(p.recipe);
      setOutput(p.output);
      setProviders(providerRows(p.recipe, p.providers));
      return;
    }
    setKind("ai");
    setWebSearch(p.webSearch);
    const nameOf = (id?: string) => others.find((c) => c.id === id)?.name;
    const company = nameOf(guessColumn("company", others)) ?? nameOf(guessColumn("company_name", others)) ?? nameOf(guessColumn("domain", others)) ?? others[0]?.name ?? "Company";
    const domain = nameOf(guessColumn("domain", others));
    const dom = domain && domain !== company ? domain : undefined;
    setPrompt(p.prompt(company, dom));
    if (p.topic) {
      setTopic("");
      setTopicPreset({ preset: p, company, domain: dom });
    }
  };
  const buildConfig = (): ColumnConfig => {
    switch (kind) {
      case "text":
        return { type: "text" };
      case "formula":
        if (op === "score") {
          const s = checkScore(scoreRules);
          return { type: "formula", op, rules: "rules" in s ? s.rules : [] };
        }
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
          ...keep,
        };
      }
      case "ai":
        return {
          type: "ai",
          prompt,
          webSearch,
          autoRun,
          ...schedule,
          ...keep,
          ...(model.trim() ? { model: model.trim() } : {}),
          ...(effort ? { effort: effort as "low" | "medium" | "high" } : {}),
          ...(reasoning ? {} : { reasoning: false as const }),
          ...(memory ? { memory: true } : {}),
          ...(approve ? { approve: true } : {}),
        };
      case "http":
        return { type: "http", ...http, autoRun, ...schedule, ...keep };
      case "lookup": {
        const { return: ret, ...rest } = lookup;
        return { type: "lookup", ...rest, ...(lookup.output !== "count" && ret ? { return: ret } : {}), autoRun, ...schedule, ...keep };
      }
    }
  };

  const addSaved = async () => {
    if (!savedChoice) return setError("Pick a saved column.");
    const built = savedRequest(savedChoice, savedPicks, name);
    if (!built.ok) return setError(built.error);
    setSaving(true);
    try {
      const col = await api.addSavedColumn(tableId, savedChoice.id, { name: built.name, inputs: built.inputs });
      onSaved(col, runNow && isRunnable(col.type));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setSaving(false);
    }
  };

  const save = async () => {
    if (pickSaved) return addSaved();
    setError("");
    if (kind === "enrich" && !providers.some((p) => p.enabled)) return setError("Turn on at least one provider.");
    if (kind === "ai" && topicPreset && !topic.trim()) return setError(`Name the ${topicPreset.preset.topic!.label.toLowerCase()} to watch.`);
    if (isRunnable(kind) && "error" in checked) return setError(checked.error);
    if (kind === "formula" && op === "score") {
      const s = checkScore(scoreRules);
      if ("error" in s) return setError(s.error);
    }
    if (kind === "lookup" && (!lookup.table || !lookup.key || !lookup.match || (lookup.output !== "count" && !lookup.return)))
      return setError("Pick the table to look in, the columns to match and the column to show.");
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
          {isRunnable(runKind) && (
            <label className="mr-auto flex items-center gap-2 text-sm text-stone-600">
              <input type="checkbox" checked={runNow} onChange={(e) => setRunNow(e.target.checked)} />
              Run on empty rows after saving
            </label>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" onClick={save} disabled={saving || pickSignal || (pickSaved && !savedChoice)}>
            {existing ? "Save" : "Add column"}
          </Button>
        </>
      }
    >
      <ErrorText>{error}</ErrorText>

      {!existing && (
        <div className="mb-4 grid grid-cols-2 gap-2 sm:grid-cols-3">
          {[
            ...KINDS,
            { kind: "signal" as const, label: "Signal", icon: Bell, blurb: "Ready-made: job changes, growth, funding, news." },
            { kind: "saved" as const, label: "Saved", icon: Bookmark, blurb: "A column you saved, from any table." },
          ].map(({ kind: k, label, icon: Icon, blurb }) => (
            <button
              key={k}
              onClick={() =>
                k === "saved" ? openSaved() : k === "signal" ? (setPickSaved(false), setPickSignal(true)) : (setPickSaved(false), setPickSignal(false), setKind(k))
              }
              className={cx(
                "rounded-lg border p-2.5 text-left transition-colors",
                (k === "saved" ? pickSaved : k === "signal" ? pickSignal : !pickSignal && !pickSaved && kind === k) ? "border-stone-900 bg-stone-50 ring-1 ring-stone-900" : "border-stone-200 hover:border-stone-400",
              )}
            >
              <Icon size={16} className="mb-1 text-accent" />
              <div className="text-sm font-medium">{label}</div>
              <div className="text-xs leading-snug text-stone-500">{blurb}</div>
            </button>
          ))}
        </div>
      )}

      {pickSaved ? (
        <>
          <Field label="Column name">
            <input className={inputClass} value={name} placeholder={savedChoice?.name ?? ""} onChange={(e) => setName(e.target.value)} />
          </Field>
          <SavedColumnFields
            saved={savedList}
            columns={others}
            choice={savedChoice}
            picks={savedPicks}
            onChoose={chooseSaved}
            onPick={(n, v) => (setSavedPicks((p) => ({ ...p, [n]: v })), setError(""))}
            onDelete={deleteSaved}
          />
        </>
      ) : pickSignal ? (
        <div>
          <p className="mb-2 text-sm text-stone-600">
            A signal is a column that re-runs on a schedule and alerts you when its value changes the way you care about. Pick one; you can adjust everything on the next step.
          </p>
          <div className="grid gap-2 sm:grid-cols-2" role="list" aria-label="Ready-made signals">
            {SIGNAL_PRESETS.map((p) => {
              const needsKey = p.kind === "ai" ? !meta.ai.keySource : !p.providers.some((id) => meta.providers.find((x) => x.id === id)?.keySource);
              return (
                <button key={p.id} role="listitem" onClick={() => applyPreset(p)} className="rounded-lg border border-stone-200 p-3 text-left hover:border-stone-400">
                  <div className="flex items-center gap-2 text-sm font-medium">
                    {p.label}
                    {needsKey && <Badge tone="amber">needs a key</Badge>}
                    {p.kind === "enrich" && p.providers.every((id) => meta.providers.find((x) => x.id === id)?.keySource === "free") && <Badge tone="green">free</Badge>}
                  </div>
                  <div className="mt-0.5 text-xs leading-snug text-stone-500">{p.description}</div>
                </button>
              );
            })}
          </div>
        </div>
      ) : (
      <>
      <Field label="Column name">
        <input className={inputClass} value={name} placeholder={suggestedName} onChange={(e) => setName(e.target.value)} />
      </Field>

      {kind === "formula" && (
        <>
          <FormulaHelper
            tableId={tableId}
            columnId={existing?.id}
            onUse={(s) => {
              const f = formFromSuggestion(s.config);
              setOp(f.op);
              setSource(f.source);
              setTemplate(f.template);
              setScoreRules(f.rules);
            }}
          />
          <Field label="Formula">
            <Select value={op} onChange={(v) => setOp(v as FormulaConfig["op"])} options={FORMULAS} />
          </Field>
          {op === "score" ? (
            <ScoreFields columns={others} value={scoreRules} onChange={setScoreRules} />
          ) : op === "template" ? (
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
          {!existing && (
            <div className="mb-3">
              <div className="mb-1 text-xs font-medium text-stone-500">Start from a preset</div>
              <div className="flex flex-wrap gap-1" role="group" aria-label="Presets">
                {AI_PRESETS.map((p) => (
                  <button
                    key={p.id}
                    title={p.description}
                    aria-pressed={aiPreset === p.id}
                    onClick={() => applyAiPreset(p)}
                    className={cx(
                      "rounded-full border px-2 py-0.5 text-xs",
                      aiPreset === p.id ? "border-stone-900 bg-stone-900 text-white" : "border-stone-200 text-stone-700 hover:border-stone-400",
                    )}
                  >
                    {p.label}
                  </button>
                ))}
              </div>
            </div>
          )}
          {topicPreset && (
            <Field label={topicPreset.preset.topic!.label} hint="What to watch each company for. The prompt below follows what you type.">
              <input
                className={inputClass}
                value={topic}
                placeholder={topicPreset.preset.topic!.placeholder}
                onChange={(e) => {
                  setTopic(e.target.value);
                  setPrompt(topicPreset.preset.prompt(topicPreset.company, topicPreset.domain, e.target.value));
                }}
              />
            </Field>
          )}
          <Field label="Prompt" hint={/<[^>]+>/.test(prompt) ? "Replace the parts in <angle brackets> with your own, then save." : "Runs once per row. Click a column to insert it."}>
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
          <label className="mb-3 flex items-center gap-2 text-sm">
            <input type="checkbox" checked={reasoning} onChange={(e) => setReasoning(e.target.checked)} />
            <Lightbulb size={14} className="text-stone-500" /> Keep the model's reasoning with each cell
          </label>
          <label className="mb-3 flex items-start gap-2 text-sm">
            <input type="checkbox" className="mt-1" checked={memory} onChange={(e) => setMemory(e.target.checked)} />
            <History size={14} className="mt-0.5 shrink-0 text-stone-500" />
            <span>
              Remember what it found
              <span className="block text-xs text-stone-500">
                Re-runs see the last answer and report what changed, or keep the cell when nothing did: an account agent, with a schedule below.
              </span>
            </span>
          </label>
          <label className="mb-3 flex items-start gap-2 text-sm">
            <input type="checkbox" className="mt-1" checked={approve} onChange={(e) => setApprove(e.target.checked)} />
            <ShieldCheck size={14} className="mt-0.5 shrink-0 text-stone-500" />
            <span>
              Ask before changing a value
              <span className="block text-xs text-stone-500">New answers wait for your approval, so nothing reaches formulas or a CRM push unreviewed.</span>
            </span>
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

      {kind === "lookup" && <LookupFields tableId={tableId} tables={tables} columns={others} value={lookup} onChange={setLookup} />}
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

      {isRunnable(kind) && <ConditionFields columns={others} value={condition} onChange={setCondition} />}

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
            {refresh && (
              <div className="mt-2 flex flex-wrap items-center gap-2 border-t border-stone-200 pt-2">
                <Bell size={13} className="text-sky-600" />
                <span className="font-medium text-stone-800">Signal when</span>
                <div className="w-52">
                  <Select
                    aria-label="Signal when"
                    value={signalWhen}
                    onChange={setSignalWhen}
                    options={[{ value: "", label: "Never (just track changes)" }, ...SIGNAL_WHEN.map((w) => ({ value: w.id, label: w.label }))]}
                  />
                </div>
                {(signalWhen === "increased" || signalWhen === "decreased") && (
                  <label className="flex items-center gap-1 text-stone-600">
                    by at least
                    <input
                      aria-label="Minimum change in percent"
                      inputMode="decimal"
                      className={cx(inputClass, "w-16!")}
                      value={signalPct}
                      placeholder="0"
                      onChange={(e) => setSignalPct(e.target.value)}
                    />
                    %
                  </label>
                )}
                {signalWhen === "changed" && canTrackChampions && (
                  <div className="flex w-full flex-wrap items-center gap-2">
                    <span className="font-medium text-stone-800">When they move</span>
                    <div className="w-64">
                      <Select
                        aria-label="When they move"
                        value={champions}
                        onChange={setChampions}
                        options={[
                          { value: "", label: "Just signal" },
                          { value: "same", label: "Add them at the new company here" },
                          ...tables.filter((t) => t.id !== tableId).map((t) => ({ value: t.id, label: `Add them at the new company in ${t.name}` })),
                        ]}
                      />
                    </div>
                    {champions && (
                      <span className="w-full text-xs text-stone-500">
                        Champion tracking: a new row with their name, LinkedIn and new company, and the old one under Previous company. Their old email stays behind, so an auto-run email column can find the new one.
                      </span>
                    )}
                  </div>
                )}
                {signalWhen && <span className="w-full text-xs text-stone-500">Signals show up under Signals in the sidebar and go to the webhook set in Settings.</span>}
              </div>
            )}
          </div>
        </div>
      )}
      </>
      )}
    </Dialog>
  );
}
