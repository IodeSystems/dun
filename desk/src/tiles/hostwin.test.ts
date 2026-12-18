// A host's window as data (tiles/hostwin.ts; docs/mockups/hosts.html):
// its sections from the side bar's model, the words its rows say, the
// MCP problem and its fix, the upgrade's line on running work, and the
// last known state an offline host keeps.

import { describe, expect, it } from "vitest";
import { newSession } from "../session";
import { navModel } from "../nav/model";
import * as wm from "../wm";
import type { HostInfo } from "../hosts";
import type { Logged } from "../recent";
import { bridgeLine, forgetKnown, hostSections, lastKnown, mcpWhere, mcpWords, remember, sessionMeta, shortAge, toFacts, upgradeWorkLine, uptimeText, versionPair } from "./hostwin";

const NOW = Date.parse("2026-12-15T15:00:00Z");
const hr = 3600_000;

const box: HostInfo = {
  name: "box",
  self: true,
  reachable: true,
  agents: [
    { name: "dun.managed", running: true, kind: "dun", label: "dun v0.24.3-dev.394.ga723f97 · managed", default: true },
    { name: "dun.path", running: false, kind: "dun", label: "dun v0.19.0-27 · ~/.local/bin (source build)" },
    { name: "dun.old", running: false, kind: "dun", label: "dun v0.18.2 · /usr/local/bin", hidden: true },
  ],
};

const row = (id: string, p: Partial<Logged>): Logged => ({ host: "box", agent: "dun.managed", sessionId: id, cwd: `/w/${id}`, updated: new Date(NOW - hr).toISOString(), size: 1, live: false, ...p });

function model(rows: Logged[]) {
  const held = { ...newSession("h1", "dun.path", "/w/held", "box"), jobs: [{ id: 1, cmd: "make e2e", state: "running" as const, started: new Date(NOW - 4 * 60_000).toISOString(), owner: "main" }] };
  return navModel({ host: "box", hosts: [box], conns: {}, sessions: { [held.key]: held }, wins: {}, layout: wm.empty }, { box: rows }, [], {}, NOW);
}

describe("a host's sections", () => {
  const rows = [
    row("fix", { title: "fix e2e nightly", activity: "waiting", cost: { amount: 1.84, currency: "USD", estimate: false } }),
    row("icons", { title: "composer icons", activity: "working", updated: new Date(NOW - 12 * 60_000).toISOString(), cost: { amount: 0.31, currency: "USD", estimate: false } }),
    row("look", { title: "sidebar look", activity: "your-turn", cost: { amount: 0.05, currency: "USD", estimate: false } }),
    row("old", { title: "shim bump", activity: "your-turn", updated: new Date(NOW - 50 * hr).toISOString(), cost: { amount: 0.12, currency: "USD", estimate: false } }),
    row("gone", { activity: "done", archived: { reason: "done", at: "2026-12-14T10:00:00Z" } as any }),
    { ...row("there", { activity: "working" }), host: "hz" },
  ];
  const s = hostSections(box, model(rows), NOW);

  it("puts working and waiting under Running, waiting first; the rest newest first; archived and other hosts' left out", () => {
    expect(s.running.map((n) => n.s.id)).toEqual(["fix", "icons"]);
    expect(s.rest.map((n) => n.s.id)).toEqual(["h1", "look", "old"]);
    expect(s.jobs.map((j) => j.job.cmd)).toEqual(["make e2e"]);
  });

  it("says each row as the mockup does", () => {
    const by = Object.fromEntries([...s.running, ...s.rest].map((n) => [n.s.id, sessionMeta(n, NOW)]));
    expect(by.fix).toBe("waiting on you · $1.84");
    expect(by.icons).toBe("working · 12m · $0.31");
    expect(by.look).toBe("your turn · 1h · $0.05");
    expect(by.old).toBe("2d · $0.12"); // not today: its age only
  });

  it("lists every dun, hidden ones too, the star the default, with the sessions using each", () => {
    expect(s.allDun).toBe(true);
    expect(s.agents.map((r) => [r.what, r.default, r.hidden, r.sessions])).toEqual([
      ["dun unstable v0.24.3-dev.394 · a723f97", true, false, 4],
      ["dun v0.19.0-27", false, false, 1],
      ["dun v0.18.2", false, true, 0],
    ]);
  });

  it("sums today's spend on this host only", () => {
    expect(s.spend).toBe("$2.20");
  });
});

describe("the words", () => {
  it("says uptime and ages short", () => {
    expect(uptimeText(new Date(NOW - 3 * 86400_000).toISOString(), NOW)).toBe("up 3 d");
    expect(uptimeText(new Date(NOW - 5 * hr).toISOString(), NOW)).toBe("up 5 h");
    expect(uptimeText(new Date(NOW - 30_000).toISOString(), NOW)).toBe("up 1 min");
    expect(uptimeText(undefined, NOW)).toBe("");
    expect(shortAge(NOW - 12 * 60_000, NOW)).toBe("12m");
  });

  it("makes an MCP problem amber with its fix", () => {
    expect(mcpWords({ id: "bash", transport: "stdio", via: "mcpx", on: true, state: "stopped" })).toEqual({ word: "on", problem: false });
    expect(mcpWords({ id: "github", transport: "http", via: "mcpx", on: true, state: "failed", auth: "needs_login" })).toMatchObject({ problem: true, fix: "sign in again" });
    expect(mcpWords({ id: "x", transport: "stdio", via: "mcpx", on: true, state: "missing" })).toMatchObject({ problem: true, fix: "install its command" });
    expect(mcpWords({ id: "x", transport: "stdio", via: "mcpx", on: false, state: "off" })).toEqual({ word: "off", problem: false });
    expect(mcpWords({ id: "x", transport: "http", via: "inline", on: true, state: "" }).word).toBe("in each session");
    expect(mcpWhere({ id: "desktop:github", transport: "host", from: "desktop", via: "mcpx", on: true, state: "" })).toBe("from desktop");
  });

  it("says what happens to running work on an upgrade", () => {
    expect(upgradeWorkLine(1, "v0.24.3")).toBe("Upgrades dun-acp to v0.24.3. 1 session is working: it finishes its turn first, then dun-acp restarts into it (the sessions come back from their logs).");
    expect(upgradeWorkLine(0, "v0.24.3")).toContain("nothing is working");
  });

  it("reads /host leniently", () => {
    expect(toFacts({ host: "box", hidden: ["a", 3], mcp: [{ id: "bash" }, { nope: 1 }], turns: "2" })).toEqual({ host: "box", started: undefined, hidden: ["a"], mcp: [{ id: "bash" }], mcpError: undefined, turns: 2, upgrade: undefined });
  });
});

describe("an offline host", () => {
  it("keeps the last state seen up, and when", () => {
    forgetKnown();
    remember({ ...box, reachable: false }, null, 1);
    expect(lastKnown("box")).toBeUndefined(); // never seen up here
    remember(box, toFacts({ host: "box", mcp: [{ id: "bash" }] }), 5);
    remember(box, null, 9); // a facts-less look keeps the facts it had
    expect(lastKnown("box")?.at).toBe(9);
    expect(lastKnown("box")?.facts?.mcp[0].id).toBe("bash");
  });
});

describe("a dun whose sessions run an older build", () => {
  it("tells two versions apart from where they differ", () => {
    expect(versionPair("v0.26.0-rc.2.dev.487", "v0.26.0-rc.2.dev.519")).toEqual(["…dev.487", "…dev.519"]);
    expect(versionPair("v0.25.0", "v0.26.0")).toEqual(["v0.25.0", "v0.26.0"]);
  });
  it("says nothing when none is older", () => {
    expect(bridgeLine({ name: "dun", running: true, version: "v0.26.0" })).toBe("");
    expect(bridgeLine({ name: "dun", running: true, version: "v0.26.0", bridges: { older: 2, running: "v0.25.1" } })).toBe("running dun v0.25.1; dun v0.26.0 is installed");
  });
});
