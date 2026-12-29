import { PROVIDERS, RECIPES, type Column, type ColumnConfig } from "@dust/core";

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
        ...(typeof min === "number" && min >= 0 && min <= 100 ? { minConfidence: min } : {}),
      };
    }

    case "ai": {
      if (typeof c.prompt !== "string" || !c.prompt.trim()) throw new Error("prompt is empty");
      if (c.prompt.length > 8000) throw new Error("prompt is too long");
      const effort = ["low", "medium", "high"].includes(c.effort as string) ? (c.effort as "low" | "medium" | "high") : undefined;
      const model = typeof c.model === "string" && c.model.trim() ? c.model.trim() : undefined;
      return { type: "ai", prompt: c.prompt, webSearch: Boolean(c.webSearch), autoRun: c.autoRun === true, ...(model ? { model } : {}), ...(effort ? { effort } : {}) };
    }

    default:
      throw new Error("unknown column type");
  }
}
