// Dragging a tab (docs/dun-acp.md "Dragging tabs"): to another tile's tab
// strip, a tile's body (its middle, or an edge to split it), the desk's
// outer edge, or out of the desk into its own browser window. Pointer
// events, so mouse, pen and touch work alike: a mouse or pen starts past a
// few pixels (a click still selects the tab), a finger by holding still
// (a long press) so a swipe still scrolls; held and let go without a move
// it is the tab's menu instead (TabMenu.tsx). Where it lands is tabdrag.ts's;
// the move is one wm.moveTab.

import { useSyncExternalStore } from "react";
import * as popout from "../popout";
import * as store from "../store";
import * as wm from "../wm";
import { hitTest, type Geom, type Hit, type Rect } from "./tabdrag";
import "./tabdrag.css";

const THRESHOLD = 5; // px a mouse or pen moves before it is a drag
const LONG_PRESS = 450; // ms a finger holds still to start one
const TOUCH_SLOP = 8; // px a finger may wander while it holds
const ASK_MS = 10_000; // the "open it" button after a drop the browser would block

interface Drag {
  win: string;
  title: string;
  x: number;
  y: number;
  hit: Hit;
  pop: Rect | null;
}

interface State {
  drag: Drag | null;
  ask: { win: string } | null; // a pop-out that needs a click of its own
}

let state: State = { drag: null, ask: null };
const subs = new Set<() => void>();
function put(s: Partial<State>) {
  state = { ...state, ...s };
  subs.forEach((f) => f());
}
const subscribe = (f: () => void) => (subs.add(f), () => void subs.delete(f));

/** A tab is being dragged: keyboard mode and the desk's keys stand aside (keys.ts). */
export const dragging = () => state.drag !== null;

const rectOf = (el: Element): Rect => {
  const b = el.getBoundingClientRect();
  return { x: b.x, y: b.y, w: b.width, h: b.height };
};

/** The desk as it is on the screen now. */
function measure(): Geom {
  const view = { w: innerWidth, h: innerHeight };
  const main = document.querySelector(".deskBody > main");
  const nav = document.querySelector("#sidenav");
  const panes = [...document.querySelectorAll<HTMLElement>("section.tile[data-leaf]")].map((sec) => ({
    id: sec.dataset.leaf!,
    strip: rectOf(sec.querySelector(".tabs")!),
    body: rectOf(sec.querySelector(".body")!),
    tabs: [...sec.querySelectorAll<HTMLElement>(".tabs .tab[data-tab]:not([data-out])")].map((t) => ({ id: t.dataset.tab!, r: rectOf(t) })),
  }));
  // The pop zone is the side bar while a tab is dragged: never a place for
  // a tab, and towards the outside. Without one, a strip at the top.
  let pop = nav ? rectOf(nav) : null;
  if (!pop || pop.w < 40) pop = { x: view.w / 2 - 170, y: 6, w: 340, h: 44 };
  return { view, desk: main ? rectOf(main) : { x: 0, y: 0, ...view }, panes, pop, tiles: document.querySelectorAll("section.tile[data-leaf]").length };
}

/** Eats the click that ends a drag, so it does not also select the tab. */
function swallowClick(released: boolean) {
  const eat = (e: Event) => {
    e.stopPropagation();
    e.preventDefault();
  };
  addEventListener("click", eat, true);
  const done = () => setTimeout(() => removeEventListener("click", eat, true), 0);
  if (released) done();
  else addEventListener("pointerup", done, { capture: true, once: true });
}

/**
 * A tab's pointerdown (App.tsx's tile): watches for a drag of window win,
 * a tab of tile `from`. Nothing is stopped, so a plain click still selects.
 * A finger held still and let go without a move calls hold, the tab's
 * menu (TabMenu.tsx), at the press.
 */
export function tabPress(e: React.PointerEvent<HTMLElement>, win: string, from: string, title: string, hold?: (at: { x: number; y: number; back: HTMLElement }) => void) {
  if (state.drag || (e.pointerType === "mouse" && e.button !== 0) || !e.isPrimary) return;
  if (state.ask) put({ ask: null });
  const el = e.currentTarget;
  const pid = e.pointerId;
  const touch = e.pointerType === "touch";
  const x0 = e.clientX;
  const y0 = e.clientY;
  let geom: Geom | null = null;
  let wandered = false; // a held finger moved past the slop: a drag, not the menu
  let timer: ReturnType<typeof setTimeout> | undefined;

  const show = (x: number, y: number) => put({ drag: { win, title, x, y, hit: hitTest(geom!, x, y, win, from), pop: geom!.pop } });
  const begin = (x: number, y: number) => {
    geom = measure();
    try {
      el.setPointerCapture(pid); // the moves keep coming over iframes, and past the page's edge
    } catch {
      /* gone already */
    }
    document.body.classList.add("dragging", "tabDragging");
    if (touch) navigator.vibrate?.(15);
    show(x, y);
  };
  const move = (ev: PointerEvent) => {
    if (ev.pointerId !== pid) return;
    if (!geom) {
      const far = Math.hypot(ev.clientX - x0, ev.clientY - y0);
      if (touch) far > TOUCH_SLOP && end(); // a swipe: the strip's, not a drag
      else if (far >= THRESHOLD) begin(ev.clientX, ev.clientY);
      return;
    }
    ev.preventDefault();
    if (Math.hypot(ev.clientX - x0, ev.clientY - y0) > TOUCH_SLOP) wandered = true;
    show(ev.clientX, ev.clientY);
  };
  const up = (ev: PointerEvent) => {
    if (ev.pointerId !== pid) return;
    if (!geom) return end();
    if (touch && !wandered && hold) {
      end();
      swallowClick(true);
      return hold({ x: x0, y: y0, back: el });
    }
    const g = geom;
    const hit = hitTest(g, ev.clientX, ev.clientY, win, from);
    end();
    swallowClick(true);
    drop(win, hit, ev.clientX, ev.clientY, g);
  };
  const cancel = (ev: PointerEvent) => {
    if (ev.pointerId !== pid) return;
    end();
  };
  const key = (ev: KeyboardEvent) => {
    if (ev.key !== "Escape" || !geom) return;
    ev.preventDefault();
    ev.stopPropagation();
    swallowClick(false);
    end();
  };
  // Held, a finger's moves are the drag's: the page must not scroll under it.
  const still = (ev: TouchEvent) => geom && ev.cancelable && ev.preventDefault();
  const menu = (ev: Event) => ev.preventDefault();
  const away = () => end(); // the browser window lost the focus mid-drag: its release may never come
  function end() {
    clearTimeout(timer);
    removeEventListener("pointermove", move, true);
    removeEventListener("pointerup", up, true);
    removeEventListener("pointercancel", cancel, true);
    removeEventListener("keydown", key, true);
    removeEventListener("touchmove", still, true);
    removeEventListener("contextmenu", menu, true);
    removeEventListener("blur", away);
    try {
      if (el.hasPointerCapture(pid)) el.releasePointerCapture(pid);
    } catch {
      /* gone */
    }
    document.body.classList.remove("dragging", "tabDragging");
    geom = null;
    if (state.drag) put({ drag: null });
  }
  addEventListener("pointermove", move, true);
  addEventListener("pointerup", up, true);
  addEventListener("pointercancel", cancel, true);
  addEventListener("keydown", key, true);
  addEventListener("blur", away);
  if (touch) {
    addEventListener("touchmove", still, { capture: true, passive: false });
    addEventListener("contextmenu", menu, true); // a long press's menu
    timer = setTimeout(() => begin(x0, y0), LONG_PRESS);
  }
}

function drop(win: string, hit: Hit, x: number, y: number, g: Geom) {
  const t = hit.target;
  if (!t) return;
  if (t !== "popout") {
    const l = store.get().layout;
    // A drop on a strip keeps the saved tiles; a split or an edge arranges what is drawn (wm.commit).
    const r = wm.placeTab(t.kind === "pane" ? l : wm.commit(l, store.fitNow()), win, t, store.fitNow());
    store.set({ layout: r.layout });
    if (r.fell) store.toast(store.NO_ROOM);
    return;
  }
  if (store.get().popped[win]) return popout.showPopout(win);
  // A new window needs the click that asked for it (transient activation,
  // ~5 s from the press in Chrome); a longer drag asks for one more click.
  const ua = (navigator as Navigator & { userActivation?: { isActive: boolean } }).userActivation;
  if (ua && !ua.isActive) return ask(win);
  const outside = x < 0 || y < 0 || x >= g.view.w || y >= g.view.h;
  popout.popOut(win, outside ? { x, y } : undefined);
}

function ask(win: string) {
  put({ ask: { win } });
  const off = () => {
    clearTimeout(timer);
    removeEventListener("keydown", esc, true);
    if (state.ask?.win === win) put({ ask: null });
  };
  const esc = (e: KeyboardEvent) => {
    if (e.key !== "Escape") return;
    e.preventDefault();
    e.stopPropagation();
    off();
  };
  const timer = setTimeout(off, ASK_MS);
  addEventListener("keydown", esc, true);
}

function IconOut() {
  return (
    <svg width={18} height={18} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M14 4.5h5.5V10M19.5 4.5 11 13M10 5.5H6a1.5 1.5 0 0 0-1.5 1.5v11A1.5 1.5 0 0 0 6 19.5h11a1.5 1.5 0 0 0 1.5-1.5v-4" />
    </svg>
  );
}

const at = (r: Rect) => ({ left: r.x, top: r.y, width: r.w, height: r.h });

/** What a drag shows over the desk: the pop zone, where it lands, the tab under the pointer. */
export function TabDragLayer() {
  const { drag, ask: asking } = useSyncExternalStore(subscribe, () => state);
  if (asking) {
    const go = () => {
      put({ ask: null });
      popout.popOut(asking.win);
    };
    return (
      <div className="tdLayer">
        <div className="tdAsk" role="dialog" aria-label="Open in its own window">
          <span>The browser needs one more click to open a window.</span>
          <button onClick={() => put({ ask: null })}>Cancel</button>
          <button className="primary" onClick={go} autoFocus>
            <IconOut /> Open in its own window
          </button>
        </div>
      </div>
    );
  }
  if (!drag) return null;
  const { hit, pop } = drag;
  const out = hit.target === "popout";
  const offPage = out && !hit.shade;
  return (
    <div className="tdLayer" aria-hidden>
      {pop && (
        <div className={"tdPop" + (out ? " on" : "") + (pop.w < 120 ? " thin" : "")} style={at(pop)}>
          <IconOut />
          <span>{offPage ? "Release to open it in its own window" : "Drop here to open in its own window"}</span>
        </div>
      )}
      {hit.shade && !out && <div className={"tdShade" + (hit.target && typeof hit.target === "object" && hit.target.kind === "edge" ? " edge" : "")} style={at(hit.shade)} />}
      {hit.caret && <div className="tdCaret" style={at(hit.caret)} />}
      <div className={"tdGhost" + (hit.target ? "" : " idle")} style={{ left: drag.x + 14, top: drag.y + 10 }}>
        {drag.title}
      </div>
    </div>
  );
}
