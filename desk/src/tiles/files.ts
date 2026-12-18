// The files window's pure parts (FilesTile.tsx).

import { score } from "../editor/fuzzy";
import type { BlameLine, DirEntry, DirGit } from "../editor/open";
import type { Row as DiffRow } from "../tools/diff";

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

// ---- git (the listing's git section, /fs/blame, /fs/diff)

/** How a changed file shows: one letter, its kind (the colour), and its words. */
export interface GitSignal {
  mark: string;
  kind: "staged" | "changed" | "new" | "conflict";
  title: string;
}

const verb: Record<string, string> = { M: "modified", A: "added", D: "deleted", R: "renamed", C: "copied", T: "type changed" };

/**
 * A porcelain status (X: the index against HEAD, Y: the working tree
 * against the index) as the browser shows it: "??" untracked; U on either
 * side, or AA/DD, a merge conflict; nothing left in the working tree all
 * staged; else changed, part staged when the index differs too.
 */
export function gitSignal(status: string): GitSignal {
  const x = status[0] ?? " ";
  const y = status[1] ?? " ";
  if (status === "??") return { mark: "?", kind: "new", title: "untracked" };
  if (x === "U" || y === "U" || status === "AA" || status === "DD") return { mark: "!", kind: "conflict", title: "merge conflict" };
  if (y === " ") return { mark: x, kind: "staged", title: `${verb[x] ?? x}, staged` };
  const what = verb[y] ?? y;
  return { mark: y, kind: "changed", title: x === " " ? `${what}, not staged` : `${what}, part staged (${verb[x] ?? x})` };
}

const weight: Record<GitSignal["kind"], number> = { conflict: 3, changed: 2, staged: 1, new: 0 };

/**
 * The signals for the browsed directory's own entries, by name: a file
 * its status; a folder a dot coloured as the most pressing change under
 * it. Changes outside the directory are not its entries'.
 */
export function gitMarks(git: DirGit): Map<string, GitSignal> {
  const out = new Map<string, GitSignal>();
  const under = new Map<string, { kind: GitSignal["kind"]; n: number }>();
  const pre = git.dir ? git.dir.replace(/\/+$/, "") + "/" : "";
  for (const c of git.changed) {
    if (!c.path.startsWith(pre)) continue;
    const rel = c.path.slice(pre.length);
    const cut = rel.indexOf("/");
    const sig = gitSignal(c.status);
    if (cut < 0) {
      out.set(rel, sig);
      continue;
    }
    const name = rel.slice(0, cut);
    const u = under.get(name);
    if (!u) under.set(name, { kind: sig.kind, n: 1 });
    else {
      u.n++;
      if (weight[sig.kind] > weight[u.kind]) u.kind = sig.kind;
    }
  }
  for (const [name, u] of under) out.set(name, { mark: "•", kind: u.kind, title: `${u.n} changed inside` });
  return out;
}

/** The branch line: the branch (or "detached"), then ↑ ahead and ↓ behind its upstream when not even. */
export function branchLine(git: DirGit): string {
  let s = git.branch || "detached";
  if (git.ahead) s += ` ↑${git.ahead}`;
  if (git.behind) s += ` ↓${git.behind}`;
  return s;
}

/** The branch line's words, for its title. */
export function branchTitle(git: DirGit): string {
  const b = git.branch ? `On ${git.branch}` : "HEAD detached";
  if (!git.upstream) return `${b}, no upstream`;
  const ab = [git.ahead ? `${git.ahead} ahead of` : "", git.behind ? `${git.behind} behind` : ""].filter(Boolean).join(" and ");
  return `${b}, ${ab || "even with"} ${git.upstream} as last fetched`;
}

/**
 * A unified diff as the tool calls' rows (tools/diff.ts): each hunk a gap
 * row naming where it starts, then its lines numbered on their side. The
 * headers before the first hunk are dropped.
 */
export function diffRows(diff: string): DiffRow[] {
  const rows: DiffRow[] = [];
  let o = 0;
  let n = 0;
  let inHunk = false;
  for (const line of diff.split("\n")) {
    const h = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@ ?(.*)$/.exec(line);
    if (h) {
      o = +h[1];
      n = +h[2];
      inHunk = true;
      rows.push({ kind: "gap", text: `line ${n}` + (h[3] ? ` ${h[3]}` : "") });
      continue;
    }
    if (!inHunk) continue;
    if (line.startsWith("+")) rows.push({ kind: "+", text: line.slice(1), newNo: n++ });
    else if (line.startsWith("-")) rows.push({ kind: "-", text: line.slice(1), oldNo: o++ });
    else if (line.startsWith(" ")) rows.push({ kind: " ", text: line.slice(1), oldNo: o++, newNo: n++ });
    else if (line.startsWith("diff ")) inHunk = false;
  }
  return rows;
}

/** A blame line with whether it starts a run of lines from the same commit (the run shows its commit once). */
export function blameRuns(lines: BlameLine[]): (BlameLine & { first: boolean })[] {
  return lines.map((l, i) => ({ ...l, first: i === 0 || lines[i - 1].commit !== l.commit }));
}

/** Whether a blame line's commit is git's all-zero hash: not committed yet. */
export const uncommitted = (commit: string) => /^0+$/.test(commit);
