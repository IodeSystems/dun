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
      "/desks": gateway,
      "/login": gateway,
      "/a": { target: gateway, ws: true },
    },
  },
  build: { outDir: "dist", sourcemap: true },
});
