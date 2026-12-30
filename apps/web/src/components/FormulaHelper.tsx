import { useRef, useState } from "react";
import { api } from "../lib/api.ts";
import { previewLine, type FormulaSuggestion } from "../lib/formulaHelper.ts";
import { Loader2, Wand2 } from "./icons.tsx";
import { Button, cx, ErrorText, inputClass } from "./ui.tsx";

/** "Describe it": Claude writes the formula, the server checks it, and it shows what it gives before it's used. */
export function FormulaHelper({ tableId, columnId, onUse }: { tableId: string; columnId?: string; onUse: (s: FormulaSuggestion) => void }) {
  const [description, setDescription] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [suggestion, setSuggestion] = useState<FormulaSuggestion | null>(null);
  const inFlight = useRef(false); // Enter pressed twice sends one request

  const write = async () => {
    if (!description.trim()) return setError("Describe the formula first, e.g. “the domain of the Website column”.");
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setError("");
    setSuggestion(null);
    try {
      setSuggestion(await api.suggestFormula(tableId, description, columnId));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      inFlight.current = false;
      setBusy(false);
    }
  };

  return (
    <div className="mb-3 rounded-md border border-stone-200 bg-stone-50 px-3 py-2.5 text-sm" role="group" aria-label="Write it for me">
      <div className="flex items-center gap-2">
        <input
          aria-label="Describe what it should give"
          className={cx(inputClass, "min-w-0 flex-1")}
          value={description}
          maxLength={1000}
          placeholder="Describe it: “full name”, “score VPs at big companies higher”…"
          onChange={(e) => setDescription(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              void write();
            }
          }}
        />
        <Button size="sm" onClick={write} disabled={busy}>
          {busy ? <Loader2 size={13} className="animate-spin" /> : <Wand2 size={13} />} Write it
        </Button>
      </div>
      {error && (
        <div className="mt-2">
          <ErrorText>{error}</ErrorText>
        </div>
      )}
      {suggestion && (
        <div className="mt-2 space-y-1.5" aria-live="polite">
          <p className="text-stone-800">{suggestion.explanation}</p>
          <p className="text-xs text-stone-500">
            On the first rows: <span className="text-stone-700">{previewLine(suggestion.preview)}</span>
          </p>
          <Button
            size="sm"
            variant="primary"
            onClick={() => {
              onUse(suggestion);
              setSuggestion(null);
            }}
          >
            Use this formula
          </Button>
        </div>
      )}
    </div>
  );
}
