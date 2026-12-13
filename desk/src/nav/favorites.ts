// The person's favorite sessions (docs/dun-acp.md "The side navigation";
// Carl 2026-12-12: "100 sessions, 6 active, 3 favorite, 10 total
// recent"): pinned to the top of the side bar, in the person's order.
// They are kept on the gateway that serves the desk (GET and PUT
// /favorites, internal/acpgw/favorites.go), so the desktop and the phone
// show the same ones; the hostless app keeps them in this browser
// (relay/app.ts hfetch). Each favorite keeps its folder and title, so it
// shows (and resumes) when no host lists it any more.

import { useSyncExternalStore } from "react";
import { sessionKey } from "../hosts";
import { gwFetch } from "../net";

export interface Favorite {
  host: string;
  agent: string;
  sessionId: string;
  cwd?: string;
  title?: string;
}

export const favKey = (f: Pick<Favorite, "host" | "agent" | "sessionId">) => sessionKey(f.host, f.agent, f.sessionId);

let favs: Favorite[] = [];
const subs = new Set<() => void>();
function emit(v: Favorite[]) {
  favs = v;
  for (const f of subs) f();
}

export function favorites(): Favorite[] {
  return favs;
}

export function useFavorites(): Favorite[] {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => favs,
    () => favs,
  );
}

const isFav = (x: any): x is Favorite => x && typeof x.host === "string" && typeof x.agent === "string" && typeof x.sessionId === "string";

async function fetchList(): Promise<Favorite[] | null> {
  try {
    const r = await gwFetch("/favorites", { credentials: "same-origin" });
    if (!r.ok) return null; // an older gateway: none kept
    const j = await r.json();
    return Array.isArray(j?.favorites) ? j.favorites.filter(isFav) : [];
  } catch {
    return null; // unreachable: as they were
  }
}

/** Reads the favorites from the gateway (at boot, and as the side bar polls). */
export async function loadFavorites(): Promise<Favorite[]> {
  const v = await fetchList();
  if (v && JSON.stringify(v) !== JSON.stringify(favs)) emit(v);
  return favs;
}

/**
 * Changes the list: shown at once, then applied to the gateway's list as
 * read just now (another device may have changed it) and put; put back as
 * it was if the gateway refuses.
 */
async function change(f: (l: Favorite[]) => Favorite[]): Promise<void> {
  const before = favs;
  emit(f(before));
  const next = f((await fetchList()) ?? before);
  emit(next);
  try {
    const r = await gwFetch("/favorites", { method: "PUT", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ favorites: next }) });
    if (!r.ok) throw new Error(await r.text());
  } catch (e) {
    emit(before);
    console.warn("dun-acp: favorites not saved:", e);
  }
}

export function isFavorite(key: string, l = favs): boolean {
  return l.some((x) => favKey(x) === key);
}

/** Pins a session at the end of the favorites. */
export function addFavorite(f: Favorite): Promise<void> {
  const k = favKey(f);
  const row: Favorite = { host: f.host, agent: f.agent, sessionId: f.sessionId, ...(f.cwd ? { cwd: f.cwd } : {}), ...(f.title ? { title: f.title } : {}) };
  return change((l) => (isFavorite(k, l) ? l : [...l, row]));
}

export function removeFavorite(key: string): Promise<void> {
  return change((l) => l.filter((x) => favKey(x) !== key));
}

/** Moves a favorite up (-1) or down (+1) one place. */
export function moveFavorite(key: string, by: -1 | 1): Promise<void> {
  return change((l) => {
    const i = l.findIndex((x) => favKey(x) === key);
    const j = i + by;
    if (i < 0 || j < 0 || j >= l.length) return l;
    const n = [...l];
    [n[i], n[j]] = [n[j], n[i]];
    return n;
  });
}

/** For tests: the list as the gateway gave it. */
export function setFavoritesForTest(v: Favorite[]) {
  emit(v);
}
