import { describe, expect, it } from "vitest";
import { exitLabel, plainText } from "./ansi";

(globalThis as any).location ??= { host: "test", href: "http://test/" };
const store = await import("../store");
const { newTab, openTerminal, setTitle, shortTitle, tabKey, terminalRows } = await import("./open");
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
  it("take tabs: + and the tab keys, in the same tile and folder", () => {
    store.set({ host: "me", wins: {}, layout: wm.empty, phone: false });
    openTerminal("me", "/w/a");
    openTerminal("me", "/w/b", "right");
    const first = Object.values(store.get().wins).find((w) => w.kind === "terminal" && w.cwd === "/w/a")!;
    newTab(first.id);
    const leaf = wm.leafOf(store.get().layout, first.id)!;
    expect(leaf.tabs).toHaveLength(2);
    const added = store.get().wins[leaf.tabs[1]];
    expect(added).toMatchObject({ kind: "terminal", host: "me", cwd: "/w/a" });
    expect(leaf.active).toBe(1);
    const key = (init: KeyboardEventInit & { code?: string }, mac = false) => {
      const e = { type: "keydown", key: "", code: "", ctrlKey: false, shiftKey: false, metaKey: false, altKey: false, preventDefault() {}, stopPropagation() {}, ...init } as unknown as KeyboardEvent;
      return tabKey(e, added.id, mac);
    };
    expect(key({ key: "PageUp", ctrlKey: true })).toBe(true);
    expect(wm.leafOf(store.get().layout, first.id)!.active).toBe(0);
    expect(key({ key: "}", code: "BracketRight", metaKey: true, shiftKey: true }, true)).toBe(true);
    expect(wm.leafOf(store.get().layout, first.id)!.active).toBe(1);
    expect(key({ key: "T", ctrlKey: true, shiftKey: true })).toBe(true);
    expect(wm.leafOf(store.get().layout, first.id)!.tabs).toHaveLength(3);
    expect(key({ key: "W", ctrlKey: true, shiftKey: true })).toBe(true);
    expect(store.get().wins[added.id]).toBeUndefined();
    expect(key({ key: "t", ctrlKey: true })).toBe(false); // the shell's Ctrl+T
    expect(key({ key: "]", code: "BracketRight", metaKey: true, shiftKey: true })).toBe(false); // not a Mac
  });
  it("are titled by what the shell calls itself", () => {
    expect(shortTitle("carl@box: ~/src/dun")).toBe("dun");
    expect(shortTitle("carl@box: /")).toBe("/");
    expect(shortTitle("vim main.go")).toBe("vim main.go");
    expect(shortTitle("x".repeat(40))).toHaveLength(32);
    const w = Object.values(store.get().wins).find((x) => x.kind === "terminal")!;
    setTitle(w.id, "carl@box: ~/w/zz");
    expect(winTitle(store.get().wins[w.id], "me")).toBe("Terminal: zz");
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
