// Checks the Go port against the logged TypeScript tests (docs/go-port/ts-tests.json):
// every logged test needs a Go subtest with the same name, e.g.
//   t.Run("parseCsv > sniffs the delimiter", func(t *testing.T) { ... })
// and it has to pass. Prints progress per TypeScript file.
// Usage: node scripts/go-port/check.mjs [--strict]   (--strict fails unless all of them pass)

import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";

const root = new URL("../..", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1");
const strict = process.argv.includes("--strict");
const logged = JSON.parse(readFileSync(join(root, "docs/go-port/ts-tests.json"), "utf8"));

// go test reports a subtest's name with spaces as underscores.
const key = (name) => name.replace(/\s/g, "_");

const run = spawnSync("go", ["test", "-json", "-count=1", "./..."], { cwd: join(root, "apps/server"), encoding: "utf8", maxBuffer: 256 * 1024 * 1024 });
const passed = new Set();
const failed = new Set();
// What each test printed, to show with a failure.
const output = new Map();
for (const line of run.stdout.split("\n")) {
  if (!line.startsWith("{")) continue;
  const e = JSON.parse(line);
  if (!e.Test) continue;
  const sub = e.Test.slice(e.Test.indexOf("/") + 1);
  if (e.Action === "output") output.set(sub, (output.get(sub) ?? "") + e.Output);
  if (e.Action !== "pass" && e.Action !== "fail") continue;
  (e.Action === "pass" ? passed : failed).add(sub);
}

const byFile = new Map();
let done = 0;
const broken = [];
for (const t of logged) {
  const k = key(t.name);
  const ok = passed.has(k) && !failed.has(k);
  if (failed.has(k)) broken.push(`${t.file}: ${t.name}`);
  const f = byFile.get(t.file) ?? { done: 0, total: 0 };
  f.total++;
  if (ok) {
    f.done++;
    done++;
  }
  byFile.set(t.file, f);
}

for (const [file, f] of byFile) console.log(`${f.done === f.total ? "✔" : " "} ${String(f.done).padStart(3)}/${String(f.total).padEnd(3)} ${file}`);
console.log(`\n${done}/${logged.length} TypeScript tests pass in Go`);
if (broken.length) console.log(`failing in Go:\n  ${broken.join("\n  ")}`);
// On GitHub Actions, each failure is an annotation too: readable on the check run without the log.
if (process.env.GITHUB_ACTIONS) {
  const esc = (v) => v.replace(/%/g, "%25").replace(/\r/g, "%0D").replace(/\n/g, "%0A");
  for (const t of logged) {
    const k = key(t.name);
    if (failed.has(k)) console.log(`::error title=${esc(`Failing in Go: ${t.file}: ${t.name}`).replace(/:/g, "%3A").replace(/,/g, "%2C")}::${esc((output.get(k) ?? "").slice(-3000))}`);
  }
}
if (run.status !== 0 && !run.stdout.includes('"Action"')) console.log(run.stderr);
if (broken.length || (strict && done < logged.length)) process.exit(1);
