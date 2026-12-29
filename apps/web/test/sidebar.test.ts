import { describe, expect, it } from "vitest";
import { SIDEBAR_KEY, isSidebarShortcut, loadCollapsed, saveCollapsed } from "../src/lib/sidebar.ts";

const memory = () => {
  const m = new Map<string, string>();
  return {
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k),
    m,
  };
};

const broken = {
  getItem: () => {
    throw new Error("SecurityError");
  },
  setItem: () => {
    throw new Error("QuotaExceededError");
  },
  removeItem: () => {
    throw new Error("SecurityError");
  },
};

describe("sidebar collapse preference", () => {
  it("starts expanded and remembers a collapse", () => {
    const s = memory();
    expect(loadCollapsed(s)).toBe(false);
    saveCollapsed(true, s);
    expect(s.m.get(SIDEBAR_KEY)).toBe("collapsed");
    expect(loadCollapsed(s)).toBe(true);
    saveCollapsed(false, s);
    expect(s.m.has(SIDEBAR_KEY)).toBe(false);
    expect(loadCollapsed(s)).toBe(false);
  });

  it("treats anything unexpected as expanded", () => {
    const s = memory();
    for (const v of ["true", "1", "", "COLLAPSED", "{}"]) {
      s.m.set(SIDEBAR_KEY, v);
      expect(loadCollapsed(s)).toBe(false);
    }
  });

  it("never throws when storage is disabled or full", () => {
    expect(loadCollapsed(broken)).toBe(false);
    expect(() => saveCollapsed(true, broken)).not.toThrow();
    expect(() => saveCollapsed(false, broken)).not.toThrow();
  });

  it("reads the preference fast enough for the first paint", () => {
    const s = memory();
    saveCollapsed(true, s);
    loadCollapsed(s);
    const t = performance.now();
    for (let i = 0; i < 1000; i++) loadCollapsed(s);
    // Read once before the first render; budget per read well under a frame.
    expect((performance.now() - t) / 1000).toBeLessThan(0.05);
  });
});

describe("sidebar shortcut", () => {
  const key = (k: string, mods: Partial<Record<"ctrlKey" | "metaKey" | "shiftKey" | "altKey", boolean>> = {}) => ({
    key: k,
    ctrlKey: false,
    metaKey: false,
    shiftKey: false,
    altKey: false,
    ...mods,
  });

  it("is Ctrl+B, or Cmd+B on a Mac", () => {
    expect(isSidebarShortcut(key("b", { ctrlKey: true }))).toBe(true);
    expect(isSidebarShortcut(key("B", { ctrlKey: true }))).toBe(true);
    expect(isSidebarShortcut(key("b", { metaKey: true }))).toBe(true);
  });

  it("ignores plain b and other combinations", () => {
    expect(isSidebarShortcut(key("b"))).toBe(false);
    expect(isSidebarShortcut(key("b", { ctrlKey: true, shiftKey: true }))).toBe(false);
    expect(isSidebarShortcut(key("b", { ctrlKey: true, altKey: true }))).toBe(false);
    expect(isSidebarShortcut(key("k", { ctrlKey: true }))).toBe(false);
  });
});
