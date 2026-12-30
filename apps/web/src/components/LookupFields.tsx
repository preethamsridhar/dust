import type { Column, LookupConfig, Table } from "@dust/core";
import { useEffect, useState } from "react";
import { api } from "../lib/api.ts";
import { guessMatch } from "../lib/lookup.ts";
import { Field, Select } from "./ui.tsx";

export type LookupDraft = Pick<LookupConfig, "table" | "key" | "match" | "return" | "output">;

export const EMPTY_LOOKUP: LookupDraft = { table: "", key: "", match: "", return: "", output: "first" };

/** Which table to look in, which column of this table to look up, where to find it there and what to show. */
export function LookupFields({
  tableId,
  tables,
  columns,
  value,
  onChange,
}: {
  tableId: string;
  tables: Table[];
  columns: Column[];
  value: LookupDraft;
  onChange: (d: LookupDraft) => void;
}) {
  const [other, setOther] = useState<Column[] | null>(null);
  const [error, setError] = useState("");
  const choices = tables.filter((t) => t.id !== tableId);

  useEffect(() => {
    if (!value.table) return setOther(null);
    let live = true;
    setOther(null);
    api.columns(value.table).then(
      (cols) => live && setOther(cols),
      (e: unknown) => live && setError(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [value.table]);

  // Once the other table's columns arrive, guess the match from the key's name.
  useEffect(() => {
    if (!other || value.match) return;
    const key = columns.find((c) => c.id === value.key);
    const match = key ? guessMatch(key.name, other) : "";
    if (match) onChange({ ...value, match });
  }, [other]); // eslint-disable-line react-hooks/exhaustive-deps

  if (choices.length === 0) {
    return <p className="text-sm text-stone-600">A lookup reads another table, and this is the only one. Import or create the table to look up in first.</p>;
  }
  const otherOptions = [{ value: "", label: other ? "Pick a column" : "Loading…" }, ...(other ?? []).map((c) => ({ value: c.id, label: c.name }))];
  return (
    <>
      {error && <p className="mb-2 text-sm text-red-700">{error}</p>}
      <Field label="Look up in table">
        <Select
          value={value.table}
          onChange={(table) => onChange({ ...value, table, match: "", return: "" })}
          options={[{ value: "", label: "Pick a table" }, ...choices.map((t) => ({ value: t.id, label: t.name }))]}
        />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="This table's column" hint="The value to look for.">
          <Select
            value={value.key}
            onChange={(key) => {
              const name = columns.find((c) => c.id === key)?.name ?? "";
              onChange({ ...value, key, match: value.match || (other ? guessMatch(name, other) : "") });
            }}
            options={[{ value: "", label: "Pick a column" }, ...columns.map((c) => ({ value: c.id, label: c.name }))]}
          />
        </Field>
        <Field label="Find it in" hint="Case and spaces are ignored.">
          <Select value={value.match} onChange={(match) => onChange({ ...value, match })} options={otherOptions} />
        </Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Show">
          <Select
            value={value.output}
            onChange={(output) => onChange({ ...value, output: output as LookupDraft["output"] })}
            options={[
              { value: "first", label: "The first value" },
              { value: "all", label: "Every value (comma-separated)" },
              { value: "count", label: "How many rows match" },
            ]}
          />
        </Field>
        {value.output !== "count" && (
          <Field label="Of the column">
            <Select value={value.return ?? ""} onChange={(ret) => onChange({ ...value, return: ret })} options={otherOptions} />
          </Field>
        )}
      </div>
      <p className="text-xs text-stone-500">Free: nothing leaves your server. Runs like any enrichment, so it can run automatically, on a schedule or on matching rows only.</p>
    </>
  );
}
