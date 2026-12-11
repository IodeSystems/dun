// Which images from the web the desk loads by itself (docs/dun-acp.md,
// "Images"). None, at first: loading one tells its site this browser's
// address and that the message was read. The person loads one, or says
// "always" for a site or for a session, kept in this browser
// (localStorage). Images from the session's host and data: images are not
// the web's and always load.

import { useSyncExternalStore } from "react";
import { domainOf } from "./ref";

const KEY = "dun-acp.images.remote";
const MAX_SESSIONS = 200; // the oldest "always in this session" goes first

export interface RemotePolicy {
  domains: string[];
  sessions: string[];
}

let cache: RemotePolicy | null = null;
const loadedOnce = new Set<string>(); // URLs the person loaded, this page's life
const subs = new Set<() => void>();
let version = 0;

function storage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

export function policy(): RemotePolicy {
  if (cache) return cache;
  let p: RemotePolicy = { domains: [], sessions: [] };
  try {
    const j = JSON.parse(storage()?.getItem(KEY) ?? "null");
    if (j && Array.isArray(j.domains) && Array.isArray(j.sessions)) {
      p = { domains: j.domains.filter((d: unknown) => typeof d === "string"), sessions: j.sessions.filter((s: unknown) => typeof s === "string") };
    }
  } catch {
    /* a bad value is no value */
  }
  return (cache = p);
}

function save(p: RemotePolicy) {
  cache = p;
  try {
    storage()?.setItem(KEY, JSON.stringify(p));
  } catch {
    /* kept for this page */
  }
  version++;
  for (const f of subs) f();
}

/** Whether an image at url loads by itself in the session scope. */
export function remoteAllowed(url: string, scope: string, p = policy()): boolean {
  if (loadedOnce.has(url)) return true;
  const d = domainOf(url);
  return (!!d && p.domains.includes(d)) || (!!scope && p.sessions.includes(scope));
}

/** This one image, for as long as the page is open. */
export function loadOnce(url: string) {
  loadedOnce.add(url);
  version++;
  for (const f of subs) f();
}

export function allowDomain(domain: string) {
  const p = policy();
  if (domain && !p.domains.includes(domain)) save({ ...p, domains: [...p.domains, domain] });
}

export function allowSession(scope: string) {
  const p = policy();
  if (scope && !p.sessions.includes(scope)) save({ ...p, sessions: [...p.sessions, scope].slice(-MAX_SESSIONS) });
}

/** Forgets every "always" (for tests, and a settings reset). */
export function resetPolicy() {
  loadedOnce.clear();
  save({ domains: [], sessions: [] });
}

/** Re-renders on a change of the policy; its version. */
export function usePolicy(): number {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => version,
    () => version,
  );
}
