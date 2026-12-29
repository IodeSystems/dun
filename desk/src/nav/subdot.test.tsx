// @vitest-environment happy-dom
// The side bar's dot inside a session's status icon (nav/SessRows.tsx
// StatusIcon's sub; Carl 2026-12-18: "inside that spinner, we could have a
// pulsing dot to show that subagents are working -- when the subagents are
// stuck on a prompt, dot turns blue (other working agents cause blue
// pulse)"). From Background's rows (background/subwork.ts), at any depth.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SideNav } from "./SideNav";
import { resetFolds } from "./fold";
import { setSplit } from "./split";
import { setFavoritesForTest } from "./favorites";
import { setPinnedForTest } from "../pinned";
import { refreshBackground, resetBackgroundForTest, toItem } from "../background/background";
import { workUnder } from "../background/subwork";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// The gateway's /background: dund's sub-agent rows, listed while busy or asking.
let items: object[] = [];
globalThis.fetch = (async (u: string) => {
  const p = new URL(u, "http://x").pathname;
  if (p === "/h/box/background") return new Response(JSON.stringify({ host: "box", items }), { headers: { "Content-Type": "application/json" } });
  if (p === "/pinned") return new Response('{"pinned":[]}', { headers: { "Content-Type": "application/json" } });
  return new Response("", { status: 404 });
}) as any;
const sub = (id: string, state: string) => ({ kind: "agent", key: `agent:dun:${id}`, agent: "dun", sessionId: id, parent: id.replace(/\.\d+$/, ""), cwd: "/w/api", title: "x", state, dund: true });

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  items = [];
  resetFolds();
  setSplit(null);
  setFavoritesForTest([]);
  setPinnedForTest([]);
  resetBackgroundForTest();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => await Promise.resolve());
};

// The main session, idle: its own icon is a plain ring (your turn), so
// without the dot it looks idle however its sub-agents work.
function main(): Session {
  const s = newSession("m1", "dun", "/w/api", "box");
  store.set({ host: "box", hosts: [{ name: "box", self: true, reachable: true, agents: [{ name: "dun", running: true }] }], conns: { "box/dun": "open" }, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  return s;
}
const icon = (s: Session) => host.querySelector<SVGElement>(`li[data-skey="${s.key}"] .navSess .navSt`)!;
const dot = (s: Session) => icon(s).querySelector(".navSubDot");
const state = (s: Session) => {
  const d = dot(s);
  if (!d) return "none";
  return (d.classList.contains("ask") ? "blue" : "amber") + (d.classList.contains("pulse") ? " pulsing" : " steady");
};

describe("the side bar's sub-agents dot", () => {
  // Depth 2: m1.1 (idle, so not listed) started m1.1.2 and m1.1.3. Each
  // row's parent, then its parent's id read by the one shape read
  // (address.ts subOf, one level: <parent>.<n>).
  it("is none, pulsing, steady blue and pulsing blue from sub-agents at depth two, the main one idle", async () => {
    const s = main();
    act(() => root.render(<SideNav variant="rail" />));
    await flush();
    expect(icon(s).classList.contains("your-turn")).toBe(true);
    const at = async (rows: object[]) => {
      items = rows;
      await act(async () => await refreshBackground("box"));
      await flush();
      return state(s);
    };
    expect(await at([])).toBe("none");
    expect(await at([sub("m1.1.2", "busy")])).toBe("amber pulsing");
    expect(await at([sub("m1.1.3", "asking")])).toBe("blue steady");
    expect(await at([sub("m1.1.2", "busy"), sub("m1.1.3", "asking")])).toBe("blue pulsing");
    expect(await at([sub("m2.1", "busy"), sub("m1x.1", "asking")])).toBe("none"); // another session's, and one whose id only starts alike
    expect(icon(s).closest("button")!.getAttribute("title")).not.toContain("sub-agent");
    await at([sub("m1.1.3", "asking")]);
    expect(icon(s).closest("button")!.getAttribute("title")).toContain("a sub-agent waits on you");
  });

  it("follows a row's parent as the gateway names it, and counts a running sub-agent tool call", () => {
    const rows = [
      toItem("box", { ...sub("dund-7.3", "busy"), parent: "w-abc" })!, // its parent held as the desk's w-abc
      toItem("box", { kind: "agent", key: "agent:fake:s9:c1", agent: "fake", sessionId: "s9", parent: "s9", title: "Task", call: { id: "c1" } })!,
    ];
    expect(workUnder(rows, "w-abc")).toEqual({ busy: true, asking: false });
    expect(workUnder(rows, "s9")).toEqual({ busy: true, asking: false });
    expect(workUnder(rows, "dund-7")).toEqual({ busy: true, asking: false }); // its id's own parent too
    expect(workUnder(rows, "dund-7.3")).toEqual({ busy: false, asking: false }); // nothing under it
    expect(workUnder(rows, "dund-7.3", true)).toEqual({ busy: true, asking: false }); // itself, with self
  });

  it("sits inside the spinner while the main one works too", async () => {
    const s = main();
    store.set({ sessions: { [s.key]: { ...s, working: true } } });
    items = [sub("m1.1", "asking")];
    act(() => root.render(<SideNav variant="rail" />));
    await act(async () => await refreshBackground("box"));
    await flush();
    expect(icon(s).classList.contains("working")).toBe(true);
    expect(state(s)).toBe("blue steady");
  });

  it("keeps the session's own question mark: no dot over it", async () => {
    const s = main();
    store.set({ sessions: { [s.key]: { ...s, ask: { kind: "permission", id: "q1", title: "Run it?", options: [] } as any } } });
    items = [sub("m1.1", "busy")];
    act(() => root.render(<SideNav variant="rail" />));
    await act(async () => await refreshBackground("box"));
    await flush();
    expect(icon(s).classList.contains("waiting")).toBe(true);
    expect(dot(s)).toBeNull();
  });
});
