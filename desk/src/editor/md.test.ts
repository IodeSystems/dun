// The desk's editor opens a markdown file rendered: one CodeMirror document
// whose source stays markdown, rendered mode a decoration layer over it.
// Headless: the gateway's file API is stubbed, the decoration layer is read
// off the buffer's EditorState without a view.

import { describe, expect, it } from "vitest";
import type { DecorationSet } from "@codemirror/view";
import type { EditorState } from "@codemirror/state";
import { isMarkdown, markdownField } from "./markdown";

// buffers.ts pulls the store chain in, which wants a browser: a stand-in for
// location, and for the /fs/ws socket it opens per host, are enough.
(globalThis as any).location ??= { host: "test", href: "http://test/", protocol: "http:", origin: "http://test" };
(globalThis as any).localStorage ??= { getItem: () => null, setItem: () => {}, removeItem: () => {} };
(globalThis as any).WebSocket ??= class {
  static OPEN = 1;
  readyState = 0;
  onopen: any = null;
  onmessage: any = null;
  onclose: any = null;
  constructor(_url: string) {}
  send(_data: string) {}
  close() {}
};
const files: Record<string, { content: string; version: string }> = {
  "/ws/notes.md": { content: "# T\n**bold**", version: "v1" },
  "/ws/main.go": { content: "package main\n", version: "v2" },
};
globalThis.fetch = (async (url: any, init?: any) => {
  const u = new URL(String(url), "http://test/");
  const f = files[u.searchParams.get("path") ?? ""];
  if (!f || init?.method === "PUT") throw new Error(`unexpected ${init?.method ?? "GET"} ${url}`);
  return new Response(JSON.stringify({ ...f, exists: true }), { status: 200, headers: { "Content-Type": "application/json" } });
}) as any;

const { Buffer } = await import("./buffers");

/** The buffer's decoration set, or null when rendered mode is off. */
function decoOf(st: EditorState): DecorationSet | null {
  try {
    return st.field(markdownField) ?? null;
  } catch {
    return null; // rendered mode is off: the field is not in the state
  }
}

/** What the decoration layer does to text: markers it hides, and the
 * elements it styles (each with the class its decoration carries). */
function spans(doc: string, set: DecorationSet | null) {
  const hidden: string[] = [];
  const styled: { text: string; cls: string }[] = [];
  set?.between(0, Infinity, (from, to, value) => {
    const cls = (value as any).spec?.class as string | undefined;
    const text = doc.slice(from, to);
    if (cls) styled.push({ text, cls });
    else hidden.push(text);
  });
  return { hidden, styled };
}

describe("a markdown file opens rendered", () => {
  it("opens a .md file rendered: markers hidden, elements styled", async () => {
    expect(isMarkdown("notes.md")).toBe(true);
    expect(isMarkdown("NOTES.MD")).toBe(true); // case-insensitive
    expect(isMarkdown("docs/guide.markdown")).toBe(true);
    expect(isMarkdown("main.go")).toBe(false);
    expect(isMarkdown("md.md/file.txt")).toBe(false); // the extension ends the path

    const b = new Buffer("h", "/ws/notes.md");
    await b.loaded;
    expect(b.state).not.toBeNull();
    expect(b.state!.doc.toString()).toBe("# T\n**bold**"); // the source stays markdown
    expect(b.mode()).toBe("rendered");
    const { hidden, styled } = spans("# T\n**bold**", decoOf(b.state!));
    expect(hidden).toEqual(["# ", "**", "**"]); // the syntax markers are hidden
    expect(styled).toEqual([
      { text: "T", cls: expect.stringContaining("cm-md-heading") },
      { text: "bold", cls: expect.stringContaining("cm-md-bold") },
    ]);
  });

  it("holds the mode through the load: a switch before the file arrives is honoured", async () => {
    const b = new Buffer("h", "/ws/notes.md");
    b.setMode("raw"); // before load(): there is no state yet, only the mode moves
    await b.loaded;
    expect(b.mode()).toBe("raw");
    expect(decoOf(b.state!)).toBe(null); // the decoration layer keys on the mode, not the path
    b.setMode("rendered");
    expect(b.mode()).toBe("rendered");
    expect(decoOf(b.state!)).not.toBeNull();
  });

  it("leaves a non-markdown file as today's editor, with no mode", async () => {
    const b = new Buffer("h", "/ws/main.go");
    await b.loaded;
    expect(b.state!.doc.toString()).toBe("package main\n");
    expect(b.mode()).toBe("raw");
    expect(decoOf(b.state!)).toBe(null); // no decoration layer
    b.setMode("rendered"); // offers no mode: the switch does nothing
    expect(b.mode()).toBe("raw");
    expect(b.state!.doc.toString()).toBe("package main\n");
  });
});

describe("an edit survives the switch to raw", () => {
  it("keeps the edit and the markdown source through rendered → raw → rendered", async () => {
    const b = new Buffer("h", "/ws/notes.md");
    await b.loaded;
    // An edit in the rendered mode, inside the bold run.
    b.dispatch({ changes: { from: 6, to: 10, insert: "BOLD" } });
    expect(b.dirty).toBe(true);

    b.setMode("raw");
    expect(b.mode()).toBe("raw");
    expect(b.state!.doc.toString()).toBe("# T\n**BOLD**"); // unchanged: the edit shows as markdown source
    expect(decoOf(b.state!)).toBe(null); // no decorations hiding it
    expect(b.dirty).toBe(true);

    b.setMode("rendered");
    expect(b.mode()).toBe("rendered");
    expect(b.state!.doc.toString()).toBe("# T\n**BOLD**");
    const { hidden, styled } = spans("# T\n**BOLD**", decoOf(b.state!));
    expect(hidden).toEqual(["# ", "**", "**"]);
    expect(styled).toEqual([
      { text: "T", cls: expect.stringContaining("cm-md-heading") },
      { text: "BOLD", cls: expect.stringContaining("cm-md-bold") },
    ]);
    expect(b.dirty).toBe(true); // the switch did not clean the buffer
  });
});