// Opening files in editor windows, and the gateway's file API (dun-acp's
// own, /fs/; internal/acpgw/files.go). No CodeMirror here: the session
// tiles, the finder and the switcher use it before any editor loads. A
// file is on a host: the API is reached at /h/<host>/fs/ (hosts.ts), the
// desk's gateway relaying another host's.

import { fileKey, hostPath, wsURL } from "../hosts";
import * as store from "../store";
import * as wm from "../wm";
import { hooks } from "./state";
import { gwFetch } from "../net";

export type EditorWin = Extract<store.Win, { kind: "editor" }>;

export const basename = (p: string) => p.slice(p.lastIndexOf("/") + 1) || p;

/** p joined to dir unless it is absolute. */
export function absolute(p: string, dir: string): string {
  if (p.startsWith("/")) return p;
  return dir.replace(/\/+$/, "") + "/" + p.replace(/^\.\//, "");
}

// The line a file's editor goes to when it next shows it, by fileKey.
const lines = new Map<string, number>();

/** Asks for line in host's path: the next view of it moves there (gotoPending). */
export function lineAsked(host: string, path: string, line: number) {
  lines.set(fileKey(host, path), line);
}

export function takeLine(host: string, path: string): number | undefined {
  const k = fileKey(host, path);
  const l = lines.get(k);
  lines.delete(k);
  return l;
}

export function editorWins(st = store.get()): EditorWin[] {
  return Object.values(st.wins).filter((w): w is EditorWin => w.kind === "editor");
}

/**
 * Opens path on host in an editor window, at line if given. A file
 * already open is shown where it is. Otherwise it opens where how says,
 * or as a tab in the focused tile when that shows a file, or in the
 * nearest tile showing one, or in a new tile to the right.
 */
export function openFile(host: string, path: string, opts: { line?: number; how?: "new" | "tab" | "right" | "down" } = {}) {
  const st = store.get();
  if (opts.line) lineAsked(host, path, opts.line);
  const existing = editorWins(st).find((w) => w.host === host && w.path === path);
  if (existing && wm.leafOf(st.layout, existing.id)) {
    store.focusWin(existing.id);
    hooks.gotoLine?.(host, path);
    return;
  }
  // A window the conversation creates is a peek: Back closes it
  // (phone/actions.ts goBack); one already open is only shown.
  const win: EditorWin = existing ?? { id: wm.newId("e"), kind: "editor", host, path, peek: true };
  let l = st.layout;
  let how = st.phone ? "tab" : opts.how; // the phone opens everything as a tab (phone/)
  if (!how) {
    const isEditor = (leaf?: wm.Leaf) => !!leaf && st.wins[leaf.tabs[leaf.active]]?.kind === "editor";
    const shown = wm.leaves(l.root).find((leaf) => isEditor(leaf));
    if (isEditor(wm.findLeaf(l, l.focus))) how = "tab";
    else if (shown) {
      l = wm.focus(l, shown.id);
      how = "tab";
    } else how = "new";
  }
  store.set({ wins: { ...st.wins, [win.id]: win }, layout: store.placed({ layout: l, phone: st.phone }, win.id, how ?? "new") });
}

export type FilesWin = Extract<store.Win, { kind: "files" }>;

/**
 * Shows the files under root on host, at path: the files window already
 * on that root is shown (where it was, without a path), else a new one
 * opens at root as a tab of the focused tile (the phone opens everything
 * as a tab).
 */
export function openFiles(host: string, root: string, path?: string) {
  const st = store.get();
  const existing = Object.values(st.wins).find((w): w is FilesWin => w.kind === "files" && w.host === host && w.root === root);
  // A window the conversation creates is a peek: Back closes it
  // (phone/actions.ts goBack); one already open is only shown.
  const win: FilesWin = { ...(existing ?? { id: wm.newId("f"), kind: "files", host, root, peek: true }), path: path ?? existing?.path ?? root };
  const wins = { ...st.wins, [win.id]: win };
  if (existing && wm.leafOf(st.layout, existing.id)) {
    store.set({ wins });
    store.focusWin(existing.id);
    return;
  }
  store.set({ wins, layout: wm.open(st.layout, win.id, "tab") });
}

/** Moves a files window to another directory under its root. */
export function browse(id: string, path: string) {
  const st = store.get();
  const w = st.wins[id];
  if (w?.kind === "files") store.set({ wins: { ...st.wins, [id]: { ...w, path } } });
}

export interface DirEntry {
  name: string;
  dir: boolean;
  link?: boolean;
  size?: number;
}

export async function list(host: string, path: string): Promise<DirEntry[]> {
  return (await listing(host, path)).entries;
}

/** One file the working tree differs from HEAD in: its path from the repository's top, porcelain's two letters. */
export interface GitChange {
  path: string;
  status: string;
}

/**
 * The git state of a listed directory's repository (/fs/list's git
 * section): the branch ("" detached), the repository's top, the directory
 * from it ("" at the top), the upstream with the commits ahead and behind
 * it as last fetched, and the files changed against HEAD.
 */
export interface DirGit {
  branch: string;
  root: string;
  dir: string;
  upstream?: string;
  ahead?: number;
  behind?: number;
  changed: GitChange[];
  truncated?: boolean;
}

/** A directory's entries; with git, its repository's state too (none outside one). */
export async function listing(host: string, path: string, git = false): Promise<{ entries: DirEntry[]; git?: DirGit }> {
  const r = await call(host, `list?path=${encodeURIComponent(path)}${git ? "&git=1" : ""}`);
  if (!r.ok) throw await failure(r);
  const j = await r.json();
  return { entries: j.entries ?? [], git: j.git ? { ...j.git, dir: j.git.dir ?? "", changed: j.git.changed ?? [] } : undefined };
}

/** One line's last change: the commit (all zeros: not committed), its author and summary, the line's text. */
export interface BlameLine {
  line: number;
  commit: string;
  author: string;
  summary: string;
  text: string;
}

export async function blame(host: string, path: string): Promise<BlameLine[]> {
  const r = await call(host, `blame?path=${encodeURIComponent(path)}`);
  if (!r.ok) throw await failure(r);
  return (await r.json()).lines ?? [];
}

/** The file's unified diff against HEAD, the working tree's copy as the changed side ("" when equal). */
export async function diff(host: string, path: string): Promise<string> {
  const r = await call(host, `diff?path=${encodeURIComponent(path)}`);
  if (!r.ok) throw await failure(r);
  return (await r.json()).diff ?? "";
}

// ---- the file API

/** The file API's route on host: /h/<host>/fs/<route>. */
export function fsPath(host: string, route: string): string {
  return hostPath(host, "fs/" + route);
}

async function call(host: string, route: string, init?: RequestInit): Promise<Response> {
  const r = await gwFetch(fsPath(host, route), { credentials: "same-origin", ...init });
  if (r.status === 401) store.set({ authed: false });
  return r;
}

async function failure(r: Response): Promise<Error> {
  return new Error((await r.text()).trim() || `${r.status}`);
}

export interface FileText {
  content: string;
  version: string;
  exists: boolean;
  /** Outside the session's folders (elsewhere in the host user's home): read, not written. */
  readOnly?: boolean;
}

export async function readFile(host: string, path: string): Promise<FileText> {
  const r = await call(host, `file?path=${encodeURIComponent(path)}`);
  if (r.status === 404) return { content: "", version: "", exists: false };
  if (!r.ok) throw await failure(r);
  const j = await r.json();
  return { content: j.content, version: j.version, exists: true, readOnly: j.readOnly === true };
}

export type WriteResult = { ok: true; version: string } | { ok: false; conflict: FileText };

/** Writes path on host if the disk still has version ("" for a new file). */
export async function writeFile(host: string, path: string, content: string, version: string): Promise<WriteResult> {
  const r = await call(host, `file?path=${encodeURIComponent(path)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ content, version }),
  });
  if (r.status === 409) {
    const j = await r.json();
    return { ok: false, conflict: { content: j.content ?? "", version: j.version ?? "", exists: !!j.exists } };
  }
  if (!r.ok) throw await failure(r);
  return { ok: true, version: (await r.json()).version };
}

export async function roots(host: string): Promise<string[]> {
  const r = await call(host, "roots");
  if (!r.ok) throw await failure(r);
  return (await r.json()).roots ?? [];
}

export async function find(host: string, root: string): Promise<{ files: string[]; truncated: boolean }> {
  const r = await call(host, `find?root=${encodeURIComponent(root)}`);
  if (!r.ok) throw await failure(r);
  const j = await r.json();
  return { files: j.files ?? [], truncated: !!j.truncated };
}

/** host's /fs/ws, through the desk's gateway. */
export function filesURL(host: string, base = location.href): string {
  return wsURL(fsPath(host, "ws"), base);
}
