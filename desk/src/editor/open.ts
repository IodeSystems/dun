// Opening files in editor windows, and the gateway's file API (dun-acp's
// own, /fs/; internal/acpgw/files.go). No CodeMirror here: the session
// tiles, the finder and the switcher use it before any editor loads.

import * as store from "../store";
import * as wm from "../wm";
import { hooks } from "./state";

export type EditorWin = Extract<store.Win, { kind: "editor" }>;

export const basename = (p: string) => p.slice(p.lastIndexOf("/") + 1) || p;

/** p joined to dir unless it is absolute. */
export function absolute(p: string, dir: string): string {
  if (p.startsWith("/")) return p;
  return dir.replace(/\/+$/, "") + "/" + p.replace(/^\.\//, "");
}

// The line a file's editor goes to when it next shows it.
const lines = new Map<string, number>();

export function takeLine(path: string): number | undefined {
  const l = lines.get(path);
  lines.delete(path);
  return l;
}

export function editorWins(st = store.get()): EditorWin[] {
  return Object.values(st.wins).filter((w): w is EditorWin => w.kind === "editor");
}

/**
 * Opens path in an editor window, at line if given. A file already open
 * is shown where it is. Otherwise it opens where how says, or as a tab in
 * the focused tile when that shows a file, or in the nearest tile showing
 * one, or in a new tile to the right.
 */
export function openFile(path: string, opts: { line?: number; how?: "tab" | "right" | "down" } = {}) {
  const st = store.get();
  if (opts.line) lines.set(path, opts.line);
  const existing = editorWins(st).find((w) => w.path === path);
  if (existing && wm.leafOf(st.layout, existing.id)) {
    store.focusWin(existing.id);
    hooks.gotoLine?.(path);
    return;
  }
  const win: EditorWin = existing ?? { id: wm.newId("e"), kind: "editor", host: st.host, path };
  let l = st.layout;
  let how = st.phone ? "tab" : opts.how; // the phone opens everything as a tab (phone/)
  if (!how) {
    const isEditor = (leaf?: wm.Leaf) => !!leaf && st.wins[leaf.tabs[leaf.active]]?.kind === "editor";
    const shown = wm.leaves(l.root).find((leaf) => isEditor(leaf));
    if (isEditor(wm.findLeaf(l, l.focus))) how = "tab";
    else if (shown) {
      l = wm.focus(l, shown.id);
      how = "tab";
    } else how = "right";
  }
  store.set({ wins: { ...st.wins, [win.id]: win }, layout: wm.open(l, win.id, how) });
}

export type FilesWin = Extract<store.Win, { kind: "files" }>;

/**
 * Shows the files under root, at path: the files window already on that
 * root is shown (where it was, without a path), else a new one opens at
 * root as a tab of the focused tile (the phone opens everything as a tab).
 */
export function openFiles(root: string, path?: string) {
  const st = store.get();
  const existing = Object.values(st.wins).find((w): w is FilesWin => w.kind === "files" && w.root === root);
  const win: FilesWin = { ...(existing ?? { id: wm.newId("f"), kind: "files", host: st.host, root }), path: path ?? existing?.path ?? root };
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

export async function list(path: string): Promise<DirEntry[]> {
  const r = await call(`/fs/list?path=${encodeURIComponent(path)}`);
  if (!r.ok) throw await failure(r);
  return (await r.json()).entries ?? [];
}

// ---- the file API

async function call(path: string, init?: RequestInit): Promise<Response> {
  const r = await fetch(path, { credentials: "same-origin", ...init });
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
}

export async function readFile(path: string): Promise<FileText> {
  const r = await call(`/fs/file?path=${encodeURIComponent(path)}`);
  if (r.status === 404) return { content: "", version: "", exists: false };
  if (!r.ok) throw await failure(r);
  const j = await r.json();
  return { content: j.content, version: j.version, exists: true };
}

export type WriteResult = { ok: true; version: string } | { ok: false; conflict: FileText };

/** Writes path if the disk still has version ("" for a new file). */
export async function writeFile(path: string, content: string, version: string): Promise<WriteResult> {
  const r = await call(`/fs/file?path=${encodeURIComponent(path)}`, {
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

export async function roots(): Promise<string[]> {
  const r = await call("/fs/roots");
  if (!r.ok) throw await failure(r);
  return (await r.json()).roots ?? [];
}

export async function find(root: string): Promise<{ files: string[]; truncated: boolean }> {
  const r = await call(`/fs/find?root=${encodeURIComponent(root)}`);
  if (!r.ok) throw await failure(r);
  const j = await r.json();
  return { files: j.files ?? [], truncated: !!j.truncated };
}

export function filesURL(base = location.href): string {
  const u = new URL("/fs/ws", base);
  u.protocol = u.protocol === "https:" ? "wss:" : "ws:";
  return u.toString();
}
