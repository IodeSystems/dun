// @vitest-environment happy-dom
// A host's window (tiles/HostWindow.tsx; docs/mockups/hosts.html): the
// header's signals, dun-acp's upgrade (What changed left, Upgrade right,
// what happens to running work), Running, the duns with their star and
// switch (each persisted on the host's gateway), the MCP problem in amber
// with its fix, Sessions with "N more", and the offline state's last known
// view with Try now and Forget.

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const NOW = Date.now();
// An hour ago, but never before today's local midnight: "today's spend" counts
// these rows, and in the first hour of the day an hour ago is yesterday.
const RECENT = Math.max(NOW - 3600_000, new Date(NOW).setHours(0, 0, 0, 0));
let posts: [string, any][] = [];
let facts: any;
let updates: any = null;
let onChannel: (() => any) | null = null;
let hostsList: any[] = [];
let updatesStatus = 0; // an answer of /updates other than 200, with no body
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (init?.method === "POST") posts.push([path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    if (path === "/h/box/host") return json(facts);
    if (path === "/h/box/host/hide") return json({ ...facts, hidden: body.hidden ? [body.id] : [] });
    if (path === "/h/box/host/upgrade") return json({ ...facts, upgrade: { state: "waiting", since: new Date().toISOString() } });
    if (path === "/h/box/updates" && updatesStatus) return new Response("", { status: updatesStatus });
    if (path === "/h/box/updates/channel" && onChannel) return json(await onChannel());
    if (path === "/h/box/updates" && updates) return json(updates);
    if (path === "/h/box/updates")
      return json({ release: "v0.24.3", summary: "Faster tunnels.", self: { current: "v0.24.2", latest: "v0.24.3", state: "available", release: true, auto: true, canRun: true }, installs: [], available: 1 });
    if (path === "/h/box/agents/default") return json({ agents: [] });
    if (path === "/h/box/agents/follow") return json({ agents: [{ ...box.agents[0], version: "v0.26.0-rc.2.dev.519" }] });
    if (path.startsWith("/hosts")) return json({ self: "box", hosts: hostsList });
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const recent = await import("../recent");
const { forgetKnown } = await import("./hostwin");
const { HostWindow } = await import("./HostWindow");
const { resetReadFails } = await import("../readfail");
const { hostVersions } = await import("../gql/client");

const box = {
  name: "box",
  self: true,
  reachable: true,
  home: "/home/c",
  updates: { available: 1 },
  agents: [
    { name: "dun.managed", running: true, kind: "dun", label: "dun v0.24.2 · managed", default: true },
    { name: "dun.old", running: false, kind: "dun", label: "dun v0.18.2 · /usr/local/bin", hidden: true },
  ],
};
const row = (id: string, p: any) => ({ host: "box", agent: "dun.managed", sessionId: id, cwd: `/w/${id}`, updated: new Date(RECENT).toISOString(), size: 1, live: false, ...p });

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => {});
};
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const sec = (name: string) => el.querySelector(`section[aria-label="${name}"]`) as HTMLElement;

beforeEach(async () => {
  posts = [];
  updates = null;
  updatesStatus = 0;
  resetReadFails();
  onChannel = null;
  hostsList = [];
  forgetKnown();
  facts = {
    host: "box",
    started: new Date(NOW - 3 * 86400_000 - 60_000).toISOString(),
    hidden: ["dun.old"],
    turns: 1,
    isolation: { user: "dun", separate: true, person: "c", folders: 3 },
    mcp: [
      { id: "bash", transport: "stdio", via: "mcpx", on: true, state: "stopped" },
      { id: "github", transport: "http", via: "mcpx", on: true, state: "failed", auth: "needs_login", error: "401 Unauthorized" },
    ],
  };
  recent.setLoggedForTest("box", [
    row("fix", { title: "fix e2e nightly", activity: "waiting", cost: { amount: 1.84, currency: "USD", estimate: false } }),
    row("look", { title: "sidebar look", activity: "your-turn", cost: { amount: 0.05, currency: "USD", estimate: false } }),
    ...Array.from({ length: 5 }, (_, i) => row(`old${i}`, { updated: new Date(NOW - (50 + i) * 3600_000).toISOString() })),
  ]);
  store.set({ host: "box", hosts: [box as any], sessions: {}, wins: {}, phone: false, conns: {} });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root.render(<HostWindow host="box" />));
  await flush();
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("a host's window", () => {
  it("says the host in one line: where it is, how it is reached, its uptime and today's spend", () => {
    expect(el.querySelector(".hwHead h3")!.textContent).toBe("box");
    const meta = el.querySelector(".hwHead .hwM")!.textContent!;
    expect(meta).toContain("this gateway");
    expect(meta).toContain("up 3 d");
    expect(meta).toContain("$1.89 today");
    expect(el.querySelector('[aria-label="Terminal on box"]')).toBeTruthy();
    expect(el.querySelector('[aria-label="Browser on box"]')).toBeTruthy();
  });

  it("says which user it runs as in one line, and opens Security from it", async () => {
    expect(button("runs as dun · 3 folders · Security…")).toBeTruthy();
    await act(async () => button("runs as dun · 3 folders · Security…")!.click());
    expect(Object.values(store.get().wins)).toContainEqual({ id: "hostsec:box", kind: "hostsec", host: "box" });
  });

  it("offers dun-acp's upgrade: What changed on the left, Upgrade on the right, and what happens to running work", async () => {
    const line = el.querySelector(".hwAcp.warn")!;
    expect(line.textContent).toContain("dun-acp v0.24.2 → v0.24.3 is ready");
    const bs = [...line.querySelectorAll("button")].map((b) => b.textContent);
    expect(bs).toEqual(["What changed", "Upgrade box"]);
    expect(el.querySelector(".hwNote")!.textContent).toContain("1 session is working: it finishes its turn first");
    expect(el.querySelector(".hwWhy")).toBeNull(); // nothing opens by itself
    await act(async () => button("What changed")!.click());
    expect(el.querySelector(".hwWhy")!.textContent).toBe("Faster tunnels.");
    await act(async () => button("Upgrade box")!.click());
    await flush();
    expect(posts.map((p) => p[0])).toContain("/h/box/host/upgrade");
    expect(button("Waiting for the turns…")).toBeTruthy();
  });

  it("lists what runs, the duns with the star and the switch, the MCP problem with its fix, and the rest", async () => {
    expect([...sec("Running").querySelectorAll(".hwR")].map((r) => r.textContent)).toEqual(["fix e2e nightlywaiting on you · $1.84"]);
    const duns = [...sec("dun versions").querySelectorAll(".hwAg")];
    expect(duns.map((d) => d.classList.contains("off"))).toEqual([false, true]);
    expect(duns[0].querySelector(".hwStar.on")).toBeTruthy();
    expect(duns[0].querySelector(".hwM")!.textContent).toBe("7 sessions");
    const mcp = [...sec("MCP servers").querySelectorAll(".hwR")];
    expect(mcp[0].querySelector(".hwM")!.textContent).toBe("on");
    expect(mcp[1].querySelector(".hwM.warn")!.textContent).toBe("sign in again");
    expect(sec("Sessions").querySelector(".hwK")!.textContent).toBe("6");
    expect(button("3 more")).toBeTruthy();

    // The switch: shown again, kept on the host's gateway.
    await act(async () => (duns[1].querySelector('[role="switch"]') as HTMLButtonElement).click());
    await flush();
    expect(posts).toContainEqual(["/h/box/host/hide", { id: "dun.old", hidden: false }]);
    // The default's switch cannot hide it: star another first.
    expect((duns[0].querySelector('[role="switch"]') as HTMLButtonElement).disabled).toBe(true);
  });

  // PHSW: on the phone the switch is a pill, not the 44px box the
  // .phone button floor leaves the desktop pill. happy-dom does no layout
  // and applies no stylesheet, so the painted shape is proved by reading
  // phone.css (as switcher.test.tsx does for .clipL) against the switches
  // this render actually paints, in both states at once.
  it("paints the phone's on-off control as a switch pill inside a 44px target", async () => {
    await act(async () => store.set({ phone: true }));
    await flush();
    const switches = [...el.querySelectorAll('[role="switch"]')] as HTMLButtonElement[];
    expect(switches).toHaveLength(2);
    expect(switches.map((s) => s.getAttribute("aria-checked"))).toEqual(["true", "false"]);
    expect(switches.map((s) => s.classList.contains("on"))).toEqual([true, false]);

    const rule = (css: string, selector: string) => {
      const i = css.indexOf(selector);
      expect(i, `a rule for ${selector}`).toBeGreaterThanOrEqual(0);
      const open = css.indexOf("{", i);
      return css.slice(open + 1, css.indexOf("}", open));
    };
    const px = (body: string, prop: string) => {
      const m = body.match(new RegExp(`${prop}:\\s*(\\d+)px`));
      expect(m, `${prop} in ${body}`).toBeTruthy();
      return Number(m![1]);
    };
    const css = readFileSync("src/phone/phone.css", "utf8");

    // The tap target: 44px on both axes, not the desktop's 26x14 box.
    const base = rule(css, '.phone [role="switch"]');
    expect(px(base, "min-width")).toBe(44);
    expect(px(base, "min-height")).toBe(44);
    expect(px(base, "width")).toBe(44);
    expect(px(base, "height")).toBe(44);
    expect(px(base, "border-radius")).toBe(999);

    // The track: a pill inside the target, off colour by default.
    const track = rule(css, '.phone [role="switch"]::before');
    expect(track).toMatch(/position:\s*absolute/);
    expect(track).toMatch(/background:\s*var\(--chip\)/);
    expect(px(track, "width")).toBe(40);
    expect(px(track, "height")).toBe(26);
    expect(px(track, "border-radius")).toBe(999);

    // The knob: round, inset from the track's left when off, and on the
    // track's right — a clearly different position — when on, white on
    // the primary track.
    const knobOff = rule(css, '.phone [role="switch"]::after');
    expect(px(knobOff, "width")).toBe(20);
    expect(px(knobOff, "height")).toBe(20);
    expect(knobOff).toMatch(/border-radius:\s*50%/);
    expect(px(knobOff, "left")).toBe(px(track, "left") + 3);
    expect(px(knobOff, "top")).toBe(px(track, "top") + 3);
    const knobOn = rule(css, '.phone [role="switch"].on::after');
    expect(px(knobOn, "left")).toBe(px(track, "left") + px(track, "width") - px(knobOff, "width") - 3);
    expect(px(knobOn, "left")).toBeGreaterThan(px(knobOff, "left"));
    expect(knobOn).toMatch(/background:\s*(#fff|white)/);
    expect(rule(css, '.phone [role="switch"][aria-checked="true"]::after')).toContain(knobOn);
    expect(rule(css, '.phone [role="switch"].on::before')).toMatch(/background:\s*var\(--primary\)/);
    expect(rule(css, '.phone [role="switch"][aria-checked="true"]::before')).toMatch(/background:\s*var\(--primary\)/);

    // Only switches get the pill: no aria-pressed or checkbox rule in
    // phone.css, and the markdown checkbox keeps its deliberate exemption.
    expect(css).not.toMatch(/\[aria-pressed\]/);
    expect(css).not.toMatch(/\.phone\s+\.hwStar/);
    expect(rule(css, ".phone .md input[type=checkbox]")).toMatch(/min-height:\s*0/);
    expect(css.split("\n").filter((l) => l.includes('[role="switch"]')).every((l) => l.trimStart().startsWith(".phone"))).toBe(true);

    // The desktop shape is untouched.
    const hw = readFileSync("src/tiles/hostwin.css", "utf8");
    expect(px(rule(hw, ".hwTg"), "width")).toBe(26);
    expect(px(rule(hw, ".hwTg"), "height")).toBe(14);
    expect(px(rule(hw, ".hwTg"), "border-radius")).toBe(7);
    expect(px(rule(hw, ".hwTg::after"), "width")).toBe(10);
    expect(px(rule(hw, ".hwTg::after"), "left")).toBe(2);
    expect(px(rule(hw, ".hwTg.on::after"), "left")).toBe(14);
  });

  // Carl 2026-12-18: dun updated, and the session's dun acp ran the old build.
  it("says when its sessions run an older dun than the one installed, with Restart", async () => {
    expect(el.textContent).not.toContain("is installed");
    const older = { ...box.agents[0], version: "v0.26.0-rc.2.dev.519", bridges: { older: 1, running: "v0.26.0-rc.2.dev.487" } };
    store.set({ hosts: [{ ...box, agents: [older, box.agents[1]] } as any] });
    await flush();
    const line = [...sec("dun versions").querySelectorAll(".hwAg")][0].querySelector(".hwFaint.small")!;
    expect(line.textContent).toBe("running dun …dev.487; dun …dev.519 is installed · Restart");
    await act(async () => button("Restart")!.click());
    await flush();
    expect(posts).toContainEqual(["/h/box/agents/follow", { id: "dun.managed" }]);
    expect(el.textContent).not.toContain("is installed"); // the answer has none older
  });

  it("moves the star: New session starts with the one clicked", async () => {
    store.set({ hosts: [{ ...box, agents: [box.agents[0], { ...box.agents[1], hidden: false }] } as any] });
    await flush();
    const star = sec("dun versions").querySelectorAll(".hwStar")[1] as HTMLButtonElement;
    await act(async () => star.click());
    await flush();
    expect(posts).toContainEqual(["/h/box/agents/default", { id: "dun.old" }]);
  });

  it("keeps an offline host's last known state, faint, with Forget on the left and Try now on the right", async () => {
    store.set({ host: "desk", hosts: [{ ...box, self: false, reachable: false, error: "no answer" } as any] });
    await flush();
    expect(el.querySelector(".hw.hwOff")).toBeTruthy();
    const off = el.querySelector(".hwOffLine")!;
    expect(off.textContent).toMatch(/offline · last seen \d\d:\d\d/);
    expect([...off.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Forget", "Try now"]);
    expect(sec("dun versions").querySelectorAll(".hwAg").length).toBe(2); // what it had
    expect(sec("MCP servers").querySelectorAll(".hwR").length).toBe(2);
  });

  // Carl 2026-12-28: his Mac's older gateway answered /updates with a 405,
  // the desk dropped it, and the Mac was never offered its update.
  it("names a read of the host that failed, with its version, until the next one works", async () => {
    const again = async (key: string) => {
      await act(async () => root.render(<HostWindow key={key} host="box" />));
      await flush();
    };
    // This mock has no /shares: an older host's, said on its own line.
    const lines = () => [...el.querySelectorAll(".hwFail")].map((p) => p.textContent).filter((t) => !t!.startsWith("Couldn't read shares"));
    expect(lines()).toEqual([]);
    hostVersions([{ name: "box", version: "v0.26.0-rc.2.dev.682.gabc1234" }]);
    updatesStatus = 405;
    await again("a");
    expect(lines()).toEqual(["Couldn't read updates: this host is on v0.26.0-rc.2.dev.682 and needs an update"]);
    updatesStatus = 502;
    await again("b");
    expect(lines()).toEqual(["Couldn't read updates: 502 from the host"]);
    updatesStatus = 0;
    await again("c");
    expect(lines()).toEqual([]);
  });

  // Carl 2026-12-17, on his Mac: a switch of a release dun whose dun update
  // has no --channel failed on the gateway, and the desk hung. The press
  // ends with the failure on the row, and the choice is usable again.
  it("ends a channel switch that failed: the failure on the row, the choice usable again", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const rel = { id: "dun.local-bin", label: "dun", origin: "release", current: "v0.24.2", latest: "v0.24.3", state: "available", action: "self-update", channel: "release", canChannel: true };
      const base = { release: "v0.24.3", unstable: "v0.24.4-dev.9.gabc", self: { current: "v0.24.2", state: "current", release: true, auto: false }, available: 2 };
      const at = () => new Date().toISOString();
      updates = { ...base, installs: [rel] };
      onChannel = () => {
        // The gateway's answer to the press: its run started.
        updates = { ...base, installs: [{ ...rel, run: { state: "running", channel: "unstable", at: at() } }] };
        const answer = updates;
        // It fails at once, as an old dun update refuses --channel.
        updates = { ...base, installs: [{ ...rel, run: { state: "failed", channel: "unstable", at: at(), error: "this dun's dun update has no --channel: update it first, then switch" } }] };
        return answer;
      };
      hostsList = [{ ...box, updates: { available: 2 }, agents: [...box.agents, { name: "dun.local-bin", running: false, kind: "dun", label: "dun v0.24.2 · /usr/local/bin" }] }];
      store.set({ hosts: hostsList });
      await act(async () => root.render(<HostWindow host="box" />));
      await flush();
      const row = () => [...sec("dun versions").querySelectorAll(".hwAg")].find((li) => li.textContent?.includes("/usr/local/bin") && li.querySelector(".updChan"))!;
      const linkIn = (t: string) => [...row().querySelectorAll("button")].find((b) => b.textContent === t) as HTMLButtonElement;
      expect(row()).toBeTruthy();
      await act(async () => linkIn("Unstable").click());
      await act(async () => linkIn("Switch").click());
      await flush();
      expect(posts).toContainEqual(["/h/box/updates/channel", { id: "dun.local-bin", channel: "unstable" }]);
      await act(async () => {
        vi.advanceTimersByTime(2_000);
      });
      await flush();
      expect(row().textContent).toContain("Update failed: this dun's dun update has no --channel");
      expect(row().querySelector("[role=alertdialog]")).toBeNull();
      expect(linkIn("Unstable").disabled).toBe(false);
      expect(linkIn("Beta").disabled).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  // Carl's Mac's update.log, the same minute: dun-acp switched and
  // restarted, then the dun's switch. A press whose call the restart drops
  // (no answer, ever) ends after a bound; the window keeps asking, and the
  // new gateway's answer is what the row shows. A run that says running
  // for longer than any run lasts (its gateway lost it) is no answer, with
  // a way to ask again.
  it("ends a press the gateway's restart dropped, and a run its gateway lost", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const { CALL_MS, RUN_STALE_MS } = await import("../updates");
      const rel = { id: "dun.local-bin", label: "dun", origin: "release", current: "v0.24.2", latest: "v0.24.3", state: "available", action: "self-update", channel: "release", canChannel: true };
      const base = { release: "v0.24.3", self: { current: "v0.24.2", state: "current", release: true, auto: false }, available: 3 };
      updates = { ...base, installs: [rel] };
      onChannel = () => new Promise(() => {}); // the restart dropped it: no answer
      const toasts: string[] = [];
      const off = store.subscribe(() => {
        const t = store.get().toast;
        if (t) toasts.push(t);
      });
      hostsList = [{ ...box, updates: { available: 3 }, agents: [...box.agents, { name: "dun.local-bin", running: false, kind: "dun", label: "dun v0.24.2 · /usr/local/bin" }] }];
      store.set({ hosts: hostsList });
      await act(async () => root.render(<HostWindow host="box" />));
      await flush();
      const row = () => [...sec("dun versions").querySelectorAll(".hwAg")].find((li) => li.textContent?.includes("/usr/local/bin") && li.querySelector(".updChan"))!;
      const linkIn = (t: string) => [...row().querySelectorAll("button")].find((b) => b.textContent === t) as HTMLButtonElement;
      await act(async () => linkIn("Beta").click());
      await act(async () => linkIn("Switch").click());
      await flush();
      expect(linkIn("Beta").disabled).toBe(true); // the press is out
      // The new gateway: its answer, the run it never had a failure on.
      updates = { ...base, installs: [{ ...rel, run: { state: "failed", channel: "beta", at: new Date().toISOString(), error: "this dun's dun update has no --channel: update it first, then switch" } }] };
      await act(async () => {
        vi.advanceTimersByTime(CALL_MS + 1_000);
      });
      await flush();
      expect(linkIn("Beta").disabled).toBe(false);
      expect(row().textContent).toContain("Update failed: this dun's dun update has no --channel");
      expect(toasts).toContainEqual("Updates on box: no answer from the host: check again");

      // A run its gateway lost: no answer, and Check again.
      updates = { ...base, installs: [{ ...rel, run: { state: "running", channel: "beta", at: new Date(Date.now() - RUN_STALE_MS - 60_000).toISOString() } }] };
      await act(async () => {
        vi.advanceTimersByTime(2_000);
      });
      await flush();
      expect(row().textContent).toContain("No answer from the host about this update.");
      expect(row().textContent).not.toContain("Updating");
      updates = { ...base, installs: [rel] };
      await act(async () => linkIn("Check again").click());
      await flush();
      expect(row().textContent).not.toContain("No answer");
      off();
    } finally {
      vi.useRealTimers();
    }
  });

  // dun-acp's own switch restarts the gateway: the window asks the new one
  // (often, for a while after the press), not keep what the old one said.
  it("asks again after dun-acp's own switch, which restarts the gateway", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const self = { current: "v0.24.2", state: "current", release: true, auto: true, canChannel: true, channel: "release" };
      const base = { release: "v0.24.3", installs: [], available: 4 };
      updates = { ...base, self };
      onChannel = () => ({ ...base, self }); // the old process answers before it restarts
      hostsList = [{ ...box, updates: { available: 4 } }];
      store.set({ hosts: hostsList });
      await act(async () => root.render(<HostWindow host="box" />));
      await flush();
      const acp = () => el.querySelector(".hwAcp")!;
      const linkIn = (t: string) => [...acp().querySelectorAll("button")].find((b) => b.textContent === t) as HTMLButtonElement;
      await act(async () => linkIn("Beta").click());
      await act(async () => linkIn("Switch").click());
      await flush();
      expect(acp().querySelector("[aria-current]")?.textContent).toBe("Release");
      updates = { ...base, self: { ...self, channel: "beta" } }; // the new process
      await act(async () => {
        vi.advanceTimersByTime(2_000);
      });
      await flush();
      expect(acp().querySelector("[aria-current]")?.textContent).toBe("Beta");
    } finally {
      vi.useRealTimers();
    }
  });
});
