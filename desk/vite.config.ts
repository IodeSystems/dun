import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development the desk runs on Vite's server and reaches a gateway on
// 127.0.0.1:7477 through this proxy; start the gateway with
// --origin http://localhost:5173 so it accepts the page.
const gateway = process.env.DUN_ACP_GATEWAY ?? "http://127.0.0.1:7477";

export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      "/agents": gateway,
      "/hosts": gateway,
      "/h": { target: gateway, ws: true }, // every host's routes (/h/<host>/…)
      "/auth": gateway,
      "/desks": gateway,
      "/login": gateway,
      "/fs": { target: gateway, ws: true },
      "/a": { target: gateway, ws: true },
    },
  },
  build: { outDir: "dist", sourcemap: true, chunkSizeWarningLimit: 800 }, // the editor's chunk (CodeMirror, Vim, merge) loads lazily
});
