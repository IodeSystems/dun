// Which chat windows have their details open beside them on the desktop
// (ChatDetails.tsx; docs/product.md "The chat's panel can stay open beside
// the chat"): by window id, kept in this browser, so a reload keeps the
// panel where the person left it. The phone's drawer is not kept: it
// opens over the chat and closes when something in it is opened.

import { useSyncExternalStore } from "react";

export const OPEN_KEY = "dun-acp.detailsOpen";

let open: string[] = read();
const subs = new Set<() => void>();

function read(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(OPEN_KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x) => typeof x === "string") : [];
  } catch {
    return [];
  }
}

export function detailsOpen(win: string): boolean {
  return open.includes(win);
}

export function useDetailsOpen(win: string): boolean {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => open.includes(win),
    () => false,
  );
}

export function setDetailsOpen(win: string, on: boolean) {
  if (on === open.includes(win)) return;
  open = on ? [...open, win].slice(-50) : open.filter((x) => x !== win);
  try {
    localStorage.setItem(OPEN_KEY, JSON.stringify(open));
  } catch {
    /* private mode: for this page */
  }
  for (const f of subs) f();
}

/** For tests: as a reload reads it. */
export function reloadDetailsOpenForTest() {
  open = read();
  for (const f of subs) f();
}
