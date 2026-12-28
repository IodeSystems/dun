// @vitest-environment happy-dom
// A file:line link to a file open in a tab not yet drawn: the line waits
// for the view, which scrolls to it (Carl 2026-12-28: "unsupervised.go:361"
// opened the file at its top).

import { EditorView } from "@codemirror/view";
import { describe, expect, it, vi } from "vitest";

vi.mock("./open", async (orig) => ({
  ...(await orig<object>()),
  readFile: async () => ({ content: Array.from({ length: 400 }, (_, i) => "line " + (i + 1)).join("\n"), version: "1", exists: true }),
}));

import { Buffer } from "./buffers";
import { lineAsked, takeLine } from "./open";

describe("gotoPending", () => {
  it("keeps the line until a view shows the text, then moves there", async () => {
    const b = new Buffer("laptop", "/w/unsupervised.go");
    await b.loaded;
    lineAsked("laptop", "/w/unsupervised.go", 361);
    b.gotoPending(); // no view yet: a tab not drawn
    expect(b.state!.selection.main.head).toBe(0);
    const host = document.createElement("div");
    document.body.append(host);
    b.view = new EditorView({ state: b.state!, parent: host, dispatchTransactions: (trs, v) => (v.update(trs), b.updated(trs)) });
    b.gotoPending(); // the view's mount
    expect(b.state!.doc.lineAt(b.state!.selection.main.head).number).toBe(361);
    expect(takeLine("laptop", "/w/unsupervised.go")).toBeUndefined();
    b.view.destroy();
  });
});
