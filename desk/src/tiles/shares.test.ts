// Sharing between hosts, as data (tiles/shares.ts; docs/mockups/routing.html):
// the rows' words on the owner ("shared with hz, mac · hz $1.21 today",
// "this host only") and on the user ("from desktop", "every session ·
// scripted · 6 ms", "peer link · 3 ms · cap $5/day"), the owner offline
// said on its rows, what is offered and not used yet, the dialogs' forms
// (the cap required; scope and mode), the Map's nodes and edges, and the
// New host model step's shared providers.

import { describe, expect, it } from "vitest";
import { dataWords, edgeLabel, mapData, mcpRows, nodeLine, offerFromForm, offeredRows, ownerMeta, providerRows, shareFormOf, sharedModels, toShares, useFromForm, usageWords, withdrawAsk, zdrWords, type Shares } from "./shares";
import type { HostMCP } from "./hostwin";

// desktop owns corrallm and github; hz uses both, mac uses corrallm; office offers jira to hz.
const desktop: Shares = toShares({
  host: "desktop",
  offers: [
    { kind: "provider", name: "corrallm", hosts: ["hz", "mac"], capUSD: 5, zdr: true, zdrHow: "local", approval: "local", today: { hz: { usd: 1.21, calls: 4 }, mac: { usd: 0, calls: 0 } } },
    { kind: "mcp", name: "github", hosts: ["hz"], today: { hz: { usd: 0, calls: 12 } } },
  ],
  received: [{ host: "office", online: true, path: "lan", latencyMs: 18.2, offers: [{ kind: "mcp", name: "jira", id: "office:jira" }] }],
  uses: [{ id: "office:jira", kind: "mcp", host: "office", name: "jira", scope: "host", mode: "scripted", on: true }],
});

const hz: Shares = toShares({
  host: "hz",
  offers: [],
  received: [
    {
      host: "desktop",
      online: true,
      path: "lan",
      latencyMs: 3.2,
      offers: [
        { kind: "provider", name: "corrallm", id: "desktop:corrallm", capUSD: 5, zdr: true, zdrHow: "gateway", noZdrIds: ["remote-x"], used: true, today: { usd: 1.21, calls: 4 } },
        { kind: "mcp", name: "github", id: "desktop:github" },
        { kind: "mcp", name: "linear", id: "desktop:linear" },
      ],
    },
    { host: "office", online: true, path: "relay", latencyMs: 41, offers: [{ kind: "mcp", name: "jira", id: "office:jira" }] },
    { host: "mac", online: true, path: "lan", latencyMs: 2, offers: [] },
  ],
  uses: [
    { id: "desktop:github", kind: "mcp", host: "desktop", name: "github", scope: "host", mode: "scripted", on: true },
    { id: "office:jira", kind: "mcp", host: "office", name: "jira", scope: "folder", path: "/home/c/src/horizon", mode: "inline", on: true },
    { id: "desktop:corrallm", kind: "provider", host: "desktop", name: "corrallm", scope: "host", on: true },
  ],
});

const hzMCP: HostMCP[] = [
  { id: "desktop:github", transport: "host", from: "desktop", via: "mcpx", on: true, state: "" },
  { id: "bash", transport: "stdio", via: "mcpx", on: true, state: "stopped" },
];

describe("the owner's rows", () => {
  it("say who it is shared with and today's use by caller, or this host only", () => {
    expect(ownerMeta(desktop.offers[0])).toBe("shared with hz, mac · hz $1.21 today");
    expect(ownerMeta(desktop.offers[1])).toBe("shared with hz · hz 12 calls today");
    expect(ownerMeta(undefined)).toBe("this host only");
    expect(usageWords("provider", { hz: { usd: 0.5, calls: 2, refused: 1 } })).toBe("hz $0.50 (1 refused) today");
  });

  it("list the host's providers: shared with whom, the owner's ZDR answer, Share… on each", () => {
    const rows = providerRows(
      [
        { name: "corrallm", at: "127.0.0.1", local: true, active: true, zdr: "local" },
        { name: "openrouter", at: "openrouter.ai", key: true, zdr: "openrouter" },
      ],
      desktop,
    );
    expect(rows.map((r) => [r.name, r.what, r.meta, r.share])).toEqual([
      ["corrallm", "on this machine · ZDR: local", "shared with hz, mac · hz $1.21 today", true],
      ["openrouter", "openrouter.ai · key here", "this host only", true],
    ]);
  });

  it("say no ZDR, or no ZDR · blessed, always, and offer Bless or Unbless where a blessing means something", () => {
    const rows = providerRows(
      [
        { name: "fireworks", at: "api.fireworks.ai", key: true, zdr: "none" },
        { name: "anthropic", at: "api.anthropic.com", key: true, zdr: "none", blessed: true },
        { name: "corrallm", at: "192.168.1.160", zdr: "gateway", blessedModels: ["remote-x"] },
        { name: "openrouter", at: "openrouter.ai", zdr: "openrouter" },
        { name: "old", at: "old.example" }, // an older /host: it does not say
      ],
      { ...desktop, offers: [] },
    );
    expect(rows.map((r) => [r.name, r.what, r.bless])).toEqual([
      ["fireworks", "api.fireworks.ai · key here · no ZDR", { provider: "fireworks", blessed: false }],
      ["anthropic", "api.anthropic.com · key here · no ZDR · blessed", { provider: "anthropic", blessed: true }],
      ["corrallm", "192.168.1.160 · blessed: remote-x", { provider: "corrallm", blessed: true }],
      ["openrouter", "openrouter.ai", undefined],
      ["old", "old.example", undefined],
    ]);
  });

  it("offer no Share… when the host's sharing is not known (dund not running)", () => {
    const rows = providerRows([{ name: "openrouter", at: "openrouter.ai" }], { ...desktop, error: "dund's share listener: refused" });
    expect(rows[0].share).toBe(false);
    expect(rows[0].meta).toBe("");
  });
});

describe("the user's rows", () => {
  it("say where a provider comes from, its path, latency and cap", () => {
    const rows = providerRows([{ name: "desktop:corrallm", kind: "peer" }], hz);
    expect(rows.map((r) => [r.name, r.what, r.meta, !!r.faint])).toEqual([["corrallm", "from desktop · its key stays there · ZDR: gateway, 1 model without", "peer link · 3 ms · cap $5/day · $1.21 today", false]]);
  });

  it("say the scope, mode and latency of each MCP server from another host", () => {
    const rows = mcpRows(hzMCP, hz, "/home/c");
    expect(rows.map((r) => [r.name, r.what, r.meta])).toEqual([
      ["github", "from desktop", "every session · scripted · 3 ms"],
      ["bash", "", "this host only"],
      ["jira", "from office", "~/src/horizon · inline · 41 ms"],
    ]);
  });

  it("names a session-scoped use by its session", () => {
    const sh = { ...hz, uses: [{ id: "office:jira", kind: "mcp" as const, host: "office", name: "jira", scope: "session" as const, agent: "dun", session: "s1", mode: "scripted" as const, on: true }] };
    const rows = mcpRows([], sh, "/home/c", (a, id) => (a === "dun" && id === "s1" ? "horizon cert renewals" : undefined));
    expect(rows[0].meta).toBe("horizon cert renewals · scripted · 41 ms");
  });

  it("say the owner is offline, faint, and nothing switches by itself", () => {
    const off: Shares = { ...hz, received: hz.received.map((r) => (r.host === "desktop" ? { host: "desktop", online: false, offers: [] } : r)) };
    const p = providerRows([{ name: "desktop:corrallm", kind: "peer" }], off);
    expect([p[0].meta, p[0].faint]).toEqual(["desktop is offline", true]);
    const m = mcpRows(hzMCP, off, "/home/c");
    expect([m[0].meta, m[0].faint]).toEqual(["desktop is offline", true]);
    expect(m[2].faint).toBe(false); // office is up
    expect(offeredRows(off).map((r) => r.name)).toEqual([]); // desktop's linear is not offered while it cannot say
  });
});

describe("Offered to <host>", () => {
  it("lists what an online host offers and this one does not use yet", () => {
    const rows = offeredRows(hz);
    expect(rows.map((r) => [r.name, r.what, r.offered?.owner])).toEqual([["linear", "from desktop · not used yet", "desktop"]]);
    const p = offeredRows({ ...hz, received: [{ host: "desktop", online: true, offers: [{ kind: "provider", name: "openrouter", id: "desktop:openrouter", capUSD: 2.5, models: ["a", "b"] }] }] });
    expect(p[0].what).toBe("from desktop · not used yet · 2 models · cap $2.50/day · no ZDR");
  });
});

describe("the Share… form", () => {
  const base = shareFormOf("provider", "openrouter", undefined);
  it("fills in a cap and no hosts; no ZDR vouch: the owner decides", () => {
    expect(base).toEqual({ kind: "provider", name: "openrouter", hosts: [], allModels: true, models: "", cap: "5" });
    expect(shareFormOf("provider", "corrallm", desktop.offers[0])).toMatchObject({ hosts: ["hz", "mac"], cap: "5" });
  });

  it("says the owner's ZDR answer, decided from its own config", () => {
    expect(zdrWords({ zdrHow: "openrouter" })).toBe("ZDR: OpenRouter");
    expect(zdrWords({ zdrHow: "gateway" })).toBe("ZDR: gateway");
    expect(zdrWords({ zdrHow: "local" })).toBe("ZDR: local");
    expect(zdrWords({ blessed: true })).toBe("no ZDR · blessed");
    expect(zdrWords({ blessedIds: ["a", "b"] })).toBe("no ZDR · blessed: a, b");
    expect(zdrWords({})).toBe("no ZDR");
    expect(zdrWords({ zdr: true })).toBe("ZDR"); // an older owner
    expect(dataWords("desktop", { zdrHow: "gateway" })).toBe("Every call asks for zero data retention; desktop decides it by its own config: ZDR: gateway.");
    expect(dataWords("desktop", {})).toContain('no ZDR. A call is asked about first on the host making it ("Use it without ZDR")');
    expect(dataWords("desktop", { blessed: true })).toContain("no ZDR · blessed. Its blessed models run without ZDR, unasked.");
    expect(dataWords("desktop", undefined)).toBe("Every call asks for zero data retention; desktop decides it by its own config.");
  });

  it("requires a host and a daily cap", () => {
    expect(offerFromForm(base)).toEqual({ error: "Pick the hosts to share it with." });
    for (const cap of ["", "0", "-1", "abc", "  "]) expect(offerFromForm({ ...base, hosts: ["hz"], cap })).toEqual({ error: "A daily cap is required: the most each host may spend a day." });
    expect(offerFromForm({ ...base, hosts: ["mac", "hz", "hz"], cap: "$7.5" })).toEqual({ offer: { kind: "provider", name: "openrouter", hosts: ["hz", "mac"], capUSD: 7.5 } });
  });

  it("takes all models, or the ones picked", () => {
    expect(offerFromForm({ ...base, hosts: ["hz"], allModels: false, models: " " })).toEqual({ error: "Name the models to share, or share all." });
    expect(offerFromForm({ ...base, hosts: ["hz"], allModels: false, models: "gpt-5, glm-5.3 gpt-5" })).toMatchObject({ offer: { models: ["gpt-5", "glm-5.3"] } });
  });

  it("an MCP server has no cap or models", () => {
    expect(offerFromForm({ ...shareFormOf("mcp", "github", undefined), hosts: ["hz"], cap: "" })).toEqual({ offer: { kind: "mcp", name: "github", hosts: ["hz"] } });
  });
});

describe("the Use… form", () => {
  const f = { kind: "mcp" as const, id: "desktop:linear", scope: "host" as const, path: "", session: "", mode: "scripted" as const };
  it("every session on the host, scripted, by default", () => {
    expect(useFromForm(f)).toEqual({ use: { kind: "mcp", id: "desktop:linear", scope: "host", mode: "scripted" } });
  });
  it("one folder: its full path (~ is the host's home)", () => {
    expect(useFromForm({ ...f, scope: "folder", path: "~/src/horizon/", mode: "inline" }, "/home/c")).toEqual({ use: { kind: "mcp", id: "desktop:linear", scope: "folder", path: "/home/c/src/horizon", mode: "inline" } });
    expect(useFromForm({ ...f, scope: "folder", path: "src/horizon" }, "/home/c")).toEqual({ error: "The folder's full path, from /." });
  });
  it("one session: its agent and id", () => {
    expect(useFromForm({ ...f, scope: "session", session: "dun/abc" })).toEqual({ use: { kind: "mcp", id: "desktop:linear", scope: "session", agent: "dun", session: "abc", mode: "scripted" } });
    expect(useFromForm({ ...f, scope: "session", session: "" })).toEqual({ error: "Pick the session." });
  });
  it("a provider is host-wide: no scope, no mode", () => {
    expect(useFromForm({ ...f, kind: "provider", id: "desktop:corrallm", scope: "folder", path: "x" })).toEqual({ use: { kind: "provider", id: "desktop:corrallm" } });
  });
});

describe("the Map", () => {
  it("draws who uses what, by which path, and what is only offered", () => {
    const mac = toShares({ host: "mac", offers: [], received: [{ host: "desktop", online: true, path: "relay", offers: [{ kind: "provider", name: "corrallm", id: "desktop:corrallm", used: true }] }], uses: [] });
    const m = mapData([desktop, hz, mac], ["desktop", "hz", "mac", "office"]);
    const e = (from: string, to: string) => m.edges.find((x) => x.from === from && x.to === to);
    expect(edgeLabel(e("desktop", "hz")!)).toBe("github, corrallm · peer link");
    expect(e("desktop", "hz")!.offered).toEqual(["linear"]);
    expect(edgeLabel(e("desktop", "mac")!)).toBe("corrallm · via relay");
    expect(edgeLabel(e("office", "hz")!)).toBe("jira · via relay");
    expect(edgeLabel(e("office", "desktop")!)).toBe("jira · peer link");
    const node = (h: string) => m.nodes.find((n) => n.host === h)!;
    expect(nodeLine(node("desktop"))).toBe("corrallm · github · uses jira");
    expect(nodeLine(node("mac"))).toBe("uses corrallm");
    expect(nodeLine(node("office"))).toBe("not known"); // its /shares did not answer
  });

  it("takes the owner's count for a host whose /shares did not answer", () => {
    const m = mapData([desktop], ["desktop", "hz", "mac"]);
    expect(m.edges.find((e) => e.to === "hz")).toMatchObject({ used: ["corrallm", "github"], offered: [] });
    expect(edgeLabel(m.edges.find((e) => e.to === "hz")!)).toBe("corrallm, github"); // desktop has no link to hz to say
    expect(m.edges.find((e) => e.to === "mac")).toMatchObject({ used: [], offered: ["corrallm"] });
    expect(edgeLabel(m.edges.find((e) => e.to === "mac")!)).toBe("corrallm offered");
  });
});

describe("New host's model step", () => {
  it("offers the providers online hosts share with it", () => {
    const off = { ...hz, received: [...hz.received, { host: "pi5", online: false, offers: [] }] };
    expect(sharedModels(off).map((o) => [o.owner, o.name, o.id])).toEqual([["desktop", "corrallm", "desktop:corrallm"]]);
    expect(sharedModels(null)).toEqual([]);
  });
});

describe("the system's change", () => {
  it("a host says whether it is in a system; an older one is not", () => {
    expect(toShares({ host: "hz", system: true }).system).toBe(true);
    expect(desktop.system).toBe(false);
  });

  it("withdraws by the subject its owner gave, else the owner's name", () => {
    expect(withdrawAsk({ kind: "mcp", name: "github", subject: "mcp:desk:github" }, "desktop")).toEqual({ op: "withdraw", subject: "mcp:desk:github" });
    expect(withdrawAsk({ kind: "provider", name: "corrallm" }, "desktop")).toEqual({ op: "withdraw", subject: "provider:desktop:corrallm" });
  });
});
