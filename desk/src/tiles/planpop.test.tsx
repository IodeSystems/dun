// @vitest-environment happy-dom
// A composer's sheet (tiles/Composer.tsx Pop; Carl 2026-12-18: "the
// composer plan button has a bad sheet that gets chopped off"): it fits in
// what shows of its tile and the screen, scrolling inside itself. The plan
// has no sheet since plan-card increment 3: its button goes to the plan
// card (plans/plancard.test.tsx).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type PlanEntry, type Session } from "../session";
import * as store from "../store";
import { Pop, popRoom } from "./Composer";
import { planAgent } from "./composer";
import { resetBackgroundForTest } from "../background/background";
import { setLoggedForTest } from "../recent";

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
  setLoggedForTest("hz", []);
  host.remove();
  rects.clear();
  Element.prototype.getBoundingClientRect = realRect;
});

const rect = (left: number, top: number, right: number, bottom: number) => new DOMRect(left, top, right - left, bottom - top);
const entries = (n: number): PlanEntry[] => Array.from({ length: n }, (_, i) => ({ content: `Step ${i + 1}`, status: i === 0 ? "completed" : "pending" }));
const sess = (plan: PlanEntry[]): Session => ({ ...newSession("d1", "dun", "/w/api", "hz"), plan });

describe("a sheet over the composer (Pop)", () => {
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
          <Pop icon={<span />} label="Plan" name="Plan" right>
            {() => <ol>{s.plan.map((p, i) => <li key={i}>{p.content}</li>)}</ol>}
          </Pop>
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
// plan items to nav to the agent window". A step's child is a dund session
// of its own (6d; dun's _meta names it, 6f); Background's rows say which work.
// A step's child as dun's plan entries name it (tiles/composer.ts planAgent): the plan card's worker (plans/plancard.ts rowsOfEntries).
describe("a plan entry's child", () => {
  const owned = (content: string, id: string, status = "in_progress"): PlanEntry => ({ content: `${content} (a child session works it)`, status, _meta: { dun: { session: id } } });
  it("reads the child from dun's meta, or an older dun acp's in-process child N as its own session", () => {
    expect(planAgent(owned("Parse", "k2"), "d1")).toEqual({ id: "k2", title: "Parse" });
    expect(planAgent({ content: "Parse (child 2: working)", status: "in_progress", _meta: { dun: { child: 2, title: "Parse" } } }, "d1")).toEqual({ id: "d1.2", title: "Parse" });
    expect(planAgent({ content: "Lint (child 3: waiting on job, 12m)", status: "in_progress" }, "d1")).toEqual({ id: "d1.3", title: "Lint" });
    expect(planAgent({ content: "Ship it (soon)", status: "pending" }, "d1")).toBeNull();
  });
});
