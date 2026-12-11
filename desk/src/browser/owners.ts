// Which session owns which browser window, as the gateways say: each
// window's last state (from a BrowserTile watching it, or GET
// /browser/windows on its host). The session window's browser chip and the
// tiles' identity colours read it. A host's list is fetched when something
// first asks about it and again on every _dunacp/browser note from it.

import { useSyncExternalStore } from "react";
import { hostPath } from "../hosts";
import type { BrowserInfo } from "./open";
import { gwFetch } from "../net";

let byHost: Record<string, Record<string, BrowserInfo>> = {};
const subs = new Set<() => void>();
const asked = new Set<string>();

function emit() {
  for (const f of subs) f();
}

/** A window's state, as a tile watching it got it. */
export function noteInfo(host: string, info: BrowserInfo) {
  const cur = byHost[host]?.[info.id];
  if (cur && cur.agent === info.agent && cur.sessionId === info.sessionId && cur.title === info.title && cur.url === info.url && cur.gone === info.gone) return;
  const h = { ...(byHost[host] ?? {}) };
  if (info.gone) delete h[info.id];
  else h[info.id] = info;
  byHost = { ...byHost, [host]: h };
  emit();
}

/** Asks host's gateway for its windows again. */
export async function refresh(host: string) {
  asked.add(host);
  try {
    const r = await gwFetch(hostPath(host, "browser/windows"), {
      credentials: "same-origin",
    });
    if (!r.ok) return;
    const list: BrowserInfo[] = await r.json();
    byHost = {
      ...byHost,
      [host]: Object.fromEntries(list.map((w) => [w.id, w])),
    };
    emit();
  } catch {
    /* the host is down: its chips stay as they were */
  }
}

function snapshot(host: string) {
  if (!host) return undefined;
  if (!asked.has(host)) void refresh(host);
  return byHost[host];
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => subs.delete(f);
}

/** The window agent's session sid owns on host, if any. */
export function useSessionBrowser(host: string, agent: string, sid: string): BrowserInfo | undefined {
  const h = useSyncExternalStore(subscribe, () => snapshot(host));
  return h ? Object.values(h).find((w) => w.agent === agent && w.sessionId === sid) : undefined;
}

/** A window's last known state. */
export function useBrowserInfo(host: string, browser: string): BrowserInfo | undefined {
  return useSyncExternalStore(subscribe, () => snapshot(host)?.[browser]);
}
