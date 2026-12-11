// The files window's pure parts (FilesTile.tsx).

import { score } from "../editor/fuzzy";
import type { DirEntry } from "../editor/open";

const byName = (a: string, b: string) => a.localeCompare(b, undefined, { numeric: true, sensitivity: "base" });

/** Folders first, then files, each by name as people sort them. */
export function sortEntries(es: DirEntry[]): DirEntry[] {
  return [...es].sort((a, b) => (a.dir !== b.dir ? (a.dir ? -1 : 1) : byName(a.name, b.name)));
}

/** The steps from root down to path, each with the path it goes to. */
export function crumbs(root: string, path: string): { name: string; path: string }[] {
  const r = root.replace(/\/+$/, "") || "/";
  const out = [{ name: r.slice(r.lastIndexOf("/") + 1) || "/", path: r }];
  if (path === r || !path.startsWith(r === "/" ? "/" : r + "/")) return out;
  let at = r === "/" ? "" : r;
  for (const part of path.slice(at.length + 1).split("/").filter(Boolean)) {
    at += "/" + part;
    out.push({ name: part, path: at });
  }
  return out;
}

/**
 * The files window's filter ("/"): the entries whose names match q
 * fuzzily (editor/fuzzy.ts), best first; among equals folders first, then
 * by name. An empty q keeps them all, in their order.
 */
export function filterEntries(q: string, es: DirEntry[]): DirEntry[] {
  if (!q.trim()) return es;
  const scored: [number, DirEntry][] = [];
  for (const e of es) {
    const s = score(q, e.name);
    if (s !== null) scored.push([s, e]);
  }
  scored.sort((a, b) => b[0] - a[0] || (a[1].dir !== b[1].dir ? (a[1].dir ? -1 : 1) : byName(a[1].name, b[1].name)));
  return scored.map((x) => x[1]);
}

/**
 * Everything under a root for searching everywhere, from /fs/find's files
 * (paths relative to the root): the files and every folder above them, a
 * folder with a trailing "/".
 */
export function treeEntries(files: string[]): string[] {
  const dirs = new Set<string>();
  for (const f of files) for (let i = f.indexOf("/"); i > 0; i = f.indexOf("/", i + 1)) dirs.add(f.slice(0, i + 1));
  return [...dirs, ...files];
}

/**
 * Searching everywhere: the best limit of treeEntries for q, best first,
 * as the finder ranks (a folder scored on its name, without the "/").
 */
export function searchTree(q: string, entries: string[], limit = 200): string[] {
  if (!q.trim()) return [];
  const scored: [number, string][] = [];
  for (const e of entries) {
    const s = score(q, e.endsWith("/") ? e.slice(0, -1) : e);
    if (s !== null) scored.push([s, e]);
  }
  scored.sort((a, b) => b[0] - a[0] || byName(a[1], b[1]));
  return scored.slice(0, limit).map((x) => x[1]);
}
