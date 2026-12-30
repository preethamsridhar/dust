// Records the demos in demos/: the built app against stand-ins (a fake Claude, Google, enrichment
// providers, HubSpot and Salesforce) on a throwaway database with fictional people, so no real
// account, key or paid call is involved.
//
//   pnpm build && pnpm demo:record            # every scene
//   pnpm demo:record cli mcp                  # some of them
//
// Each scene checks what it shows, like a test, and is saved as a GIF (demos/gifs, shown in the
// READMEs) and as Playwright's own WebM video (demos/videos).
import { record, startStack, stopStack } from "./harness.ts";
import { scenes } from "./scenes.ts";

const wanted = process.argv.slice(2);
const unknown = wanted.filter((w) => !scenes.some((s) => s.name === w));
if (unknown.length) {
  console.error(`no scene named ${unknown.join(", ")} (scenes: ${scenes.map((s) => s.name).join(", ")})`);
  process.exit(2);
}
try {
  await startStack();
  for (const s of scenes) {
    if (wanted.length && !wanted.includes(s.name)) continue;
    const missing = s.needs?.();
    if (missing) {
      console.log(`${s.name}: skipped (${missing})`);
      continue;
    }
    await record(s.name, s.play);
  }
} finally {
  await stopStack();
}
