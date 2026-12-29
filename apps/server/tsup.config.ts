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
  // Bundle everything (workspace TS source and npm deps) into one file, so
  // the Docker image needs no node_modules.
  noExternal: [/.*/],
  // Some bundled CommonJS deps call require(); give ESM output one.
  banner: { js: "import { createRequire as __dustCreateRequire } from 'node:module'; const require = __dustCreateRequire(import.meta.url);" },
});
