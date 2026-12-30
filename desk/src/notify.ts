// The desk's notifications (docs/dun-acp.md "Notifications"; Carl
// 2026-12-17, "Yep, go"). Off until the person turns them on in the
// settings' Notifications row: the browser's permission is asked from that
// click, never on load.
//
//   - Level 1, while a desk runs: a system notification when a new item
//     waits on the person. The kinds are KINDS (an ask, a budget pause, a
//     session's permission; a proposal is one more). Each
//     is shown once: the keys shown are kept in localStorage (a shared
//     seen-set, written under a Web Lock), so a reload or a second desk
//     window does not show it again, and each notification's tag is its
//     key, so a race replaces rather than doubles it. A click focuses the
//     desk and opens the item (an ask full screen, a session's window).
//   - Level 2, Web Push: on a device that can, On also subscribes this
//     origin to each reachable host's gateway (its own VAPID key, GET
//     /h/<host>/push/key), one service worker registration per host
//     (/sw.js, scope /push/<host>/: a subscription is bound to one key, and
//     a scope holds one subscription). The worker shows the gateway's
//     pushes when no desk runs. A host this device has a subscription on is
//     left to its pushes: level 1 does not show its items too.
//   - The badge (pwa.ts): the sessions waiting on the person plus the open
//     asks, a session counted once when its ask is why it waits.

import { useSyncExternalStore } from "react";
import { hostPath, sessionKey } from "./hosts";
import { gwFetch } from "./net";
import { GqlError, gql, orOld } from "./gql/client";
import { SubscribePushDocument, UnsubscribePushDocument } from "./gql/graphql";
import { onPlans, plansLoaded, plansNow, refreshPlans, type PlanAsk } from "./plans/plans";
import { loggedNow, onLogged, refreshLogged, type Logged } from "./recent";
import { askTitle, status, type Session } from "./session";
import * as store from "./store";
import { openAsk } from "./plans/ChatAsks";
import { followModel } from "./model/store";

/** The kinds of item that wait on the person, in the order a summary names them. */
export type Kind = "ask" | "proposal" | "budget" | "permission";
export const KINDS: readonly Kind[] = ["ask", "proposal", "budget", "permission"]; // as internal/acpgw/push.go pushKinds
const NAMES: Record<Kind, [string, string]> = { ask: ["ask", "asks"], proposal: ["proposal", "proposals"], budget: ["budget pause", "budget pauses"], permission: ["permission", "permissions"] };

/** One item waiting on the person. key is stable while it waits; open is what a click opens ("ask:<id>", "wait:<agent>/<sessionId>"). */
export interface Item {
  key: string;
  kind: Kind;
  host: string;
  title: string;
  open: string;
}

/** A session waiting on the person: a permission or a form. */
export interface Waiting {
  key: string; // sessionKey
  host: string;
  agent: string;
  sessionId: string;
  title: string;
}

/** An item's key from its host and what it opens: the same in the desk and in the worker's pushes (public/sw.js). */
export const itemKey = (host: string, open: string) => (open.startsWith("wait:") ? `wait:${host}/${open.slice(5)}` : `${open.split(":")[0]}:${host}:${open.slice(open.indexOf(":") + 1)}`);

/** The sessions waiting on the person: the desk's own (connected, an ask open), and the hosts' rows that say so for sessions the desk does not hold live. */
export function waitingSessions(sessions: Record<string, Session>, logged: Record<string, Logged[]>): Waiting[] {
  const out = new Map<string, Waiting>();
  for (const s of Object.values(sessions)) {
    if (status(s) === "waiting") out.set(s.key, { key: s.key, host: s.host, agent: s.agent, sessionId: s.id, title: s.ask ? askTitle(s.ask) : "" });
  }
  for (const [host, rows] of Object.entries(logged)) {
    for (const l of rows) {
      const key = sessionKey(host, l.agent, l.sessionId);
      const held = sessions[key];
      if (out.has(key) || (held && held.connected && !held.ended)) continue; // the desk knows better
      if (l.activity === "waiting" || l.state === "asking") out.set(key, { key, host, agent: l.agent, sessionId: l.sessionId, title: l.title ?? "" });
    }
  }
  return [...out.values()];
}

/** The owner session's key of an ask (the session the desk opens for it). */
const askOwner = (a: PlanAsk) => sessionKey(a.host, a.agent, a.sessionId);

/** The app badge's count: the open asks, plus the waiting sessions none of those asks is the reason for. */
export function badgeCount(asks: PlanAsk[], waiting: Waiting[]): number {
  const owners = new Set(asks.map(askOwner));
  return asks.length + waiting.filter((w) => !owners.has(w.key)).length;
}

/** Everything waiting on the person now, as items. A waiting session whose ask is open counts as the ask. */
export function itemsOf(asks: PlanAsk[], waiting: Waiting[]): Item[] {
  const owners = new Set(asks.map(askOwner));
  const out: Item[] = asks.map((a) => {
    // A live ask (an agent's request held open) is its session's wait, as the push names it.
    if (a.live) return { key: itemKey(a.host, `wait:${a.agent}/${a.sessionId}`), kind: "permission", host: a.host, title: a.question, open: `wait:${a.agent}/${a.sessionId}` };
    const open = `ask:${a.id}`;
    return { key: itemKey(a.host, open), kind: a.budget ? "budget" : (a.artifacts?.length ?? 0) > 0 ? "proposal" : "ask", host: a.host, title: a.question || a.stepTitle, open };
  });
  for (const w of waiting) {
    if (owners.has(w.key)) continue;
    const open = `wait:${w.agent}/${w.sessionId}`;
    out.push({ key: itemKey(w.host, open), kind: "permission", host: w.host, title: w.title, open });
  }
  return out;
}

/** "2 asks, 1 budget pause": counts by kind, in KINDS' order. */
export function summary(counts: Partial<Record<string, number>>): string {
  return KINDS.filter((k) => (counts[k] ?? 0) > 0)
    .map((k) => `${counts[k]} ${NAMES[k][counts[k] === 1 ? 0 : 1]}`)
    .join(", ");
}

/** Seen keys and when they were first seen. */
export type Seen = Record<string, number>;
const SEEN_DAYS = 30;

/**
 * The next seen-set and the items to show: the new ones are shown and
 * kept; a kept key that is no longer waiting (gone(key): the desk knows
 * that for sure) is forgotten, so it is news if it waits again; a key
 * older than 30 days is forgotten.
 */
export function step(seen: Seen, items: Item[], gone: (key: string) => boolean, now: number): { seen: Seen; show: Item[] } {
  const next: Seen = {};
  const live = new Set(items.map((i) => i.key));
  for (const [k, at] of Object.entries(seen)) if (now - at < SEEN_DAYS * 86400_000 && (live.has(k) || !gone(k))) next[k] = at;
  const show = items.filter((i) => !(i.key in next));
  for (const i of show) next[i.key] = now;
  return { seen: next, show };
}

// ---- the setting

export interface Prefs {
  on: boolean;
  titles: boolean;
}
const PREFS_KEY = "dun-acp.notify";
const SEEN_KEY = "dun-acp.notify.seen";
const PUSH_KEY = "dun-acp.notify.push"; // host -> this device's endpoint there

function readJSON<T>(k: string, d: T): T {
  try {
    const v = JSON.parse(localStorage.getItem(k) ?? "null");
    return v && typeof v === "object" ? (v as T) : d;
  } catch {
    return d;
  }
}
const writeJSON = (k: string, v: unknown) => {
  try {
    localStorage.setItem(k, JSON.stringify(v));
  } catch {
    /* private mode, full: as it was */
  }
};

let prefs: Prefs = { on: false, titles: false, ...readJSON<Partial<Prefs>>(PREFS_KEY, {}) };
let pushed: Record<string, string> = readJSON(PUSH_KEY, {});
let note = ""; // the row's one line: why it is off, or what failed
const subs = new Set<() => void>();
let view = { prefs, note, pushed: Object.keys(pushed).length > 0 };
function emit() {
  view = { prefs, note, pushed: Object.keys(pushed).length > 0 };
  for (const f of subs) f();
}
const savePrefs = (p: Prefs) => {
  prefs = p;
  writeJSON(PREFS_KEY, p);
  emit();
};
const savePushed = (p: Record<string, string>) => {
  pushed = p;
  writeJSON(PUSH_KEY, p);
  emit();
};

/** The Notifications row's state. */
export function useNotify() {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => view,
  );
}

// ---- what this browser can do

export interface Env {
  notification: boolean; // the Notification API
  permission: NotificationPermission | "unsupported";
  push: boolean; // service workers and PushManager
  ios: boolean;
  installed: boolean;
}

/** What the Notifications row says it cannot do here, in one line ("" it can). */
export function blocker(e: Env): string {
  if (e.ios && !e.installed) return "On iPhone and iPad, add dun to the Home Screen first (Share → Add to Home Screen), then turn this on there.";
  if (!e.notification) return "This browser does not show notifications.";
  if (e.permission === "denied") return "Notifications are blocked for this site in the browser's settings.";
  return "";
}

function env(): Env {
  const ua = navigator.userAgent;
  const ios = /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && (navigator.maxTouchPoints ?? 0) > 1);
  const installed = typeof matchMedia !== "undefined" && (matchMedia("(display-mode: standalone)").matches || (navigator as any).standalone === true);
  const notification = typeof Notification !== "undefined";
  return { notification, permission: notification ? Notification.permission : "unsupported", push: "serviceWorker" in navigator && typeof PushManager !== "undefined", ios, installed };
}
export const notifyEnv = env;

// ---- level 2: the subscriptions

/** A host's worker registration's scope: its own, so it holds that host's subscription alone. */
export const pushScope = (host: string) => `/push/${encodeURIComponent(host)}/`;

const keyBytes = (k: string) => Uint8Array.from(atob(k.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
const sameKey = (a: ArrayBuffer | null | undefined, b: Uint8Array) => !!a && a.byteLength === b.length && new Uint8Array(a).every((x, i) => x === b[i]);

async function activeReg(host: string): Promise<ServiceWorkerRegistration> {
  const reg = await navigator.serviceWorker.register("/sw.js", { scope: pushScope(host), updateViaCache: "none" });
  const w = reg.installing ?? reg.waiting;
  if (!reg.active && w) {
    await new Promise<void>((res) => {
      const f = () => w.state === "activated" && (w.removeEventListener("statechange", f), res());
      w.addEventListener("statechange", f);
      f();
    });
  }
  return reg;
}

/** Subscribes this device to host's pushes (again: with the titles setting now); false when the host has no push (an older gateway). */
async function subscribeHost(host: string): Promise<boolean> {
  const r = await gwFetch(hostPath(host, "push/key"), { credentials: "same-origin" });
  if (!r.ok) return false;
  const key = keyBytes(String((await r.json())?.key ?? ""));
  if (key.length !== 65) return false;
  const reg = await activeReg(host);
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub.options.applicationServerKey, key)) {
    await sub.unsubscribe(); // the gateway's key changed: a new subscription
    sub = null;
  }
  sub ??= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
  const j = sub.toJSON();
  const body = { endpoint: j.endpoint ?? "", keys: { p256dh: j.keys?.p256dh ?? "", auth: j.keys?.auth ?? "" }, host, titles: prefs.titles };
  const ok = await orOld(
    host,
    () => gql(host, SubscribePushDocument, { body }).then(
      () => true,
      (e) => {
        if (e instanceof GqlError) return false;
        throw e;
      },
    ),
    async () => {
      const p = await gwFetch(hostPath(host, "push/subscriptions"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ endpoint: j.endpoint, keys: j.keys, host, titles: prefs.titles }),
      });
      return p.ok;
    },
  );
  if (!ok) return false;
  savePushed({ ...pushed, [host]: sub.endpoint });
  return true;
}

async function unsubscribeHost(host: string): Promise<void> {
  const endpoint = pushed[host];
  const { [host]: _, ...rest } = pushed;
  savePushed(rest);
  try {
    if (endpoint)
      await orOld(
        host,
        async () => void (await gql(host, UnsubscribePushDocument, { body: { endpoint } })),
        async () => void (await gwFetch(hostPath(host, "push/subscriptions"), { method: "DELETE", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ endpoint }) })),
      );
  } catch {
    /* unreachable: its gateway drops it at its first 410 */
  }
  const reg = await navigator.serviceWorker?.getRegistration(pushScope(host));
  await (await reg?.pushManager.getSubscription())?.unsubscribe().catch(() => false);
  await reg?.unregister().catch(() => false);
}

/** Subscribes every reachable host not subscribed yet (or all, again); level 1 covers the rest. */
async function subscribeAll(again: boolean) {
  const e = env();
  if (!e.push || (e.ios && !e.installed) || e.permission !== "granted") return;
  for (const h of store.get().hosts) {
    if (!h.reachable || (!again && pushed[h.name])) continue;
    try {
      await subscribeHost(h.name);
    } catch (err) {
      console.warn("dun: push on", h.name, err); // level 1 still shows its items while a desk runs
    }
  }
}

// ---- the setting's actions (from the row's clicks)

/** On (this device): asks the permission (this click), then shows from now, and subscribes to pushes where it can. */
export async function turnOn(): Promise<void> {
  const e = env();
  const b = blocker(e);
  if (b) {
    note = b;
    emit();
    return;
  }
  const p = e.permission === "granted" ? "granted" : await Notification.requestPermission();
  if (p !== "granted") {
    note = p === "denied" ? blocker({ ...e, permission: "denied" }) : "Allow notifications when the browser asks, to turn them on.";
    emit();
    return;
  }
  note = "";
  await withSeen((seen) => step(seen, currentItems(), () => false, Date.now()).seen); // what waits now is not news
  lastSig = "";
  savePrefs({ ...prefs, on: true });
  await subscribeAll(true);
}

/** Off: no notifications on this device, and its subscriptions are dropped. */
export async function turnOff(): Promise<void> {
  savePrefs({ ...prefs, on: false });
  note = "";
  emit();
  for (const h of Object.keys(pushed)) await unsubscribeHost(h).catch(() => {});
}

/** Show titles: the items' titles in the notifications (and the pushes', on a lock screen too). */
export async function setTitles(titles: boolean): Promise<void> {
  savePrefs({ ...prefs, titles });
  if (prefs.on) await subscribeAll(true);
}

// ---- level 1: showing

function currentItems(): Item[] {
  const st = store.get();
  return itemsOf(plansNow().asks, waitingSessions(st.sessions, loggedNow()));
}

/** Whether the desk knows for sure key no longer waits: its host's data is read. */
function goneKnown(key: string): boolean {
  const st = store.get();
  if (key.startsWith("wait:")) {
    const skey = key.slice(5);
    const host = skey.split("/")[0];
    const held = st.sessions[skey];
    return (!!held && held.connected) || host in loggedNow();
  }
  return plansLoaded(key.split(":")[1] ?? "");
}

/** Runs f on the seen-set under a lock shared by the origin's windows (a Web Lock where there is one). */
async function withSeen(f: (seen: Seen) => Seen): Promise<void> {
  const run = () => writeJSON(SEEN_KEY, f(readJSON<Seen>(SEEN_KEY, {})));
  const locks = (navigator as any).locks;
  if (locks?.request) await locks.request("dun-acp.notify", async () => run());
  else run();
}

function show(items: Item[]) {
  if (!items.length) return;
  const last = items[items.length - 1];
  const counts: Record<string, number> = {};
  for (const i of items) counts[i.kind] = (counts[i.kind] ?? 0) + 1;
  const one = items.length === 1;
  const body = prefs.titles && last.title ? last.title : `${summary(counts)}${store.get().hosts.length > 1 ? " · " + last.host : ""}`;
  const tag = one ? last.key : "dun-acp.waiting";
  const opts: NotificationOptions = { body, tag, icon: "/icon-192.png", data: { host: last.host, open: last.open } };
  try {
    const n = new Notification(one ? "Waiting on you" : `${items.length} things wait on you`, opts);
    n.onclick = () => {
      n.close();
      window.focus();
      openItem(last.host, last.open);
    };
  } catch {
    // A browser that shows them only from a worker (Chrome on Android): a host's registration's, whose click opens it as a push's does.
    void navigator.serviceWorker
      ?.getRegistrations()
      .then((rs) => rs[0]?.showNotification(one ? "Waiting on you" : `${items.length} things wait on you`, opts))
      .catch(() => {});
  }
}

let checking = false;
let again = false;
let lastSig = "";
/** Compares what waits with what was shown, and shows what is new (only when what waits, or what the desk has read, changed: the store changes often). */
async function check() {
  if (!prefs.on || env().permission !== "granted") return;
  const sig = [
    currentItems()
      .map((i) => i.key)
      .join(" "),
    Object.keys(loggedNow()).join(" "),
    store
      .get()
      .hosts.map((h) => h.name + (plansLoaded(h.name) ? "+" : ""))
      .join(" "),
  ].join("|");
  if (sig === lastSig) return;
  lastSig = sig;
  if (checking) {
    again = true;
    return;
  }
  checking = true;
  try {
    const items = currentItems();
    let show1: Item[] = [];
    await withSeen((seen) => {
      const r = step(seen, items, goneKnown, Date.now());
      show1 = r.show;
      return r.seen;
    });
    show(show1.filter((i) => !pushed[i.host])); // a host with this device's subscription pushes its own
  } finally {
    checking = false;
    if (again) {
      again = false;
      lastSig = ""; // what changed while it ran is read now
      void check();
    }
  }
}

// ---- opening an item

/** Opens what a notification is about: an ask full screen, a waiting session's window. */
export function openItem(host: string, open: string) {
  if (open.startsWith("ask:")) {
    openAsk(host, open.slice(4));
    return;
  }
  if (open.startsWith("wait:")) {
    const [agent, ...rest] = open.slice(5).split("/");
    const sid = rest.join("/");
    const key = sessionKey(host, agent, sid);
    if (store.get().sessions[key]) store.reopenSession(key);
    else store.resumeSession(host, agent, sid, loggedNow()[host]?.find((l) => l.agent === agent && l.sessionId === sid)?.cwd ?? "");
  }
}

/** A ?open= the worker's click opened this window with: host, a newline, the item. Taken out of the address. */
function takeOpenParam(): { host: string; open: string } | null {
  const u = new URL(location.href);
  const v = u.searchParams.get("open");
  if (!v) return null;
  u.searchParams.delete("open");
  history.replaceState(history.state, "", u.pathname + u.search + u.hash);
  const [host, open] = v.split("\n");
  return host && open ? { host, open } : null;
}

/** Opens o once the desk has its hosts (its saved layout is back). */
function openWhenReady(o: { host: string; open: string }) {
  const ready = () => store.get().authed === true && store.get().hosts.length > 0;
  if (ready()) return openItem(o.host, o.open);
  const off = store.subscribe(() => {
    if (!ready()) return;
    off();
    openItem(o.host, o.open);
  });
}

// ---- start

let started = false;
/** Starts the notifications (main.tsx, the desk's windows only, not a pop-out). */
export function startNotify() {
  if (started || store.get().popout) return;
  started = true;
  const o = takeOpenParam();
  if (o) openWhenReady(o);
  navigator.serviceWorker?.addEventListener?.("message", (e: MessageEvent) => {
    if (e.data?.type === "dun-open" && typeof e.data.host === "string" && typeof e.data.open === "string") openItem(e.data.host, e.data.open);
  });
  navigator.serviceWorker?.startMessages?.(); // a worker's click's message, before the page has loaded too
  let hosts = "";
  const sync = () => {
    const names = store
      .get()
      .hosts.filter((h) => h.reachable)
      .map((h) => h.name)
      .join("\n");
    if (names !== hosts) {
      hosts = names;
      if (prefs.on) void subscribeAll(false); // a host added since
    }
    void check();
  };
  store.subscribe(sync);
  onPlans(sync);
  onLogged(sync);
  // While on, the hosts' asks and rows are read even with no list showing
  // them: once (FRESH_MS shares a read with the side bar's), then again on
  // each change of the host's model (plans.ts, recent.ts): no clock.
  const follow = () => {
    if (!prefs.on) return;
    for (const h of store.get().hosts) {
      if (!h.reachable) continue;
      void refreshPlans(h.name);
      void refreshLogged(h.name);
      followModel(h.name);
    }
  };
  follow();
  subs.add(follow); // turned on
  let followed = "";
  store.subscribe(() => {
    const names = store.get().hosts.filter((h) => h.reachable).map((h) => h.name).join("\n");
    if (names === followed) return;
    followed = names; // a host added or reachable again
    follow();
  });
  addEventListener("storage", (e) => {
    if (e.key === PREFS_KEY || e.key === PUSH_KEY) {
      prefs = { on: false, titles: false, ...readJSON<Partial<Prefs>>(PREFS_KEY, {}) };
      pushed = readJSON(PUSH_KEY, {});
      emit();
    }
  });
}
