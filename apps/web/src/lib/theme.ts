/**
 * Light, dark, or whatever the OS says. The pick is remembered per browser;
 * index.html applies it before the first paint so a dark page never flashes white.
 */

export type ThemePref = "light" | "dark" | "system";
export type Theme = "light" | "dark";

type Storage = Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">;

/** Also read by the inline script in index.html: keep the two in step. */
export const THEME_KEY = "dust.theme";

export const THEME_PREFS: { value: ThemePref; label: string }[] = [
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
  { value: "system", label: "System" },
];

export function loadTheme(storage: Storage = localStorage): ThemePref {
  try {
    const v = storage.getItem(THEME_KEY);
    return v === "light" || v === "dark" ? v : "system";
  } catch {
    return "system";
  }
}

export function saveTheme(pref: ThemePref, storage: Storage = localStorage): void {
  try {
    if (pref === "system") storage.removeItem(THEME_KEY);
    else storage.setItem(THEME_KEY, pref);
  } catch {
    // Storage disabled or full: the pick lasts until the page is closed.
  }
}

export function resolveTheme(pref: ThemePref, prefersDark: boolean): Theme {
  return pref === "system" ? (prefersDark ? "dark" : "light") : pref;
}

interface Root {
  classList: { toggle(name: string, force: boolean): boolean };
  style: { colorScheme: string };
}

/** The `dark` class swaps the colour variables (index.css); colorScheme darkens native controls and scrollbars. */
export function applyTheme(theme: Theme, root: Root = document.documentElement): void {
  root.classList.toggle("dark", theme === "dark");
  root.style.colorScheme = theme;
}

export const prefersDarkQuery = () => window.matchMedia("(prefers-color-scheme: dark)");
