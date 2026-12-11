import { describe, expect, it } from "vitest";
import { sessionKey } from "./hosts";
import { runningElsewhere } from "./nav/model";
import { hasMoreDund, previousOf, sourceText, type Logged } from "./recent";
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

  it("lists the running ones the desk does not hold in the nav, newest first", () => {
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
    expect(runningElsewhere(logged, held).map((l) => l.sessionId)).toEqual(["b", "a", "f"]);
    expect(previousOf(logged.box, held).map((l) => l.sessionId)).toEqual(["a", "b", "c", "d", "f", "g"]);
  });
});
