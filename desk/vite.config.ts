import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// In development the desk runs on Vite's server and reaches a gateway on
// 127.0.0.1:7477 through this proxy; start the gateway with
// --origin http://localhost:5173 so it accepts the page.
const gateway = process.env.DUN_ACP_GATEWAY ?? "http://127.0.0.1:7477";

// Vite's and vitest's caches stay in desk/node_modules (ignored) whatever
// --root a run names: a run from the repo root (--root . --config
// desk/vite.config.ts) wrote node_modules/.vite and .vitest-cache at the
// repo root (i_1ma2px1875e8ynah0hg8t5).
const nodeModules = fileURLToPath(new URL("./node_modules/", import.meta.url));

export default defineConfig({
  plugins: [react()],
  cacheDir: nodeModules + ".vite",
  // A test's deadline is a stuck test's, not a slow box's (AGENTS.md
  // "Tests wait on events"): vitest's own, 5 s a test and 10 s a hook, is
  // wall-clock, and on a loaded box a whole-desk render (baseproof, plans,
  // yourasks) or gen.test's codegen alone takes longer, so they failed only
  // in a full run under load. vi.waitFor's default is this deadline too
  // (src/testsetup.ts), not its own 1 s.
  test: { fsModuleCachePath: nodeModules + ".vitest-cache", testTimeout: 120_000, hookTimeout: 120_000, setupFiles: ["src/testsetup.ts"] },
  // React's profiling build in the release: its Profiler counts commits
  // (the debug panel, src/debug/prof.tsx); the production build's does
  // nothing. A little slower than production, a lot less than development.
  resolve: { alias: [{ find: /^react-dom\/client$/, replacement: "react-dom/profiling" }] },
  server: {
    proxy: {
      "/agents": gateway,
      "/hosts": gateway,
      "/h": { target: gateway, ws: true }, // every host's routes (/h/<host>/…)
      "/auth": gateway,
      "/desks": gateway,
      "/favorites": gateway, // the person's favorite sessions (src/nav/favorites.ts)
      "/login": gateway,
      "/fs": { target: gateway, ws: true },
      "/a": { target: gateway, ws: true },
      "/debug": gateway, // bug reports and error logs (src/debug/reports.ts)
    },
  },
  build: { outDir: "dist", sourcemap: true, chunkSizeWarningLimit: 800 }, // the editor's chunk (CodeMirror, Vim, merge) loads lazily
});
