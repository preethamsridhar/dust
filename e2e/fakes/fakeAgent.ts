// The in-app agent's stand-in model: a small, fixed script that plays Claude's side of a chat with
// Dust's tools, so Ask Dust is tested (and recorded) without a key or a paid call. It knows two
// requests, listing tables and merging duplicates, and reports only what the tools returned.

type Block = { type: string; text?: string; id?: string; name?: string; input?: Record<string, unknown>; tool_use_id?: string; content?: { type: string; text?: string }[] | string; is_error?: boolean };
type Message = { role: string; content: Block[] | string };

export const AGENT_SYSTEM = "You are the assistant inside Dust";

const reply = (content: object[], stop = "end_turn") => ({ id: "msg_agent", type: "message", role: "assistant", model: "claude-opus-5-5", content, stop_reason: stop, usage: { input_tokens: 1, output_tokens: 1 } });
const say = (text: string) => reply([{ type: "text", text }]);
let calls = 0;
const use = (text: string, name: string, input: Record<string, unknown>) => reply([{ type: "text", text }, { type: "tool_use", id: `toolu_${++calls}`, name, input }], "tool_use");

const blocks = (m: Message | undefined): Block[] => (!m ? [] : typeof m.content === "string" ? [{ type: "text", text: m.content }] : m.content);
const textOf = (r: Block) => (typeof r.content === "string" ? r.content : (r.content ?? []).map((c) => c.text ?? "").join(""));
const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

export function agentAnswer(messages: Message[]) {
  const last = blocks(messages.at(-1));
  const result = last.find((b) => b.type === "tool_result");
  // The request: the last thing the user wrote.
  const asked = [...messages].reverse().map((m) => (m.role === "user" ? blocks(m).find((b) => b.type === "text")?.text : undefined)).find(Boolean) ?? "";
  const [, table, tableId] = /\(The user is looking at the table "([^"]+)": in tools use its id, (\w+)\.\)/.exec(asked) ?? [];
  const request = asked.split("\n\n(The user is looking")[0]!;
  // A scheduled task names its table instead: Merge duplicate emails in "Inbound".
  const named = /duplicate.*\bin "([^"]+)"/i.exec(request)?.[1];
  const tableName = table ?? named;

  if (result) {
    // What tool this answers: the assistant's call just before.
    const call = blocks(messages.at(-2)).find((b) => b.type === "tool_use" && b.id === result.tool_use_id);
    const text = textOf(result);
    if (result.is_error && /isn't allowed/.test(text)) return say(`${tableName} has duplicate emails, but this task isn't allowed to merge them, so I left them for you to review.`);
    if (result.is_error) return say(/declined/.test(text) ? "OK, I left the table as it was." : `That didn't work: ${text}`);
    const out = JSON.parse(text) as Record<string, unknown>;
    switch (call?.name) {
      case "list_tables": {
        const tables = out.tables as { id: string; name: string; rows: number }[];
        const t = named ? tables.find((x) => x.name === named) : undefined;
        if (named) return t ? use(`Checking ${named} for rows with the same email.`, "find_duplicates", { table: t.id, columns: ["Email"] }) : say(`There's no table called ${named}.`);
        return say(`You have ${plural(tables.length, "table")}: ${tables.map((t) => `${t.name} (${plural(t.rows, "row")})`).join(", ")}.`);
      }
      case "find_duplicates": {
        const n = out.duplicate_rows as number;
        if (!n) return say(`No two rows in ${tableName} share an email.`);
        return use(`${tableName} has ${plural(n, "duplicate row")} by email. I'll merge them, keeping the first of each.`, "merge_duplicates", call.input!);
      }
      case "merge_duplicates":
        return say(`Merged: ${plural(out.rows_removed as number, "row")} removed, ${plural(out.cells_filled as number, "empty cell")} filled from the duplicates.`);
    }
    return say("Done.");
  }
  if (/tables/i.test(request)) return use("Let me look.", "list_tables", {});
  if (/duplicate/i.test(request)) {
    if (named) return use("Let me find that table.", "list_tables", {});
    if (!table) return say("Which table? Open it and ask again.");
    return use(`Checking ${table} for rows with the same email.`, "find_duplicates", { table: tableId, columns: ["Email"] });
  }
  return say("In this stand-in I can list your tables or merge duplicate emails.");
}
