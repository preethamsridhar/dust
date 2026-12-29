/** Whether the left menu is collapsed to an icon rail, remembered per browser. */

type Storage = Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">;

export const SIDEBAR_KEY = "dust.sidebar";

export function loadCollapsed(storage: Storage = localStorage): boolean {
  try {
    return storage.getItem(SIDEBAR_KEY) === "collapsed";
  } catch {
    return false;
  }
}

export function saveCollapsed(collapsed: boolean, storage: Storage = localStorage): void {
  try {
    if (collapsed) storage.setItem(SIDEBAR_KEY, "collapsed");
    else storage.removeItem(SIDEBAR_KEY);
  } catch {
    // Storage disabled or full: the choice just won't survive a reload.
  }
}

/** Ctrl+B (Cmd+B on a Mac) toggles the menu, as in most editors. */
export function isSidebarShortcut(e: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "shiftKey" | "altKey">): boolean {
  return (e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "b";
}
