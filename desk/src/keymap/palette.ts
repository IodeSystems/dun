// The palette's key and keyboard mode (Carl 2026-12-11: "I find shift
// shift to be somewhat problematic", "ctrl+k and debug makes more sense").
// Pure, so the rules are tested (palette.test.ts); keys.ts runs them.
//
// The palette (the switcher) opens on Alt+X everywhere (Emacs's M-x; a
// Mac's Option+X when Option is Meta), on Ctrl+K outside a text box (in
// one Ctrl+K is the Emacs kill), and on ⌘K anywhere on a Mac. The palette
// key again, while the palette is open and empty, turns on keyboard mode:
// sticky single keys for the tiles until Esc, the palette key or a click.

import { letterOf, type KeyLike } from "./emacs";

export type PaletteKey = "alt-x" | "ctrl-k" | "cmd-k";

export interface Where {
  mac: boolean;
  /** Typing goes to a text box (a field, the terminal, the editor). */
  inText: boolean;
  /** Emacs keys are on: Ctrl+K in a text box is theirs. */
  emacs: boolean;
  /** Alt is Meta (not a Mac's Option typing ≈). */
  altMeta: boolean;
  /** The palette is open, or keyboard mode on: Ctrl+K is the palette key even in its field. */
  ours: boolean;
}

export function paletteKeyOf(e: KeyLike, w: Where): PaletteKey | null {
  if (e.shiftKey) return null;
  const l = letterOf(e);
  if (e.altKey && !e.ctrlKey && !e.metaKey && l === "x" && w.altMeta) return "alt-x";
  if (l !== "k" || e.altKey) return null;
  if (w.mac && e.metaKey && !e.ctrlKey) return "cmd-k";
  if (e.ctrlKey && !e.metaKey && (!w.inText || !w.emacs || w.ours)) return "ctrl-k";
  return null;
}

/** A shortcut that is not the field's (Ctrl+P find a file, Ctrl+B the side bar): Ctrl outside text (or with Emacs keys off), ⌘ on a Mac anywhere. */
export function deskCtrl(e: KeyLike, letter: string, w: Pick<Where, "mac" | "inText" | "emacs">): boolean {
  if (e.altKey || e.shiftKey || letterOf(e) !== letter) return false;
  if (w.mac && e.metaKey && !e.ctrlKey) return true;
  return e.ctrlKey && !e.metaKey && (!w.inText || !w.emacs);
}

export type PaletteAction = "open" | "close" | "keyboard-mode" | "mode-off";

/** What the palette key does now. */
export function onPaletteKey(s: { open: boolean; query: string; mode: boolean; phone: boolean }): PaletteAction {
  if (s.mode) return "mode-off";
  if (!s.open) return "open";
  return s.query === "" && !s.phone ? "keyboard-mode" : "close";
}

export type Dir = "h" | "j" | "k" | "l";
const arrows: Record<string, Dir> = { ArrowLeft: "h", ArrowDown: "j", ArrowUp: "k", ArrowRight: "l" };

export type ModeAction =
  | { t: "focus"; d: Dir }
  | { t: "move"; d: Dir }
  | { t: "grow"; d: Dir }
  | { t: "zoom" }
  | { t: "resize" }
  | { t: "back" } // resize → keyboard mode
  | { t: "own" } // pop the focused window out
  | { t: "pick"; i: number } // the side bar's mode i
  | { t: "debug" }
  | { t: "sidebar" }
  | { t: "last" }
  | { t: "tab"; n: -1 | 1 }
  | { t: "close" }
  | { t: "new"; how: "new" | "tab" | "right" | "down" }
  | { t: "off" }
  | { t: "none" };

/** A key in keyboard mode (mode: "window") or its resize (mode: "resize"). Every key is the mode's while it is on. */
export function modeAction(e: KeyLike, mode: "window" | "resize", modes: number): ModeAction {
  if (e.ctrlKey || e.metaKey || e.altKey) return { t: "none" };
  const k = e.key;
  const dir: Dir | undefined = arrows[k] ?? ("hjkl".includes(k.toLowerCase()) && k.length === 1 ? (k.toLowerCase() as Dir) : undefined);
  const shifted = e.shiftKey || (k.length === 1 && k !== k.toLowerCase());
  if (mode === "resize") {
    if (k === "Escape" || k === "Enter") return { t: "back" };
    return dir ? { t: "grow", d: dir } : { t: "none" };
  }
  if (k === "Escape") return { t: "off" };
  if (dir) return shifted ? { t: "move", d: dir } : { t: "focus", d: dir };
  if (!e.shiftKey) {
    const i = "123456789".indexOf(k);
    if (i >= 0 && k.length === 1) return i < modes ? { t: "pick", i } : { t: "none" };
  }
  switch (k) {
    case "f":
      return { t: "zoom" };
    case "r":
      return { t: "resize" };
    case "o":
      return { t: "own" };
    case "d":
      return { t: "debug" };
    case "b":
      return { t: "sidebar" };
    case "Tab":
      return { t: "last" };
    case "[":
      return { t: "tab", n: -1 };
    case "]":
      return { t: "tab", n: 1 };
    case "q":
      return { t: "close" };
    case "n":
      return { t: "new", how: "tab" };
    case "v":
      return { t: "new", how: "right" };
    case "s":
      return { t: "new", how: "down" };
  }
  return { t: "none" };
}
