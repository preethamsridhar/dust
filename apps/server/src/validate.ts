import { HTTP_METHODS, httpRefs, PROVIDERS, RECIPES, REFRESH_EVERY, SIGNAL_WHEN, type Column, type ColumnConfig, type RefreshEvery, type SignalRule } from "@dust/core";

/** The optional signal rule: which changes from scheduled re-runs are worth an alert. */
function signalOf(v: unknown): { signal?: SignalRule } {
  if (v === undefined || v === null || v === "") return {};
  const r = v as { when?: unknown; minChangePct?: unknown };
  const when = SIGNAL_WHEN.find((w) => w.id === r?.when)?.id;
  if (!when) throw new Error(`signal: "when" must be one of: ${SIGNAL_WHEN.map((w) => w.id).join(", ")}`);
  const pct = r.minChangePct;
  if (pct !== undefined && (typeof pct !== "number" || !Number.isFinite(pct) || pct < 0 || pct > 10_000)) {
    throw new Error("signal: minChangePct must be a number from 0 to 10000");
  }
  return { signal: { when, ...(when !== "changed" && typeof pct === "number" && pct > 0 ? { minChangePct: pct } : {}) } };
}

/** The optional re-run schedule shared by every runnable column. */
function refreshOf(v: unknown): { refresh?: RefreshEvery } {
  if (v === undefined || v === null || v === "" || v === "never") return {};
  const found = REFRESH_EVERY.find((r) => r.id === v);
  if (!found) throw new Error(`refresh must be one of: ${REFRESH_EVERY.map((r) => r.id).join(", ")}`);
  return { refresh: found.id };
}

/** Checks a column config from the browser and fills in defaults. Throws with a readable message. */
export function validateColumnConfig(raw: unknown, columns: Column[]): ColumnConfig {
  if (!raw || typeof raw !== "object") throw new Error("config is required");
  const c = raw as Record<string, unknown>;
  const ids = new Set(columns.map((col) => col.id));
  const colRef = (v: unknown, what: string) => {
    if (typeof v !== "string" || !ids.has(v)) throw new Error(`${what}: pick a column`);
    return v;
  };

  switch (c.type) {
    case "text":
      return { type: "text" };

    case "formula": {
      const ops = ["template", "domain", "first_name", "last_name", "lower", "trim"] as const;
      const op = ops.find((o) => o === c.op);
      if (!op) throw new Error("unknown formula");
      if (op === "template") {
        if (typeof c.template !== "string" || !c.template.trim()) throw new Error("template is empty");
        return { type: "formula", op, template: c.template };
      }
      return { type: "formula", op, source: colRef(c.source, "source") };
    }

    case "enrich": {
      const recipe = RECIPES[c.recipe as keyof typeof RECIPES];
      if (!recipe) throw new Error("unknown enrichment");
      const output = typeof c.output === "string" ? c.output : "";
      if (!recipe.outputs.some((o) => o.name === output)) throw new Error("unknown output for this enrichment");
      const inputsRaw = (c.inputs ?? {}) as Record<string, unknown>;
      const inputs: Record<string, string> = {};
      for (const spec of recipe.inputs) {
        const v = inputsRaw[spec.name];
        if (v === undefined || v === "" || v === null) {
          if (spec.required) throw new Error(`${spec.label}: pick a column`);
          continue;
        }
        inputs[spec.name] = colRef(v, spec.label);
      }
      const providers = Array.isArray(c.providers) ? c.providers.filter((p): p is string => typeof p === "string") : [];
      const order = providers.length ? providers : recipe.defaultProviders;
      for (const p of order) {
        if (!PROVIDERS[p]?.recipes.includes(recipe.id)) throw new Error(`${p} can't do "${recipe.label}"`);
      }
      const min = c.minConfidence;
      return {
        type: "enrich",
        recipe: recipe.id,
        output,
        inputs,
        providers: [...new Set(order)],
        autoRun: c.autoRun === true,
        ...refreshOf(c.refresh), ...signalOf(c.signal),
        ...(typeof min === "number" && min >= 0 && min <= 100 ? { minConfidence: min } : {}),
      };
    }

    case "ai": {
      if (typeof c.prompt !== "string" || !c.prompt.trim()) throw new Error("prompt is empty");
      if (c.prompt.length > 8000) throw new Error("prompt is too long");
      const effort = ["low", "medium", "high"].includes(c.effort as string) ? (c.effort as "low" | "medium" | "high") : undefined;
      const model = typeof c.model === "string" && c.model.trim() ? c.model.trim() : undefined;
      return { type: "ai", prompt: c.prompt, webSearch: Boolean(c.webSearch), autoRun: c.autoRun === true, ...refreshOf(c.refresh), ...signalOf(c.signal), ...(model ? { model } : {}), ...(effort ? { effort } : {}) };
    }

    case "http": {
      const method = HTTP_METHODS.find((m) => m === String(c.method ?? "GET").toUpperCase());
      if (!method) throw new Error(`method must be one of ${HTTP_METHODS.join(", ")}`);
      const url = typeof c.url === "string" ? c.url.trim() : "";
      if (!/^https?:\/\/[^\s/{}]/i.test(url)) throw new Error("URL must start with http:// or https:// and a host");
      if (url.length > 4000) throw new Error("URL is too long");
      const rawHeaders = Array.isArray(c.headers) ? c.headers : [];
      if (rawHeaders.length > 20) throw new Error("at most 20 headers");
      const headers = rawHeaders
        .map((h) => ({ name: String((h as { name?: unknown })?.name ?? "").trim(), value: String((h as { value?: unknown })?.value ?? "") }))
        .filter((h) => h.name || h.value);
      for (const h of headers) {
        if (!/^[A-Za-z0-9!#$%&'*+.^_`|~-]+$/.test(h.name)) throw new Error(`invalid header name: "${h.name}"`);
        if (h.value.length > 4000 || /[\r\n]/.test(h.value)) throw new Error(`header ${h.name}: value is too long or has line breaks`);
      }
      const body = typeof c.body === "string" && c.body.trim() && method !== "GET" && method !== "DELETE" ? c.body : undefined;
      if (body && body.length > 20_000) throw new Error("body is too long");
      const extract = typeof c.extract === "string" ? c.extract.trim() : "";
      // a.b, a[0].b, $.a.b, [0].id: names and indexes separated by dots, nothing empty in between.
      if (extract && !/^(\$\.?)?([A-Za-z0-9_-]+|\[\d+\])(\[\d+\])*(\.[A-Za-z0-9_-]+(\[\d+\])*)*$/.test(extract)) {
        throw new Error('extract path should look like data.company.name or items[0].id');
      }
      const names = new Set(columns.map((col) => col.name.toLowerCase()));
      for (const ref of httpRefs({ url, headers, body }).columns) {
        if (!names.has(ref.toLowerCase())) throw new Error(`no column named "${ref}"`);
      }
      return { type: "http", method, url, headers, ...(body ? { body } : {}), ...(extract ? { extract } : {}), autoRun: c.autoRun === true, ...refreshOf(c.refresh), ...signalOf(c.signal) };
    }

    default:
      throw new Error("unknown column type");
  }
}
