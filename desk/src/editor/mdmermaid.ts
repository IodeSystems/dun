// A ```mermaid block in a markdown file shown as it reads (RenderedMd.tsx):
// its diagram, drawn as the conversation draws one (markdown/mermaid.ts:
// strict, sanitised, cached), and its source a click away, edited in place;
// the diagram follows the source. Other code blocks are as Milkdown shows
// them.

import { $view } from "@milkdown/kit/utils";
import { codeBlockSchema } from "@milkdown/kit/preset/commonmark";
import { drawn, renderMermaid } from "../markdown/mermaid";

export function mermaidView() {
  return $view(codeBlockSchema.node, () => (node) => {
    const lang = () => String(node.attrs.language ?? "").toLowerCase();
    const pre = document.createElement("pre");
    const code = document.createElement("code");
    pre.append(code);
    if (lang() !== "mermaid") {
      if (node.attrs.language) pre.dataset.language = node.attrs.language;
      return {
        dom: pre,
        contentDOM: code,
        update: (n) => n.type === node.type && String(n.attrs.language ?? "").toLowerCase() !== "mermaid" && ((node = n), true),
      };
    }
    const dom = document.createElement("div");
    dom.className = "mdMermaid";
    const bar = document.createElement("div");
    bar.className = "mdMermaidBar small";
    bar.contentEditable = "false";
    const note = document.createElement("span");
    note.className = "muted";
    const toggle = Object.assign(document.createElement("button"), { className: "tbtn", type: "button" });
    bar.append(Object.assign(document.createElement("span"), { className: "mono muted", textContent: "mermaid" }), note, toggle);
    const svg = document.createElement("div");
    svg.className = "mdSvg";
    svg.contentEditable = "false";
    svg.setAttribute("role", "img");
    svg.setAttribute("aria-label", "Diagram");
    dom.append(bar, svg, pre);

    let source = false;
    const setSource = (v: boolean) => {
      source = v;
      dom.classList.toggle("source", v);
      toggle.textContent = v ? "Diagram" : "Source";
    };
    toggle.onmousedown = (e) => e.preventDefault();
    toggle.onclick = () => setSource(!source);

    let drawing = 0;
    let text = "";
    const draw = (t: string) => {
      if (t === text) return;
      text = t;
      const n = ++drawing;
      const hit = drawn(t);
      // mermaid's output, sanitised by it under securityLevel "strict"
      if (hit !== null) svg.innerHTML = hit;
      else svg.classList.add("stale");
      void renderMermaid(t).then((r) => {
        if (n !== drawing) return;
        svg.classList.remove("stale");
        if ("svg" in r) {
          svg.innerHTML = r.svg;
          note.textContent = "";
        } else {
          note.textContent = "diagram didn't parse";
          note.title = r.error;
          if (!svg.innerHTML) setSource(true); // nothing to show: its source
        }
      });
    };
    setSource(false);
    draw(node.textContent);
    return {
      dom,
      contentDOM: code,
      update: (n) => {
        if (n.type !== node.type || String(n.attrs.language ?? "").toLowerCase() !== "mermaid") return false;
        node = n;
        draw(n.textContent);
        return true;
      },
      ignoreMutation: (m) => !code.contains(m.target as Node),
      stopEvent: (e) => bar.contains(e.target as Node),
    };
  });
}
