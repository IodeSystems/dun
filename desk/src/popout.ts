// A window broken out of the desk into its own browser window (Carl
// 2026-12-11: "there should be a way to break a tab out into its own
// window"; docs/dun-acp.md "Pop-out windows").
//
// The pop-out is the desk's own page at /?win=<id>: it boots as the desk
// does (its own gateway calls, its own ACP connection or relay tunnels,
// so it works on its own once open), shows only that window, full size,
// and saves nothing. The desk keeps the window in its layout, shown as
// "in its own window" with Bring back, until the pop-out goes.
//
// The two talk over a BroadcastChannel (same origin, same browser):
//
//	pop-out → desks   out {id}      it shows id (at start, and to every who)
//	                  gone {id}     its page is going (closed, or reloading)
//	                  win {win}     the window changed (a terminal's shell, a browser's id)
//	                  back {id}     bring it back (the pop-out's button); a desk answers ack
//	                  close {id}    closed for good (its ×, a shell that ended)
//	                  open {win}    a new window it opened (a file a session links): the desk opens it
//	                  left {id}     it let go of its session on the gateway (before it closes on the desk's word)
//	desk → pop-outs   who           which windows are out? (at start, and every POLL_MS without locks)
//	                  back {id}     the desk's Bring back: the pop-out closes
//	                  close {id}    the desk closed it: the pop-out closes
//	                  ack {id}      it is back on a desk
//
// The window as the desk had it is kept in localStorage (store.POPOUT_KEY),
// which the pop-out reads, so a reload of either side keeps it: a desk
// that starts with one kept takes it as out until no pop-out says so.
// Whether the pop-out still lives: a Web Lock it holds (secure pages; the
// desk waits on it, so a crash counts), else its answers to who; and the
// desk's own handle to the window while it has one (window.closed).

import * as editor from "./editor/state";
import * as store from "./store";
import { hooks as termHooks } from "./term/open";
import * as wm from "./wm";

export type Msg =
  | { t: "out"; id: string }
  | { t: "gone"; id: string }
  | { t: "win"; win: store.Win }
  | { t: "open"; win: store.Win }
  | { t: "back"; id: string; from: "desk" | "popout" }
  | { t: "close"; id: string; from: "desk" | "popout" }
  | { t: "who" }
  | { t: "ack"; id: string }
  | { t: "left"; id: string };

const CHANNEL = "dun-acp.popout";
const LOCK = "dun-acp.popout.";
const POLL_MS = 10_000; // who, without Web Locks
const GONE_MS = 2_000; // a "gone" waits this long for the same window to say "out" again (a reload)
const ACK_MS = 600; // the pop-out's Bring back waits this long for a desk

let chan: BroadcastChannel | null = null;
const post = (m: Msg) => chan?.postMessage(m);

/** The pop-out's address: this page, showing window id alone. */
export function popoutURL(id: string, base = location.href): string {
  const u = new URL(base);
  u.search = "?win=" + encodeURIComponent(id);
  u.hash = "";
  return u.toString();
}

/** The browser window's name: popping the same window again reaches the same one. */
export const popoutName = (id: string) => "dun-win-" + id.replace(/[^A-Za-z0-9_-]/g, "_");

/** window.open's features: the tile's size, where it is on the screen. */
export function popoutFeatures(r: { x: number; y: number; w: number; h: number } | null, screenX = 0, screenY = 0, chromeH = 0): string {
  const w = Math.max(420, Math.round(r?.w ?? 900));
  const h = Math.max(320, Math.round(r?.h ?? 700));
  const left = Math.round(screenX + (r?.x ?? 80));
  const top = Math.round(screenY + chromeH + (r?.y ?? 80));
  return `popup,width=${w},height=${h},left=${left},top=${top}`;
}

/** The ids a desk starting up takes as out: those kept in this browser that it has. */
export function keptOut(keys: string[], wins: Record<string, unknown>): string[] {
  return keys.filter((k) => k.startsWith(store.POPOUT_KEY)).map((k) => k.slice(store.POPOUT_KEY.length)).filter((id) => id in wins);
}

function storageKeys(): string[] {
  const out: string[] = [];
  for (let i = 0; i < localStorage.length; i++) out.push(localStorage.key(i)!);
  return out;
}

const locks = (): LockManager | null => (typeof navigator !== "undefined" && navigator.locks ? navigator.locks : null);

// ---- the desk's side

const handles = new Map<string, Window>(); // the windows this page opened
const watched = new Set<string>(); // ids whose lock the desk waits on
const goneTimers = new Map<string, ReturnType<typeof setTimeout>>();
let ready = false; // the desk has its windows (and asked who is out)
let answered = new Set<string>(); // ids that said out since the last who

function setPopped(id: string, on: boolean) {
  const st = store.get();
  if (!!st.popped[id] === on) return;
  const popped = { ...st.popped };
  if (on) popped[id] = true;
  else delete popped[id];
  store.set({ popped });
  // A terminal's client goes while it is out (the pop-out has its own,
  // and two would fight over the shell's size); a new one reattaches with
  // the scrollback when it is back.
  if (on && st.wins[id]?.kind === "terminal") termHooks.closed?.(id);
}

/** It is back on the desk: shown in its tile again, forgotten in this browser. */
function unpop(id: string) {
  clearTimeout(goneTimers.get(id));
  goneTimers.delete(id);
  handles.delete(id);
  localStorage.removeItem(store.POPOUT_KEY + id);
  setPopped(id, false);
}

function out(id: string) {
  clearTimeout(goneTimers.get(id));
  goneTimers.delete(id);
  answered.add(id);
  if (!ready) return; // the desk's who asks again once it has its windows
  if (!store.get().wins[id]) {
    post({ t: "close", id, from: "desk" }); // not this desk's (closed meanwhile)
    return;
  }
  setPopped(id, true);
  watch(id);
}

/** Waits on the pop-out's lock: when it is free, the pop-out is gone. */
function watch(id: string) {
  const lm = locks();
  if (!lm || watched.has(id)) return;
  watched.add(id);
  void lm.request(LOCK + id, () => {
    watched.delete(id);
    if (store.get().popped[id]) unpop(id);
  });
}

// The desk waiting for a pop-out it closed to let go of its session
// (store.closeWin, before it asks the gateway to close the session as empty).
const leftWaits = new Map<string, () => void>();
const LEFT_MS = 2_000; // a pop-out that does not say left (gone, or an older page)

/** Resolves when window id's pop-out says it let go of its session, or after LEFT_MS. */
export function waitLeft(id: string): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(done, LEFT_MS);
    function done() {
      clearTimeout(t);
      if (leftWaits.get(id) === done) leftWaits.delete(id);
      resolve();
    }
    leftWaits.get(id)?.();
    leftWaits.set(id, done);
  });
}
store.popoutHooks.left = waitLeft;
store.popoutHooks.show = (id) => showPopout(id);

export function onDeskMsg(m: Msg) {
  switch (m.t) {
    case "left":
      leftWaits.get(m.id)?.();
      return;
    case "out":
      return out(m.id);
    case "gone": {
      // A reload says gone, then out again: wait a moment before it is back.
      clearTimeout(goneTimers.get(m.id));
      goneTimers.set(m.id, setTimeout(() => unpop(m.id), GONE_MS));
      return;
    }
    case "win": {
      const st = store.get();
      if (st.wins[m.win.id]) store.set({ wins: { ...st.wins, [m.win.id]: m.win } });
      return;
    }
    case "open": {
      const st = store.get();
      store.openOnce(m.win.id, () => store.set({ wins: { ...st.wins, [m.win.id]: m.win }, layout: store.placed(st, m.win.id, "new") }));
      return;
    }
    case "back":
      if (m.from !== "popout") return;
      if (store.get().wins[m.id]) {
        unpop(m.id);
        store.focusWin(m.id);
        post({ t: "ack", id: m.id });
      }
      return;
    case "close":
      if (m.from !== "popout") return;
      unpop(m.id);
      if (store.get().wins[m.id]) store.closeWin(m.id);
      return;
  }
}

/**
 * Pops window id out into its own browser window (the tile's button,
 * keyboard mode's o, a tab dragged out). Placed as its tile is; a tab
 * dropped past the page's edge gives `at`, where it was let go (page
 * coordinates), and the window opens there.
 */
export function popOut(id: string, at?: { x: number; y: number }) {
  const st = store.get();
  const win = st.wins[id];
  if (!win || st.phone || st.popout) return;
  if (st.popped[id]) return showPopout(id);
  if (win.kind === "editor" && editor.hooks.status?.(win.host, win.path) === "dirty") {
    store.toast("Save the file first: the window on its own opens it as it is saved.");
    return;
  }
  localStorage.setItem(store.POPOUT_KEY + id, JSON.stringify(win));
  const tile = document.querySelector(`[data-win="${CSS.escape(id)}"]`)?.getBoundingClientRect();
  const chromeH = Math.max(0, window.outerHeight - window.innerHeight);
  let r = tile ? { x: tile.x, y: tile.y, w: tile.width, h: tile.height } : null;
  if (at) r = { x: at.x - 40, y: at.y - 12, w: r?.w ?? 900, h: r?.h ?? 700 };
  const w = window.open(popoutURL(id), popoutName(id), popoutFeatures(r, window.screenX, window.screenY, chromeH));
  if (!w) {
    localStorage.removeItem(store.POPOUT_KEY + id);
    store.toast(`The browser blocked the new window: allow pop-ups for ${location.host} (the icon at the end of the address bar), then Pop out again.`);
    return;
  }
  handles.set(id, w);
  setPopped(id, true);
}

/** Brings the pop-out's window to the front, when this page opened it. */
export function showPopout(id: string) {
  const w = handles.get(id);
  if (w && !w.closed) w.focus();
  else store.toast("It is in its own browser window: switch to it, or Bring back.");
}

/** The desk's Bring back: the pop-out closes, the tile shows it again. */
export function bringBack(id: string) {
  post({ t: "back", id, from: "desk" });
  const w = handles.get(id);
  unpop(id);
  try {
    w?.close();
  } catch {
    /* the pop-out closes itself on back */
  }
  store.focusWin(id);
}

function startDesk() {
  // Kept from before a reload: out until shown otherwise.
  const kept = new Set<string>();
  const adopt = () => {
    if (ready || !store.get().layout.root) return;
    ready = true;
    const st = store.get();
    for (const id of keptOut(storageKeys(), st.wins)) {
      kept.add(id);
      setPopped(id, true);
    }
    post({ t: "who" });
    const lm = locks();
    if (lm) {
      // Held: watched; not held: gone while the desk was away.
      void lm.query().then((q) => {
        const held = new Set((q.held ?? []).map((l) => l.name));
        for (const id of kept) {
          if (held.has(LOCK + id)) watch(id);
          else if (!answered.has(id)) unpop(id);
        }
      });
    } else {
      setTimeout(() => {
        for (const id of kept) if (!answered.has(id)) unpop(id);
      }, GONE_MS);
    }
  };
  // The desk's windows come with its load; a closed window's record goes.
  store.subscribe(() => {
    adopt();
    const st = store.get();
    for (const id of Object.keys(st.popped)) {
      if (!st.wins[id]) {
        post({ t: "close", id, from: "desk" });
        unpop(id);
      }
    }
  });
  adopt();
  setInterval(() => {
    for (const [id, w] of handles) if (w.closed && store.get().popped[id]) unpop(id);
  }, 1000);
  if (!locks()) {
    // No locks (a page not on https or localhost): who, and those that did not answer the last are gone.
    setInterval(() => {
      for (const id of Object.keys(store.get().popped)) if (!answered.has(id) && !handles.get(id)) unpop(id);
      answered = new Set();
      post({ t: "who" });
    }, POLL_MS);
  }
}

// ---- the pop-out's side

let leaving = false; // closing on the desk's word: not said back

export function onPopoutMsg(m: Msg) {
  const id = store.get().popout;
  if (!id) return;
  switch (m.t) {
    case "who":
      post({ t: "out", id });
      return;
    case "close":
      if (m.id !== id || m.from !== "desk") return;
      leaving = true;
      // Its session let go of first: the desk asks next whether it was empty.
      void store.leaveSession(store.get().wins[id]).then(() => {
        post({ t: "left", id });
        window.close();
        setTimeout(() => store.set({ popoutDone: "closed" }), 300);
      });
      return;
    case "back":
      if (m.id !== id || m.from !== "desk") return;
      leaving = true;
      window.close();
      // A page the person opened by hand cannot close itself: say so.
      setTimeout(() => store.set({ popoutDone: m.t === "back" ? "back" : "closed" }), 300);
      return;
    case "ack":
      if (m.id === id) acked = true;
      return;
  }
}

let acked = false;

/** The pop-out's Bring back: to the desk that has it, else this page becomes the desk. */
export function popoutBack() {
  const id = store.get().popout;
  if (!id) return;
  acked = false;
  post({ t: "back", id, from: "popout" });
  setTimeout(() => {
    leaving = true;
    if (acked) {
      window.close();
      return;
    }
    // No desk open in this browser: this page is the desk now.
    localStorage.removeItem(store.POPOUT_KEY + id);
    location.replace(popoutURL(id).replace(/\?.*$/, ""));
  }, ACK_MS);
}

function startPopout(id: string) {
  const say = () => post({ t: "out", id });
  const lm = locks();
  if (lm) void lm.request(LOCK + id, () => (say(), new Promise<void>(() => {}))); // held while the page lives
  else say();
  addEventListener("pagehide", () => !leaving && post({ t: "gone", id }));
  // What the window becomes (a shell's id, a title) goes to the desk and
  // to what a reload reads; closed here (its ×, a shell that ended), it
  // closes on the desk.
  let last = store.get().wins[id];
  store.subscribe(() => {
    const st = store.get();
    // Anything else it opens (a file a session links, a terminal) opens on the desk.
    const others = Object.values(st.wins).filter((w) => w.id !== id);
    if (others.length) {
      for (const w of others) post({ t: "open", win: w });
      store.set({ wins: st.wins[id] ? { [id]: st.wins[id] } : {}, layout: st.wins[id] ? wm.open(wm.empty, id) : wm.empty });
      store.toast(others.length === 1 ? "Opened on the desk." : `Opened ${others.length} windows on the desk.`);
      return;
    }
    const w = st.wins[id];
    if (w === last) return;
    const had = last;
    last = w;
    if (w) {
      localStorage.setItem(store.POPOUT_KEY + id, JSON.stringify(w));
      post({ t: "win", win: w });
    } else if (had && !leaving) {
      leaving = true;
      localStorage.removeItem(store.POPOUT_KEY + id);
      // Its session let go of first, so the desk's close does not count
      // this page as another desk showing it (emptyclose.ts).
      void store.leaveSession(had).then(() => {
        post({ t: "close", id, from: "popout" });
        window.close();
        setTimeout(() => store.set({ popoutDone: "closed" }), 300);
      });
    }
  });
}

/** Starts the desk's or the pop-out's half; once, at start (main.tsx). */
export function startPopouts() {
  if (chan || typeof BroadcastChannel === "undefined") return;
  chan = new BroadcastChannel(CHANNEL);
  const id = store.get().popout;
  chan.onmessage = (e: MessageEvent<Msg>) => (id ? onPopoutMsg(e.data) : onDeskMsg(e.data));
  if (id) startPopout(id);
  else startDesk();
}
