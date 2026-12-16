import { describe, expect, it } from "vitest";
import { sessionKey } from "./hosts";
import { applySessionsNote, hasMoreDund, loggedNow, loopsNow, patchRows, previousOf, setLoggedForTest, sourceText, toLogged, toLoops, type Logged } from "./recent";
import { newSession } from "./session";

const row = (o: Partial<Logged>): Logged => ({ host: "box", agent: "dun", sessionId: "x", cwd: "/w", updated: "2026-12-11T10:00:00Z", size: 0, live: false, ...o });

describe("dund's sessions in the lists", () => {
  it("marks who started one and its state", () => {
    expect(sourceText(row({ dund: true, source: "IntelliJ IDEA", status: "live", state: "idle", clients: ["IntelliJ IDEA"] }))).toBe("IntelliJ IDEA · live");
    expect(sourceText(row({ dund: true, source: "IntelliJ IDEA", status: "live", state: "busy" }))).toBe("IntelliJ IDEA · working");
    expect(sourceText(row({ dund: true, source: "terminal", status: "live", state: "asking" }))).toBe("terminal · asking");
    expect(sourceText(row({ dund: true, source: "terminal", status: "idle" }))).toBe("terminal · idle");
    expect(sourceText(row({ dund: true, status: "saved" }))).toBe("dun · saved");
    // A gateway session: only the other clients on it.
    expect(sourceText(row({ clients: ["dun-acp", "IntelliJ IDEA"] }))).toBe("also open in IntelliJ IDEA");
    expect(sourceText(row({ clients: ["dun-acp"] }))).toBe("");
    expect(sourceText(row({}))).toBe("");
    // An agent's own (Claude Code's).
    expect(sourceText(row({ listed: true, source: "Claude", status: "live", inUse: true }))).toBe("Claude · in use");
    expect(sourceText(row({ listed: true, source: "Claude", status: "recent", inUse: true }))).toBe("Claude · active just now");
    expect(sourceText(row({ listed: true, source: "Claude", status: "saved" }))).toBe("Claude · saved");
  });

  it("asks for more only when dund has more", () => {
    expect(hasMoreDund(undefined)).toBe(false);
    expect(hasMoreDund({ up: true, total: 30, shown: 28, asked: 30 })).toBe(false);
    expect(hasMoreDund({ up: true, total: 31, shown: 30, asked: 30 })).toBe(true);
    expect(hasMoreDund(undefined, { claude: { shown: 30, asked: 30, more: true } })).toBe(true);
    expect(hasMoreDund(undefined, { claude: { shown: 3, asked: 30, more: false } })).toBe(false);
  });

  it("lists the ones the desk does not hold as previous", () => {
    const logged = {
      box: [
        row({ sessionId: "a", dund: true, status: "live", updated: "2026-12-11T09:00:00Z" }),
        row({ sessionId: "b", dund: true, status: "idle", updated: "2026-12-11T10:00:00Z" }),
        row({ sessionId: "c", dund: true, status: "saved" }),
        row({ sessionId: "d", live: true }), // the gateway's own
        row({ sessionId: "e", dund: true, status: "live" }),
        row({ sessionId: "f", agent: "claude", listed: true, status: "live", inUse: true, updated: "2026-12-11T08:00:00Z" }),
        row({ sessionId: "g", agent: "claude", listed: true, status: "recent", inUse: true }),
      ],
    };
    const held = { [sessionKey("box", "dun", "e")]: newSession("e", "dun", "/w", "box") };
    expect(previousOf(logged.box, held).map((l) => l.sessionId)).toEqual(["a", "b", "c", "d", "f", "g"]);
  });
});

describe("the side bar's data (internal/acpgw/sidebar.go)", () => {
  it("reads a row's cost, line, activity and next, and leaves out what it cannot read", () => {
    const r = toLogged("box", {
      agent: "dun",
      sessionId: "s1",
      cwd: "/w",
      updated: "2026-12-15T10:00:00Z",
      size: 10,
      live: true,
      state: "busy",
      cost: { amount: 1.84, currency: "USD", estimate: true },
      line: "Running the e2e suite",
      activity: "plan-working",
      next: { from: "gateway", at: "2026-12-15T11:00:00Z", every: "10m", gate: "make check", prompt: "check CI" },
    });
    expect(r.host).toBe("box");
    expect(r.state).toBe("busy"); // dund's engine's, untouched
    expect(r.cost).toEqual({ amount: 1.84, currency: "USD", estimate: true });
    expect(r.line).toBe("Running the e2e suite");
    expect(r.activity).toBe("plan-working");
    expect(r.next).toEqual({ from: "gateway", at: "2026-12-15T11:00:00Z", every: "10m", gate: "make check", prompt: "check CI" });
    const bad = toLogged("box", { agent: "a", sessionId: "s", cwd: "", updated: "", size: 0, live: false, cost: { amount: "x" }, activity: "napping", next: { from: "dund" }, line: 3 });
    expect(bad.cost).toBeUndefined();
    expect(bad.activity).toBeUndefined();
    expect(bad.next).toBeUndefined(); // neither a time nor idle
    expect(bad.line).toBeUndefined();
    // An idle self-paced loop of dund's: no time, idle.
    expect(toLogged("box", { agent: "a", sessionId: "s", next: { from: "dund", idle: true, every: "self", gate: "gh run list" } }).next).toEqual({
      from: "dund",
      idle: true,
      every: "self",
      gate: "gh run list",
    });
  });

  it("reads a host's loops, skipping one with no session or no time", () => {
    const l = toLoops([
      { from: "dund", at: "2026-12-16T09:00:00Z", every: "24h", prompt: "draft the notes", agent: "dun", sessionId: "d1", id: 4, name: "release notes", runs: 3 },
      { from: "dund", idle: true, every: "self", gate: "gh run list | grep -q failure", agent: "dun", sessionId: "d2", id: 5 },
      { from: "gateway", at: "2026-12-15T11:00:00Z", every: "10m", agent: "claude", sessionId: "c1", left: 2 },
      { from: "gateway", at: "2026-12-15T11:00:00Z", agent: "claude" },
      { from: "dund", agent: "dun", sessionId: "d3" },
    ]);
    expect(l.map((x) => x.sessionId)).toEqual(["d1", "d2", "c1"]);
    expect(l[0]).toMatchObject({ id: 4, name: "release notes", runs: 3, every: "24h" });
    expect(l[1]).toMatchObject({ idle: true, gate: "gh run list | grep -q failure" });
    expect(l[1].at).toBeUndefined();
    expect(l[2].left).toBe(2);
    expect(toLoops(undefined)).toEqual([]);
  });

  it("patches the rows a push names, clearing what it no longer says, and says when one is missing", () => {
    const rows = [
      row({ sessionId: "a", cost: { amount: 1, currency: "USD", estimate: false }, line: "old", activity: "working", next: { from: "gateway", at: "2026-12-15T11:00:00Z" } }),
      row({ sessionId: "b", line: "kept" }),
    ];
    const { rows: out, missing } = patchRows(rows, [{ agent: "dun", sessionId: "a", live: true, updated: "2026-12-15T12:00:00Z", cost: { amount: 2, currency: "USD" }, activity: "stopped" }]);
    expect(missing).toBe(false);
    expect(out[0]).toMatchObject({ sessionId: "a", live: true, updated: "2026-12-15T12:00:00Z", cost: { amount: 2, currency: "USD", estimate: false }, activity: "stopped" });
    expect(out[0].line).toBeUndefined(); // the push carries every field: absent is none
    expect(out[0].next).toBeUndefined();
    expect(out[1]).toBe(rows[1]);
    expect(patchRows(rows, [{ agent: "dun", sessionId: "zz", activity: "working" }]).missing).toBe(true);
    expect(patchRows(rows, []).rows).toBe(rows);
  });

  it("applies a host's push: its rows, and its loops when sent", () => {
    setLoggedForTest("box", [row({ sessionId: "a" })]);
    applySessionsNote("box", { host: "box", rows: [{ agent: "dun", sessionId: "a", live: true, updated: "2026-12-15T12:00:00Z", line: "Moving the jobs", activity: "working" }] });
    expect(loggedNow().box[0]).toMatchObject({ line: "Moving the jobs", activity: "working", live: true });
    expect(loopsNow().box ?? []).toEqual([]);
    applySessionsNote("box", { host: "box", rows: [], loops: [{ from: "gateway", at: "2026-12-15T13:00:00Z", every: "1h", agent: "dun", sessionId: "a" }] });
    expect(loopsNow().box).toHaveLength(1);
    expect(loggedNow().box[0].line).toBe("Moving the jobs"); // no rows: the rows stay
  });
});
