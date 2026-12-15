// @vitest-environment happy-dom
// A ```mermaid block in a markdown file shown as it reads (mdmermaid.ts):
// its diagram, its source a click away, the diagram following an edit.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { EditorState, type TransactionSpec } from "@codemirror/state";
import { editorViewCtx, type Editor } from "@milkdown/kit/core";
import { describe, expect, it, vi } from "vitest";
import type { Buffer } from "./buffers";

const drawnFor: string[] = [];
vi.mock("../markdown/mermaid", () => ({
  drawn: () => null,
  renderMermaid: async (t: string) => {
    drawnFor.push(t);
    return t.includes("bad") ? { error: "parse error" } : { svg: `<svg data-src="${t.length}"></svg>` };
  },
}));
const { default: RenderedMd } = await import("./RenderedMd");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

describe("a mermaid block", () => {
  it("shows its diagram, its source on a click, and follows an edit", async () => {
    const text = "# D\n\n```mermaid\ngraph TD; A-->B\n```\n\n```go\nx := 1\n```\n";
    const b = {
      host: "box",
      path: "/p/README.md",
      readOnly: false,
      state: EditorState.create({ doc: text }),
      dispatched: [] as TransactionSpec[],
      dispatch(spec: TransactionSpec) {
        b.dispatched.push(spec);
        b.state = b.state.update(spec).state;
      },
    };
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    let editor: Editor | undefined;
    await act(async () => root.render(<RenderedMd b={b as unknown as Buffer} focused={false} onEditor={(e) => (editor = e)} />));
    await vi.waitFor(() => expect(el.querySelector(".mdMermaid .mdSvg svg")).not.toBeNull());
    const block = el.querySelector(".mdMermaid")!;
    expect(block.classList.contains("source")).toBe(false);
    expect(drawnFor).toEqual(["graph TD; A-->B"]);
    expect(el.querySelector('pre[data-language="go"]')).not.toBeNull(); // another block, as it was
    (block.querySelector(".mdMermaidBar button") as HTMLButtonElement).click();
    expect(block.classList.contains("source")).toBe(true);
    expect(b.dispatched).toEqual([]);

    // An edit in its source: drawn again, and in the file.
    const view = editor!.action((ctx) => ctx.get(editorViewCtx));
    let at = -1;
    view.state.doc.descendants((n: any, pos: number) => {
      if (n.type.name === "code_block" && n.attrs.language === "mermaid") at = pos + 1 + n.textContent.length;
    });
    view.dispatch(view.state.tr.insertText("; B-->C", at));
    await vi.waitFor(() => expect(drawnFor.at(-1)).toBe("graph TD; A-->B; B-->C"));
    await vi.waitFor(() => expect(b.state.doc.toString()).toContain("graph TD; A-->B; B-->C\n```"));
    root.unmount();
  });
});
