import { useEffect, useRef, useState } from "react";
import { THEME_PREFS, type Theme, type ThemePref } from "../lib/theme.ts";
import { Check, Monitor, Moon, Sun, type Icon } from "./icons.tsx";
import { cx } from "./ui.tsx";

const ICON: Record<ThemePref, Icon> = { light: Sun, dark: Moon, system: Monitor };

/** Header button for light / dark / system. Shows the theme in use; the menu marks the pick. */
export function ThemeMenu({ pref, theme, onChange }: { pref: ThemePref; theme: Theme; onChange: (p: ThemePref) => void }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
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
  const Current = theme === "dark" ? Moon : Sun;
  const label = THEME_PREFS.find((p) => p.value === pref)!.label;
  return (
    <div ref={ref} className="relative">
      <button
        aria-label="Theme"
        aria-haspopup="menu"
        aria-expanded={open}
        title={`Theme: ${label}`}
        onClick={() => setOpen(!open)}
        className="grid h-7 w-7 place-items-center rounded-md text-stone-500 hover:bg-stone-100 hover:text-stone-900"
      >
        <Current size={16} />
      </button>
      {open && (
        <div role="menu" aria-label="Theme" className="absolute top-8 right-0 z-30 w-36 overflow-hidden rounded-lg border border-stone-200 bg-white py-1 shadow-lg">
          {THEME_PREFS.map(({ value, label }) => {
            const I = ICON[value];
            const on = value === pref;
            return (
              <button
                key={value}
                role="menuitemradio"
                aria-checked={on}
                className={cx("flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-stone-100", on && "font-medium")}
                onClick={() => {
                  setOpen(false);
                  onChange(value);
                }}
              >
                <I size={14} className="text-stone-500" /> {label}
                {on && <Check size={13} className="ml-auto text-accent" />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
