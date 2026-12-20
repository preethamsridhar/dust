import { defineConfig } from "tsup";

export default defineConfig({
  entry: ["src/index.ts"],
  format: ["esm"],
  platform: "node",
  target: "node24",
  clean: true,
  splitting: false,
  sourcemap: true,
  // Keep "node:" prefixes: node:sqlite has no bare "sqlite" alias.
  removeNodeProtocol: false,
  // Bundle the workspace package (it ships TypeScript source); keep npm deps external.
  noExternal: ["@dust/core"],
});
