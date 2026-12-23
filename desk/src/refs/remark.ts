// A remark plugin (Markdown.tsx): the words of a message's prose and its
// inline code that scan.ts takes for a path or a loopback URL become link
// nodes marked data-ref, which Markdown.tsx draws as RefLink (text until
// the host answers yes). Links, code blocks, images and HTML are left as
// they are.

import { parseCand, splitText } from "./scan";

type Node = { type: string; value?: string; children?: Node[]; data?: any; url?: string };

const SKIP = new Set(["link", "linkReference", "image", "imageReference", "code", "html", "definition"]);

function refLink(raw: string, loose: boolean, child: Node): Node {
  return { type: "link", url: "#", children: [child], data: { hProperties: { "data-ref": raw, ...(loose ? { "data-loose": "1" } : {}) } } };
}

function walk(n: Node, bare: boolean) {
  if (!n.children) return;
  const out: Node[] = [];
  for (const c of n.children) {
    if (c.type === "text" && c.value) {
      const parts = splitText(c.value, bare);
      if (parts.length === 1 && typeof parts[0] === "string") {
        out.push(c);
        continue;
      }
      for (const p of parts) out.push(typeof p === "string" ? { type: "text", value: p } : refLink(p.raw, !!p.loose, { type: "text", value: p.raw }));
    } else if (c.type === "inlineCode" && c.value && parseCand(c.value.trim(), true)) {
      out.push(refLink(c.value.trim(), true, c));
    } else {
      if (!SKIP.has(c.type)) walk(c, bare);
      out.push(c);
    }
  }
  n.children = out;
}

/** The plugin; bare: a bare file name in prose is a candidate too (the Asks view's chats). */
export function remarkRefs(opts: { bare?: boolean } = {}) {
  return (tree: Node) => walk(tree, !!opts.bare);
}
