// Runs the built Go server (apps/server/bin/dust), reading ./.env if there is one.
// Usage: pnpm start   (after `pnpm build`)
import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { dustBin } from "./dust-bin.mjs";

if (!existsSync(dustBin)) {
  console.error(`No server binary at ${dustBin}: run \`pnpm build\` first (it needs Go, see CONTRIBUTING.md).`);
  process.exit(1);
}
const child = spawn(dustBin, ["-env-file", ".env"], { stdio: "inherit" });
for (const sig of ["SIGINT", "SIGTERM"]) process.on(sig, () => child.kill(sig));
child.on("exit", (code) => process.exit(code ?? 0));
