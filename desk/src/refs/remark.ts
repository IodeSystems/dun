// A remark plugin (Markdown.tsx): the words of a message's prose and its
// inline code that scan.ts takes for a path or a loopback URL become link
// nodes marked data-ref, which Markdown.tsx draws as RefLink (text until
// the host answers yes). A word or inline code that names an ask or a step
// (address.ts proseAddress: ya3, ask:pa67, 20261217-150405#3) becomes a
// link node marked data-addr, which Markdown.tsx draws as AddrLink. Links,
// code blocks, images and HTML are left as they are.

import { proseAddress } from "../address";
import { parseCand, splitText, trim } from "./scan";

type Node = { type: string; value?: string; children?: Node[]; data?: any; url?: string };

const SKIP = new Set(["link", "linkReference", "image", "imageReference", "code", "html", "definition"]);

function refLink(raw: string, loose: boolean, child: Node): Node {
  return { type: "link", url: "#", children: [child], data: { hProperties: { "data-ref": raw, ...(loose ? { "data-loose": "1" } : {}) } } };
}

function addrLink(raw: string, child: Node): Node {
  return { type: "link", url: "#", children: [child], data: { hProperties: { "data-addr": raw } } };
}

/** A run of prose with its ask and step addresses made links. */
function addrs(value: string): Node[] {
  const out: Node[] = [];
  let last = 0;
  for (const m of value.matchAll(/\S+/g)) {
    const core = trim(m[0]);
    if (!proseAddress(core)) continue;
    const at = m.index! + m[0].indexOf(core);
    if (at > last) out.push({ type: "text", value: value.slice(last, at) });
    out.push(addrLink(core, { type: "text", value: core }));
    last = at + core.length;
  }
  if (last === 0) return [{ type: "text", value }];
  if (last < value.length) out.push({ type: "text", value: value.slice(last) });
  return out;
}

function walk(n: Node) {
  if (!n.children) return;
  const out: Node[] = [];
  for (const c of n.children) {
    if (c.type === "text" && c.value) {
      const parts = splitText(c.value);
      if (parts.length === 1 && typeof parts[0] === "string" && addrs(c.value).length === 1) {
        out.push(c);
        continue;
      }
      for (const p of parts) {
        if (typeof p === "string") out.push(...addrs(p));
        else out.push(refLink(p.raw, false, { type: "text", value: p.raw }));
      }
    } else if (c.type === "inlineCode" && c.value && proseAddress(c.value.trim())) {
      out.push(addrLink(c.value.trim(), c));
    } else if (c.type === "inlineCode" && c.value && parseCand(c.value.trim(), true)) {
      out.push(refLink(c.value.trim(), true, c));
    } else {
      if (!SKIP.has(c.type)) walk(c);
      out.push(c);
    }
  }
  n.children = out;
}

/** The plugin. */
export function remarkRefs() {
  return (tree: Node) => walk(tree);
}
