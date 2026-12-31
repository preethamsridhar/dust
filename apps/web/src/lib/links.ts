/**
 * The address to link to, or null when it isn't an http(s) URL. Values in a table come from imports,
 * providers and AI answers: a javascript: or data: link would run script when clicked.
 */
export function safeHref(s: string): string | null {
  const v = s.trim();
  if (!/^https?:\/\/[^\s/]/i.test(v)) return null;
  try {
    const u = new URL(v);
    return u.protocol === "http:" || u.protocol === "https:" ? v : null;
  } catch {
    return null;
  }
}
