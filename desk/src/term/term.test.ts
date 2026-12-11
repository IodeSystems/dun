import { describe, expect, it } from "vitest";
import { exitLabel, plainText } from "./ansi";

(globalThis as any).location ??= { host: "test", href: "http://test/" };
const store = await import("../store");
const { openTerminal, terminalRows } = await import("./open");
const { winTitle } = await import("../hosts");
const wm = await import("../wm");

describe("an agent's terminal as text", () => {
  it("drops colours, titles and cursor moves", () => {
    expect(plainText("\x1b[1;32mok\x1b[0m  \tpkg\n")).toBe("ok  \tpkg\n");
    expect(plainText("\x1b]0;title\x07a\x1b[2Kb\x1b[?25l")).toBe("ab");
    expect(plainText("x\x1b]8;;http://a\x1b\\link\x1b]8;;\x1b\\")).toBe("xlink");
  });
  it("shows a carriage return's line as a terminal does", () => {
    expect(plainText("10%\r50%\r100%\ndone\n")).toBe("100%\ndone\n");
    expect(plainText("long text\rshort")).toBe("shorttext");
    expect(plainText("ab\bc\r\n")).toBe("ac\n");
    expect(plainText("a\x07b\x00c")).toBe("abc");
  });
  it("names how it ended", () => {
    expect(exitLabel(undefined)).toBe("running");
    expect(exitLabel({ exitCode: 0 })).toBe("exit 0");
    expect(exitLabel({ signal: "SIGTERM" })).toBe("SIGTERM");
  });
});

describe("terminal windows", () => {
  it("open, reuse and title", () => {
    store.set({ host: "me", wins: {}, layout: wm.empty, phone: false });
    openTerminal("me", "/w/proj");
    openTerminal("me", "/w/proj", "right", true);
    const ts = Object.values(store.get().wins).filter((w) => w.kind === "terminal");
    expect(ts).toHaveLength(1);
    expect(winTitle(ts[0], "me")).toBe("Terminal: proj");
    expect(winTitle({ ...ts[0], host: "box" }, "me")).toBe("Terminal: proj @ box");
    openTerminal("me", "/w/proj");
    expect(Object.values(store.get().wins).filter((w) => w.kind === "terminal")).toHaveLength(2);
  });
  it("are offered by the switcher per host and session directory", () => {
    store.set({
      hosts: [
        { name: "me", reachable: true, home: "/home/me", agents: [] },
        { name: "down", reachable: false, agents: [] },
      ],
      wins: { s: { id: "s", kind: "session", host: "me", workspace: "box", agent: "a", sessionId: "1", cwd: "/p" } },
    });
    const r = terminalRows(store.get());
    expect(r.hosts.map((x) => x.label)).toEqual(["Terminal @ me"]);
    expect(r.dirs.map((x) => [x.label, x.host])).toEqual([["Terminal in p @ box", "box"]]);
    expect(r.open).toEqual([]);
  });
});
