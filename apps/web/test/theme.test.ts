import { describe, expect, it } from "vitest";
import { THEME_KEY, applyTheme, loadTheme, resolveTheme, saveTheme } from "../src/lib/theme.ts";

const memory = () => {
  const m = new Map<string, string>();
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k),
    m,
  };
};

const fakeRoot = () => {
  const classes = new Set<string>();
  return {
    classList: { toggle: (c: string, on: boolean) => (on ? classes.add(c) : classes.delete(c), on) },
    style: { colorScheme: "" },
    classes,
  };
};

describe("theme preference", () => {
  it("follows the system until the user picks one, and remembers the pick", () => {
    const s = memory();
    expect(loadTheme(s)).toBe("system");
    saveTheme("dark", s);
    expect(s.m.get(THEME_KEY)).toBe("dark");
    expect(loadTheme(s)).toBe("dark");
    saveTheme("light", s);
    expect(loadTheme(s)).toBe("light");
    saveTheme("system", s);
    expect(s.m.has(THEME_KEY)).toBe(false);
  });

  it("ignores values it doesn't know, and disabled storage", () => {
    const s = memory();
    s.m.set(THEME_KEY, "solarized");
    expect(loadTheme(s)).toBe("system");
    const broken = {
      getItem: (): string | null => {
        throw new Error("SecurityError");
      },
      setItem: () => {
        throw new Error("QuotaExceededError");
      },
      removeItem: () => {
        throw new Error("SecurityError");
      },
    };
    expect(loadTheme(broken)).toBe("system");
    expect(() => saveTheme("dark", broken)).not.toThrow();
  });

  it("resolves system from the OS setting", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
    expect(resolveTheme("light", true)).toBe("light");
  });

  it("applies by toggling one class and the native color scheme, well inside a frame", () => {
    const root = fakeRoot();
    applyTheme("dark", root);
    expect(root.classes.has("dark")).toBe(true);
    expect(root.style.colorScheme).toBe("dark");
    applyTheme("light", root);
    expect(root.classes.has("dark")).toBe(false);
    expect(root.style.colorScheme).toBe("light");

    applyTheme("dark", root);
    const t = performance.now();
    for (let i = 0; i < 1000; i++) applyTheme(i % 2 ? "dark" : "light", root);
    // Switching repaints through CSS variables; the JS side must cost next to nothing.
    expect((performance.now() - t) / 1000).toBeLessThan(0.05);
  });
});
