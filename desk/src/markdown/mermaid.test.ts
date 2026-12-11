import { describe, expect, it, vi } from "vitest";

// mermaid itself wants a browser; this stands in for it.
const m = vi.hoisted(() => ({
  initialize: vi.fn(),
  parse: vi.fn(async (t: string) => {
    if (t.includes("bad")) throw new Error("Parse error on line 2:\n...-->\n----^");
    return { diagramType: "flowchart" };
  }),
  render: vi.fn(async (id: string, t: string) => ({ svg: `<svg id="${id}">${t}</svg>` })),
}));
vi.mock("mermaid", () => ({ default: m }));

const { drawn, renderMermaid } = await import("./mermaid");

describe("renderMermaid", () => {
  it("loads mermaid strict, without HTML labels, and draws", async () => {
    const r = await renderMermaid("graph TD\nA-->B");
    expect(r).toEqual({ svg: '<svg id="dun-mermaid-1">graph TD\nA-->B</svg>' });
    expect(m.initialize).toHaveBeenCalledTimes(1);
    const cfg = m.initialize.mock.calls[0][0];
    expect(cfg).toMatchObject({ startOnLoad: false, securityLevel: "strict", htmlLabels: false, suppressErrorRendering: true, theme: "dark" });
    expect(cfg.secure).toEqual(expect.arrayContaining(["securityLevel", "htmlLabels", "suppressErrorRendering", "dompurifyConfig"]));
    expect(drawn("graph TD\nA-->B")).toContain("<svg");
  });

  it("says why a diagram did not parse, and draws nothing for it", async () => {
    m.render.mockClear();
    const r = await renderMermaid("graph TD\nbad -->");
    expect(r).toEqual({ error: "Parse error on line 2:" });
    expect(m.render).not.toHaveBeenCalled(); // no error picture
    expect(drawn("graph TD\nbad -->")).toBeNull();
  });

  it("draws one at a time, and a text once", async () => {
    m.render.mockClear();
    let busy = 0;
    let most = 0;
    m.render.mockImplementation(async (id: string, t: string) => {
      most = Math.max(most, ++busy);
      await new Promise((r) => setTimeout(r, 5));
      busy--;
      return { svg: `<svg id="${id}">${t}</svg>` };
    });
    await Promise.all(["graph 1", "graph 2", "graph 3"].map(renderMermaid));
    expect(most).toBe(1);
    await renderMermaid("graph 2");
    expect(m.render).toHaveBeenCalledTimes(3);
  });
});
