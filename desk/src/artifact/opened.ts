// What the person opened from each chat (docs/product.md "The chat's
// panel": "a resource is in the panel once the person opened it from the
// chat; nothing is added for them"; Carl 2026-12-26: "resources shouldn't
// be auto added, if we click them, they get added"). The chat's details
// list these, and only these, as its resources (ChatDetails.tsx): a file a
// message names, once clicked; a proposal or question opened as a tab; a
// resource opened from the details. Nothing the chat's prose or tools name
// is added. store.openResource records each one it opens.
//
// Per person and shared across their devices: kept on the gateway that
// serves the desk (GET and PUT /opened, internal/acpgw/opened.go), as the
// pins are (pinned.ts); the hostless app keeps them in this browser
// (relay/app.ts hfetch). This browser keeps a copy (localStorage), so the
// list shows at once on a reload and offline; a change the gateway did not
// take is put to it on the next read.
//
// The order is when each was first opened, newest first: opening one again
// does not move it, so a row never moves under the pointer.

import { useSyncExternalStore } from "react";
import { gwFetch } from "../net";
import type { Res, ResKind } from "./res";

export interface Opened {
  /** The chat's session key. */
  chat: string;
  /** The resource's key among the chat's (res.ts Res.key). */
  key: string;
  kind?: ResKind;
  name?: string;
  host?: string;
  made?: "wrote" | "refers to";
  /** When it was first opened from the chat, RFC 3339. */
  at?: string;
}

/** How many a chat keeps, and every chat's together: the oldest go first. */
export const PER_CHAT = 50;
export const ALL = 1500;
export const LOCAL_KEY = "dun-acp.opened";

let list: Opened[] = readLocal().list;
let dirty = readLocal().dirty;
const subs = new Set<() => void>();
function emit(v: Opened[]) {
  list = v;
  byChat = {};
  for (const f of subs) f();
}

const isOpened = (x: any): x is Opened => x && typeof x.chat === "string" && typeof x.key === "string" && !!x.chat && !!x.key;

function readLocal(): { list: Opened[]; dirty: boolean } {
  try {
    const j = JSON.parse(localStorage.getItem(LOCAL_KEY) ?? "null");
    return { list: Array.isArray(j?.opened) ? j.opened.filter(isOpened) : [], dirty: !!j?.dirty };
  } catch {
    return { list: [], dirty: false };
  }
}

function saveLocal() {
  try {
    localStorage.setItem(LOCAL_KEY, JSON.stringify({ opened: list, ...(dirty ? { dirty } : {}) }));
  } catch {
    /* private mode: kept for this page */
  }
}

async function fetchList(): Promise<Opened[] | null> {
  try {
    const r = await gwFetch("/opened", { credentials: "same-origin" });
    if (!r.ok) return null; // an older gateway: this browser's copy only
    const j = await r.json();
    return Array.isArray(j?.opened) ? j.opened.filter(isOpened) : [];
  } catch {
    return null;
  }
}

async function putList(v: Opened[]): Promise<boolean> {
  try {
    const r = await gwFetch("/opened", { method: "PUT", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ opened: v }) });
    return r.ok;
  } catch {
    return false;
  }
}

/** The newest PER_CHAT of each chat, ALL in all. */
export function trim(v: Opened[]): Opened[] {
  const n = new Map<string, number>();
  const kept: Opened[] = [];
  for (const o of [...v].sort(newest)) {
    const c = n.get(o.chat) ?? 0;
    if (c >= PER_CHAT || kept.length >= ALL) continue;
    n.set(o.chat, c + 1);
    kept.push(o);
  }
  const keep = new Set(kept);
  return v.filter((o) => keep.has(o));
}

const newest = (a: Opened, b: Opened) => (b.at ?? "").localeCompare(a.at ?? "");

/**
 * Reads the list from the gateway (when a chat's details first show, and
 * again when asked: another device may have changed it). A change this
 * browser made that the gateway did not take is put to it first.
 */
export async function loadOpened(): Promise<Opened[]> {
  if (dirty) {
    if (await putList(list)) {
      dirty = false;
      saveLocal();
    }
    return list;
  }
  const v = await fetchList();
  if (v && JSON.stringify(v) !== JSON.stringify(list)) {
    emit(v);
    saveLocal();
  }
  return list;
}

let byChat: Record<string, Opened[]> = {};
const EMPTY: Opened[] = [];

/** Chat skey's opened resources, newest first. */
export function openedOf(skey: string, l = list): Opened[] {
  if (l !== list) return l.filter((o) => o.chat === skey).sort(newest);
  return (byChat[skey] ??= list.filter((o) => o.chat === skey).sort(newest));
}

export function useOpened(skey: string): Opened[] {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => openedOf(skey) ?? EMPTY,
    () => EMPTY,
  );
}

/**
 * Changes the list: shown and kept in this browser at once, then applied to
 * the gateway's list as read just now and put. One the gateway refuses or
 * cannot be reached for stays here, marked to put on the next read.
 */
async function change(f: (l: Opened[]) => Opened[]): Promise<void> {
  emit(trim(f(list)));
  dirty = true;
  saveLocal();
  const there = await fetchList();
  if (there === null) return; // offline, or an older gateway: kept here
  const next = trim(f(there));
  if (await putList(next)) {
    dirty = false;
    emit(next);
  }
  saveLocal();
}

/** Records r as opened from chat skey (store.openResource): first time only; again changes nothing. */
export function noteOpened(skey: string, r: Pick<Res, "key" | "kind" | "name" | "made"> & { host?: string }, at = new Date().toISOString()): Promise<void> {
  if (list.some((o) => o.chat === skey && o.key === r.key)) return Promise.resolve();
  const row: Opened = { chat: skey, key: r.key, kind: r.kind, name: r.name.slice(0, 200), ...(r.host ? { host: r.host } : {}), ...(r.made ? { made: r.made } : {}), at };
  return change((l) => (l.some((o) => o.chat === skey && o.key === r.key) ? l : [...l, row]));
}

/** Puts one back as it was (Undo of a remove). */
export function restoreOpened(o: Opened): Promise<void> {
  return change((l) => (l.some((x) => x.chat === o.chat && x.key === o.key) ? l : [...l, o]));
}

/** Takes one off chat skey's list; the resource itself is left as it is. */
export function forgetOpened(skey: string, key: string): Promise<void> {
  return change((l) => l.filter((o) => !(o.chat === skey && o.key === key)));
}

/** A row's resource, as store.openResource takes it. */
export function resOf(o: Opened): Res {
  const name = o.name || o.key.slice(o.key.indexOf(":") + 1);
  if (o.key.startsWith("file:")) return { key: o.key, kind: "file", name, path: o.key.slice(5), made: o.made ?? "refers to" };
  if (o.key.startsWith("job:")) {
    const [owner, id] = o.key.slice(4).split(":");
    return { key: o.key, kind: "job", name, job: { owner, id: Number(id) } as unknown as Res["job"] }; // what openResource reads of it
  }
  const id = o.key.startsWith("ask:") ? o.key.slice(4) : o.key;
  return { key: o.key, kind: o.kind === "question" ? "question" : "proposal", name, ask: { id, host: o.host ?? "" } as Res["ask"] };
}

/** For tests: the list as the gateway gave it, and this browser's copy gone. */
export function setOpenedForTest(v: Opened[]) {
  dirty = false;
  try {
    localStorage.removeItem(LOCAL_KEY);
  } catch {
    /* none */
  }
  emit(v);
}

/** For tests: read this browser's copy again, as a reload does. */
export function reloadOpenedForTest() {
  const l = readLocal();
  dirty = l.dirty;
  emit(l.list);
}
