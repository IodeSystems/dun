// The browser's Back (a mouse button, Alt+Left, Android's gesture) steps
// back through the desk before it leaves the site: it closes the newest
// open layer (a dialog, a sheet, the drawer, a zoomed window), and on the
// phone it then goes to the window shown before.
//
// One history entry above the page's own is kept while the desk is open
// ("top"); a Back lands on the page's entry ("base"), the desk closes a
// layer and pushes "top" again. With nothing to close, Back goes on and
// leaves. Closing a layer by other means (Esc, a click) only drops it from
// the stack: no history.back(), whose asynchrony raced with the next layer's
// push and lost the desk's entry (the phone's old per-layer entries).

import { useEffect, useRef } from "react";
import { setFinder, useFinder } from "./editor/state";
import { closePicker, usePickerOpen } from "./FolderPicker";
import { closeSessionList, useSessionListOpen } from "./SessionList";
import * as store from "./store";
import * as wm from "./wm";

type Layer = { close: () => void };

const stack: Layer[] = [];
let fallback: (() => boolean) | null = null;
let started = false;

function onPop() {
  if (history.state?.dun === "top") return; // Forward, back onto our entry
  const l = stack.pop();
  if (l) l.close();
  else if (!fallback?.()) {
    history.back(); // nothing of the desk's left: leave as Back meant
    return;
  }
  history.pushState({ dun: "top" }, "");
}

/** Arms Back; once, at start. */
export function startBack() {
  if (started) return;
  started = true;
  if (history.state?.dun !== "top") {
    history.replaceState({ dun: "base" }, "");
    history.pushState({ dun: "top" }, "");
  }
  addEventListener("popstate", onPop);
}

/** Opens a layer Back closes; the returned function drops it (closed otherwise). */
export function pushLayer(close: () => void): () => void {
  const l = { close };
  stack.push(l);
  return () => {
    const i = stack.indexOf(l);
    if (i >= 0) stack.splice(i, 1);
  };
}

/** What Back does when no layer is open: true when it did something. */
export function setFallback(f: (() => boolean) | null) {
  fallback = f;
}

/** A layer for as long as open is true; Back calls close. */
export function useBackLayer(open: boolean, close: () => void) {
  const ref = useRef(close);
  ref.current = close;
  useEffect(() => {
    if (!open) return;
    return pushLayer(() => ref.current());
  }, [open]);
}

/** For tests. */
export function depth(): number {
  return stack.length;
}

/**
 * The layers both views have: the switcher, the file finder, the folder
 * picker, the session list, and on the desktop a zoomed window.
 */
export function useDeskLayers(desktop: boolean) {
  const switcher = store.useStore((s) => s.switcher);
  const zoom = store.useStore((s) => s.layout.zoom);
  useBackLayer(switcher, () => store.set({ switcher: false }));
  useBackLayer(useFinder(), () => setFinder(false));
  useBackLayer(usePickerOpen(), closePicker);
  useBackLayer(useSessionListOpen(), closeSessionList);
  useBackLayer(desktop && !!zoom, () => {
    store.set({ layout: wm.unzoom(store.get().layout) });
  });
}
