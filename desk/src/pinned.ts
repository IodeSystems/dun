// The person's pinned items, for every section of the side bar
// (docs/desk-sections.md "Every item": a pinned item stays at the top of
// its section until unpinned, across reloads and hosts, kept by the
// gateway, per person). Generic: a pin is a section's id and the key the
// section gives the item, with what it needs to show it while the item is
// not listed (its host, a title). Kept on the gateway that serves the desk
// (GET and PUT /pinned, internal/acpgw/pinned.go), as the favorites are
// (nav/favorites.ts); the hostless app keeps them in this browser
// (relay/app.ts hfetch).
//
// A section uses it so:
//   useEffect(() => void loadPinned(), [hasItems]);  // read once it has items to show
//   const pins = usePinned("background");          // its pins, oldest pin first
//   pinnedFirst(items, (x) => x.key, pins);        // its items, the pinned ones on top
//   togglePin({ section: "background", key, host, title });

import { useSyncExternalStore } from "react";
import { gwFetch } from "./net";

export interface Pin {
  section: string;
  key: string;
  host?: string;
  title?: string;
  at?: string; // when it was pinned
}

let pins: Pin[] = [];
let loaded = false;
const subs = new Set<() => void>();
function emit(v: Pin[]) {
  pins = v;
  for (const f of subs) f();
}

const isPin = (x: any): x is Pin => x && typeof x.section === "string" && typeof x.key === "string" && !!x.section && !!x.key;
const same = (a: Pick<Pin, "section" | "key">, b: Pick<Pin, "section" | "key">) => a.section === b.section && a.key === b.key;

async function fetchList(): Promise<Pin[] | null> {
  try {
    const r = await gwFetch("/pinned", { credentials: "same-origin" });
    if (!r.ok) return null; // an older gateway: none kept
    const j = await r.json();
    return Array.isArray(j?.pinned) ? j.pinned.filter(isPin) : [];
  } catch {
    return null;
  }
}

/** Whether the pins have been read from the gateway once. */
export const pinnedLoaded = () => loaded;

/** Reads the pins from the gateway (when a section first has items, and again when asked: another device may have changed them). */
export async function loadPinned(): Promise<Pin[]> {
  loaded = true;
  const v = await fetchList();
  if (v && JSON.stringify(v) !== JSON.stringify(pins)) emit(v);
  return pins;
}

/** Every pin, every section's. */
export function pinnedNow(): Pin[] {
  return pins;
}

const EMPTY: Pin[] = [];
let bySection: Record<string, Pin[]> = {};
let bySectionOf: Pin[] | null = null;
function sectionPins(section: string): Pin[] {
  if (bySectionOf !== pins) {
    bySection = {};
    bySectionOf = pins;
  }
  return (bySection[section] ??= pins.filter((p) => p.section === section));
}

/** A section's pins, oldest pin first (loadPinned reads them from the gateway: a section calls it once it has items to show). */
export function usePinned(section: string): Pin[] {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => sectionPins(section) ?? EMPTY,
    () => EMPTY,
  );
}

export function isPinned(section: string, key: string, l = pins): boolean {
  return l.some((p) => same(p, { section, key }));
}

/** items with the pinned ones first, in the order they were pinned; the rest as they were. */
export function pinnedFirst<T>(items: T[], keyOf: (x: T) => string, sectionPinsList: Pin[]): T[] {
  if (!sectionPinsList.length) return items;
  const at = new Map(sectionPinsList.map((p, i) => [p.key, i]));
  const top = items.filter((x) => at.has(keyOf(x))).sort((a, b) => at.get(keyOf(a))! - at.get(keyOf(b))!);
  return [...top, ...items.filter((x) => !at.has(keyOf(x)))];
}

/**
 * Changes the pins: shown at once, then applied to the gateway's list as
 * read just now and put; put back as they were if the gateway refuses.
 */
async function change(f: (l: Pin[]) => Pin[]): Promise<void> {
  const before = pins;
  emit(f(before));
  const next = f((await fetchList()) ?? before);
  emit(next);
  try {
    const r = await gwFetch("/pinned", { method: "PUT", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ pinned: next }) });
    if (!r.ok) throw new Error(await r.text());
  } catch (e) {
    emit(before);
    console.warn("dun-acp: pins not saved:", e);
  }
}

export function pin(p: Pin): Promise<void> {
  const row: Pin = { section: p.section, key: p.key, ...(p.host ? { host: p.host } : {}), ...(p.title ? { title: p.title.slice(0, 200) } : {}), at: p.at ?? new Date().toISOString() };
  return change((l) => (isPinned(p.section, p.key, l) ? l : [...l, row]));
}

export function unpin(section: string, key: string): Promise<void> {
  return change((l) => l.filter((x) => !same(x, { section, key })));
}

export function togglePin(p: Pin): Promise<void> {
  return isPinned(p.section, p.key) ? unpin(p.section, p.key) : pin(p);
}

/** For tests: the pins as the gateway gave them. */
export function setPinnedForTest(v: Pin[]) {
  loaded = true;
  emit(v);
}
