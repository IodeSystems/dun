// No bounce in a session's log (docs/dun-acp.md, "No bounce"; the TUI's
// rule in docs/ui-decisions.md): while a turn streams, what is on screen
// only grows. A block of the turn (a thought, a run of tool calls) is
// held: its height never goes down, whatever it draws (a thought it showed
// folded into its run, the call running now replaced by the next). Once
// the turn is over, a held block lets go, and folds to its line, only when
// it is out of view, so nothing the person is looking at moves; when it
// was above the view, the scroll is put back by what it gave up.
//
// Long content (a run opened, a thought, a call's output) is a box of
// about 2/5 of the screen that scrolls in place and follows its bottom
// while it grows, unless the person scrolled up in it.

import { useLayoutEffect, useRef, useState, type RefObject } from "react";
import type { Item } from "../session";

/** A block's hold: whether it is held, and the tallest it has been since. */
export interface Hold {
  held: boolean;
  max: number;
}

/** A block's hold when it is drawn: held while its turn runs. */
export const hold = (active: boolean): Hold => ({ held: active, max: 0 });

/** The block measured: while held, the tallest it has been. */
export const measured = (h: Hold, height: number): Hold => (h.held && height > h.max ? { ...h, max: height } : h);

/** Its min-height: the tallest it has been while held; none once let go. */
export const minHeight = (h: Hold): number | undefined => (h.held && h.max > 0 ? h.max : undefined);

/** The turn started again (held again) or ended: let go only out of view. */
export function seen(h: Hold, active: boolean, inView: boolean): Hold {
  if (active) return h.held ? h : { held: true, max: 0 };
  if (h.held && !inView) return { held: false, max: 0 };
  return h;
}

/** The person opened or shut it: what they asked for, at its own height
 *  (a shut run is a line again), still held from there. */
export const reset = (h: Hold): Hold => ({ ...h, max: 0 });

/** The scroll after a block above the view let go: what was in view stays
 *  where it was. top: the scroll before; was, now: the block's heights. */
export const restoreTop = (top: number, was: number, now: number, above: boolean) => (above ? Math.max(0, top - (was - now)) : top);

/** A box's scroll that shows a row in it: unchanged when the row is wholly
 *  in view; else the row's top at the box's top (less pad), so a card
 *  taller than the box shows its head. Rects in the page's coordinates. */
export function showIn(scrollTop: number, box: { top: number; bottom: number }, row: { top: number; bottom: number }, pad = 4): number {
  if (row.top >= box.top && row.bottom <= box.bottom) return scrollTop;
  return Math.max(0, scrollTop + row.top - box.top - pad);
}

/** The log's scroll that brings a block into its view, moving as little as
 *  it can (scrollIntoView's "nearest", on the log alone); its top wins
 *  when it is taller than the view. */
export function nearestTop(scrollTop: number, view: { top: number; bottom: number }, el: { top: number; bottom: number }): number {
  if (el.top < view.top) return scrollTop + el.top - view.top;
  if (el.bottom > view.bottom) return scrollTop + Math.min(el.bottom - view.bottom, el.top - view.top);
  return scrollTop;
}

/** Where the turn running now begins in a log: after the person's last
 *  message (a turn's blocks are the items from there). */
export function turnStart(items: Item[]): number {
  for (let i = items.length - 1; i >= 0; i--) if (items[i].kind === "user") return i + 1;
  return 0;
}

const anchoring = typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("overflow-anchor", "auto");

/**
 * Holds a block of the log (hold, above): its height never goes down while
 * active (its turn runs); after, it lets go when out of view. Returns
 * whether it is held, for what the block draws (a thought shows its text
 * while held). resetKey: what the person toggled (open or shut), which is
 * theirs to change at once.
 */
export function useHold(ref: RefObject<HTMLElement | null>, active: boolean, resetKey: unknown): boolean {
  const h = useRef<Hold>(hold(active));
  const [held, setHeld] = useState(active);
  if (active && !held) {
    h.current = seen(h.current, true, true);
    setHeld(true);
  }
  const back = useRef<{ top: number; was: number; root: HTMLElement; above: boolean } | null>(null);
  const key = useRef(resetKey);

  // The person's toggle: its own height, at once.
  useLayoutEffect(() => {
    if (key.current === resetKey) return;
    key.current = resetKey;
    h.current = reset(h.current);
    if (ref.current) ref.current.style.minHeight = "";
  }, [resetKey, ref]);

  // While held: the tallest it has been, as its min-height (set on the
  // element: no render, so a measure cannot loop).
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !held || typeof ResizeObserver === "undefined") return;
    const fit = () => {
      h.current = measured(h.current, el.offsetHeight);
      const m = minHeight(h.current);
      el.style.minHeight = m === undefined ? "" : m + "px";
    };
    fit();
    const ro = new ResizeObserver(fit);
    ro.observe(el);
    return () => ro.disconnect();
  }, [held, ref]);

  // Its turn over: let go once out of view.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || active || !held) return;
    const root = el.closest<HTMLElement>(".log");
    if (typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(
      (es) => {
        const e = es[es.length - 1];
        const next = seen(h.current, false, e.isIntersecting);
        if (next.held) return;
        h.current = next;
        if (root) back.current = { root, top: root.scrollTop, was: el.offsetHeight, above: e.boundingClientRect.bottom <= (e.rootBounds?.top ?? 0) };
        el.style.minHeight = "";
        setHeld(false);
      },
      { root },
    );
    io.observe(el);
    return () => io.disconnect();
  }, [active, held, ref]);

  // Let go above the view: what is in view stays put. The browser's scroll
  // anchoring does it where it has it; elsewhere, by hand.
  useLayoutEffect(() => {
    const b = back.current;
    back.current = null;
    if (!b || anchoring || !ref.current) return;
    b.root.scrollTop = restoreTop(b.top, b.was, ref.current.offsetHeight, b.above);
  }, [held, ref]);

  return held;
}

/**
 * A box of long content (CSS .sbox: at most about 2/5 of the screen, it
 * scrolls) that follows its bottom as it grows, unless the person scrolled
 * up in it; a fade at an edge with more beyond it.
 */
export function useFollow(ref: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    let stuck = true;
    // A fade at an edge with more beyond it (CSS .sbox.fadeTop, .fadeBottom).
    const edges = () => {
      el.classList.toggle("fadeTop", el.scrollTop > 1);
      el.classList.toggle("fadeBottom", el.scrollHeight - el.scrollTop - el.clientHeight > 1);
    };
    const onScroll = () => {
      stuck = el.scrollHeight - el.scrollTop - el.clientHeight < 4;
      edges();
    };
    const fit = () => {
      // A box the person was taken to a place in (a failed call, ToolRun.tsx)
      // stays there: it does not follow its bottom until let go.
      if (el.dataset.nofollow) return edges();
      if (stuck && el.scrollTop !== el.scrollHeight - el.clientHeight) el.scrollTop = el.scrollHeight;
      edges();
    };
    fit();
    el.addEventListener("scroll", onScroll);
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(fit);
    ro?.observe(el);
    if (el.firstElementChild) ro?.observe(el.firstElementChild);
    const mo = typeof MutationObserver === "undefined" ? null : new MutationObserver(fit);
    mo?.observe(el, { subtree: true, childList: true, characterData: true });
    return () => {
      el.removeEventListener("scroll", onScroll);
      ro?.disconnect();
      mo?.disconnect();
    };
  }, [ref]);
}
