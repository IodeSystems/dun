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

  it("strips href and xlink:href from a rendered diagram, keeping the node, and returns the stripped SVG from drawn()", async () => {
    const text = 'graph TD\n  s1["Wait"]\n  click s1 href "https://example.com/x"\n  s2["Release"]\n  click s2 href "/plans/p1?step=s2"';
    const rendered =
      '<svg id="dun-mermaid-test" xmlns="http://www.w3.org/2000/svg">' +
      '<g class="node default" id="flowchart-s1-1"><a href="https://example.com/x" target="_blank"><g id="flowchart-s1-1"><text>Wait</text></g></a></g>' +
      `<g class="node default" id="flowchart-s2-2"><a xlink:href='/plans/p1?step=s2' target="_blank"><g id="flowchart-s2-2"><text>Release</text></g></a></g>` +
      "</svg>";
    m.render.mockImplementationOnce(async () => ({ svg: rendered }));
    const r = await renderMermaid(text);
    expect("svg" in r).toBe(true);
    if (!("svg" in r)) return;
    expect(r.svg).not.toContain("href");
    expect(r.svg).not.toContain("xlink:href");
    expect(r.svg).not.toContain("example.com");
    expect(r.svg).not.toContain("/plans/p1");
    expect(r.svg).toContain('id="flowchart-s1-1"');
    expect(r.svg).toContain("<text>Wait</text>");
    expect(r.svg).toContain('id="flowchart-s2-2"');
    expect(r.svg).toContain("<text>Release</text>");
    expect(drawn(text)).toBe(r.svg);
  });

  it("leaves a diagram with no anchor byte-for-byte unchanged", async () => {
    const rendered =
      '<svg id="dun-mermaid-test" xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" style="max-width: 200px;">' +
      '<defs><marker id="arrowhead" orient="auto"><path d="M0,0 L10,5 L0,10 z"/></marker></defs>' +
      '<g class="node default" id="flowchart-A-4"><rect x="0" y="0" width="60" height="40"/><text>A</text></g>' +
      '<path marker-end="url(#arrowhead)"/><use href="#arrowhead"/>' +
      "</svg>";
    // A fresh text: "graph TD\nA-->B" is already cached by the first test.
    const fresh = "graph TD\nA-->B\n";
    m.render.mockImplementationOnce(async () => ({ svg: rendered }));
    const r = await renderMermaid(fresh);
    expect(r).toEqual({ svg: rendered });
    expect(drawn(fresh)).toBe(rendered);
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
