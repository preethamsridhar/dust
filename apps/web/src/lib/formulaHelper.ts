// The AI formula helper: a checked suggestion from the server, turned into the dialog's fields.
import type { FormulaConfig } from "@dust/core";
import { toScoreDraft, type ScoreRuleDraft } from "./score.ts";

export interface FormulaPreview {
  rowId: string;
  value: string;
}

export interface FormulaSuggestion {
  config: { type: "formula" } & FormulaConfig;
  explanation: string;
  preview: FormulaPreview[];
  tries: number;
}

export interface FormulaForm {
  op: FormulaConfig["op"];
  source: string;
  template: string;
  rules: ScoreRuleDraft[];
}

export function formFromSuggestion(config: FormulaConfig & { type?: "formula" }): FormulaForm {
  return { op: config.op, source: config.source ?? "", template: config.template ?? "", rules: toScoreDraft(config.rules) };
}

export function previewLine(preview: FormulaPreview[]): string {
  if (preview.length === 0) return "No rows yet to try it on.";
  return preview.map((p) => p.value || "(empty)").join(" · ");
}
