// When the person last looked at each session (docs/product.md principle
// 12, "Pinned, active, recent": Active's last seen sort): when they opened
// it, or the last moment it was the focused window while the page was
// visible. Kept in this browser (dun-acp.navSeen, the newest SEEN_MAX),
// as Active's sort and count are: what one person looked at on one device
// is that device's. watchSeen (App.tsx) follows the focused window.

import { useSyncExternalStore } from "react";

export const SEEN_KEY = "dun-acp.navSeen";
export const SEEN_MAX = 500;

/** The kept record, read from what the browser kept: only finite times. */
export function parseSeen(raw: string | null): Map<string, number> {
  const m = new Map<string, number>();
  if (!raw) return m;
  try {
    const v = JSON.parse(raw);
    if (v && typeof v === "object") for (const [k, t] of Object.entries(v)) if (typeof t === "number" && Number.isFinite(t)) m.set(k, t);
  } catch {
    /* not a record: none */
  }
  return m;
}

let seen: Map<string, number> = (() => {
  try {
    return parseSeen(typeof localStorage !== "undefined" ? localStorage.getItem(SEEN_KEY) : null);
  } catch {
    return new Map(); // a sandboxed frame
  }
})();
let looking = ""; // the focused session's key while the page is visible: seen now
let version = 0;
const subs = new Set<() => void>();
const emit = () => {
  version++;
  for (const f of subs) f();
};

function save() {
  if (seen.size > SEEN_MAX) seen = new Map([...seen].sort((a, b) => b[1] - a[1]).slice(0, SEEN_MAX));
  try {
    localStorage.setItem(SEEN_KEY, JSON.stringify(Object.fromEntries(seen)));
  } catch {
    /* private mode: kept for the page */
  }
}

/** The person looked at session key at at (now). */
export function markSeen(key: string, at = Date.now()) {
  if (!key || (seen.get(key) ?? -Infinity) >= at) return;
  seen.set(key, at);
  save();
  emit();
}

/** When the person last looked at key: now while it is the focused window of a visible page; undefined when never in this browser. */
export function seenAt(key: string): number | undefined {
  return key && key === looking ? Date.now() : seen.get(key);
}

/** Sets the session being looked at ("" none): the one it replaces is seen until now. */
function look(key: string) {
  if (key === looking) return;
  if (looking) markSeen(looking);
  looking = key;
  if (key) markSeen(key);
  else emit();
}

/**
 * Follows the focused window: focused() is its session's key ("" when it
 * is no session), subscribe the store's. A hidden page looks at nothing.
 * Returns the stop.
 */
export function watchSeen(focused: () => string, subscribe: (f: () => void) => () => void): () => void {
  const visible = () => typeof document === "undefined" || document.visibilityState !== "hidden";
  const check = () => look(visible() ? focused() : "");
  check();
  const off = subscribe(check);
  document.addEventListener("visibilitychange", check);
  return () => {
    off();
    document.removeEventListener("visibilitychange", check);
    look("");
  };
}

/** Forgets every record (tests). */
export function resetSeen() {
  seen = new Map();
  looking = "";
  try {
    localStorage.removeItem(SEEN_KEY);
  } catch {
    /* nothing kept */
  }
  emit();
}

/** Draws again when a row is seen. */
export function useSeen(): number {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => version,
    () => version,
  );
}
