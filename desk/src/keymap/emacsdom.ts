// Emacs keys on the page's text boxes: which elements take them, and
// applying emacs.ts's Ops to one. Edits go through
// document.execCommand("insertText" / "delete") so the browser's undo keeps
// them and React's controlled fields see an input event; where that is not
// there (or refuses), setRangeText and an input event of our own (React
// still sees the change: its value tracker holds the old value).

import { commandOf, isKill, KillRing, run, type Cmd, type Field, type KeyLike, type Op } from "./emacs";

/** A text field, as much of HTMLInputElement / HTMLTextAreaElement as this needs. */
export interface TextEl {
  tagName: string;
  type?: string;
  value: string;
  selectionStart: number | null;
  selectionEnd: number | null;
  selectionDirection?: string | null;
  readOnly?: boolean;
  disabled?: boolean;
  setSelectionRange(a: number, b: number, dir?: "forward" | "backward" | "none"): void;
  setRangeText(text: string, start: number, end: number, mode?: "select" | "start" | "end" | "preserve"): void;
  dispatchEvent(e: Event): boolean;
  closest?(sel: string): unknown;
}

/** Fields with keys of their own: the terminal's (the shell's), CodeMirror's (its keymap, Vim's), the browser tile's (the page's). */
const OWN_KEYS = ".xterm, .cm-editor, .bField, [data-emacs=off]";
const TEXT_TYPES = new Set(["text", "search", "url", "tel", ""]);

/** The field e's keys go to, when Emacs keys apply there; null elsewhere (a password: its kills would reach the clipboard). */
export function emacsTarget(t: unknown): TextEl | null {
  const el = t as TextEl | null;
  if (!el || typeof el.tagName !== "string") return null;
  const tag = el.tagName.toUpperCase();
  if (tag !== "TEXTAREA" && !(tag === "INPUT" && TEXT_TYPES.has((el.type ?? "").toLowerCase()))) return null;
  if (el.readOnly || el.disabled) return null;
  if (el.closest?.(OWN_KEYS)) return null;
  return el;
}

/** Where typing goes, for the palette's and the finder's keys: Ctrl+K, P and B are the field's there (with Emacs keys). */
export function isTextTarget(t: unknown): boolean {
  const el = t as (TextEl & { isContentEditable?: boolean }) | null;
  if (!el || typeof el.tagName !== "string") return false;
  const tag = el.tagName.toUpperCase();
  if (tag === "TEXTAREA" || tag === "SELECT") return true;
  if (tag === "INPUT") return !["button", "submit", "reset", "checkbox", "radio", "range", "color", "file", "image"].includes((el.type ?? "").toLowerCase());
  return !!el.isContentEditable || !!el.closest?.(".xterm, .cm-editor");
}

export function fieldOf(el: TextEl): Field {
  const start = el.selectionStart ?? el.value.length;
  const end = el.selectionEnd ?? start;
  return { value: el.value, start, end, backward: el.selectionDirection === "backward", multiline: el.tagName.toUpperCase() === "TEXTAREA" };
}

interface Doc {
  execCommand?(cmd: string, ui?: boolean, value?: string): boolean;
}

function inputEvent(text: string): Event {
  const init = { bubbles: true, inputType: text ? "insertText" : "deleteContentForward", data: text || null };
  return typeof InputEvent === "function" ? new InputEvent("input", init) : new Event("input", { bubbles: true });
}

/** Replaces [from, to) with text through the browser's editing (undo keeps it), else setRangeText. */
export function replace(el: TextEl, from: number, to: number, text: string, caret: number, doc: Doc | undefined = typeof document !== "undefined" ? document : undefined) {
  el.setSelectionRange(from, to);
  let ok = from === to && !text; // nothing to do
  try {
    if (!ok && doc?.execCommand) ok = doc.execCommand(text ? "insertText" : "delete", false, text);
  } catch {
    ok = false;
  }
  if (!ok) {
    // execCommand refused (or is not there): edit the value directly.
    el.setRangeText(text, from, to, "end");
    el.dispatchEvent(inputEvent(text));
  }
  el.setSelectionRange(caret, caret);
}

export function writeClipboard(text: string) {
  try {
    void navigator.clipboard?.writeText(text).catch(() => {});
  } catch {
    /* no clipboard here (an insecure origin, a test): the kill ring still has it */
  }
}

/** The state across keys: the ring, and what the last command was, on which field. */
export class Emacs {
  ring = new KillRing();
  last: { el: TextEl; cmd: Cmd; yank?: { from: number; to: number; i: number }; goal?: number; after: string } | null = null;
  constructor(
    private clip: (text: string) => void = writeClipboard,
    private doc?: Doc,
  ) {}

  /** Any other key, a click, a focus change: the next kill starts a new entry, Alt+Y has nothing to swap. */
  reset() {
    this.last = null;
  }

  /**
   * Runs e on el if it is an Emacs key there; true when it was (the caller
   * prevents the browser's default). meta: Alt counts as Meta; escMeta:
   * this key follows an Esc that stands for Meta.
   */
  key(e: KeyLike & { isComposing?: boolean; keyCode?: number }, el: TextEl, o: { meta: boolean; escMeta?: boolean }): boolean {
    if (e.isComposing || e.keyCode === 229) return false; // an IME's: never ours
    const cmd = commandOf(e, o);
    if (!cmd) {
      if (!["Control", "Alt", "Shift", "Meta", "AltGraph", "Escape"].includes(e.key)) this.reset();
      return false;
    }
    const f = fieldOf(el);
    // The last command, if it was on this field and nothing has changed its text since (a paste, an IME, typing without a keydown).
    const same = this.last?.el === el && this.last.after === el.value ? this.last : null;
    let op: Op;
    let yank: { from: number; to: number; i: number } | undefined;
    if (cmd === "yank") {
      const text = this.ring.at(0);
      op = run(cmd, f, { yank: text });
      if (op.t === "edit") yank = { from: op.from, to: op.from + op.text.length, i: 0 };
    } else if (cmd === "yank-pop") {
      const y = same && (same.cmd === "yank" || same.cmd === "yank-pop") ? same.yank : undefined;
      const text = y && this.ring.entries.length > 1 ? this.ring.at(y.i + 1) : undefined;
      if (!y || text === undefined || el.value.length < y.to) {
        this.reset();
        return true; // Alt+Y not after a yank: nothing, as Emacs (but not Option's ¥ either)
      }
      op = run(cmd, f, { pop: { from: y.from, to: y.to, text } });
      yank = { from: y.from, to: y.from + text.length, i: y.i + 1 };
    } else {
      const goal = same && (same.cmd === "prev-line" || same.cmd === "next-line") ? same.goal : undefined;
      op = run(cmd, f, { goal });
    }
    let goal: number | undefined;
    switch (op.t) {
      case "none":
        break;
      case "move":
        el.setSelectionRange(op.pos, op.pos);
        goal = op.goal;
        break;
      case "copy":
        this.ring.push(op.text);
        this.clip(op.text);
        el.setSelectionRange(op.caret, op.caret);
        break;
      case "edge":
        // The field's own Up/Down: a list's choice (the palette, the finder), the slash menu's.
        if (typeof KeyboardEvent === "function") {
          const key = op.dir === "up" ? "ArrowUp" : "ArrowDown";
          el.dispatchEvent(new KeyboardEvent("keydown", { key, code: key, bubbles: true, cancelable: true }));
        }
        break;
      case "edit":
        replace(el, op.from, op.to, op.text, op.caret, this.doc);
        if (op.killed) this.clip(this.ring.kill(op.killed.text, op.killed.back, !!same && isKill(same.cmd)));
        break;
    }
    this.last = { el, cmd, yank, goal, after: el.value };
    return true;
  }
}

export const emacs = new Emacs();
