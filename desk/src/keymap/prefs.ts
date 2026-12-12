// The keyboard's settings, kept per device in this browser (as the side
// bar's mode and Vim are): Emacs keys in text boxes, on unless turned off,
// and on a Mac, Option as Meta, on unless turned off and only while Emacs
// keys are on. Option as Meta off gives Option its characters back (⌥B is
// ∫ again); the Alt bindings are then Esc, then the letter, as in Emacs.

import { useSyncExternalStore } from "react";

export const EMACS_KEY = "dun-acp.emacs";
export const OPTION_META_KEY = "dun-acp.optionMeta";

/** The platform: a Mac has ⌘ and Option. */
export const mac = typeof navigator !== "undefined" && /^Mac/.test(navigator.platform ?? "");

interface Store {
  getItem(k: string): string | null;
  setItem(k: string, v: string): void;
  removeItem(k: string): void;
}

function ls(): Store | null {
  try {
    return typeof localStorage !== "undefined" ? localStorage : null;
  } catch {
    return null; // a sandboxed frame
  }
}

const subs = new Set<() => void>();
let version = 0;
const emit = () => {
  version++;
  for (const f of subs) f();
};

const flag = (k: string) => ls()?.getItem(k) !== "0";
function setFlag(k: string, on: boolean) {
  try {
    if (on) ls()?.removeItem(k);
    else ls()?.setItem(k, "0");
  } catch {
    /* private mode: kept for the page */
  }
  emit();
}

export const emacsOn = () => flag(EMACS_KEY);
export const setEmacs = (on: boolean) => setFlag(EMACS_KEY, on);
/** The Option as Meta setting itself (what its box shows). */
export const optionMetaPref = () => flag(OPTION_META_KEY);
export const setOptionMeta = (on: boolean) => setFlag(OPTION_META_KEY, on);

/** Alt is Meta: everywhere but a Mac, and there while Option as Meta is on (with Emacs keys). */
export function altIsMeta(isMac = mac): boolean {
  return !isMac || (emacsOn() && optionMetaPref());
}

/** Esc, then a letter, is Meta: on a Mac whose Option types its characters, with Emacs keys on. */
export function escIsMeta(isMac = mac): boolean {
  return isMac && emacsOn() && !optionMetaPref();
}

/** Re-renders on a change. */
export function usePrefs(): number {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => version,
  );
}
