// The images a viewer pages through (docs/dun-acp.md, "Images"): those of
// one card or message, or every image in the session in log order. Only
// refs are gathered here, nothing is loaded: the viewer loads the one shown
// and its neighbours. Pure, so it can be tested.

import { linkTarget } from "../markdown/links";
import type { Item, ToolCall, ToolPart } from "../session";
import { dataURLImage, IMAGE_EXT, imagePaths, MAX_PATHS, refKey, type ImageRef } from "./ref";

/** An image in a set: where it is shown in the log (at: the item's index)
 *  and, for a path only guessed from a tool's text, quiet. */
export interface SetEntry {
  img: ImageRef;
  host: string;
  at: number;
  quiet?: boolean;
}

/** Names an entry: its place and its bytes. */
export const entryKey = (e: SetEntry) => e.at + "\0" + refKey(e.img, e.host);

/** The images a call's content holds (image blocks), and those its text
 *  output names by path (ref.ts imagePaths): the second are only guesses,
 *  shown quietly. */
export function toolImages(parts: ToolPart[]): { blocks: ImageRef[]; paths: ImageRef[] } {
  const blocks: ImageRef[] = [];
  const seen = new Set<string>();
  for (const p of parts) {
    if (p.type !== "image") continue;
    blocks.push(p.img);
    if (p.img.kind === "path") seen.add(p.img.path);
  }
  const paths: ImageRef[] = [];
  for (const p of parts) {
    if (p.type !== "text") continue;
    for (const f of imagePaths(p.text)) {
      if (!seen.has(f) && paths.length < MAX_PATHS) {
        seen.add(f);
        paths.push({ kind: "path", path: f });
      }
    }
  }
  return { blocks, paths };
}

// ![alt](src "title") and [text](url): what Markdown.tsx shows as an image
// (Img) or with a preview beside it (Link). Code is not read.
const MD_LINK = /(!?)\[([^\]\n]*)\]\(\s*(?:<([^>\n]*)>|([^)\s]+))(?:\s+(?:"[^"\n]*"|'[^'\n]*'))?\s*\)/g;
const CODE = /```[\s\S]*?(?:```|$)|~~~[\s\S]*?(?:~~~|$)|`[^`\n]*`/g;

/** The images a Markdown message shows, in order, as Markdown.tsx does. */
export function markdownImages(text: string, cwd: string): ImageRef[] {
  if (!text.includes("](")) return [];
  const out: ImageRef[] = [];
  for (const m of text.replace(CODE, "").matchAll(MD_LINK)) {
    const src = m[3] ?? m[4] ?? "";
    const alt = m[2] || undefined;
    if (m[1]) {
      const data = dataURLImage(src);
      if (data) {
        out.push({ ...data, name: alt });
        continue;
      }
      const t = linkTarget(src, cwd);
      if (t?.kind === "web" && /^https?:/i.test(t.href)) out.push({ kind: "url", url: t.href, name: alt });
      else if (t?.kind === "file" && IMAGE_EXT.test(t.path)) out.push({ kind: "path", path: t.path, name: alt });
    } else if (/^https?:/i.test(src) && IMAGE_EXT.test(src.replace(/[?#].*$/, ""))) {
      out.push({ kind: "url", url: src }); // a link to a web image: its preview
    }
  }
  return out;
}

const cache = new WeakMap<object, SetEntry[]>();

/** The images one item of the log shows, in the order they are drawn. */
export function itemImages(it: Item, t: ToolCall | undefined, cwd: string, host: string, at: number): SetEntry[] {
  const owner: object | undefined = it.kind === "tool" ? t : it;
  if (!owner) return [];
  const hit = cache.get(owner);
  if (hit && hit[0]?.at === at && hit[0]?.host === host) return hit;
  const out: SetEntry[] = [];
  const add = (img: ImageRef, quiet?: boolean) => out.push(quiet ? { img, host, at, quiet } : { img, host, at });
  if (it.kind === "agent") {
    for (const r of markdownImages(it.text, cwd)) add(r);
    for (const r of it.images ?? []) add(r);
  } else if (it.kind === "user") {
    for (const r of it.images ?? []) add(r);
  } else if (it.kind === "tool" && t) {
    const { blocks, paths } = toolImages(t.content);
    for (const r of blocks) add(r);
    for (const r of paths) add(r, true);
  }
  cache.set(owner, out);
  return out;
}

/** Every image in a session, in log order: rendered or not. */
export function sessionImages(s: { items: Item[]; tools: Record<string, ToolCall>; cwd: string; workspace: string }): SetEntry[] {
  const out: SetEntry[] = [];
  s.items.forEach((it, i) => {
    for (const e of itemImages(it, it.kind === "tool" ? s.tools[it.id] : undefined, s.cwd, s.workspace, i)) out.push(e);
  });
  return out;
}

/** Where img (shown at item at, or anywhere when at is undefined) is in a set; -1 if not. */
export function findIn(set: SetEntry[], img: ImageRef, host: string, at?: number): number {
  const k = refKey(img, host);
  let i = set.findIndex((e) => (at === undefined || e.at === at) && refKey(e.img, e.host) === k);
  if (i < 0 && at !== undefined) i = set.findIndex((e) => refKey(e.img, e.host) === k);
  return i;
}

/** An index moved within n images: no wrap at the ends. */
export function clampIndex(i: number, n: number): number {
  return n <= 0 ? 0 : Math.max(0, Math.min(n - 1, i));
}

export type Nav = "prev" | "next" | "first" | "last";
export function navigate(i: number, n: number, how: Nav): number {
  switch (how) {
    case "prev":
      return clampIndex(i - 1, n);
    case "next":
      return clampIndex(i + 1, n);
    case "first":
      return 0;
    case "last":
      return clampIndex(n - 1, n);
  }
}

/** The index of what from's index i shows, in another set; fallback when it is not there. */
export function rescope(from: SetEntry[], i: number, to: SetEntry[], fallback = 0): number {
  const e = from[i];
  if (!e) return clampIndex(fallback, to.length);
  const j = findIn(to, e.img, e.host, e.at); // the same place, else the same image
  return j >= 0 ? j : clampIndex(fallback, to.length);
}

/** The neighbours to load ahead: ±1, inside the set. */
export function neighbours(i: number, n: number): number[] {
  return [i - 1, i + 1].filter((j) => j >= 0 && j < n);
}

// The viewer's modes: one image; picking the second of a comparison from
// the filmstrip; two side by side (or one over the other).
export type CompareView = "side" | "slider" | "onion";
export type Mode = { kind: "view" } | { kind: "pick" } | { kind: "compare"; a: number; b: number; view: CompareView };

/** Picks b against the image shown (a); picking a itself does nothing. */
export function pick(m: Mode, cur: number, b: number, n: number): Mode {
  if (m.kind !== "pick" || b === cur || b < 0 || b >= n) return m;
  return { kind: "compare", a: cur, b, view: "side" };
}

/** Esc and Back: a comparison or a pick returns to the one image; else null (close). */
export function back(m: Mode): Mode | null {
  return m.kind === "view" ? null : { kind: "view" };
}

/** The grid's columns for n images (1 is no grid): 2 for 2 to 4, 3 past that. */
export function gridCols(n: number, phone = false): number {
  if (n < 2) return 1;
  if (phone) return 2;
  return n <= 4 ? 2 : 3;
}
