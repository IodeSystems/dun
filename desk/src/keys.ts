// The desk's keys: Ctrl+K (Cmd+K) for the switcher, Ctrl+P (Cmd+P) for the
// file finder, Ctrl+S (Cmd+S) to save the focused editor, Ctrl+B (Cmd+B)
// for the side navigation, and window mode,
// entered by pressing Shift twice, with i3's bindings (docs/dun-acp.md).

import { runAction } from "./debug/actions";
import { onModeKey } from "./nav/modes";
import * as editor from "./editor/state";
import { popOut } from "./popout";
import * as store from "./store";
import { dragging } from "./tiles/TabDrag";
import * as wm from "./wm";

const DOUBLE_SHIFT_MS = 350;
const arrows: Record<string, wm.Dir> = { ArrowLeft: "h", ArrowDown: "j", ArrowUp: "k", ArrowRight: "l" };

let lastShift = 0;
let pendingShift = 0; // one Shift of a Shift Shift H, waiting to see if an H follows

/** The focused tile's active window. */
export function focusedWin(): string | undefined {
  const st = store.get();
  const leaf = wm.findLeaf(st.layout, st.layout.focus);
  return leaf?.tabs[leaf.active];
}

function dirOf(e: KeyboardEvent): { d: wm.Dir; shift: boolean } | null {
  if (arrows[e.key]) return { d: arrows[e.key], shift: e.shiftKey };
  const k = e.key;
  if ("hjkl".includes(k) && k.length === 1) return { d: k as wm.Dir, shift: false };
  if ("HJKL".includes(k) && k.length === 1) return { d: k.toLowerCase() as wm.Dir, shift: true };
  return null;
}

export function onKeyDown(e: KeyboardEvent) {
  if (dragging()) return; // a dragged tab has the keys: Esc drops it where it was (tiles/TabDrag.tsx)
  const st = store.get();
  if (st.popout) return popoutKey(e, st);
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "k") {
    e.preventDefault();
    editor.setFinder(false);
    store.set({ switcher: !st.switcher, mode: null });
    return;
  }
  // A dialog (the folder picker, the session list, the switcher) has the
  // keys: window mode must not start behind it, nor q close the window
  // under it. Ctrl/Cmd+K (above) still toggles the switcher.
  if (document.querySelector('[role="dialog"]')) {
    if (st.mode) store.set({ mode: null });
    return;
  }
  // In a terminal, Ctrl+P is the shell's (its history); Cmd+P still finds.
  const inTerminal = !!(e.target as Element | null)?.closest?.(".xterm");
  if ((e.metaKey || (e.ctrlKey && !inTerminal)) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "p") {
    e.preventDefault();
    e.stopPropagation();
    store.set({ switcher: false, mode: null });
    editor.setFinder(!editor.finderOpen());
    return;
  }
  // Ctrl/Cmd+B: the side navigation, expanded or its icon rail. In a
  // terminal Ctrl+B is the shell's (back a character; tmux's prefix), and
  // in the editor with Vim on it is Vim's (a page up); Cmd+B, and window
  // mode's b, still toggle it there.
  const inVim = !!(e.target as Element | null)?.closest?.(".cm-editor") && editor.vimOn();
  if ((e.metaKey || (e.ctrlKey && !inTerminal && !inVim)) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "b" && !st.phone) {
    e.preventDefault();
    e.stopPropagation();
    store.set({ sidenav: !st.sidenav });
    return;
  }
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "s") {
    const w = focusedWin();
    const win = w ? st.wins[w] : undefined;
    if (win?.kind === "editor") {
      e.preventDefault();
      e.stopPropagation();
      editor.hooks.save?.(win.host, win.path);
    }
    return;
  }
  if (st.switcher || editor.finderOpen()) return; // the dialog has the keys
  if (st.phone) return; // no window mode on the phone: one window at a time (phone/)

  if (e.key === "Shift") {
    if (e.repeat) return;
    const now = performance.now();
    if (lastShift && now - lastShift < DOUBLE_SHIFT_MS) {
      lastShift = 0;
      pendingShift = now; // a Shift Shift H follows with the H to toggle the hint bar
      store.set({ mode: st.mode ? null : "window" });
    } else lastShift = now;
    return;
  }
  if (pendingShift) {
    const quick = performance.now() - pendingShift < DOUBLE_SHIFT_MS;
    pendingShift = 0;
    if (quick && e.key.toLowerCase() === "h" && !e.ctrlKey && !e.metaKey && !e.altKey) {
      // The pair meant the hint bar, not window mode: leave it and toggle.
      e.preventDefault();
      store.set({ mode: null, hints: !store.get().hints });
      return;
    }
  }
  lastShift = 0;
  if (!st.mode) return;

  // Window mode owns every key until it ends.
  e.preventDefault();
  e.stopPropagation();
  const dir = dirOf(e);

  if (st.mode === "resize") {
    if (e.key === "Escape" || e.key === "Enter") store.set({ mode: "window" });
    else if (dir) store.layout((l) => wm.resize(l, dir.d));
    return;
  }

  if (e.key === "Escape" || e.key === "Enter") {
    store.set({ mode: null });
    return;
  }
  if (dir) {
    store.layout((l) => (dir.shift ? wm.move(l, dir.d) : wm.focusDir(l, dir.d)));
    return;
  }
  if (onModeKey(e)) return; // 1 … 9: the side bar's modes (nav/modes.tsx)
  switch (e.key) {
    case "Tab":
      store.layout(wm.focusLast);
      return;
    case "f":
      store.layout(wm.toggleZoom);
      return;
    case "r":
      store.set({ mode: "resize" });
      return;
    case "b":
      store.set({ mode: null, sidenav: !st.sidenav });
      return;
    case "d":
      // The debug panel (debug/actions.ts): network, rendering, timings, errors.
      store.set({ mode: null });
      runAction("debug.toggle");
      return;
    case "[":
      store.layout((l) => wm.cycleTab(l, -1));
      return;
    case "]":
      store.layout((l) => wm.cycleTab(l, 1));
      return;
    case "o": {
      const w = focusedWin();
      store.set({ mode: null });
      if (w) popOut(w);
      return;
    }
    case "q": {
      const w = focusedWin();
      if (w) store.closeWin(w);
      return;
    }
    case "n":
    case "v":
    case "s":
      // New things are picked in the switcher; v and s say where they go.
      pendingSplit = e.key === "s" ? "down" : e.key === "v" ? "right" : "tab";
      store.set({ mode: null, switcher: true });
      return;
  }
}

/** A pop-out's keys (popout.ts): one window, so no switcher and no window mode; Ctrl/Cmd+S still saves its editor. */
function popoutKey(e: KeyboardEvent, st: store.State) {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "s") {
    const win = st.popout ? st.wins[st.popout] : undefined;
    if (win?.kind === "editor") {
      e.preventDefault();
      e.stopPropagation();
      editor.hooks.save?.(win.host, win.path);
    }
  }
}

/** Where the switcher's next choice opens, set by n, v and s in window mode. */
export let pendingSplit: "tab" | "right" | "down" | null = null;
export function takeSplit(fallback: "tab" | "right" | "down"): "tab" | "right" | "down" {
  const s = pendingSplit ?? fallback;
  pendingSplit = null;
  return s;
}

export const windowHints: [string, string][] = [
  ["h j k l / arrows", "focus"],
  ["H J K L / Shift arrows", "move tile"],
  ["Tab", "last tile"],
  ["f", "zoom"],
  ["r", "resize"],
  ["b", "side bar"],
  ["v / s", "split right / down"],
  ["n", "new here"],
  ["[ ]", "prev / next tab"],
  ["o", "pop out: its own window"],
  ["d", "debug panel"],
  ["q", "close"],
  ["Esc / Enter / Shift Shift", "back to typing"],
];

export const resizeHints: [string, string][] = [
  ["l j / → ↓", "grow"],
  ["h k / ← ↑", "shrink"],
  ["Esc / Enter", "back to window mode"],
];
