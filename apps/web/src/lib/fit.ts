import { useLayoutEffect, useRef } from "react";

type Rect = { left: number; top: number; right: number; bottom: number };

/** Space between a popover and the panel's edge. */
const MARGIN = 8;
/** A popover never gets smaller than this: below it, it scrolls rather than vanish. */
const MIN_HEIGHT = 160;
const MIN_WIDTH = 240;

/** The most a popover at `box` can measure and stay inside `panel` (the table's rounded panel,
 * which clips what overflows it). */
export function fitSize(panel: Rect, box: Rect): { maxHeight: number; maxWidth: number } {
  return {
    maxHeight: Math.max(MIN_HEIGHT, Math.floor(panel.bottom - box.top - MARGIN)),
    maxWidth: Math.max(MIN_WIDTH, Math.floor(panel.right - box.left - MARGIN)),
  };
}

/**
 * Keeps an open popover inside the panel it sits in: it narrows, and scrolls when long, instead
 * of being cut off by the panel's rounded clip. Put the ref on the popover and give it
 * overflow-y-auto.
 */
export function useFitInPanel<T extends HTMLElement>(open: boolean) {
  const ref = useRef<T>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!open || !el) return;
    const fit = () => {
      const panel = el.closest("main");
      if (!panel) return;
      el.style.maxHeight = "";
      el.style.maxWidth = "";
      const { maxHeight, maxWidth } = fitSize(panel.getBoundingClientRect(), el.getBoundingClientRect());
      el.style.maxHeight = `${maxHeight}px`;
      el.style.maxWidth = `${maxWidth}px`;
    };
    fit();
    addEventListener("resize", fit);
    return () => removeEventListener("resize", fit);
  }, [open]);
  return ref;
}
