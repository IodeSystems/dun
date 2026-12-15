// Every request to a gateway goes through net.ts: in the hostless app a
// bare fetch of a host's route reaches the app's own server, which answers
// with its page ("Unexpected token '<', "<!doctype "... is not valid
// JSON": the MCP panel, 2026-12-15).
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((n) => {
    const p = join(dir, n);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.tsx?$/.test(n) && !/\.test\.tsx?$/.test(n) ? [p] : [];
  });
}

describe("gateway requests", () => {
  it("no host route is fetched or dialed bare", () => {
    const bare = /(?<![\w.])(fetch|new WebSocket)\(\s*(hostPath|wsURL)\(/;
    const found = sources(join(__dirname)).filter((f) => bare.test(readFileSync(f, "utf8")));
    expect(found).toEqual([]);
  });
});
