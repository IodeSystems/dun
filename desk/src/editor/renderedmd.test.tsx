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
import { htmlImg, imagePath } from "./mdimage";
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
    host: "box",
    path: "/home/me/proj/docs/README.md",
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
    expect(el.querySelectorAll("table th").length).toBeGreaterThan(0); // a header row, styled as the chat's
    expect(el.querySelectorAll("table td").length).toBeGreaterThan(0);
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

  it("keeps an edit across the switch to raw and back", async () => {
    // Raw is the buffer's CodeMirror document (EditorTile hides it while
    // rendered): the switch unmounts the rendered view, and switching back
    // makes it again from that document.
    const b = fakeBuffer("# Title\n\n- one\n");
    const first = await mount(b);
    const view = first.editor.action((ctx) => ctx.get(editorViewCtx));
    view.dispatch(view.state.tr.insertText(" edited", view.state.doc.child(0).nodeSize - 1));
    await vi.waitFor(() => expect(b.dispatched.length).toBe(1));
    first.root.unmount();
    expect(b.state.doc.toString()).toBe("# Title edited\n\n- one\n"); // raw: the edit as markdown source
    const again = await mount(b);
    expect(again.el.querySelector("h1")?.textContent).toBe("Title edited");
    expect(again.el.querySelectorAll("li").length).toBe(1);
    await act(async () => {});
    expect(b.dispatched.length).toBe(1); // shown, not written again
    again.root.unmount();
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

describe("a markdown file's images", () => {
  it("are read beside the file", () => {
    const md = "/home/me/proj/docs/README.md";
    expect(imagePath("img/x.png", md)).toBe("/home/me/proj/docs/img/x.png");
    expect(imagePath("./x.png", md)).toBe("/home/me/proj/docs/x.png");
    expect(imagePath("../shots/a%20b.png?raw=1", md)).toBe("/home/me/proj/shots/a b.png");
    expect(imagePath("/abs/y.png", md)).toBe("/abs/y.png");
    expect(imagePath("https://example.org/z.png", md)).toBeNull();
    expect(imagePath("data:image/png;base64,AAAA", md)).toBeNull();
    expect(imagePath("//cdn.example.org/z.png", md)).toBeNull();
  });
  it("include an HTML <img> alone", () => {
    expect(htmlImg('<img src="y.png" alt="Y" width="200">')).toEqual({ src: "y.png", alt: "Y", title: "" });
    expect(htmlImg("<img src='z.png'/>")?.src).toBe("z.png");
    expect(htmlImg("<div><img src=y.png></div>")).toBeNull();
    expect(htmlImg("<img alt=no-src>")).toBeNull();
  });
  it("load through the desk's image loader, a web one only when asked", async () => {
    const fetched: string[] = [];
    vi.stubGlobal("fetch", async (u: string) => {
      fetched.push(String(u));
      return new Response(new Blob([new Uint8Array([137, 80, 78, 71])], { type: "image/png" }));
    });
    URL.createObjectURL ??= () => "blob:x";
    const b = fakeBuffer('![pic](img/x.png)\n\n<img src="../y.png">\n\n![web](https://example.org/w.png)\n');
    const { el, root } = await mount(b);
    await vi.waitFor(() => expect(el.querySelectorAll(".mdImg img").length).toBe(2));
    expect(fetched.map((u) => decodeURIComponent(u.split("path=")[1]))).toEqual(["/home/me/proj/docs/img/x.png", "/home/me/proj/y.png"]);
    const load = el.querySelector(".mdImg button") as HTMLButtonElement;
    expect(load.textContent).toBe("Load image: web");
    load.click();
    await vi.waitFor(() => expect(el.querySelectorAll(".mdImg img").length).toBe(3));
    expect(b.dispatched).toEqual([]);
    root.unmount();
    vi.unstubAllGlobals();
  });
});
