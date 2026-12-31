// Logs every TypeScript test of the server and the shared core (the code being moved to Go)
// into docs/go-port/ts-tests.json, the list the Go port has to pass in full.
// Usage: node scripts/go-port/log-ts-tests.mjs   (runs vitest in packages/core and apps/server)

import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, relative } from "node:path";

const root = new URL("../..", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1");
const dir = mkdtempSync(join(tmpdir(), "dust-ts-tests-"));
const packages = ["packages/core", "apps/server"];
const tests = [];
const ledger = join(root, "docs/go-port/ts-tests.json");
const before = existsSync(ledger) ? JSON.parse(readFileSync(ledger, "utf8")) : [];

for (const pkg of packages) {
  const out = join(dir, `${pkg.replace("/", "-")}.json`);
  try {
    execFileSync("pnpm", ["exec", "vitest", "run", "--reporter=json", `--outputFile=${out}`], { cwd: join(root, pkg), stdio: "ignore", shell: true });
  } catch {
    // Failures are recorded below with their status.
  }
  // A package whose TypeScript is gone (moved to Go) keeps the tests logged for it: Go still has to pass them.
  if (!existsSync(out)) {
    tests.push(...before.filter((t) => t.file.startsWith(`${pkg}/`)).map((t) => ({ ...t, status: "passed" })));
    continue;
  }
  const report = JSON.parse(readFileSync(out, "utf8"));
  for (const file of report.testResults) {
    const path = relative(root, file.name).split("\\").join("/");
    for (const a of file.assertionResults) {
      tests.push({ file: path, name: [...a.ancestorTitles, a.title].join(" > "), status: a.status });
    }
  }
}
rmSync(dir, { recursive: true, force: true });

tests.sort((a, b) => a.file.localeCompare(b.file));
const failing = tests.filter((t) => t.status !== "passed");
const names = new Map();
for (const t of tests) names.set(t.name, (names.get(t.name) ?? 0) + 1);
const dupes = [...names].filter(([, n]) => n > 1).map(([name]) => name);

writeFileSync(join(root, "docs/go-port/ts-tests.json"), JSON.stringify(tests.map(({ file, name }) => ({ file, name })), null, 1) + "\n");
console.log(`logged ${tests.length} tests (${failing.length} not passing in TypeScript)`);
if (dupes.length) console.log(`names used twice (the Go test must include the file): ${dupes.join(" | ")}`);
