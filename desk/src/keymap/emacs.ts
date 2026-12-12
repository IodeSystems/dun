// Emacs keys in the desk's text boxes (Carl 2026-12-11: "I'd like to have
// emacs keys, alt w, ctrl u, ctrl k in text boxes"). This file is the pure
// part: which key is which command, and what a command does to a field's
// text and caret, as an Op the DOM side (emacsdom.ts) applies. Lines are
// logical lines (between newlines), not the lines a textarea wraps into:
// the caret's place in the text, not the layout, decides, so it is the
// same in every width and testable without one. docs/dun-acp.md has the
// table; docs/decisions.md the why.

export type Cmd =
  | "bol" // Ctrl+A: line start
  | "eol" // Ctrl+E: line end
  | "back-char" // Ctrl+B
  | "fwd-char" // Ctrl+F
  | "back-word" // Alt+B
  | "fwd-word" // Alt+F
  | "del-char" // Ctrl+D
  | "kill-word" // Alt+D
  | "kill-word-back" // Alt+Backspace
  | "kill-line" // Ctrl+K
  | "kill-bol" // Ctrl+U
  | "copy" // Alt+W
  | "yank" // Ctrl+Y
  | "yank-pop" // Alt+Y
  | "prev-line" // Ctrl+P
  | "next-line"; // Ctrl+N

export interface KeyLike {
  key: string;
  code?: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

/**
 * The letter a key names: e.key when it is one (so a Dvorak or AZERTY
 * layout's letters are their own), else the physical key's (e.code), which
 * is what a Mac's Option gives: Option+X is "≈" in e.key but KeyX in e.code.
 */
export function letterOf(e: KeyLike): string | null {
  if (/^[a-z]$/i.test(e.key)) return e.key.toLowerCase();
  if (e.code && /^Key[A-Z]$/.test(e.code)) return e.code.slice(3).toLowerCase();
  return null;
}

const ctrlCmds: Record<string, Cmd> = { a: "bol", e: "eol", b: "back-char", f: "fwd-char", d: "del-char", k: "kill-line", u: "kill-bol", y: "yank", p: "prev-line", n: "next-line" };
const metaCmds: Record<string, Cmd> = { b: "back-word", f: "fwd-word", d: "kill-word", w: "copy", y: "yank-pop" };

/**
 * The command e is, or null. meta: Alt counts as Meta (off on a Mac whose
 * Option types its characters; then Esc, then the letter, is Meta: the
 * caller passes escMeta for the key after an Esc).
 */
export function commandOf(e: KeyLike, o: { meta: boolean; escMeta?: boolean }): Cmd | null {
  if (e.shiftKey || e.metaKey) return null;
  if (o.escMeta && !e.ctrlKey && !e.altKey) {
    const l = letterOf(e);
    return (l && metaCmds[l]) || (e.key === "Backspace" ? "kill-word-back" : null);
  }
  if (e.ctrlKey && !e.altKey) {
    const l = letterOf(e);
    return (l && ctrlCmds[l]) || null;
  }
  if (e.altKey && !e.ctrlKey && o.meta) {
    if (e.key === "Backspace") return "kill-word-back";
    const l = letterOf(e);
    return (l && metaCmds[l]) || null;
  }
  return null;
}

export const isKill = (c: Cmd) => c === "kill-word" || c === "kill-word-back" || c === "kill-line" || c === "kill-bol";

export interface Field {
  value: string;
  start: number;
  end: number;
  backward?: boolean; // the selection was made leftwards: the caret is at start
  multiline: boolean;
}

export type Op =
  | { t: "none" }
  | { t: "move"; pos: number; goal?: number }
  /** Replace [from, to) with text; the caret ends at caret. killed: what went to the kill ring, and which way. */
  | { t: "edit"; from: number; to: number; text: string; caret: number; killed?: { text: string; back: boolean } }
  | { t: "copy"; text: string; caret: number }
  /** Ctrl+P on the first line, Ctrl+N on the last (or in a one-line field): the field's own Up or Down (a list's choice, a menu's). */
  | { t: "edge"; dir: "up" | "down" };

/** The caret: the selection's moving end. */
export const pointOf = (f: Field) => (f.backward ? f.start : f.end);

export const lineStart = (v: string, p: number) => v.lastIndexOf("\n", p - 1) + 1;
export function lineEnd(v: string, p: number): number {
  const i = v.indexOf("\n", p);
  return i < 0 ? v.length : i;
}

const wordRe = /[\p{L}\p{N}]/u;
const isWord = (c: string | undefined) => c !== undefined && wordRe.test(c);
const isHigh = (c: number) => c >= 0xd800 && c <= 0xdbff;
const isLow = (c: number) => c >= 0xdc00 && c <= 0xdfff;

/** One character on, not half of a surrogate pair. */
export function nextChar(v: string, p: number): number {
  if (p >= v.length) return v.length;
  return isHigh(v.charCodeAt(p)) && isLow(v.charCodeAt(p + 1)) ? p + 2 : p + 1;
}
export function prevChar(v: string, p: number): number {
  if (p <= 0) return 0;
  return isLow(v.charCodeAt(p - 1)) && isHigh(v.charCodeAt(p - 2)) ? p - 2 : p - 1;
}

/** Emacs's forward-word: past any non-word characters, then past the word. */
export function fwdWord(v: string, p: number): number {
  while (p < v.length && !isWord(v[p])) p++;
  while (p < v.length && isWord(v[p])) p++;
  return p;
}
export function backWord(v: string, p: number): number {
  while (p > 0 && !isWord(v[p - 1])) p--;
  while (p > 0 && isWord(v[p - 1])) p--;
  return p;
}

/**
 * What cmd does to f. ring: the kill ring's text to yank (Ctrl+Y) or, for
 * Alt+Y, the next older one and the range the last yank put in. goal: the
 * column Ctrl+P and Ctrl+N aim for, kept across a run of them.
 */
export function run(cmd: Cmd, f: Field, x: { yank?: string; pop?: { from: number; to: number; text: string }; goal?: number } = {}): Op {
  const v = f.value;
  const p = pointOf(f);
  const sel = f.start !== f.end;
  const kill = (from: number, to: number, back: boolean): Op => (from === to ? { t: "none" } : { t: "edit", from, to, text: "", caret: from, killed: { text: v.slice(from, to), back } });
  switch (cmd) {
    case "bol":
      return { t: "move", pos: lineStart(v, p) };
    case "eol":
      return { t: "move", pos: lineEnd(v, p) };
    case "back-char":
      return { t: "move", pos: prevChar(v, p) };
    case "fwd-char":
      return { t: "move", pos: nextChar(v, p) };
    case "back-word":
      return { t: "move", pos: backWord(v, p) };
    case "fwd-word":
      return { t: "move", pos: fwdWord(v, p) };
    case "del-char":
      if (sel) return { t: "edit", from: f.start, to: f.end, text: "", caret: f.start };
      return p >= v.length ? { t: "none" } : { t: "edit", from: p, to: nextChar(v, p), text: "", caret: p };
    case "kill-word":
      return kill(p, fwdWord(v, p), false);
    case "kill-word-back":
      return kill(backWord(v, p), p, true);
    case "kill-line": {
      // To the line's end; at the end, the newline (as Emacs's C-k).
      const e = lineEnd(v, p);
      return kill(p, e === p && e < v.length ? e + 1 : e, false);
    }
    case "kill-bol": {
      // To the line's start; at the start, the newline before (C-k's mirror).
      const s = lineStart(v, p);
      return kill(s === p && s > 0 ? s - 1 : s, p, true);
    }
    case "copy":
      return sel ? { t: "copy", text: v.slice(f.start, f.end), caret: p } : { t: "none" };
    case "yank":
      if (!x.yank) return { t: "none" };
      return { t: "edit", from: sel ? f.start : p, to: sel ? f.end : p, text: x.yank, caret: (sel ? f.start : p) + x.yank.length };
    case "yank-pop":
      if (!x.pop) return { t: "none" };
      return { t: "edit", from: x.pop.from, to: x.pop.to, text: x.pop.text, caret: x.pop.from + x.pop.text.length };
    case "prev-line":
    case "next-line": {
      const up = cmd === "prev-line";
      if (!f.multiline) return { t: "edge", dir: up ? "up" : "down" };
      const s = lineStart(v, p);
      const goal = x.goal ?? p - s;
      if (up) {
        if (s === 0) return { t: "edge", dir: "up" };
        const ps = lineStart(v, s - 1);
        return { t: "move", pos: Math.min(ps + goal, s - 1), goal };
      }
      const e = lineEnd(v, p);
      if (e === v.length) return { t: "edge", dir: "down" };
      return { t: "move", pos: Math.min(e + 1 + goal, lineEnd(v, e + 1)), goal };
    }
  }
}

/**
 * The kill ring: kills in a row join into one entry (forward kills append,
 * backward ones prepend), as in Emacs; Ctrl+Y yanks the newest and Alt+Y,
 * right after a yank, swaps it for the next older one.
 */
export class KillRing {
  entries: string[] = [];
  constructor(readonly max = 60) {}

  /** A kill: joins the newest entry when the last command was a kill too. Returns the newest entry. */
  kill(text: string, back: boolean, join: boolean): string {
    if (join && this.entries.length) this.entries[0] = back ? text + this.entries[0] : this.entries[0] + text;
    else this.push(text);
    return this.entries[0];
  }

  push(text: string) {
    this.entries.unshift(text);
    if (this.entries.length > this.max) this.entries.length = this.max;
  }

  /** The entry i places older than the newest, wrapping round. */
  at(i: number): string | undefined {
    const n = this.entries.length;
    return n ? this.entries[((i % n) + n) % n] : undefined;
  }
}
