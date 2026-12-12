// What the keyboard's own UI shows: the Keyboard shortcuts table (a
// dialog) and the intro (a card, never a dialog: it must not take the keys).

import { useSyncExternalStore } from "react";
import { advance, due, markDone, start, type Intro, type IntroEvent } from "./intro";

interface UI {
  help: boolean;
  intro: Intro | null;
}

let ui: UI = { help: false, intro: null };
const subs = new Set<() => void>();
const set = (p: Partial<UI>) => {
  ui = { ...ui, ...p };
  for (const f of subs) f();
};

const flags = () => {
  try {
    return typeof localStorage !== "undefined" ? localStorage : null;
  } catch {
    return null;
  }
};

export const get = () => ui;

export function openHelp(on = true) {
  set({ help: on });
  if (on) introEvent("help-open");
}

/** The intro: shown now (from the palette or the table), whatever the flag says. */
export function showIntro() {
  set({ intro: start(), help: false });
}

/** On the desk's first open on this device: the intro, unless it was finished or skipped here. */
export function introIfDue() {
  if (!ui.intro && due(flags())) set({ intro: start() });
}

export function introEvent(ev: IntroEvent) {
  if (!ui.intro) return;
  const n = advance(ui.intro, ev);
  if (n === ui.intro) return;
  if (n.done) {
    markDone(flags());
    set({ intro: null });
  } else set({ intro: n });
}

export function useUI<T>(f: (u: UI) => T): T {
  return useSyncExternalStore(
    (cb) => {
      subs.add(cb);
      return () => subs.delete(cb);
    },
    () => f(ui),
  );
}
