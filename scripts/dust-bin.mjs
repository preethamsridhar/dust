// Where `pnpm build` puts the Go server binary (apps/server/bin/dust, .exe on Windows).
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const dustBin = join(dirname(fileURLToPath(import.meta.url)), "..", "apps", "server", "bin", process.platform === "win32" ? "dust.exe" : "dust");
