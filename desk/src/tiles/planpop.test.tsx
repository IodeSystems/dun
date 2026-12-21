// @vitest-environment happy-dom
// The composer's plan sheet (tiles/Composer.tsx PlanPop; Carl 2026-12-18:
// "the composer plan button has a bad sheet that gets chopped off"): it
// fits in what shows of its tile and the screen, scrolling inside itself.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type PlanEntry, type Session } from "../session";
import * as store from "../store";
import { PlanPop, popRoom } from "./Composer";
import { planAgent } from "./composer";
import { resetBackgroundForTest, setBackgroundForTest, type BgItem } from "../background/background";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
const rects = new Map<Element, DOMRect>();
const realRect = Element.prototype.getBoundingClientRect;
beforeEach(() => {
  localStorage.clear();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  Element.prototype.getBoundingClientRect = function (this: Element) {
    return rects.get(this) ?? realRect.call(this);
  };
});
afterEach(() => {
  act(() => root.unmount());
  resetBackgroundForTest();
  host.remove();
  rects.clear();
  Element.prototype.getBoundingClientRect = realRect;
});

const rect = (left: number, top: number, right: number, bottom: number) => new DOMRect(left, top, right - left, bottom - top);
const entries = (n: number): PlanEntry[] => Array.from({ length: n }, (_, i) => ({ content: `Step ${i + 1}`, status: i === 0 ? "completed" : "pending" }));
const sess = (plan: PlanEntry[]): Session => ({ ...newSession("d1", "dun", "/w/api", "hz"), plan });

describe("the plan sheet", () => {
  // The tile clips what is outside it (overflow hidden): a sheet taller
  // than the room above its icon in a short tile lost its head and first
  // steps, with nothing to scroll to them. Its room is from its bottom to
  // the tile's top (or the screen's), less a gap.
  it("is no taller than the room above it in its tile, and scrolls inside itself", () => {
    const s = sess(entries(30));
    store.set({ sessions: { [s.key]: s } });
    act(() =>
      root.render(
        <div className="tile" style={{ overflow: "hidden" }}>
          <PlanPop s={s} count="1/30" label="Plan" />
        </div>,
      ),
    );
    const tile = host.querySelector(".tile")!;
    rects.set(tile, rect(250, 400, 1280, 800));
    const btn = host.querySelector<HTMLButtonElement>("button[aria-label=Plan]")!;
    // As drawn: the sheet above the icon, from 290 to 757, its top past the tile's.
    const pop = () => host.querySelector<HTMLElement>(".cPop[aria-label=Plan]")!;
    act(() => btn.click());
    rects.set(pop(), rect(912, 290, 1232, 757));
    act(() => void dispatchEvent(new Event("resize")));
    expect(pop().style.getPropertyValue("--room")).toBe(`${757 - 400 - 6}px`);
  });

  it("moves inside the tile's sides; a sheet that fits is left as it is", () => {
    const tile = document.createElement("div");
    tile.style.overflow = "hidden";
    const p = document.createElement("div");
    tile.appendChild(p);
    host.appendChild(tile);
    rects.set(tile, rect(600, 0, 900, 800));
    // A right-anchored sheet from an icon near a narrow tile's left edge:
    // no wider than the tile less the gaps (width), and moved inside it.
    rects.set(p, rect(500, 300, 820, 700));
    expect(popRoom(p)).toEqual({ room: 700 - 0 - 6, dx: 100, width: 300 - 12 });
    rects.set(p, rect(532, 300, 820, 700)); // drawn at that width
    expect(popRoom(p).dx).toBe(606 - 532);
    rects.set(p, rect(620, 300, 880, 700));
    expect(popRoom(p)).toEqual({ room: 694, dx: 0, width: 288 });
    // The phone's sheet, edge to edge, stays so.
    rects.set(tile, rect(0, 0, 390, 760));
    rects.set(p, rect(0, 170, 390, 680));
    expect(popRoom(p).dx).toBe(0);
  });

  it("with no clipping parent, the screen is its bound", () => {
    const p = document.createElement("div");
    host.appendChild(p);
    rects.set(p, rect(10, 200, 330, 500));
    const r = popRoom(p);
    expect(r.room).toBe(500 - 6);
    expect(r.dx).toBe(0);
  });
});

// Carl 2026-12-18: "show the working agents, and be able to click on the
// plan items to nav to the agent window". Sub-agents are dund sessions
// "<parent>.<n>" owning plan steps; Background's rows say which work.
describe("the plan sheet's sub-agents", () => {
  const sub = (id: string, state: string, parent = id.replace(/\.\d+$/, "")): BgItem => ({ host: "hz", kind: "agent", key: `agent:dun:${id}`, agent: "dun", sessionId: id, parent, cwd: "/w/api", title: "x", state, dund: true });
  const owned = (content: string, n: number, status = "in_progress"): PlanEntry => ({ content: `${content} (child ${n}: working)`, status, _meta: { dun: { child: n, title: content } } });
  const open = (plan: PlanEntry[]) => {
    const s = sess(plan);
    store.set({ sessions: { [s.key]: s }, wins: {} });
    act(() => root.render(<PlanPop s={s} count="0/4" label="Plan" />));
    act(() => host.querySelector<HTMLButtonElement>("button[aria-label=Plan]")!.click());
    return s;
  };
  const rows = () => [...host.querySelectorAll<HTMLLIElement>(".cPlan li")];

  it("says each step's sub-agent and whether it works or waits on you; one no sub-agent owns is not a link", () => {
    setBackgroundForTest("hz", [sub("d1.2", "busy"), sub("d1.3", "asking"), sub("d1.5.1", "asking")]);
    open([owned("Parse", 2), owned("Lint", 3), { content: "Ship", status: "pending" }, owned("Docs", 4), owned("Index", 5)]);
    const r = rows();
    expect(r.map((li) => li.querySelector(".cPlanWho")?.textContent?.trim() ?? null)).toEqual([
      "sub-agent 2 · working",
      "sub-agent 3 · waiting on you",
      null,
      "sub-agent 4", // idle: not listed, still its window
      "sub-agent 5 · waiting on you", // its own sub-agent asks
    ]);
    expect(r[0].querySelector(".cPlanText > span")!.textContent).toBe("Parse"); // the title, not the text's "(child 2: working)"
    expect(r[2].querySelector("button")).toBeNull();
    expect(r[0].querySelector(".navSubDot.pulse:not(.ask)")).not.toBeNull();
    expect(r[1].querySelector(".navSubDot.ask:not(.pulse)")).not.toBeNull();
    expect(r[3].querySelector(".navSubDot")).toBeNull();
  });

  it("opens the sub-agent's window, the one Background opens, and closes the sheet", () => {
    setBackgroundForTest("hz", [sub("d1.2", "busy")]);
    open([owned("Parse", 2)]);
    act(() => rows()[0].querySelector<HTMLButtonElement>("button")!.click());
    const subs = Object.values(store.get().wins).filter((w) => w.kind === "session" && w.sessionId === "d1.2");
    expect(subs).toEqual([expect.objectContaining({ host: "hz", agent: "dun", cwd: "/w/api" })]);
    expect(host.querySelector(".cPop")).toBeNull();
    // Background's row for it opens the same window, not a second.
    store.resumeSession("hz", "dun", "d1.2", "/w/api");
    expect(Object.values(store.get().wins).filter((w) => w.kind === "session" && w.sessionId === "d1.2")).toHaveLength(1);
  });

  it("shows the conversation that ran the step's cost and context from dun's meta", () => {
    const costed: PlanEntry = { content: "Parse (child 2: working)", status: "in_progress", _meta: { dun: { child: 2, title: "Parse", cost: 0.07, currency: "USD", context: 800 } } };
    setBackgroundForTest("hz", [sub("d1.2", "busy")]);
    open([costed, owned("Lint", 3)]);
    const r = rows();
    expect(r[0].querySelector(".cPlanWho")?.textContent).toContain("$0.07");
    expect(r[0].querySelector(".cPlanWho")?.textContent).toContain("ctx 800");
    expect(r[1].querySelector(".cPlanWho")?.textContent).not.toContain("$");
    expect(r[1].querySelector(".cPlanWho")?.textContent).not.toContain("ctx");
  });

  it("reads the sub-agent from dun's meta, or from an older dun acp's text", () => {
    expect(planAgent(owned("Parse", 2))).toEqual({ n: 2, title: "Parse" });
    expect(planAgent({ content: "Lint (child 3: waiting on job, 12m)", status: "in_progress" })).toEqual({ n: 3, title: "Lint" });
    expect(planAgent({ content: "Ship it (soon)", status: "pending" })).toBeNull();
  });
});
