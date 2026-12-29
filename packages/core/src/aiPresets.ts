// Ready-made prompts for AI columns. A preset's template names what it needs as {{@slot}};
// fillAiPreset swaps each slot for the best-matching column of the table ({{Company name}}),
// so the prompt is ready to run. What only the user can decide (their categories, their ideal
// customer) is left in <angle brackets> to edit.

export type AiSlot = "company" | "first_name" | "title" | "text";

export interface AiPreset {
  id: string;
  label: string;
  description: string;
  /** Suggested column name. */
  name: string;
  webSearch: boolean;
  effort?: "low" | "medium" | "high";
  template: string;
}

export const AI_PRESETS: AiPreset[] = [
  {
    id: "summarise",
    label: "Summarise a company",
    description: "One plain sentence on what the company does and who it sells to.",
    name: "Summary",
    webSearch: true,
    effort: "low",
    template: "In one sentence of at most 25 words, say what {{@company}} does and who it sells to. Plain words, no marketing language.",
  },
  {
    id: "categorise",
    label: "Categorise",
    description: "Puts each company in exactly one of your categories. Edit the list to yours.",
    name: "Category",
    webSearch: true,
    effort: "low",
    template:
      "Put {{@company}} into exactly one of these categories: <SaaS, Fintech, E-commerce, Healthcare, Other>. Answer with the category only.",
  },
  {
    id: "personalise",
    label: "Personalised opener",
    description: "A first line for a cold email, about something specific and recent at the person's company.",
    name: "Opener",
    webSearch: true,
    template:
      "Write the opening line of a cold email to {{@first_name}}, {{@title}} at {{@company}}. Mention one specific, recent thing about the company. One sentence, under 30 words, no greeting, no flattery.",
  },
  {
    id: "fit_score",
    label: "Fit score",
    description: "Scores each company 1-10 against your ideal customer, with the reason. Describe yours in the prompt.",
    name: "Fit score",
    webSearch: true,
    template:
      'Score from 1 to 10 how well {{@company}} fits this ideal customer: <B2B software, 50-500 employees, sells to sales teams>. Answer as "<score> - <reason in under 15 words>".',
  },
  {
    id: "seniority",
    label: "Seniority from title",
    description: "Turns a job title into a level: C-level, VP, Director, Manager or Individual contributor. No web search.",
    name: "Seniority",
    webSearch: false,
    effort: "low",
    template:
      'Classify the job title "{{@title}}" as one of: C-level, VP, Director, Manager, Individual contributor. Answer with the level only.',
  },
  {
    id: "extract",
    label: "Extract from text",
    description: "Pulls one fact out of a text column, such as a description or notes. No web search.",
    name: "Extracted",
    webSearch: false,
    effort: "low",
    template: 'From the text below, extract <the main product>. Answer with the value only, or "Not found".\n\n{{@text}}',
  },
];

const SLOTS: Record<AiSlot, { label: string; names: string[] }> = {
  company: { label: "Company", names: ["company", "companyname", "organization", "organisation", "account", "domain", "companydomain", "website", "companywebsite"] },
  first_name: { label: "First name", names: ["firstname", "first", "givenname", "fullname"] },
  title: { label: "Job title", names: ["jobtitle", "title", "position", "role"] },
  text: { label: "Description", names: ["description", "about", "bio", "notes", "summary", "text"] },
};

const norm = (s: string) => s.toLowerCase().replace(/[^a-z]/g, "");

/** The column that best fits a slot: an exact name in order of preference, then one that contains it. */
function pick(slot: AiSlot, columns: { name: string }[]): string | undefined {
  const names = SLOTS[slot].names;
  const normed = columns.map((c) => ({ name: c.name, n: norm(c.name) }));
  for (const w of names) {
    const hit = normed.find((c) => c.n === w);
    if (hit) return hit.name;
  }
  for (const w of names) {
    const hit = normed.find((c) => c.n.includes(w));
    if (hit) return hit.name;
  }
  return undefined;
}

/** The preset's prompt with {{@slot}} swapped for this table's columns (or a plain stand-in to fix). */
export function fillAiPreset(preset: AiPreset, columns: { name: string }[]): string {
  return preset.template.replace(/\{\{@(\w+)\}\}/g, (_, slot: AiSlot) => `{{${pick(slot, columns) ?? SLOTS[slot]?.label ?? slot}}}`);
}
