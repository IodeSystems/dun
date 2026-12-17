// The desk as an installed app (docs/dun-acp.md "The desk as an app"; Carl
// 2026-12-11: "no install pwa on the client? I'd like to be able to
// install it as an app on osx"). The manifest and icons are static files
// (desk/public); this is what the page does about it:
//
//   - the install offer in the side bar's foot: the browser's own prompt
//     where it has one (Chrome, Edge: beforeinstallprompt), a one-line hint
//     where it has none (Safari on macOS: File → Add to Dock; iOS: Share →
//     Add to Home Screen), nothing once it runs installed;
//   - the app's badge: the sessions waiting on the person (a permission, a
//     form) plus the open plan asks, a session counted once when its ask is
//     why it waits (notify.ts badgeCount), cleared at none, where the
//     browser has the Badging API;
//   - each window's title: the focused window (a session by its title), so
//     the Dock's and the window switcher's lists say which is which.
//
// The service worker (public/sw.js) is push only, registered by notify.ts
// when the person turns notifications on: no browser needs one to install
// the desk, and the desk does nothing offline (docs/decisions.md).

import { focusedOf } from "./phone/model";
import { winTitle } from "./hosts";
import { status, type Session } from "./session";
import * as store from "./store";
import { badgeCount, waitingSessions } from "./notify";
import { onPlans, plansNow } from "./plans/plans";
import { loggedNow, onLogged } from "./recent";

/** How many sessions wait on the person: the app badge's count. */
export function waitingCount(sessions: Record<string, Session>): number {
  let n = 0;
  for (const s of Object.values(sessions)) if (status(s) === "waiting") n++;
  return n;
}

/**
 * A window's title for the browser's window: as its tab says (a session's
 * name: its title, else its folder's name; hosts.ts sessionName).
 */
export function windowLabel(st: Pick<store.State, "wins" | "sessions" | "host">, id: string | undefined): string {
  const w = id ? st.wins[id] : undefined;
  if (!w) return "";
  return winTitle(w, st.host, st.sessions);
}

/** The page's title: a pop-out's one window; the desk's focused window, then dun. */
export function pageTitle(st: Pick<store.State, "wins" | "sessions" | "host" | "layout" | "popout">): string {
  if (st.popout) return windowLabel(st, st.popout) || "dun";
  const l = windowLabel(st, focusedOf(st.layout));
  return l ? `${l} — dun` : "dun";
}

/** Whether a link leaves the desk: another origin (http or https), not this page's. */
export function leavesDesk(href: string, here: string): boolean {
  try {
    const u = new URL(href, here);
    return (u.protocol === "http:" || u.protocol === "https:") && u.origin !== new URL(here).origin;
  } catch {
    return false;
  }
}

// ---- the install offer

export interface InstallEnv {
  /** The page runs as an installed app (display-mode standalone, or iOS's navigator.standalone). */
  installed: boolean;
  /** The browser fired beforeinstallprompt and its prompt is kept. */
  prompt: boolean;
  userAgent: string;
  /** navigator.maxTouchPoints: an iPad says it is a Mac, with touch. */
  touch: number;
}

export type Offer = { kind: "prompt"; text: string } | { kind: "hint"; text: string } | null;

/** Safari's major version (its "Version/17.4 … Safari/"), or 0 when it is not Safari. */
export function safariVersion(ua: string): number {
  if (!/Safari\//.test(ua) || /Chrome|Chromium|CriOS|FxiOS|EdgiOS|Edg\/|OPR\/|Android/.test(ua)) return 0;
  const m = /Version\/(\d+)/.exec(ua);
  return m ? Number(m[1]) : 0;
}

/** What the side bar offers to install the desk as an app, if anything. */
export function installOffer(env: InstallEnv): Offer {
  if (env.installed) return null;
  if (env.prompt) return { kind: "prompt", text: "Install dun as an app" };
  const ios = /iPhone|iPad|iPod/.test(env.userAgent) || (/Macintosh/.test(env.userAgent) && env.touch > 1);
  const v = safariVersion(env.userAgent);
  if (ios && (v || /CriOS|FxiOS|EdgiOS/.test(env.userAgent))) return { kind: "hint", text: "Install: Share → Add to Home Screen" };
  if (/Macintosh/.test(env.userAgent) && v >= 17) return { kind: "hint", text: "Safari: File → Add to Dock" };
  return null; // Firefox on the desktop, an older Safari, a Chrome that has not offered (already installed, or not a secure page)
}

interface InstallPrompt extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

let kept: InstallPrompt | null = null;
let installedNow = false;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((f) => f());

function runsInstalled(): boolean {
  if (installedNow) return true;
  if (typeof matchMedia === "undefined") return false;
  return ["standalone", "window-controls-overlay", "minimal-ui", "fullscreen"].some((m) => matchMedia(`(display-mode: ${m})`).matches) || (navigator as any).standalone === true;
}

/** This browser's install environment now. */
export function installEnv(): InstallEnv {
  return { installed: runsInstalled(), prompt: !!kept, userAgent: navigator.userAgent, touch: navigator.maxTouchPoints ?? 0 };
}

/** Subscribes to changes of the install offer (the prompt kept, the app installed). */
export function onInstallChange(f: () => void): () => void {
  listeners.add(f);
  return () => listeners.delete(f);
}

/** Shows the browser's install prompt kept from beforeinstallprompt. */
export async function install(): Promise<void> {
  const p = kept;
  if (!p) return;
  kept = null; // a prompt shows once
  changed();
  await p.prompt();
  const { outcome } = await p.userChoice.catch(() => ({ outcome: "dismissed" as const }));
  if (outcome === "accepted") installedNow = true;
  changed();
}

// ---- the badge

type Badging = { setAppBadge?: (n?: number) => Promise<void>; clearAppBadge?: () => Promise<void> };

/** Sets the app's badge to n (cleared at 0); nothing where there is no Badging API. */
export function setBadge(n: number, nav: Badging = navigator as Badging): void {
  try {
    const p = n > 0 ? nav.setAppBadge?.(n) : nav.clearAppBadge?.();
    void p?.catch(() => {}); // not installed, or not allowed: nothing to show
  } catch {
    /* no Badging API */
  }
}

let started = false;
/** Starts the install offer's listeners, the badge and the titles; once, at startup. */
export function startApp() {
  if (started) return;
  started = true;
  addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault(); // no mini-infobar: the side bar offers it
    kept = e as InstallPrompt;
    changed();
  });
  addEventListener("appinstalled", () => {
    kept = null;
    installedNow = true;
    changed();
  });
  if (typeof matchMedia !== "undefined") matchMedia("(display-mode: standalone)").addEventListener?.("change", changed);
  // A link to another site opens in the browser, never in the app's window
  // (where it would replace the desk): one without a target gets _blank.
  addEventListener(
    "click",
    (e) => {
      const a = (e.target as Element | null)?.closest?.("a[href]") as HTMLAnchorElement | null;
      if (a && !a.target && !a.hasAttribute("download") && leavesDesk(a.href, location.href)) {
        a.target = "_blank";
        a.rel = "noopener noreferrer";
      }
    },
    true,
  );

  let badge = -1;
  let title = "";
  const sync = () => {
    const st = store.get();
    // The badge is the app's, one for all its windows: the desk sets it, a
    // pop-out (one session of the desk's) leaves it alone.
    if (!st.popout) {
      const n = badgeCount(plansNow().asks, waitingSessions(st.sessions, loggedNow()));
      if (n !== badge) setBadge((badge = n));
    }
    const t = pageTitle(st);
    if (t !== title) document.title = title = t;
  };
  store.subscribe(sync);
  onPlans(sync);
  onLogged(sync);
  sync();
}
