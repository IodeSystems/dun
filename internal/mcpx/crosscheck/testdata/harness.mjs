// Cross-check harness (JS side): node harness.mjs <module-file> <jobs.json>
// Run with NODE_OPTIONS=--import <pkg>/register.mjs. Prints one JSON outcome per job.
import fs from "node:fs";
import { pathToFileURL } from "node:url";

const [modFile, jobsPath] = process.argv.slice(2);
const m = await import(pathToFileURL(modFile).href);
const rt = await import("@iodesystems/dun-mcp/runtime");
let warned = 0;
console.warn = (s) => { if (String(s).includes("changed since")) warned++; };
const out = [];
for (const job of JSON.parse(fs.readFileSync(jobsPath, "utf8"))) {
  const { tool, args } = job;
  const safe = tool.replace(/[^A-Za-z0-9_$]/g, "_");
  const fn = m[tool] ?? m[safe] ?? m[safe + "_"];
  if (typeof fn !== "function") { out.push({ tool, skip: "no function" }); continue; }
  const rec = { tool };
  warned = 0;
  const res = (r) => ({ text: r.text, content: r.content, structured: r.structured, files: r.files, stale: !!r.stale });
  try {
    const r = await fn(args);
    if (r && typeof r === "object" && Array.isArray(r.content) && typeof r.text === "string") {
      Object.assign(rec, { kind: "result" }, res(r));
    } else {
      Object.assign(rec, { kind: "structured", structured: r });
    }
  } catch (e) {
    if (!(e instanceof rt.McpError)) throw e;
    rec.kind = "error"; rec.code = e.code; rec.exit = e.exit;
    if (e.result) Object.assign(rec, { text: e.result.text, content: e.result.content, files: e.result.files, stale: !!e.result.stale });
  }
  rec.warned = warned;
  out.push(rec);
}
console.log(JSON.stringify(out));
