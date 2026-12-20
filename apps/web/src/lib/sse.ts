// Minimal Server-Sent Events parser over fetch, so requests can carry an
// Authorization header (the browser's EventSource can't).

export interface SseMessage {
  event: string;
  data: string;
}

/** Feeds text chunks in and returns complete messages; keeps partial ones buffered. */
export function createSseParser() {
  let buffer = "";
  return (chunk: string): SseMessage[] => {
    buffer += chunk.replace(/\r\n?/g, "\n");
    const out: SseMessage[] = [];
    let idx: number;
    while ((idx = buffer.indexOf("\n\n")) >= 0) {
      const block = buffer.slice(0, idx);
      buffer = buffer.slice(idx + 2);
      let event = "message";
      const data: string[] = [];
      for (const line of block.split("\n")) {
        if (!line || line.startsWith(":")) continue;
        const colon = line.indexOf(":");
        const field = colon < 0 ? line : line.slice(0, colon);
        const value = colon < 0 ? "" : line.slice(colon + 1).replace(/^ /, "");
        if (field === "event") event = value;
        else if (field === "data") data.push(value);
      }
      if (data.length) out.push({ event, data: data.join("\n") });
    }
    return out;
  };
}

/** Streams messages until aborted; reconnects with backoff when the connection drops. */
export async function subscribeSse(
  url: string,
  headers: Record<string, string>,
  onMessage: (m: SseMessage) => void,
  signal: AbortSignal,
  onReconnect?: () => void,
) {
  let delay = 500;
  let first = true;
  while (!signal.aborted) {
    try {
      const res = await fetch(url, { headers: { ...headers, Accept: "text/event-stream" }, signal });
      if (!res.ok || !res.body) throw new Error(`events: HTTP ${res.status}`);
      if (!first) onReconnect?.(); // we may have missed events: let the caller refetch
      first = false;
      delay = 500;
      const parse = createSseParser();
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        for (const m of parse(value)) onMessage(m);
      }
    } catch {
      if (signal.aborted) return;
    }
    await new Promise((r) => setTimeout(r, delay));
    delay = Math.min(delay * 2, 10_000);
    first = false;
  }
}
