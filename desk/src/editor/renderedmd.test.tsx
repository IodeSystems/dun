// @vitest-environment happy-dom
// A markdown file edited as it reads (RenderedMd.tsx): the buffer's
// document stays the file; opening one never rewrites it; a change from
// elsewhere shows.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { EditorState, type TransactionSpec } from "@codemirror/state";
import { describe, expect, it, vi } from "vitest";
import { editorViewCtx, type Editor } from "@milkdown/kit/core";
import RenderedMd, { minimalChange } from "./RenderedMd";
import type { Buffer } from "./buffers";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("the smallest change", () => {
  it("keeps what is common to both ends", () => {
    expect(minimalChange("abc", "abc")).toBeNull();
    expect(minimalChange("hello world", "hello brave world")).toEqual({ from: 6, to: 6, insert: "brave " });
    expect(minimalChange("aXb", "ab")).toEqual({ from: 1, to: 2, insert: "" });
    expect(minimalChange("aaa", "aaaa")).toEqual({ from: 3, to: 3, insert: "a" });
    expect(minimalChange("", "x")).toEqual({ from: 0, to: 0, insert: "x" });
  });
  it("turns one into the other", () => {
    for (const [a, b] of [
      ["# T\n\n- one\n- two\n", "# T\n\n* one\n* two\n"],
      ["x", ""],
      ["abcabc", "abc"],
    ]) {
      const c = minimalChange(a, b)!;
      expect(a.slice(0, c.from) + c.insert + a.slice(c.to)).toBe(b);
    }
  });
});

/** The part of Buffer RenderedMd uses. */
function fakeBuffer(text: string) {
  const b = {
    readOnly: false,
    state: EditorState.create({ doc: text }),
    dispatched: [] as TransactionSpec[],
    dispatch(spec: TransactionSpec) {
      b.dispatched.push(spec);
      b.state = b.state.update(spec).state;
    },
  };
  return b;
}

async function mount(b: ReturnType<typeof fakeBuffer>) {
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  let editor: Editor | undefined;
  const ui = () => <RenderedMd b={b as unknown as Buffer} focused={false} onEditor={(e) => (editor = e)} />;
  await act(async () => root.render(ui()));
  await vi.waitFor(() => expect(editor).toBeDefined());
  return { el, root, editor: editor!, rerender: () => act(async () => root.render(ui())) };
}

describe("a markdown file as it reads", () => {
  it("shows the file and does not rewrite it", async () => {
    // A list Milkdown would write with another marker, and a table it would pad.
    const text = "# Title\n\n- one\n- two\n\n|a|b|\n|-|-|\n|1|2|\n";
    const b = fakeBuffer(text);
    const { el, root } = await mount(b);
    expect(el.querySelector("h1")?.textContent).toBe("Title");
    expect(el.querySelectorAll("li").length).toBe(2);
    expect(el.querySelector("table")).not.toBeNull();
    await act(async () => {}); // let the listener's update, if any, come
    expect(b.dispatched).toEqual([]);
    expect(b.state.doc.toString()).toBe(text);
    root.unmount();
  });

  it("puts a person's edit into the file, as the smallest change", async () => {
    const b = fakeBuffer("# Title\n\n- one\n- two\n");
    const { root, editor } = await mount(b);
    const view = editor.action((ctx) => ctx.get(editorViewCtx));
    const end = view.state.doc.child(0).nodeSize - 1; // the end of the heading's text
    view.dispatch(view.state.tr.insertText(" two", end));
    await vi.waitFor(() => expect(b.dispatched.length).toBe(1));
    expect(b.state.doc.toString().startsWith("# Title two\n")).toBe(true);
    expect((b.dispatched[0].changes as any).insert).toBe(" two");
    root.unmount();
  });

  it("shows a change made elsewhere", async () => {
    const b = fakeBuffer("first\n");
    const { el, root, rerender } = await mount(b);
    b.state = b.state.update({ changes: { from: 0, to: b.state.doc.length, insert: "## changed\n\n|a|b|\n|-|-|\n|1|2|\n" } }).state; // a table it pads
    await rerender();
    await vi.waitFor(() => expect(el.querySelector("h2")?.textContent).toBe("changed"));
    await act(async () => {}); // the listener's update, if any
    expect(b.dispatched).toEqual([]); // shown, not written back in the editor's writing
    expect(b.state.doc.toString()).toBe("## changed\n\n|a|b|\n|-|-|\n|1|2|\n");
    root.unmount();
  });
});
