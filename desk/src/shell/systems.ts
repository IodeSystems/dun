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

/** Why an address is not a system's own, and where the person finds it. */
function notSystem(url: string): string {
  const how = "Open Add a device on a device already in the system: its link or QR has the system's address.";
  try {
    const u = new URL(url);
    if (u.protocol === "https:" || u.protocol === "http:") return placeOf({ hostname: u.hostname, host: u.host }).kind === "apex" ? `That is the app's address. ${how}` : `That is a machine's own address, not the system's. ${how}`;
  } catch {
    // below
  }
  return `That is not a system's address. ${how}`;
}

/**
 * A system's own origin, from its label and its relay's address: the
 * relay serves each system at <label>.<its host> (internal/relay
 * systemOrigin, /relay/info system_origin). "" when the relay is at an IP
 * address, which has no names under it.
 */
export function systemAt(label: string, relay: string): string {
  if (!LABEL.test(label)) return "";
  try {
    const u = new URL(relay);
    if (u.protocol !== "https:" && u.protocol !== "http:") return "";
    const p = placeOf({ hostname: u.hostname, host: u.host });
    return p.kind === "plain" ? "" : systemOrigin(label, p.apex, u.protocol);
  } catch {
    return "";
  }
}

/**
 * The relay's own scheme and host, from an address it serves: the apex of
 * a system's origin (<label>.<apex>), else the address's host. A system
 * that kept its own origin as its relay names the same relay as one that
 * kept the apex; http and https at one host are two relays.
 */
export function relayOf(relay: string): { scheme: string; host: string } {
  const u = new URL(relay);
  const p = placeOf({ hostname: u.hostname, host: u.host });
  return { scheme: u.protocol, host: p.kind === "plain" ? u.host : p.apex };
}

/** Whether two addresses name the same relay (relayOf): scheme and host. */
export function sameRelay(a: string, b: string): boolean {
  const x = relayOf(a);
  const y = relayOf(b);
  return x.scheme === y.scheme && x.host === y.host;
}

/** Keeps another system here by name (an address already kept is renamed). Not this page's own. */
export function remember(name: string, url: string) {
  const label = labelOf(url);
  if (!label) throw new Error(notSystem(url));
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

/**
 * A join code as a system's Add a device shows it: a number and three
 * words (relay/system.ts parseCode checks the words against its list at
 * the system's own origin). Here only its shape, lower-cased and
 * hyphenated; null when it is not one.
 */
export function joinCode(s: string): string | null {
  const parts = s.trim().toLowerCase().split(/[\s-]+/).filter(Boolean);
  if (parts.length !== 4 || !/^[0-9]{1,7}$/.test(parts[0]) || !parts.slice(1).every((w) => /^[a-z]{2,12}$/.test(w))) return null;
  return parts.join("-");
}

/**
 * The link Add a device offers: the system's own origin with the code in
 * the fragment (#join=), which the browser never sends to a server; the
 * origin takes it from the address at once (takeJoin). scan: the QR's
 * link, with &scan=1, which joins without the Join press; the link shown
 * and copied has none, since a mail or chat scanner may open it
 * (docs/relay.md "Joining a device: who sends what"). number: the reverse
 * join's (Show a code: the person pressed Join on this device already),
 * with &scan=1&number=1: it joins at once and shows the join number.
 */
export function joinLink(origin: string, code: string, scan = false, number = false): string {
  const c = joinCode(code);
  if (!c || !labelOf(origin)) throw new Error("not a system's address and code");
  return `${new URL(origin).origin}/#join=${c}${scan || number ? "&scan=1" : ""}${number ? "&number=1" : ""}`;
}

/** A join code this page was sent, whether it came by the QR (joins at once), and whether it shows the join number (the reverse join). */
export interface SentJoin {
  code: string;
  scan: boolean;
  number?: boolean;
}

/**
 * What a join code this page was sent (joinLink), taken from the address
 * at once whatever it is (a code joins only at its system's origin, which
 * checks the label: relay/flows.ts joinAsDevice); null when none.
 */
export function takeJoin(hash = location.hash): SentJoin | null {
  const p = new URLSearchParams(hash.replace(/^#/, ""));
  const c = p.get("join");
  if (c === null) return null;
  if (typeof history !== "undefined") history.replaceState(null, "", location.pathname + location.search);
  const code = joinCode(c);
  return code ? { code, scan: p.get("scan") === "1", ...(p.get("number") === "1" ? { number: true } : {}) } : null;
}

/**
 * Where to join, from what the person pasted: the link (the address with
 * #join=), or the address and the code apart (the code given wins). The
 * address is kept as its origin only; its path, query and fragment are
 * dropped. An address without a scheme gets this page's.
 */
export function parseJoin(link: string, code = "", protocol = typeof location !== "undefined" ? location.protocol : "https:"): { url: string; code: string } | { error: string } {
  let s = link.trim();
  if (!s) return { error: "Paste the link, or the system's address." };
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) s = `${protocol}//${s}`;
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return { error: "That is not an address." };
  }
  // No lookup of a nameplate's system at the relay (docs/decisions.md "Joining from the app's address").
  if (!labelOf(u.href)) return { error: notSystem(u.href) };
  const given = code.trim() ? joinCode(code) : null;
  if (code.trim() && !given) return { error: "A code is a number and three words, e.g. 7-guitar-orbit-velvet." };
  const inLink = new URLSearchParams(u.hash.replace(/^#/, "")).get("join");
  const c = given ?? (inLink !== null ? joinCode(inLink) : null);
  if (!c) return { error: inLink !== null ? "The code in that link is not one: copy the link again, or type the code." : "The code too: Add a device shows it beside the address." };
  return { url: u.origin, code: c };
}

/**
 * Joins a system the person has: keeps its name and address in this
 * origin's list (nothing else of it), then goes to its own origin with the
 * code in the fragment, where the join happens. Nothing is sent from here.
 */
export function joinAt(name: string, url: string, code: string, go: (href: string) => void = (h) => location.assign(h)) {
  const link = joinLink(url, code);
  remember(name, url);
  go(link);
}
