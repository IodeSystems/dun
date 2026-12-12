import { describe, expect, it } from "vitest";
import { commandOf, KillRing, run, type Field, type KeyLike } from "./emacs";
import { Emacs, emacsTarget, isTextTarget, replace, type TextEl } from "./emacsdom";

/** An input or a textarea, as much as the DOM side uses: setRangeText, the selection, input events. */
class FakeField implements TextEl {
  selectionStart = 0;
  selectionEnd = 0;
  selectionDirection: string | null = "none";
  readOnly = false;
  disabled = false;
  events: Event[] = [];
  constructor(
    public tagName: "INPUT" | "TEXTAREA",
    public value: string,
    caret = value.length,
    public type = "text",
  ) {
    this.selectionStart = this.selectionEnd = caret;
  }
  setSelectionRange(a: number, b: number, dir?: "forward" | "backward" | "none") {
    this.selectionStart = a;
    this.selectionEnd = b;
    this.selectionDirection = dir ?? "none";
  }
  setRangeText(text: string, start: number, end: number) {
    this.value = this.value.slice(0, start) + text + this.value.slice(end);
    this.selectionStart = this.selectionEnd = start + text.length;
  }
  dispatchEvent(e: Event) {
    this.events.push(e);
    return true;
  }
  closest() {
    return null;
  }
}

const key = (k: string, m: Partial<KeyLike> = {}): KeyLike & { isComposing?: boolean } => ({ key: k, code: /^[a-z]$/i.test(k) ? "Key" + k.toUpperCase() : k, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...m });
const C = (k: string) => key(k, { ctrlKey: true });
const M = (k: string) => key(k, { altKey: true });

function setup(tag: "INPUT" | "TEXTAREA", value: string, caret = value.length) {
  const el = new FakeField(tag, value, caret);
  const clip: string[] = [];
  const em = new Emacs((t) => clip.push(t), {});
  const press = (e: KeyLike) => em.key(e, el, { meta: true });
  return { el, clip, em, press };
}

describe("which key is which command", () => {
  it("Ctrl letters, Alt letters as Meta, Alt+Backspace", () => {
    expect(commandOf(C("a"), { meta: true })).toBe("bol");
    expect(commandOf(C("k"), { meta: true })).toBe("kill-line");
    expect(commandOf(C("u"), { meta: true })).toBe("kill-bol");
    expect(commandOf(M("w"), { meta: true })).toBe("copy");
    expect(commandOf(M("Backspace"), { meta: true })).toBe("kill-word-back");
    expect(commandOf(C("w"), { meta: true })).toBeNull(); // the browser's: it closes the tab
  });
  it("a Mac's Option letter by its physical key; none when Option types its characters", () => {
    const opt = { key: "∫", code: "KeyB", ctrlKey: false, metaKey: false, altKey: true, shiftKey: false };
    expect(commandOf(opt, { meta: true })).toBe("back-word");
    expect(commandOf(opt, { meta: false })).toBeNull();
  });
  it("Esc, then the letter, is Meta", () => {
    expect(commandOf(key("b"), { meta: false, escMeta: true })).toBe("back-word");
    expect(commandOf(key("w"), { meta: false, escMeta: true })).toBe("copy");
    expect(commandOf(key("Backspace"), { meta: false, escMeta: true })).toBe("kill-word-back");
    expect(commandOf(key("b"), { meta: false })).toBeNull();
    expect(commandOf(key("q"), { meta: false, escMeta: true })).toBeNull();
  });
  it("leaves Shift and ⌘ combinations alone", () => {
    expect(commandOf(key("a", { ctrlKey: true, shiftKey: true }), { meta: true })).toBeNull();
    expect(commandOf(key("a", { metaKey: true }), { meta: true })).toBeNull();
  });
});

describe("motion", () => {
  const f = (value: string, p: number, multiline = true): Field => ({ value, start: p, end: p, multiline });
  it("Ctrl+A / Ctrl+E: the logical line's start and end", () => {
    expect(run("bol", f("one\ntwo three", 8))).toEqual({ t: "move", pos: 4 });
    expect(run("eol", f("one\ntwo three", 5))).toEqual({ t: "move", pos: 13 });
    expect(run("eol", f("one\ntwo", 1))).toEqual({ t: "move", pos: 3 });
  });
  it("Ctrl+B / F a character, not half an emoji; Alt+B / F a word", () => {
    expect(run("fwd-char", f("ab", 0))).toEqual({ t: "move", pos: 1 });
    expect(run("fwd-char", f("😀x", 0))).toEqual({ t: "move", pos: 2 });
    expect(run("back-char", f("😀x", 2))).toEqual({ t: "move", pos: 0 });
    expect(run("back-char", f("ab", 0))).toEqual({ t: "move", pos: 0 });
    expect(run("fwd-word", f("foo, bar baz", 0))).toEqual({ t: "move", pos: 3 });
    expect(run("fwd-word", f("foo, bar baz", 3))).toEqual({ t: "move", pos: 8 });
    expect(run("back-word", f("foo, bar baz", 8))).toEqual({ t: "move", pos: 5 });
    expect(run("back-word", f("foo, bar", 5))).toEqual({ t: "move", pos: 0 });
  });
  it("Ctrl+P / N keep the column across short lines; at the ends, the field's Up / Down", () => {
    const v = "abcdef\nab\nabcdef";
    const down = run("next-line", f(v, 4));
    expect(down).toEqual({ t: "move", pos: 9, goal: 4 });
    expect(run("next-line", f(v, 9), { goal: 4 })).toEqual({ t: "move", pos: 14, goal: 4 });
    expect(run("prev-line", f(v, 14), { goal: 4 })).toEqual({ t: "move", pos: 9, goal: 4 });
    expect(run("prev-line", f(v, 2))).toEqual({ t: "edge", dir: "up" });
    expect(run("next-line", f(v, 12))).toEqual({ t: "edge", dir: "down" });
    expect(run("next-line", f("one line", 2, false))).toEqual({ t: "edge", dir: "down" });
  });
});

for (const tag of ["INPUT", "TEXTAREA"] as const) {
  describe(`kills and yanks in ${tag.toLowerCase()}`, () => {
    it("Ctrl+K kills to the end, Ctrl+Y yanks it back, the clipboard has it", () => {
      const { el, clip, press } = setup(tag, "hello world", 6);
      expect(press(C("k"))).toBe(true);
      expect(el.value).toBe("hello ");
      expect(clip).toEqual(["world"]);
      press(C("a"));
      expect(el.selectionStart).toBe(0);
      press(C("y"));
      expect(el.value).toBe("worldhello ");
      expect(el.selectionStart).toBe(5);
    });
    it("Ctrl+U kills to the start; kills in a row join (backward ones in front)", () => {
      const { el, clip, em, press } = setup(tag, "one two three");
      press(M("Backspace"));
      press(M("Backspace"));
      expect(el.value).toBe("one ");
      expect(em.ring.entries).toEqual(["two three"]);
      expect(clip[clip.length - 1]).toBe("two three");
      press(C("u"));
      expect(el.value).toBe("");
      expect(em.ring.entries).toEqual(["one two three"]);
    });
    it("forward kills in a row append; another key starts a new entry", () => {
      const { el, em, press } = setup(tag, "aa bb cc", 0);
      press(M("d"));
      press(M("d"));
      expect(el.value).toBe(" cc");
      expect(em.ring.entries).toEqual(["aa bb"]);
      press(C("f"));
      press(M("d"));
      expect(em.ring.entries).toEqual(["cc", "aa bb"]);
    });
    it("a plain key between kills breaks the run", () => {
      const { em, el, press } = setup(tag, "aa bb cc", 0);
      press(M("d"));
      em.key(key("x"), el, { meta: true });
      press(M("d"));
      expect(em.ring.entries.length).toBe(2);
    });
    it("text changed between kills without a key (a paste, an IME) breaks the run", () => {
      const { em, el, press } = setup(tag, "aa bb cc", 0);
      press(M("d"));
      el.value = "xx" + el.value;
      el.setSelectionRange(0, 0);
      press(M("d"));
      expect(em.ring.entries).toEqual(["xx", "aa"]);
    });
    it("Alt+Y right after a yank swaps in the older kill; not otherwise", () => {
      const { el, em, press } = setup(tag, "", 0);
      em.ring.push("first");
      em.ring.push("second");
      press(C("y"));
      expect(el.value).toBe("second");
      press(M("y"));
      expect(el.value).toBe("first");
      expect(el.selectionStart).toBe(5);
      press(M("y"));
      expect(el.value).toBe("second"); // round the ring
      press(C("b"));
      expect(press(M("y"))).toBe(true);
      expect(el.value).toBe("second"); // not after a yank: nothing
    });
    it("Alt+W copies the selection to the ring and the clipboard, and drops the selection", () => {
      const { el, em, clip, press } = setup(tag, "copy me", 0);
      el.setSelectionRange(0, 4);
      press(M("w"));
      expect(em.ring.entries[0]).toBe("copy");
      expect(clip).toEqual(["copy"]);
      expect(el.value).toBe("copy me");
      expect([el.selectionStart, el.selectionEnd]).toEqual([4, 4]);
    });
    it("Ctrl+D deletes forward without a kill", () => {
      const { el, em, press } = setup(tag, "abc", 1);
      press(C("d"));
      expect(el.value).toBe("ac");
      expect(em.ring.entries).toEqual([]);
    });
    it("an edit fires an input event (React's onChange)", () => {
      const { el, press } = setup(tag, "abc", 0);
      press(C("k"));
      expect(el.events.some((e) => e.type === "input")).toBe(true);
    });
    it("an IME's keys are never ours", () => {
      const { el, press } = setup(tag, "abc", 0);
      expect(press({ ...C("k"), isComposing: true } as KeyLike)).toBe(false);
      expect(el.value).toBe("abc");
    });
  });
}

describe("lines in a textarea", () => {
  it("Ctrl+K at a line's end kills the newline; kills in a row join", () => {
    const { el, em, press } = setup("TEXTAREA", "one\ntwo\nthree", 0);
    press(C("k")); // one
    press(C("k")); // the newline
    press(C("k")); // two
    expect(el.value).toBe("\nthree");
    press(C("k"));
    expect(el.value).toBe("three");
    expect(em.ring.entries).toEqual(["one\ntwo\n"]);
  });
  it("Ctrl+U at a line's start kills the newline before", () => {
    const { el, press } = setup("TEXTAREA", "one\ntwo", 4);
    press(C("u"));
    expect(el.value).toBe("onetwo");
  });
  it("Ctrl+N keeps its goal column over a short line", () => {
    const { el, press } = setup("TEXTAREA", "abcdef\nab\nabcdef", 4);
    press(C("n"));
    expect(el.selectionStart).toBe(9);
    press(C("n"));
    expect(el.selectionStart).toBe(14);
  });
  it("Ctrl+P on an input's (one) line is its Up: the palette's choice", () => {
    const { el, press } = setup("INPUT", "query", 2);
    const seen: string[] = [];
    el.dispatchEvent = (e: Event) => (seen.push((e as KeyboardEvent).key), true);
    expect(press(C("p"))).toBe(true);
    if (typeof KeyboardEvent === "function") expect(seen).toEqual(["ArrowUp"]);
  });
});

describe("edits keep the browser's undo", () => {
  it("goes through execCommand where it is there (so Ctrl+Z undoes a kill)", () => {
    const el = new FakeField("TEXTAREA", "abc def", 0);
    const calls: string[] = [];
    const doc = {
      execCommand(cmd: string, _ui?: boolean, v?: string) {
        calls.push(cmd + (v ? ":" + v : ""));
        el.setRangeText(cmd === "insertText" ? (v ?? "") : "", el.selectionStart, el.selectionEnd);
        return true;
      },
    };
    const em = new Emacs(() => {}, doc);
    em.key(C("k"), el, { meta: true });
    em.key(C("y"), el, { meta: true });
    expect(calls).toEqual(["delete", "insertText:abc def"]);
    expect(el.events).toEqual([]); // the browser fires the input event itself
  });
  it("falls back to setRangeText and an input event when execCommand refuses", () => {
    const el = new FakeField("INPUT", "abc", 0);
    replace(el, 0, 1, "", 0, { execCommand: () => false });
    expect(el.value).toBe("bc");
    expect(el.events.map((e) => e.type)).toEqual(["input"]);
  });
});

describe("which fields take the keys", () => {
  it("text inputs and textareas, not passwords, nor the terminal's, CodeMirror's or the browser tile's", () => {
    expect(emacsTarget(new FakeField("INPUT", ""))).not.toBeNull();
    expect(emacsTarget(new FakeField("TEXTAREA", ""))).not.toBeNull();
    expect(emacsTarget(new FakeField("INPUT", "", 0, "password"))).toBeNull();
    expect(emacsTarget(new FakeField("INPUT", "", 0, "checkbox"))).toBeNull();
    const term = Object.assign(new FakeField("TEXTAREA", ""), { closest: (s: string) => (s.includes(".xterm") ? {} : null) });
    expect(emacsTarget(term)).toBeNull();
    expect(emacsTarget({ tagName: "DIV" })).toBeNull();
  });
  it("text targets: fields, the terminal, the editor, contenteditable", () => {
    expect(isTextTarget(new FakeField("INPUT", "", 0, "password"))).toBe(true);
    expect(isTextTarget(new FakeField("INPUT", "", 0, "checkbox"))).toBe(false);
    expect(isTextTarget({ tagName: "DIV", isContentEditable: true })).toBe(true);
    expect(isTextTarget({ tagName: "DIV", closest: (s: string) => (s.includes(".cm-editor") ? {} : null) })).toBe(true);
    expect(isTextTarget({ tagName: "BUTTON" })).toBe(false);
    expect(isTextTarget(null)).toBe(false);
  });
});

describe("the kill ring", () => {
  it("is bounded and wraps", () => {
    const r = new KillRing(2);
    r.push("a");
    r.push("b");
    r.push("c");
    expect(r.entries).toEqual(["c", "b"]);
    expect(r.at(2)).toBe("c");
  });
});
