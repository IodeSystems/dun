// The files window's pure parts (FilesTile.tsx).

import type { DirEntry } from "../editor/open";

/** Folders first, then files, each by name as people sort them. */
export function sortEntries(es: DirEntry[]): DirEntry[] {
  return [...es].sort((a, b) => (a.dir !== b.dir ? (a.dir ? -1 : 1) : a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" })));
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
