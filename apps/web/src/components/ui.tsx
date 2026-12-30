import { useFitInPanel } from "../lib/fit.ts";
import { ChevronDown, X, type Icon } from "./icons.tsx";
import { cloneElement, isValidElement, useEffect, useRef, useState, type ButtonHTMLAttributes, type ReactNode } from "react";

export function cx(...parts: (string | false | null | undefined)[]) {
  return parts.filter(Boolean).join(" ");
}

type Variant = "primary" | "secondary" | "ghost" | "danger";

export function Button({
  variant = "secondary",
  size = "md",
  className,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: "sm" | "md" }) {
  return (
    <button
      type="button"
      {...props}
      className={cx(
        "inline-flex items-center justify-center gap-1.5 rounded-md font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50",
        size === "sm" ? "h-[26px] px-2 text-xs" : "h-7 px-2.5 text-[13px]",
        variant === "primary" && "bg-stone-900 text-white hover:bg-stone-700",
        variant === "secondary" && "border border-stone-300 bg-white text-stone-800 hover:bg-stone-100",
        variant === "ghost" && "text-stone-600 hover:bg-stone-200/70 hover:text-stone-900",
        variant === "danger" && "border border-red-200 bg-white text-red-700 hover:bg-red-50",
        className,
      )}
    />
  );
}

export function Dialog({
  title,
  onClose,
  children,
  footer,
  wide,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  wide?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  // Parents pass a new onClose on every render; read the latest one, but focus only on open.
  // (Re-running this on each render pulled focus back to the first field while you typed.)
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && closeRef.current();
    window.addEventListener("keydown", onKey);
    ref.current?.querySelector<HTMLElement>("input, textarea, select")?.focus();
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return (
    <div className="fixed inset-0 z-40 flex items-start justify-center overflow-y-auto bg-stone-900/30 dark:bg-black/60 p-4 pt-[8vh]" onMouseDown={onClose}>
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onMouseDown={(e) => e.stopPropagation()}
        className={cx("w-full rounded-xl border border-stone-200 bg-white shadow-xl", wide ? "max-w-2xl" : "max-w-md")}
      >
        <div className="flex items-center justify-between border-b border-stone-200 px-5 py-3">
          <h2 className="text-sm font-semibold">{title}</h2>
          <button aria-label="Close" onClick={onClose} className="rounded p-1 text-stone-500 hover:bg-stone-100">
            <X size={16} />
          </button>
        </div>
        <div className="max-h-[70vh] overflow-y-auto px-5 py-4">{children}</div>
        {footer && <div className="flex justify-end gap-2 border-t border-stone-200 px-5 py-3">{footer}</div>}
      </div>
    </div>
  );
}

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  // Name the control explicitly: a wrapping <label> would also absorb a <select>'s option text.
  const control =
    isValidElement<{ "aria-label"?: string }>(children) && !children.props["aria-label"]
      ? cloneElement(children, { "aria-label": label })
      : children;
  return (
    <label className="mb-3 block">
      <span className="mb-1 block text-xs font-medium text-stone-600">{label}</span>
      {control}
      {hint && <span className="mt-1 block text-xs text-stone-500">{hint}</span>}
    </label>
  );
}

export const inputClass =
  "h-7 w-full rounded-md border border-stone-300 bg-white px-2 text-[13px] placeholder:text-stone-400 focus:border-stone-500 focus:outline-none";

export function Select({
  value,
  onChange,
  options,
  placeholder,
  ariaLabel,
  "aria-label": ariaLabelAttr,
}: {
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
  placeholder?: string;
  ariaLabel?: string;
  "aria-label"?: string;
}) {
  return (
    <select aria-label={ariaLabel ?? ariaLabelAttr}className={inputClass} value={value} onChange={(e) => onChange(e.target.value)}>
      {placeholder !== undefined && <option value="">{placeholder}</option>}
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

export function Badge({ tone = "stone", children }: { tone?: "stone" | "green" | "amber" | "red" | "blue"; children: ReactNode }) {
  const tones = {
    stone: "bg-stone-100 text-stone-700",
    green: "bg-emerald-50 text-emerald-700",
    amber: "bg-amber-50 text-amber-800",
    red: "bg-red-50 text-red-700",
    blue: "bg-sky-50 text-sky-700",
  };
  return <span className={cx("inline-flex items-center rounded px-1.5 py-0.5 text-[11px] font-medium", tones[tone])}>{children}</span>;
}

export function ErrorText({ children }: { children: ReactNode }) {
  return children ? <p className="mb-3 rounded-md bg-red-50 px-3 py-2 text-sm text-red-700">{children}</p> : null;
}

/** A small button that opens a list of actions. Closes on a pick, a click outside or Escape. */
export function MenuButton({ label, icon: Icon, items }: { label: string; icon?: Icon; items: { label: string; icon: Icon; onSelect: () => void }[] }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const menuRef = useFitInPanel<HTMLDivElement>(open);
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
  return (
    <div ref={ref} className="relative">
      <Button size="sm" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        {Icon && <Icon size={13} />} {label} <ChevronDown size={12} className="text-stone-400" />
      </Button>
      {open && (
        <div ref={menuRef} role="menu" aria-label={label} className="absolute top-8 right-0 z-30 w-52 overflow-y-auto rounded-lg border border-stone-200 bg-white py-1 shadow-lg">
          {items.map((it) => (
            <button
              key={it.label}
              role="menuitem"
              className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-stone-100"
              onClick={() => {
                setOpen(false);
                it.onSelect();
              }}
            >
              <it.icon size={14} className="text-stone-500" /> {it.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
