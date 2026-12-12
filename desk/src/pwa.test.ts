import { describe, expect, it, vi } from "vitest";
vi.mock("./store", () => ({ get: () => ({}), subscribe: () => () => {} }));
import { newSession, type Session } from "./session";
import type { State, Win } from "./store";
import * as wm from "./wm";
import { installOffer, leavesDesk, pageTitle, safariVersion, setBadge, waitingCount, type InstallEnv } from "./pwa";

const ask = { method: "session/request_permission", params: {}, answer: () => {} };
const sess = (id: string, more: Partial<Session> = {}) => ({ ...newSession(id, "fake", "/w/" + id, "box"), ...more }) as Session;

describe("waitingCount", () => {
  it("counts the sessions with an ask, connected and not ended", () => {
    expect(waitingCount({})).toBe(0);
    const ss = {
      a: sess("a", { ask } as any),
      b: sess("b", { ask, working: true } as any), // waiting wins over working
      c: sess("c", { working: true }),
      d: sess("d", { ask, connected: false } as any), // reconnecting: not waiting
      e: sess("e", { ask, ended: "exited" } as any),
      f: sess("f"),
    };
    expect(waitingCount(ss)).toBe(2);
  });
});

describe("setBadge", () => {
  it("sets the count, clears at none, and survives no API or a refusal", async () => {
    const nav = { setAppBadge: vi.fn(() => Promise.resolve()), clearAppBadge: vi.fn(() => Promise.resolve()) };
    setBadge(3, nav);
    setBadge(0, nav);
    expect(nav.setAppBadge).toHaveBeenCalledWith(3);
    expect(nav.clearAppBadge).toHaveBeenCalledTimes(1);
    expect(() => setBadge(2, {})).not.toThrow();
    const refused = { setAppBadge: vi.fn(() => Promise.reject(new Error("NotAllowedError"))) };
    expect(() => setBadge(1, refused)).not.toThrow();
    await Promise.resolve();
  });
});

const UA = {
  chromeMac: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
  edgeMac: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
  safari17: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15",
  safari16: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.6 Safari/605.1.15",
  firefoxMac: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) Gecko/20100101 Firefox/133.0",
  iphone: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1",
  iphoneChrome: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0.6778.73 Mobile/15E148 Safari/604.1",
  android: "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
};
const env = (userAgent: string, more: Partial<InstallEnv> = {}): InstallEnv => ({ installed: false, prompt: false, userAgent, touch: 0, ...more });

describe("installOffer", () => {
  it("offers the browser's prompt where it fired (Chrome, Edge, Android)", () => {
    for (const ua of [UA.chromeMac, UA.edgeMac, UA.android]) expect(installOffer(env(ua, { prompt: true }))).toEqual({ kind: "prompt", text: "Install dun as an app" });
  });
  it("hints Add to Dock on Safari 17+ on macOS, which has no prompt", () => {
    expect(installOffer(env(UA.safari17))).toEqual({ kind: "hint", text: "Safari: File → Add to Dock" });
    expect(installOffer(env(UA.safari16))).toBeNull();
  });
  it("hints Add to Home Screen on iOS, and on an iPad that says it is a Mac", () => {
    expect(installOffer(env(UA.iphone))).toEqual({ kind: "hint", text: "Install: Share → Add to Home Screen" });
    expect(installOffer(env(UA.iphoneChrome))?.kind).toBe("hint");
    expect(installOffer(env(UA.safari17, { touch: 5 }))).toEqual({ kind: "hint", text: "Install: Share → Add to Home Screen" });
  });
  it("offers nothing where nothing installs, or Chrome has not offered", () => {
    expect(installOffer(env(UA.firefoxMac))).toBeNull();
    expect(installOffer(env(UA.chromeMac))).toBeNull();
  });
  it("offers nothing once it runs installed", () => {
    for (const ua of Object.values(UA)) expect(installOffer(env(ua, { installed: true, prompt: true }))).toBeNull();
  });
  it("reads Safari's version, and no other browser's", () => {
    expect(safariVersion(UA.safari17)).toBe(17);
    expect(safariVersion(UA.chromeMac)).toBe(0);
    expect(safariVersion(UA.edgeMac)).toBe(0);
    expect(safariVersion(UA.firefoxMac)).toBe(0);
    expect(safariVersion(UA.iphoneChrome)).toBe(0);
  });
});

describe("pageTitle", () => {
  const ws: Win = { id: "w1", kind: "session", host: "box", workspace: "box", agent: "fake", sessionId: "s1", cwd: "/w/alpha" };
  const wt: Win = { id: "t1", kind: "terminal", host: "box", cwd: "/w/alpha", title: "vim" };
  const st = (sessions: Record<string, Session>, focus: string | null, popout: string | null = null) => {
    let layout = wm.open(wm.empty, "w1");
    layout = wm.open(layout, "t1", "right");
    if (focus) layout = { ...layout, focus: wm.leafOf(layout, focus)!.id };
    return { wins: { w1: ws, t1: wt }, sessions, host: "box", layout, popout } as unknown as State;
  };
  it("names the desk's focused window, a session by its title", () => {
    expect(pageTitle(st({ "box/fake/s1": sess("s1", { title: "Fix the build" }) }, "w1"))).toBe("Fix the build · fake — dun");
    expect(pageTitle(st({}, "w1"))).toBe("alpha · fake — dun"); // no title yet: its folder
    expect(pageTitle(st({}, "t1"))).toBe("Terminal: vim — dun");
    expect(pageTitle({ wins: {}, sessions: {}, host: "box", layout: wm.empty, popout: null } as unknown as State)).toBe("dun");
  });
  it("names a pop-out by its one window", () => {
    expect(pageTitle(st({ "box/fake/s1": sess("s1", { title: "Fix the build" }) }, "t1", "w1"))).toBe("Fix the build · fake");
  });
});

describe("leavesDesk", () => {
  it("is another site's http(s) link, not the desk's own or another scheme", () => {
    const here = "https://app.dun.iodesystems.com/?win=w1";
    expect(leavesDesk("https://example.com/x", here)).toBe(true);
    expect(leavesDesk("http://app.dun.iodesystems.com:8080/", here)).toBe(true);
    expect(leavesDesk("/install.sh", here)).toBe(false);
    expect(leavesDesk("https://app.dun.iodesystems.com/h/box/fs", here)).toBe(false);
    expect(leavesDesk("mailto:a@b.c", here)).toBe(false);
    expect(leavesDesk("blob:https://app.dun.iodesystems.com/1", here)).toBe(false);
  });
});
