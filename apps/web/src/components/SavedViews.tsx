import type { Column, SavedView } from "@dust/core";
import { useEffect, useRef, useState } from "react";
import { useFitInPanel } from "../lib/fit.ts";
import { normalizeView, viewSummary } from "../lib/view.ts";
import { Check, ChevronDown, Copy, Eye, Plus, Trash2 } from "./icons.tsx";
import { Button, cx, ErrorText, inputClass } from "./ui.tsx";

/**
 * The Views menu: the table's saved views, and saving the current one. A saved view is shared:
 * everyone using this Dust sees it, and its link opens the table with it applied.
 */
export function SavedViews({
  views,
  activeId,
  modified,
  columns,
  onApply,
  onSaveNew,
  onUpdate,
  onDelete,
  onCopyLink,
}: {
  views: SavedView[];
  activeId: string | null;
  /** The view on screen differs from the active saved view. */
  modified: boolean;
  columns: Column[];
  onApply: (v: SavedView) => void;
  onSaveNew: (name: string) => Promise<void>;
  onUpdate: () => Promise<void>;
  onDelete: () => Promise<void>;
  onCopyLink: () => void;
}) {
  const [open, setOpen] = useState(false);
  const menuRef = useFitInPanel<HTMLDivElement>(open);
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const active = views.find((v) => v.id === activeId) ?? null;

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !ref.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    window.addEventListener("mousedown", close);
    window.addEventListener("keydown", esc);
    return () => {
      window.removeEventListener("mousedown", close);
      window.removeEventListener("keydown", esc);
    };
  }, [open]);

  const run = async (fn: () => Promise<void>, close = true) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      if (close) setOpen(false);
      setNaming(false);
      setName("");
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const save = () => {
    if (!name.trim()) return setError("Give the view a name.");
    void run(() => onSaveNew(name.trim()));
  };

  return (
    <div ref={ref} className="relative">
      <Button
        size="sm"
        variant={active ? "secondary" : "ghost"}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
          setError(null);
        }}
        className={cx(active && "border-sky-300 bg-sky-50")}
      >
        <Eye size={13} />
        {active ? active.name : "Views"}
        {active && modified && <span className="text-stone-500">(edited)</span>}
        <ChevronDown size={12} className="text-stone-500" />
      </Button>
      {open && (
        <div ref={menuRef} role="menu" aria-label="Saved views" className="absolute top-8 left-0 z-30 w-80 overflow-y-auto rounded-lg border border-stone-200 bg-white py-1 shadow-lg">
          {views.length === 0 && <p className="px-3 py-1.5 text-xs text-stone-500">No saved views yet. Set up search, filters, sort and hidden columns, then save them here.</p>}
          {views.map((v) => (
            <button
              key={v.id}
              role="menuitem"
              className="flex w-full items-start gap-2 px-3 py-1.5 text-left hover:bg-stone-50"
              onClick={() => {
                onApply(v);
                setOpen(false);
              }}
            >
              <Check size={13} className={cx("mt-0.5 shrink-0", v.id === activeId ? "text-sky-700" : "invisible")} />
              <span className="min-w-0">
                <span className="block truncate text-sm">{v.name}</span>
                <span className="block truncate text-[11px] text-stone-500">{viewSummary(normalizeView(v.view), columns)}</span>
              </span>
            </button>
          ))}
          <div className="my-1 border-t border-stone-100" />
          <ErrorText>{error}</ErrorText>
          {naming ? (
            <div className="flex items-center gap-1.5 px-3 py-1.5">
              <input
                aria-label="View name"
                className={`${inputClass} h-7 min-w-0 flex-1 py-0 text-xs`}
                placeholder="Name, e.g. Ready to email"
                autoFocus
                maxLength={80}
                value={name}
                onChange={(e) => {
                  setName(e.target.value);
                  setError(null);
                }}
                onKeyDown={(e) => e.key === "Enter" && save()}
              />
              <Button size="sm" variant="primary" onClick={save} disabled={busy}>
                Save
              </Button>
            </div>
          ) : (
            <button role="menuitem" className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-stone-50" onClick={() => setNaming(true)}>
              <Plus size={13} /> Save as a new view…
            </button>
          )}
          {active && modified && (
            <button role="menuitem" disabled={busy} className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-stone-50" onClick={() => void run(onUpdate)}>
              <Check size={13} /> Save changes to {active.name}
            </button>
          )}
          {active && (
            <>
              <button
                role="menuitem"
                className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-stone-50"
                onClick={() => {
                  onCopyLink();
                  setOpen(false);
                }}
              >
                <Copy size={13} /> Copy link to {active.name}
              </button>
              <button role="menuitem" disabled={busy} className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm text-red-700 hover:bg-red-50" onClick={() => void run(onDelete)}>
                <Trash2 size={13} /> Delete {active.name}
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}
