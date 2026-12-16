// The other systems this origin knows (docs/relay.md "The switcher and
// Ctrl+K only switch"): kept by the person, per origin, as a name and an
// address each; nothing else of another system is ever kept, shown or
// sent here. Switching is a plain navigation to that origin, carrying
// nothing (no path, query or fragment). A new system is made on its own
// origin: this page picks its id (so its address), and the new origin is
// told only that id and the name the person typed (in the fragment, which
// never leaves the browser).

import { useSyncExternalStore } from "react";
import { LABEL, placeOf, systemOrigin } from "./origin";

/** Another system, as this origin was given it. */
export interface Known {
  name: string;
  /** Its origin: <protocol>//<label>.<apex>. */
  url: string;
}

/** localStorage key: this origin's list. The only place another system's address is kept. */
export const KNOWN_KEY = "dun.systems";

const subs = new Set<() => void>();
let cache: { raw: string | null; list: Known[] } | null = null;

function read(raw: string | null): Known[] {
  try {
    const v = JSON.parse(raw ?? "[]");
    // Only a name and a system's own address: whatever else is there is not kept.
    return Array.isArray(v) ? v.filter((k) => k && typeof k.name === "string" && typeof k.url === "string" && labelOf(k.url)).map((k) => ({ name: k.name.slice(0, 64), url: new URL(k.url).origin })) : [];
  } catch {
    return [];
  }
}

/** The systems this origin knows, in the person's order (the same array while the list is unchanged). */
export function known(): Known[] {
  const raw = localStorage.getItem(KNOWN_KEY);
  if (cache?.raw !== raw) cache = { raw, list: read(raw) };
  return cache.list;
}

function write(list: Known[]) {
  if (list.length) localStorage.setItem(KNOWN_KEY, JSON.stringify(list));
  else localStorage.removeItem(KNOWN_KEY);
  for (const f of subs) f();
}

if (typeof window !== "undefined")
  window.addEventListener("storage", (e) => {
    if (e.key !== KNOWN_KEY) return;
    for (const f of subs) f();
  });

export function useKnown(): Known[] {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    known,
    known,
  );
}

/** The label of a system's address, or "" when it is none. */
export function labelOf(url: string): string {
  try {
    const u = new URL(url);
    if (u.protocol !== "https:" && u.protocol !== "http:") return "";
    const p = placeOf({ hostname: u.hostname, host: u.host });
    return p.kind === "system" ? p.label : "";
  } catch {
    return "";
  }
}

/** Keeps another system here by name (an address already kept is renamed). Not this page's own. */
export function remember(name: string, url: string) {
  const label = labelOf(url);
  if (!label) throw new Error("That is not a system's address: it looks like https://<32 hex>.<the app's address>.");
  const here = placeOf();
  if (here.kind === "system" && here.label === label) throw new Error("That is this system's own address.");
  const origin = new URL(url).origin;
  const n = name.trim().slice(0, 64) || "System";
  const list = known().filter((k) => labelOf(k.url) !== label);
  write([...list, { name: n, url: origin }]);
}

/** Forgets one here (nothing changes in it). */
export function forgetKnown(url: string) {
  const label = labelOf(url);
  write(known().filter((k) => labelOf(k.url) !== label));
}

/** Goes to another system: a plain navigation to its origin's root, carrying nothing. */
export function switchTo(url: string, go: (href: string) => void = (h) => location.assign(h)) {
  if (!labelOf(url)) throw new Error("not a system's address");
  go(new URL(url).origin + "/");
}

/** The label of a system's 16-byte id (acpsys.RelaySystemID): SHA-256 of a fixed prefix and the id, 16 bytes, hex. */
export async function labelOfID(id: Uint8Array): Promise<string> {
  const pre = new TextEncoder().encode("dun-relay-system-v1\n");
  const buf = new Uint8Array(pre.length + id.length);
  buf.set(pre);
  buf.set(id, pre.length);
  const h = new Uint8Array(await crypto.subtle.digest("SHA-256", buf));
  return Array.from(h.subarray(0, 16), (x) => x.toString(16).padStart(2, "0")).join("");
}

const b64url = (b: Uint8Array) => btoa(String.fromCharCode(...b)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const fromB64url = (s: string) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

/**
 * A new system's address under apex, and where to send the person to make
 * it there: a fresh random id (the label is its hash), and the name they
 * typed, in the fragment.
 */
export async function newSystem(name: string, apex: string, protocol = location.protocol): Promise<{ url: string; go: string; label: string }> {
  const id = crypto.getRandomValues(new Uint8Array(16));
  const label = await labelOfID(id);
  const url = systemOrigin(label, apex, protocol);
  return { url, label, go: `${url}/#create=${b64url(id)}&name=${encodeURIComponent(name.trim().slice(0, 64))}` };
}

/** What a new system's page was sent (newSystem), if its label is the page's; it is taken from the address at once. */
export async function takeCreate(label: string, hash = location.hash): Promise<{ id: Uint8Array; name: string } | null> {
  const p = new URLSearchParams(hash.replace(/^#/, ""));
  const c = p.get("create");
  if (!c) return null;
  if (typeof history !== "undefined") history.replaceState(null, "", location.pathname + location.search);
  try {
    const id = fromB64url(c);
    if (id.length !== 16 || !LABEL.test(label) || (await labelOfID(id)) !== label) return null;
    return { id, name: (p.get("name") ?? "").slice(0, 64) };
  } catch {
    return null;
  }
}
