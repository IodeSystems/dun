// The desk's keys (docs/dun-acp.md "Keys"): the palette on Alt+X anywhere,
// Ctrl+K outside a text box and ⌘K on a Mac; that key again, with the
// palette empty, turns on keyboard mode (sticky single keys for the tiles,
// keymap/palette.ts); Ctrl+P (⌘P) finds a file and Ctrl+B (⌘B) toggles the
// side bar outside a text box; Ctrl+S (⌘S) saves the focused editor; and
// Emacs keys in the text boxes (keymap/emacsdom.ts). Shift Shift is gone
// (docs/decisions.md).

import { runAction } from "./debug/actions";
import * as editor from "./editor/state";
import { emacs, emacsTarget, isTextTarget } from "./keymap/emacsdom";
import { deskCtrl, modeAction, onPaletteKey, paletteKeyOf, type Where } from "./keymap/palette";
import * as prefs from "./keymap/prefs";
import { modeKeys } from "./keymap/table";
import * as kui from "./keymap/ui";
import { navModes, onModeKey } from "./nav/modes";
import { popOut } from "./popout";
import * as store from "./store";
import { dragging } from "./tiles/TabDrag";
import * as wm from "./wm";

/** The focused tile's active window. */
export function focusedWin(): string | undefined {
  const st = store.get();
  const leaf = wm.findLeaf(st.layout, st.layout.focus);
  return leaf?.tabs[leaf.active];
}

/** The palette's query, as the switcher has it (Switcher.tsx): the palette key again with it empty is keyboard mode. */
let paletteQuery = "";
export function setPaletteQuery(q: string) {
  paletteQuery = q;
}

/** Keyboard mode's keys, for its bar (App.tsx) and the debug panel's test of its d. */
export const windowHints = modeKeys();

/** An Esc that stands for Meta (a Mac with Option typing its characters): the next key is Meta+key. */
let escArmed = false;
/** This Esc was the desk's (keyboard mode, the palette, a dialog's): it neither closes the intro nor arms Meta. */
let escUsed = false;

function where(e: KeyboardEvent, st: store.State): Where {
  return {
    mac: prefs.mac,
    inText: isTextTarget(e.target),
    emacs: prefs.emacsOn(),
    altMeta: prefs.altIsMeta(),
    ours: st.switcher || !!st.mode,
  };
}

export function onKeyDown(e: KeyboardEvent) {
  if (dragging()) return; // a dragged tab has the keys: Esc drops it where it was (tiles/TabDrag.tsx)
  const st = store.get();
  const armed = escArmed;
  escArmed = false;
  if (e.key === "Escape") escUsed = !!st.mode || st.switcher || editor.finderOpen() || !!document.querySelector('[role="dialog"]');

  if (st.popout) return popoutKey(e, st, armed);

  // The palette's key: open it, again for keyboard mode, or leave keyboard mode.
  const w = where(e, st);
  const pk = armed && !e.ctrlKey && !e.altKey && !e.metaKey && e.key.toLowerCase() === "x" ? "alt-x" : paletteKeyOf(e, w);
  if (pk) {
    e.preventDefault();
    e.stopPropagation();
    switch (onPaletteKey({ open: st.switcher, query: paletteQuery, mode: !!st.mode, phone: st.phone })) {
      case "mode-off":
        store.set({ mode: null });
        break;
      case "open":
        editor.setFinder(false);
        store.set({ switcher: true });
        break;
      case "close":
        store.set({ switcher: false });
        break;
      case "keyboard-mode":
        store.set({ switcher: false, mode: "window" });
        break;
    }
    return;
  }

  // Emacs keys in a text box (not while keyboard mode has every key).
  if (!st.mode && prefs.emacsOn()) {
    const el = emacsTarget(e.target);
    if (el && emacs.key(e, el, { meta: prefs.altIsMeta(), escMeta: armed })) {
      e.preventDefault();
      e.stopPropagation();
      kui.introEvent("emacs");
      return;
    }
  }

  // A dialog (the folder picker, the session list, the switcher) has the
  // keys: keyboard mode must not start behind it, nor q close the window
  // under it. The palette key (above) still toggles the switcher.
  if (document.querySelector('[role="dialog"]')) {
    if (st.mode) store.set({ mode: null });
    return;
  }
  // Ctrl+P: in a terminal it is the shell's (its history), in a text box Emacs's; ⌘P still finds.
  if (deskCtrl(e, "p", w)) {
    e.preventDefault();
    e.stopPropagation();
    store.set({ switcher: false, mode: null });
    editor.setFinder(!editor.finderOpen());
    return;
  }
  // Ctrl+B: the side navigation, expanded or its icon rail. In a terminal
  // it is the shell's (tmux's prefix), in a text box Emacs's, in the
  // editor with Vim on Vim's (a page up); ⌘B and keyboard mode's b work there.
  const inVim = !!(e.target as Element | null)?.closest?.(".cm-editor") && editor.vimOn();
  if (deskCtrl(e, "b", { ...w, inText: w.inText || inVim }) && !st.phone) {
    e.preventDefault();
    e.stopPropagation();
    store.set({ sidenav: !st.sidenav });
    return;
  }
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "s") {
    const fw = focusedWin();
    const win = fw ? st.wins[fw] : undefined;
    if (win?.kind === "editor") {
      e.preventDefault();
      e.stopPropagation();
      editor.hooks.save?.(win.host, win.path);
    }
    return;
  }
  if (st.switcher || editor.finderOpen()) return; // the dialog has the keys: typing in the palette always searches
  if (st.phone || !st.mode) return; // no keyboard mode on the phone: one window at a time (phone/)
  if (["Shift", "Control", "Alt", "Meta"].includes(e.key)) return;

  // Keyboard mode owns every key until it ends.
  e.preventDefault();
  e.stopPropagation();
  modeKey(e, st);
}

/** One key in keyboard mode. Sticky: only Esc, o and n v s end it. */
function modeKey(e: KeyboardEvent, st: store.State) {
  const a = modeAction(e, st.mode === "resize" ? "resize" : "window", navModes.length);
  switch (a.t) {
    case "back":
      return store.set({ mode: "window" });
    case "grow":
      return store.layout((l) => wm.resize(l, a.d, undefined, store.deskFit ?? undefined));
    case "off":
      return store.set({ mode: null });
    case "focus":
      kui.introEvent("mode-move");
      return store.layout((l) => wm.focusDir(l, a.d));
    case "move":
      return store.layout((l) => wm.move(l, a.d, store.deskFit ?? undefined));
    case "pick":
      onModeKey(e);
      return;
    case "zoom":
      return store.layout(wm.toggleZoom);
    case "resize":
      return store.set({ mode: "resize" });
    case "sidebar":
      return store.set({ sidenav: !st.sidenav });
    case "debug":
      runAction("debug.toggle"); // the debug panel (debug/actions.ts); keyboard mode stays on
      return;
    case "last":
      return store.layout(wm.focusLast);
    case "tab":
      return store.layout((l) => wm.cycleTab(l, a.n));
    case "own": {
      const w = focusedWin();
      store.set({ mode: null });
      if (w) popOut(w);
      return;
    }
    case "close": {
      const w = focusedWin();
      if (w) store.closeWin(w);
      return;
    }
    case "new":
      // New things are picked in the switcher; v and s say where they go.
      pendingSplit = a.how;
      return store.set({ mode: null, switcher: true });
  }
}

/** After every handler has had the key (a bubbling listener): an unused Esc closes the intro, and arms Meta where Esc is Meta. */
export function afterKeyDown(e: KeyboardEvent) {
  if (e.key !== "Escape" || e.defaultPrevented || escUsed) {
    escUsed = false;
    return;
  }
  if (prefs.escIsMeta()) escArmed = true;
  kui.introEvent("skip");
}

/** A click: keyboard mode ends, and the Emacs keys forget the last command (the next kill is a new entry). */
export function onPointerDown(e: Event) {
  emacs.reset();
  escArmed = false;
  if (store.get().mode && !(e.target as Element | null)?.closest?.("[data-keymode]")) store.set({ mode: null });
}

/** A pop-out's keys (popout.ts): one window, so no palette and no keyboard mode; Emacs keys, and Ctrl/Cmd+S saves its editor. */
function popoutKey(e: KeyboardEvent, st: store.State, armed: boolean) {
  if (prefs.emacsOn()) {
    const el = emacsTarget(e.target);
    if (el && emacs.key(e, el, { meta: prefs.altIsMeta(), escMeta: armed })) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
  }
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "s") {
    const win = st.popout ? st.wins[st.popout] : undefined;
    if (win?.kind === "editor") {
      e.preventDefault();
      e.stopPropagation();
      editor.hooks.save?.(win.host, win.path);
    }
  }
}

/** Where the switcher's next choice opens, set by n, v and s in keyboard mode. */
export let pendingSplit: "new" | "tab" | "right" | "down" | null = null;
export function takeSplit(fallback: "new" | "tab" | "right" | "down"): "new" | "tab" | "right" | "down" {
  const s = pendingSplit ?? fallback;
  pendingSplit = null;
  return s;
}
