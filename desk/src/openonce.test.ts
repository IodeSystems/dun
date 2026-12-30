// @vitest-environment happy-dom
// One window per thing (docs/ux-desk.md "One window per thing"; Carl
// 2026-12-30): each opener, called twice, gives one window; the second
// call brings it up, its browser window focused when popped out, and it
// pulses for FLASH_MS (store.openOnce).

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { openFile, openFiles } from "./editor/open";
import { openPreview } from "./preview/open";
import { newSession } from "./session";
import * as store from "./store";
import { openTerminal } from "./term/open";
import * as wm from "./wm";

// recent.ts, plans and the desk's save: no gateway here.
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const H = "box";
const s1 = newSession("s1", "fake", "/w/1", H);
const KEY = s1.key;
const OTHER = "other";

function seed(phone = false) {
  const chat: store.Win = { id: "w1", kind: "session", host: H, workspace: H, agent: "fake", sessionId: "s1", cwd: "/w/1" };
  const other: store.Win = { id: OTHER, kind: "overview" };
  store.set({
    authed: true,
    host: H,
    hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "fake", running: true }] } as any],
    sessions: { [KEY]: s1 },
    wins: { w1: chat, [OTHER]: other },
    layout: wm.open(wm.open(wm.empty, "w1"), OTHER, "tab"),
    phone,
    popout: null,
    popped: {},
    flash: undefined,
  });
}

const count = (f: (w: store.Win) => boolean) => Object.values(store.get().wins).filter((w) => f(w) && wm.leafOf(store.get().layout, w.id)).length;
const shown = () => wm.focusedTab(store.get().layout);
/** Back to the other tab, so the second open has to bring its window up. */
const away = () => store.layout((l) => wm.activate(l, OTHER));

// Each opener kind, and what tells its window.
const openers: { name: string; open: () => void; is: (w: store.Win) => boolean }[] = [
  { name: "a session (reopenSession)", open: () => store.reopenSession(KEY), is: (w) => w.kind === "session" && w.sessionId === "s1" },
  { name: "a session (resumeSession)", open: () => store.resumeSession(H, "fake", "s1", "/w/1"), is: (w) => w.kind === "session" && w.sessionId === "s1" },
  { name: "a tool call (openTool)", open: () => store.openTool(KEY, "c1"), is: (w) => w.kind === "tool" && w.call === "c1" },
  { name: "a running call (openRunning)", open: () => store.openRunning(H, "fake", "s1", "/w/1", { call: "c2" }), is: (w) => w.kind === "tool" && w.call === "c2" },
  { name: "a plan (openPlans)", open: () => store.openPlans({ host: H, session: "s1" }), is: (w) => w.kind === "plans" },
  { name: "an ask in full (openAskFull)", open: () => store.openAskFull(H, "a1"), is: (w) => w.kind === "plans" },
  { name: "Your asks (showYourAsks)", open: () => store.showYourAsks(), is: (w) => w.kind === "plans" },
  { name: "an ask's artifact (openArtifact)", open: () => store.openArtifact(H, "a1", 0, "doc"), is: (w) => w.kind === "artifact" && w.ask === "a1" },
  { name: "a chat's resource (openResource)", open: () => store.openResource(KEY, { key: "file:/w/1/x.md", kind: "file", name: "x.md", path: "/w/1/x.md" } as any, false), is: (w) => w.kind === "artifact" && w.path === "/w/1/x.md" },
  { name: "a chat's job (openResource)", open: () => store.openResource(KEY, { key: "job:a:3", kind: "job", name: "job", job: { id: 3, owner: "a" } } as any, false), is: (w) => w.kind === "tool" && !!w.job },
  { name: "a host (openHostWin)", open: () => store.openHostWin(H), is: (w) => w.kind === "host" },
  { name: "a host's security (openHostSec)", open: () => store.openHostSec(H), is: (w) => w.kind === "hostsec" },
  { name: "New host (openNewHost)", open: () => store.openNewHost(), is: (w) => w.kind === "newhost" },
  { name: "Usage (openUsage)", open: () => store.openUsage(H), is: (w) => w.kind === "usage" },
  { name: "Recent (openRecent)", open: () => store.openRecent("working" as any), is: (w) => w.kind === "recent" },
  { name: "Devices (openDevices)", open: () => store.openDevices(), is: (w) => w.kind === "devices" },
  { name: "debug (toggleDebug)", open: () => store.toggleDebug(true), is: (w) => w.kind === "debug" },
  { name: "a file (openFile)", open: () => openFile(H, "/w/1/a.go"), is: (w) => w.kind === "editor" },
  { name: "files (openFiles)", open: () => openFiles(H, "/w/1"), is: (w) => w.kind === "files" },
  { name: "a preview (openPreview)", open: () => openPreview(H, { port: 3000 }), is: (w) => w.kind === "preview" },
  { name: "a terminal, reused (openTerminal)", open: () => openTerminal(H, "/w/1", "new", true), is: (w) => w.kind === "terminal" },
];

beforeEach(() => {
  vi.useFakeTimers();
  seed();
});
afterEach(() => {
  vi.runOnlyPendingTimers();
  vi.useRealTimers();
  store.popoutHooks.show = undefined;
});

describe("opening a thing twice", () => {
  for (const o of openers)
    it(`gives one window, brought up and pulsing: ${o.name}`, () => {
      o.open();
      expect(count(o.is)).toBe(1);
      const id = Object.values(store.get().wins).find(o.is)!.id;
      vi.advanceTimersByTime(store.FLASH_MS);
      expect(store.get().flash).toBeUndefined();
      away();
      o.open();
      expect(count(o.is)).toBe(1);
      expect(shown()).toBe(id);
      expect(store.get().flash).toBe(id);
      vi.advanceTimersByTime(store.FLASH_MS - 1);
      expect(store.get().flash).toBe(id);
      vi.advanceTimersByTime(1);
      expect(store.get().flash).toBeUndefined();
    });

  it("does not pulse a window opened new", () => {
    store.openTool(KEY, "c9");
    expect(store.get().flash).toBeUndefined();
  });

  it("switches the phone's screen to it", () => {
    seed(true);
    store.openDevices();
    away();
    expect(shown()).toBe(OTHER);
    store.openDevices();
    expect(shown()).toBe(store.DEVICES_WIN);
    expect(store.get().flash).toBe(store.DEVICES_WIN);
  });

  it("focuses a popped-out window's own browser window", () => {
    const show = vi.fn();
    store.popoutHooks.show = show;
    store.openTool(KEY, "c1");
    const id = "tool:" + KEY + ":c1";
    store.set({ popped: { [id]: true } });
    store.openTool(KEY, "c1");
    expect(show).toHaveBeenCalledWith(id);
    expect(count((w) => w.kind === "tool")).toBe(1);
  });

  it("turns the Plans window to another view without a pulse", () => {
    store.openPlans({ host: H, session: "s1" });
    vi.advanceTimersByTime(store.FLASH_MS);
    store.openPlans({ host: H, ask: "a2" });
    expect(count((w) => w.kind === "plans")).toBe(1);
    expect((store.get().wins[store.PLANS_WIN] as any).view).toEqual({ host: H, ask: "a2" });
    expect(store.get().flash).toBeUndefined();
  });

  it("opens a new terminal each time without reuse", () => {
    openTerminal(H, "/w/1");
    openTerminal(H, "/w/1");
    expect(count((w) => w.kind === "terminal")).toBe(2);
  });
});
