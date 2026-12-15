// The hostless app (docs/relay.md "The app, hostless, and adding hosts"):
// when the desk is served by `dun-acp serve --hostless` it has no gateway
// of its own. It keeps this device's keys and its system in IndexedDB,
// opens a tunnel through the relay to each host of the system, and answers
// the desk's gateway calls itself: /h/<host>/<route> goes through that
// host's tunnel to its gateway (so the desk above barely changes), /hosts
// is made from the system's hosts, and the desk's layout stays in this
// browser. net.ts sends the desk's calls here when the app is hostless.

import { useSyncExternalStore } from "react";

import { fromStored, generate, idbDelete, idbGet, idbPut, type DeviceKeys, type StoredKeys } from "./devkey";
import { hostsOf, removeFromSystem, type HostRef, type LocalSystem, type MemberRef } from "./flows";
import { admission, confirmCode, drop, redeem, seen as relaySeen, sendCode, vouch, type Admission, type SeenHost, type Who } from "./admit";
import { b64, equal, fromB64, type Bytes } from "./bytes";
import { relaySystemID, verifyList, type Entry } from "./system";
import { HostTunnel, TunnelSocket, tunnelFetch, type TunnelCause, type TunnelPath, type TunnelState } from "./tunnel";
import { openRTC, supported as rtcSupported, type RTCAnswer, type RTCOffer } from "./rtc";
import { afterAttempt, afterDrop, afterNetworkChange, freshRTC, idleRTC, rtcBackoff, rtcWhyNot, type NetKind, type RTCView } from "./pathplan";
import { watchSocket } from "../debug/instrument";

/** What the app knows of a host's direct path on this machine (docs/relay.md "As built (direct: loopback)"). */
export interface DirectView {
  /** The host's loopback address (ws://127.0.0.1:<port>/tunnel/<nonce>), as it told us inside the tunnel; "" if none. */
  addr: string;
  /**
   * none: the host announced no direct path (yet); untried; trying;
   * connected; failed (nothing answered: another machine, or the host
   * restarted); blocked (the browser refused local access); ask (the
   * browser will ask the person first); off (the person prefers the relay).
   */
  state: "none" | "untried" | "trying" | "connected" | "failed" | "blocked" | "ask" | "off";
  why: string;
  /** When it was last tried (ms since the epoch), 0 if never. */
  at: number;
}

export interface HostView {
  label: string; // the desk's name for it: /h/<label>/
  ref: HostRef;
  state: TunnelState;
  why: string;
  /** The path the host's frames take now. */
  path: TunnelPath;
  /** The loopback path (this machine). */
  direct: DirectView;
  /** The WebRTC path (any network both are on: LAN, VPN, internet). */
  rtc: RTCView;
  /** The host announced WebRTC (/_sys/paths). */
  rtcOffered: boolean;
  /** The last handshake's time per path (ms). */
  handshakeMs: Partial<Record<TunnelPath, number>>;
  /** The person prefers the relay for this host (kept in this browser). */
  preferRelay: boolean;
  /** The host's dun-acp version and whether it is a signed release (from /_sys/paths). */
  version: string;
  release: boolean;
  /** Why the relay path last failed (status.ts says it in words). */
  cause: TunnelCause;
  /** The host's OS as it last said (/_sys/paths, kept in this browser), "" not known. */
  os: string;
  /** It answered without /_sys/paths: older than this app. */
  old: boolean;
  /** When this browser last had its tunnel open (ms; kept), 0 never. */
  lastReached: number;
}

export type Dialog =
  | null
  | { kind: "addHost"; replaces?: string } // replaces: the host being paired again (its label)
  | { kind: "addDevice" }
  | { kind: "system"; redeem?: boolean } // redeem: with the invite form open
  | { kind: "path"; mailbox: string };

export interface HostlessState {
  /** The desk is the hostless app (null: not known yet). */
  on: boolean | null;
  /** setup: no system in this browser yet; ready: a system. */
  phase: "setup" | "ready";
  sys: LocalSystem | null;
  hosts: HostView[];
  dialog: Dialog;
  extractable: boolean;
  /** The relay's public URL, as `serve --hostless --public-url` says (else this page's origin). */
  publicURL: string;
  /** The serving dun-acp's version, and whether it is a signed release's build (else a development build). */
  version: string;
  release: boolean;
  /** The newest signed release's dun-acp, from the app's own check (/relay/info; "" not known). */
  latest: string;
  /** The serving relay is invite-only (/relay/info): creating a system takes an invite. */
  invite: boolean;
  /** The system's relay id (acpsys.RelaySystemID), what an invite-only relay knows it by. */
  relaySys: string;
  /** What the system's relay says of it, its user included (null: not asked yet, or it did not answer). */
  admission: Admission | null;
  /** Why the last admission check failed ("" it did not): the way in is offered regardless. */
  admissionError: string;
  /** What the relay says of each host's mailbox (by mailbox): online, last seen, removed. */
  seen: Record<string, SeenHost>;
  /** Since when the relay keeps last seen (its start), 0 not known. */
  relayStarted: number;
  /**
   * The browser's loopback permission (Chrome's Local Network Access,
   * "loopback-network"): unsupported where the browser has no such
   * permission or does not gate this page (one on loopback itself), so
   * loopback goes through.
   */
  loopback: "unknown" | "granted" | "prompt" | "denied" | "unsupported";
  /** The STUN servers for the WebRTC path: the relay's (/relay/info), or this browser's own (STUN_KEY); none: host candidates only. */
  stun: string[];
}

let st: HostlessState = {
  on: null,
  phase: "setup",
  sys: null,
  hosts: [],
  dialog: null,
  extractable: false,
  publicURL: "",
  version: "",
  release: false,
  latest: "",
  invite: false,
  relaySys: "",
  admission: null,
  admissionError: "",
  seen: {},
  relayStarted: 0,
  loopback: "unknown",
  stun: [],
};
const subs = new Set<() => void>();
const set = (p: Partial<HostlessState>) => {
  st = { ...st, ...p };
  for (const f of subs) f();
};

export const get = () => st;
/** Calls f after every change; returns the unsubscribe. */
export function subscribe(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}
export function useHostless<T>(sel: (s: HostlessState) => T): T {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => sel(st),
    () => sel(st), // server rendering (tests)
  );
}
export const openDialog = (d: Dialog) => set({ dialog: d });

/** Whether the desk is hostless (asks the server once). */
export function active(): boolean {
  return st.on === true;
}

export async function detect(): Promise<boolean> {
  try {
    const r = await fetch("/relay/info", { cache: "no-store" });
    const j = r.ok && (r.headers.get("Content-Type") ?? "").includes("json") ? await r.json() : null;
    set({
      on: j?.hostless === true,
      publicURL: typeof j?.public === "string" ? j.public.replace(/\/+$/, "") : "",
      version: typeof j?.version === "string" ? j.version : "",
      release: j?.release === true,
      latest: typeof j?.latest === "string" ? j.latest : "",
      invite: j?.invite === true,
      stun: Array.isArray(j?.stun) ? j.stun.filter((u: unknown) => typeof u === "string" && /^stuns?:/.test(u)).slice(0, 4) : [],
    });
  } catch {
    set({ on: false });
  }
  return st.on === true;
}

let keys: DeviceKeys | null = null;

/** This device's keys, made (non-extractable where the browser can) on first use. */
export async function deviceKeys(): Promise<DeviceKeys> {
  if (keys) return keys;
  const stored = await idbGet<StoredKeys>("device");
  if (stored) keys = fromStored(stored);
  else {
    const g = await generate();
    await idbPut("device", g.stored);
    keys = g.keys;
  }
  set({ extractable: keys.extractable });
  return keys;
}

/** Loads the system this browser holds; false when there is none yet. */
export async function load(): Promise<boolean> {
  const sys = await idbGet<LocalSystem>("system");
  if (!sys) {
    set({ phase: "setup" });
    return false;
  }
  await deviceKeys();
  await adopt(sys, false);
  return true;
}

/** Keeps sys as this browser's system and connects to its hosts. */
export async function adopt(sys: LocalSystem, persist = true) {
  await verifyList(sys.entries, 0).catch(async (e) => {
    // Before its first host the list has only this device's entry.
    if (sys.entries.length !== 1) throw e;
  });
  if (persist) await idbPut("system", sys);
  set({ sys, phase: "ready", relaySys: await relaySystemID(sys.entries[0].system) });
  void refreshAdmission();
  await connectHosts();
  void refreshSeen();
}

/**
 * Asks the system's relay whether it admits the system. A failed check
 * keeps its reason (admissionError): the screens still offer to redeem an
 * invite, and the redemption says whether one is needed.
 */
export async function refreshAdmission() {
  const sys = st.sys;
  if (!sys) return;
  await takeAdmission((async () => admission(sys.relay, await relaySystemID(sys.entries[0].system), (await deviceKeys()).sign))());
}

/** Keeps what an admission check said, or why it failed. */
export async function takeAdmission(check: Promise<Admission>) {
  try {
    set({ admission: await check, admissionError: "" });
  } catch (e) {
    set({ admission: null, admissionError: e instanceof Error ? e.message : String(e) });
  }
}

/** Sets the app's state (tests). */
export const testSet = (p: Partial<HostlessState>) => set(p);

/** Asks the relay when it last saw each host (and which the system removed there); then gives waiting removals to hosts that are back. */
export async function refreshSeen() {
  const sys = st.sys;
  if (!sys) return;
  const mbs = [...new Set([...st.hosts.map((h) => h.ref.mailbox), ...(sys.notices ?? []).map((n) => n.mailbox)])];
  if (!mbs.length) return;
  try {
    const inviteOnly = st.admission?.invite ?? st.invite;
    const r = await relaySeen(sys.relay, st.relaySys || (await relaySystemID(sys.entries[0].system)), mbs, inviteOnly ? (await deviceKeys()).sign : undefined);
    set({ seen: r.hosts, relayStarted: r.started });
  } catch {
    return; // an older relay, or none: the app's own last reach is shown
  }
  void deliverNotices();
}

/** The host's Try again: dial now past the backoff, ask the relay again, take a newer list from a host that is on. */
export async function retryHost(mailbox?: string) {
  for (const [mb, t] of tunnels) if (!mailbox || mb === mailbox) t.retryNow();
  await Promise.allSettled([refreshAdmission(), refreshSeen()]);
  for (const [mb, t] of tunnels) if (t.state === "open") void syncFrom(mb);
}

const REACHED_KEY = "dun-acp.hostless.reached."; // + mailbox: when this browser last had its tunnel open
const OS_KEY = "dun-acp.hostless.os."; // + mailbox: the host's OS, as it last said
const storedNum = (k: string) => Number(localStorage.getItem(k)) || 0;

function reached(mailbox: string) {
  const now = Date.now();
  localStorage.setItem(REACHED_KEY + mailbox, String(now));
  patchHost(mailbox, () => ({ lastReached: now }));
}

/**
 * Removes a host or a device from the system (docs/relay.md "Removing a
 * host or a device"): code is the authenticator's. The signed entry is
 * applied by a host that is on (flows.removeFromSystem); the relay is told
 * (an invite-only one drops it, closing a removed host's link); a removed
 * host that could not be told, on an open relay, is told when it is next
 * on. Removing this device itself is leaveSystem.
 */
export async function removeMember(m: MemberRef, code: string): Promise<{ by: string; relay: string }> {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  const k = await deviceKeys();
  const open = (h: HostRef) => tunnels.get(h.mailbox)?.state === "open";
  const r = await removeFromSystem(sys, m, code, k, sysCall, open);
  let relay = "";
  let next = r.sys;
  try {
    const d = await drop(sys.relay, st.relaySys || (await relaySystemID(sys.entries[0].system)), k.sign, [m.key]);
    relay = d.open ? "open" : "dropped";
  } catch (e) {
    relay = "failed: " + (e instanceof Error ? e.message : String(e));
  }
  if (m.kind === "host" && relay === "open" && !r.told.some((h) => equal(h.key, m.key))) {
    const mailbox = (await hostsOf(await verifyList(sys.entries))).find((h) => equal(h.key, m.key))?.mailbox;
    if (mailbox) next = { ...next, notices: [...(next.notices ?? []).filter((n) => n.mailbox !== mailbox), { name: m.name, key: b64(m.key), dh: b64(m.dh), mailbox }] };
  }
  if (m.kind === "device" && equal(m.key, k.sign.pub)) return { by: r.by.name, relay }; // leaveSystem forgets
  await adopt(next);
  if (m.kind === "host") {
    const mb = (await hostsOf(await verifyList(sys.entries))).find((h) => equal(h.key, m.key))?.mailbox;
    if (mb) {
      localStorage.removeItem(DIRECT_KEY + mb);
      localStorage.removeItem(PREFER_KEY + mb);
      localStorage.removeItem(REACHED_KEY + mb);
      localStorage.removeItem(OS_KEY + mb);
    }
  }
  return { by: r.by.name, relay };
}

/** This device leaves its system (a removal of itself, with the code), then forgets it here. */
export async function leaveSystem(code: string) {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  const k = await deviceKeys();
  const me = (await verifyList(sys.entries)).members.find((m) => m.kind === "device" && equal(m.key, k.sign.pub));
  if (!me) throw new Error("this device is not in the system's list");
  await removeMember(me, code);
  await forget();
}

let delivering = false;
/** Gives each waiting removal to its host if the relay sees it on: it takes the list, closes its tunnels and stops. */
async function deliverNotices() {
  const sys = st.sys;
  if (!sys?.notices?.length || delivering) return;
  delivering = true;
  try {
    const k = await deviceKeys();
    let left = sys.notices;
    for (const n of sys.notices) {
      if (!st.seen[n.mailbox]?.online) continue;
      const t = new HostTunnel({ url: relayWS(sys.relay, n.mailbox), hostDH: fromB64(n.dh), device: k.dh });
      try {
        if (!(await waitOpen(t, 8000))) continue;
        const r = await (await tunnelFetch(t, "/_sys/sync", { method: "POST", body: JSON.stringify({ entries: sys.entries }), headers: { "Content-Type": "application/json" }, signal: AbortSignal.timeout(10000) })).json();
        // Taken (or it had left already): done.
        if (!r.error || /no system|no longer|not joined|in no system/.test(r.error)) left = left.filter((x) => x.mailbox !== n.mailbox);
      } catch {
        /* next time */
      } finally {
        t.stop();
      }
    }
    if (left.length !== sys.notices.length && st.sys === sys) {
      const next = { ...sys, notices: left };
      await idbPut("system", next);
      set({ sys: next });
    }
  } finally {
    delivering = false;
  }
}

/** The members' signing keys but this device's. */
async function otherMembers(sys: LocalSystem): Promise<Bytes[]> {
  const k = await deviceKeys();
  const state = await verifyList(sys.entries).catch(() => null);
  return (state?.members ?? []).map((m) => m.key).filter((key) => !key.every((x, i) => x === k.sign.pub[i]));
}

/**
 * Redeems an invite for this browser's system on its relay: the system's
 * existing hosts and devices are admitted with it (an existing system that
 * was on the relay before it was invite-only). The hosts get back on by
 * themselves (they redial within half a minute).
 */
export async function redeemInvite(invite: string, who?: Who) {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  const k = await deviceKeys();
  await redeem(sys.relay, invite, await relaySystemID(sys.entries[0].system), k.sign, await otherMembers(sys), who);
  await refreshAdmission();
  dropAll();
}

/** Has the relay mail a code to confirm the user's email (email: a new one; "" the waiting or unconfirmed one again). */
export async function sendEmailCode(email = "", name = "") {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  await sendCode(sys.relay, await relaySystemID(sys.entries[0].system), (await deviceKeys()).sign, email, name);
  await refreshAdmission();
}

/** Confirms the mailed code. */
export async function confirmEmailCode(code: string) {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  await confirmCode(sys.relay, await relaySystemID(sys.entries[0].system), (await deviceKeys()).sign, code);
  await refreshAdmission();
}

/** Sets what the relay said of the system (tests; refreshAdmission otherwise). */
export function setAdmission(a: Admission | null, relaySys = st.relaySys) {
  set({ admission: a, relaySys });
}

/** flows.issuerPending's vouch: admits a newcomer on an invite-only relay. */
export async function vouchMembers(members: Bytes[]) {
  const sys = st.sys;
  if (!sys || !(st.admission?.invite ?? st.invite)) return;
  const k = await deviceKeys();
  await vouch(sys.relay, await relaySystemID(sys.entries[0].system), k.sign, members);
}

/** The key to prove membership with when opening a code (an invite-only relay), else none. */
export async function memberKey() {
  if (!(st.admission?.invite ?? st.invite)) return undefined;
  return (await deviceKeys()).sign;
}

/** Forgets the system and this device's keys (a fresh start). */
export async function forget() {
  for (const mb of tunnels.keys()) {
    localStorage.removeItem(DIRECT_KEY + mb);
    localStorage.removeItem(PREFER_KEY + mb);
  }
  for (const t of tunnels.values()) t.stop();
  tunnels.clear();
  await idbDelete("system");
  await idbDelete("device");
  keys = null;
  set({ sys: null, hosts: [], phase: "setup", relaySys: "", admission: null, admissionError: "", seen: {}, relayStarted: 0, dialog: null });
}

const tunnels = new Map<string, HostTunnel>(); // by mailbox

// ---- the direct paths (docs/relay.md "As built (direct: loopback)", "As built (direct: WebRTC)")

const DIRECT_KEY = "dun-acp.hostless.direct."; // + mailbox: the host's announced loopback address
const PREFER_KEY = "dun-acp.hostless.prefer."; // + mailbox: "relay" when the person prefers it

/** A host's loopback address as /_sys/paths gives it. */
interface Loopback {
  port: number;
  nonce: string;
  hosts?: string[];
}

function storedLoopback(mailbox: string): Loopback | null {
  try {
    const v = JSON.parse(localStorage.getItem(DIRECT_KEY + mailbox) ?? "null");
    return v && Number.isInteger(v.port) && v.port > 0 && v.port < 65536 && typeof v.nonce === "string" && /^[A-Za-z0-9_-]{8,64}$/.test(v.nonce) ? v : null;
  } catch {
    return null;
  }
}

function loopbackURL(lb: Loopback | null): string {
  return lb ? `ws://127.0.0.1:${lb.port}/tunnel/${lb.nonce}` : "";
}

const preferRelayOf = (mailbox: string) => localStorage.getItem(PREFER_KEY + mailbox) === "relay";

/** Updates one host's view. */
function patchHost(mailbox: string, f: (h: HostView) => Partial<HostView>) {
  set({ hosts: st.hosts.map((h) => (h.ref.mailbox === mailbox ? { ...h, ...f(h) } : h)) });
}
const patchDirect = (mailbox: string, d: Partial<DirectView>) => patchHost(mailbox, (h) => ({ direct: { ...h.direct, ...d } }));

/** Why the browser will not let the app reach loopback, in words, with what to do. */
export const BLOCKED_WHY = "the browser blocked local network access for this app";
export const ASK_WHY = "the browser asks before the app may reach this machine";

/** Whether the app may try the direct path for a host now, without asking the person; its address if so. */
function directNow(mailbox: string): string | null {
  const h = st.hosts.find((x) => x.ref.mailbox === mailbox);
  if (!h || h.preferRelay || !h.direct.addr) return null;
  // Not before the browser has said (a request in "prompt" would ask the
  // person on page load, for a host that may well be on another machine).
  if (st.loopback !== "granted" && st.loopback !== "unsupported") return null;
  // Backing off: a host on another machine never answers here.
  if (h.direct.state === "failed" && Date.now() - h.direct.at < backoff(mailbox)) return null;
  return h.direct.addr;
}

const fails = new Map<string, number>(); // consecutive failed attempts, by mailbox
function backoff(mailbox: string) {
  const n = fails.get(mailbox) ?? 0;
  return n === 0 ? 0 : Math.min(15000 * 2 ** (n - 1), 10 * 60000);
}

/** The direct state a host shows when it is not on the direct path. */
function idleDirect(h: HostView): Pick<DirectView, "state" | "why"> {
  if (h.preferRelay) return { state: "off", why: "you chose the relay for this host" };
  if (!h.direct.addr) return { state: "none", why: "" };
  if (st.loopback === "denied") return { state: "blocked", why: BLOCKED_WHY };
  if (st.loopback === "prompt") return { state: "ask", why: ASK_WHY };
  if (h.direct.state === "failed" || h.direct.state === "untried") return { state: h.direct.state, why: h.direct.why };
  return { state: "untried", why: "" };
}

function refreshIdle(mailbox: string) {
  patchHost(mailbox, (h) => (h.path === "direct" && h.state === "open" ? {} : { direct: { ...h.direct, ...idleDirect(h) } }));
  patchHost(mailbox, (h) => (h.path === "webrtc" && h.state === "open" ? {} : { rtc: { ...h.rtc, ...idleRTC({ path: h.path, preferRelay: h.preferRelay, offered: h.rtcOffered, supported: rtcSupported(), rtc: h.rtc }) } }));
}

const STUN_KEY = "dun-acp.hostless.stun"; // this browser's own STUN servers (a JSON list), past the relay's

/** The STUN servers the WebRTC path uses: this browser's own if set, else the relay's. */
export function stunServers(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(STUN_KEY) ?? "null");
    if (Array.isArray(v)) return v.filter((u) => typeof u === "string" && /^stuns?:/.test(u)).slice(0, 4);
  } catch {
    /* not set */
  }
  return st.stun;
}

const rtcKinds = new Map<string, NetKind>(); // the last WebRTC pair's network, by mailbox
const rtcRetry = new Map<string, ReturnType<typeof setTimeout>>(); // the next attempt after a failure, by mailbox
const patchRTC = (mailbox: string, f: (v: RTCView) => RTCView) => patchHost(mailbox, (h) => ({ rtc: f(h.rtc) }));

/** Tries again after the backoff (a failed attempt, a dropped path). */
function scheduleRTC(mailbox: string) {
  clearTimeout(rtcRetry.get(mailbox));
  const h = st.hosts.find((x) => x.ref.mailbox === mailbox);
  if (!h || h.preferRelay || !h.rtcOffered) return;
  rtcRetry.set(
    mailbox,
    setTimeout(() => void probeRTC(mailbox), rtcBackoff(h.rtc.fails) + 50),
  );
}

/**
 * Tries a host's WebRTC path if it may be tried now: the offer goes through
 * the host's tunnel (its current path), and the session moves onto the
 * channel once it is up. asked: the person clicked (past the backoff).
 * again: renegotiate though it is on WebRTC (the network changed).
 */
async function probeRTC(mailbox: string, asked = false, again = false): Promise<string | null> {
  const t = tunnels.get(mailbox);
  const h = st.hosts.find((x) => x.ref.mailbox === mailbox);
  if (!t || !h) return "no such host";
  const not = rtcWhyNot({ open: t.state === "open", path: again && t.path === "webrtc" ? "relay" : t.path, preferRelay: h.preferRelay, offered: h.rtcOffered, supported: rtcSupported(), rtc: h.rtc, now: Date.now() }, asked);
  if (not) return not;
  clearTimeout(rtcRetry.get(mailbox));
  patchRTC(mailbox, (v) => ({ ...v, state: "trying", why: "", at: Date.now() }));
  const why = await t.tryRTC(
    async () => {
      const sock = await openRTC({
        stun: stunServers(),
        signal: async (o: RTCOffer): Promise<RTCAnswer> => {
          const r = await tunnelFetch(t, "/_sys/rtc", { method: "POST", body: JSON.stringify(o), headers: { "Content-Type": "application/json" }, signal: AbortSignal.timeout(10000) });
          const j = await r.json();
          if (!r.ok) throw new Error(j?.error || `the host answered ${r.status}`);
          return j;
        },
      });
      rtcKinds.set(mailbox, sock.kind);
      return sock;
    },
    undefined,
    again,
  );
  if (why === "busy") patchRTC(mailbox, (v) => ({ ...v, state: v.state === "trying" ? "untried" : v.state }));
  return why;
}

/** The network changed (Wi-Fi to another, a VPN up or down): find the shortest path again. */
function networkChanged() {
  fails.clear();
  for (const [mb, t] of tunnels) {
    patchRTC(mb, afterNetworkChange);
    if (t.state !== "open") continue;
    // On WebRTC, a new negotiation (the ICE restart): its channel replaces
    // the old once up, and if the old goes first the tunnel falls back.
    if (t.path === "webrtc") void probeRTC(mb, true, true);
    else void probe(mb).then((why) => {
      if (why !== null && t.path === "relay") void probeRTC(mb);
    });
  }
}

function pageOnLoopback(): boolean {
  const h = location.hostname.replace(/^\[|\]$/g, "");
  return h === "localhost" || h.endsWith(".localhost") || h === "::1" || /^127\.\d+\.\d+\.\d+$/.test(h);
}

let permWatched = false;
/** Reads the browser's loopback permission and follows its changes. */
async function watchLoopbackPermission() {
  if (permWatched) return;
  permWatched = true;
  // A page on loopback itself (a host's own address, a test) is not gated:
  // Chrome checks requests that go to a more private address space than
  // the page's, yet still reports "prompt" for one on loopback.
  const known = (v: HostlessState["loopback"]) => {
    set({ loopback: v });
    for (const mb of tunnels.keys()) refreshIdle(mb);
    if (v === "granted" || v === "unsupported") probeAll(true);
  };
  if (pageOnLoopback()) return known("unsupported");
  try {
    // "loopback-network" only: the older "local-network-access" name can
    // crash an older Chrome's renderer (Chrome's own guidance).
    const p = await navigator.permissions.query({ name: "loopback-network" as PermissionName });
    known(p.state as HostlessState["loopback"]);
    p.addEventListener("change", () => known(p.state as HostlessState["loopback"]));
  } catch {
    known("unsupported"); // no such permission: loopback is not gated
  }
}

/** Asks a host for its direct addresses (inside its tunnel) and keeps them. */
async function learnPaths(mailbox: string) {
  const t = tunnels.get(mailbox);
  if (!t) return;
  try {
    const r = await tunnelFetch(t, "/_sys/paths", { signal: AbortSignal.timeout(8000) });
    if (r.status === 404) return patchHost(mailbox, () => ({ old: true })); // an older host: no direct path
    if (!r.ok) return;
    const j: { loopback?: Loopback; version?: string; release?: boolean; os?: string; webrtc?: { v: number } } = await r.json();
    if (j.os) localStorage.setItem(OS_KEY + mailbox, j.os);
    const lb = j.loopback && Number.isInteger(j.loopback.port) && typeof j.loopback.nonce === "string" ? { port: j.loopback.port, nonce: j.loopback.nonce, hosts: j.loopback.hosts } : null;
    if (lb) localStorage.setItem(DIRECT_KEY + mailbox, JSON.stringify(lb));
    else localStorage.removeItem(DIRECT_KEY + mailbox);
    const addr = loopbackURL(lb);
    if (addr !== st.hosts.find((h) => h.ref.mailbox === mailbox)?.direct.addr) fails.delete(mailbox); // a new address: try it now
    patchHost(mailbox, (h) => ({ version: j.version ?? "", release: j.release === true, os: j.os || h.os, old: false, rtcOffered: j.webrtc?.v === 1, direct: { ...h.direct, addr, ...(addr !== h.direct.addr ? { state: "untried" as const, why: "" } : {}) } }));
    refreshIdle(mailbox);
    // Loopback first (the shortest); WebRTC when it is not to be had.
    const why = await probe(mailbox);
    if (why !== null && t.path !== "direct") void probeRTC(mailbox);
  } catch {
    /* next time the tunnel opens */
  }
}

/** Tries a host's direct path if it may be tried now; long: the person asked (the browser may prompt them). */
async function probe(mailbox: string, asked = false): Promise<string | null> {
  const t = tunnels.get(mailbox);
  const h = st.hosts.find((x) => x.ref.mailbox === mailbox);
  if (!t || !h) return "no such host";
  if (t.path === "direct" && t.state === "open") return null;
  const addr = asked ? h.direct.addr || null : directNow(mailbox);
  if (!addr) return "not now";
  patchDirect(mailbox, { state: "trying", why: "", at: Date.now() });
  // The browser's own prompt waits for the person: give them time.
  return t.tryDirect(addr, asked ? 60000 : undefined);
}

/** Tries every host's shorter paths that may be tried now (a timer, the page shown again, the network changed). */
function probeAll(reset = false) {
  if (reset) fails.clear();
  for (const [mb, t] of tunnels) {
    if (t.state !== "open" || t.path === "direct") continue;
    void probe(mb).then((why) => {
      if (why !== null && t.path === "relay") void probeRTC(mb);
    });
  }
}

let probing: ReturnType<typeof setInterval> | undefined;
let hiddenAt = 0; // when the page was last hidden (0: shown)
const resumed = new Set<string>(); // tunnels redialed on the page's return: their shorter paths are tried when open
function startProbing() {
  if (probing) return;
  probing = setInterval(() => {
    probeAll();
    // A host that is down, or a removal waiting for its host: ask the relay.
    if (st.hosts.some((h) => h.state !== "open") || st.sys?.notices?.length) void refreshSeen();
  }, 30000);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden") {
      hiddenAt = Date.now();
      return;
    }
    const away = hiddenAt ? Date.now() - hiddenAt : 0;
    hiddenAt = 0;
    for (const [mb, t] of tunnels) {
      resumed.add(mb); // before: resume's onState comes at once
      t.resume(away); // tunnel.ts: a frozen page's transport is not trusted
      if (t.state === "open") resumed.delete(mb); // kept: probeAll below tries its paths
    }
    probeAll(true);
  });
  window.addEventListener("online", networkChanged);
  (navigator as any).connection?.addEventListener?.("change", networkChanged);
}

/** The dialog's "Try direct again": a person's click, so the browser may ask them. */
export async function tryDirectAgain(mailbox: string): Promise<string | null> {
  fails.delete(mailbox);
  const t = tunnels.get(mailbox);
  if (t && t.state === "open" && t.path === "relay") void learnPaths(mailbox); // the host may have a new address
  const h = st.hosts.find((x) => x.ref.mailbox === mailbox);
  let why = h?.direct.addr ? await probe(mailbox, true) : "no loopback address";
  if (st.loopback !== "unsupported" && h?.direct.addr) await recheckPermission();
  if (why !== null && t && t.path !== "direct") {
    const rtcWhy = await probeRTC(mailbox, true);
    why = rtcWhy === null || t.path === "webrtc" ? null : rtcWhy;
  }
  return why;
}

async function recheckPermission() {
  try {
    const p = await navigator.permissions.query({ name: "loopback-network" as PermissionName });
    set({ loopback: p.state as HostlessState["loopback"] });
  } catch {
    /* unsupported */
  }
}

/** The person's choice for a host: the relay always, or the shortest path. */
export async function setPreferRelay(mailbox: string, on: boolean) {
  if (on) localStorage.setItem(PREFER_KEY + mailbox, "relay");
  else localStorage.removeItem(PREFER_KEY + mailbox);
  patchHost(mailbox, () => ({ preferRelay: on }));
  refreshIdle(mailbox);
  const t = tunnels.get(mailbox);
  if (!t) return;
  if (on) {
    clearTimeout(rtcRetry.get(mailbox));
    if (t.path !== "relay") await t.toRelay();
  }
  if (!on) {
    fails.delete(mailbox);
    patchRTC(mailbox, (v) => ({ ...v, fails: 0 }));
    if ((await probe(mailbox)) !== null && t.path === "relay") await probeRTC(mailbox);
  }
}

function relayWS(relay: string, mailbox: string): string {
  const u = new URL("/relay/dev/" + mailbox, relay);
  u.protocol = u.protocol === "https:" ? "wss:" : "ws:";
  return u.toString();
}

async function connectHosts() {
  const sys = st.sys;
  if (!sys) return;
  const state = await verifyList(sys.entries).catch(() => null);
  const refs = state ? await hostsOf(state) : [];
  const k = await deviceKeys();
  const seen = new Set<string>();
  const views: HostView[] = [];
  const used = new Set<string>();
  for (const ref of refs) {
    seen.add(ref.mailbox);
    let label = ref.name.replace(/[^A-Za-z0-9._-]/g, "-") || "host";
    for (let i = 2; used.has(label); i++) label = `${ref.name}-${i}`;
    used.add(label);
    let t = tunnels.get(ref.mailbox);
    const old = st.hosts.find((h) => h.ref.mailbox === ref.mailbox);
    const preferRelay = preferRelayOf(ref.mailbox);
    const addr = loopbackURL(storedLoopback(ref.mailbox));
    const view: HostView = old
      ? { ...old, label, ref }
      : {
          label,
          ref,
          state: t?.state ?? "connecting",
          why: t?.why ?? "",
          path: t?.path ?? "relay",
          direct: { addr, state: "untried", why: "", at: 0 },
          rtc: freshRTC(),
          rtcOffered: false,
          handshakeMs: {},
          preferRelay,
          version: "",
          release: false,
          cause: t?.cause ?? "",
          os: localStorage.getItem(OS_KEY + ref.mailbox) ?? "",
          old: false,
          lastReached: storedNum(REACHED_KEY + ref.mailbox),
        };
    if (!old) Object.assign(view.direct, idleDirect(view));
    if (!t) {
      const mb = ref.mailbox;
      t = new HostTunnel({
        url: relayWS(sys.relay, mb),
        hostDH: ref.dh,
        device: k.dh,
        direct: () => directNow(mb),
        onState: (s, why) => {
          const tt = tunnels.get(mb);
          const was = st.hosts.find((h) => h.ref.mailbox === mb)?.state;
          patchHost(mb, (h) => ({ state: s, why: why ?? "", cause: tt?.cause ?? h.cause, path: tt?.path ?? h.path, handshakeMs: { ...(tt?.handshakeMs ?? {}) } }));
          if (s === "open" || was === "open") reached(mb); // opened, or the last moment it was
          if (s === "open") {
            void syncFrom(mb);
            void learnPaths(mb);
            if (resumed.delete(mb)) {
              fails.delete(mb);
              void probe(mb).then((w) => {
                if (w !== null && tunnels.get(mb)?.path === "relay") void probeRTC(mb);
              });
            }
          } else if (s === "offline" && was !== "offline") {
            void refreshSeen(); // when the relay last saw it
            if (tt?.cause === "not_admitted" || tt?.cause === "removed") void refreshAdmission();
          } else if (tt?.path === "direct" && !resumed.has(mb)) {
            // The direct path dropped: the tunnel goes back to the relay.
            patchDirect(mb, { state: "failed", why: why || "the direct connection dropped", at: Date.now() });
          } else if (tt?.path === "webrtc" && resumed.has(mb)) {
            // Let go of on the page's return (tunnel.ts resume): not a failure of WebRTC's.
          } else if (tt?.path === "webrtc") {
            // The WebRTC path dropped: the tunnel falls back (loopback, else
            // the relay) and the session resumes there; WebRTC is tried
            // again after the backoff.
            patchRTC(mb, (v) => afterDrop(v, why ?? "", Date.now()));
            scheduleRTC(mb);
          }
        },
        onPath: (p, attempt) => {
          const tt = tunnels.get(mb);
          patchHost(mb, () => ({ path: p, handshakeMs: { ...(tt?.handshakeMs ?? {}) } }));
          if (attempt?.path === "webrtc") {
            patchRTC(mb, (v) => afterAttempt(v, attempt, Date.now(), rtcKinds.get(mb) ?? ""));
            if (!attempt.ok) scheduleRTC(mb);
            refreshIdle(mb);
            return;
          }
          if (attempt?.ok) {
            fails.delete(mb);
            patchDirect(mb, { state: "connected", why: "", at: Date.now() });
            clearTimeout(rtcRetry.get(mb));
            refreshIdle(mb); // WebRTC stands by
          } else if (attempt) {
            fails.set(mb, (fails.get(mb) ?? 0) + 1);
            const why = st.loopback === "denied" ? BLOCKED_WHY : attempt.why;
            patchDirect(mb, { state: st.loopback === "denied" ? "blocked" : "failed", why, at: Date.now() });
          } else refreshIdle(mb);
        },
      });
      tunnels.set(mb, t);
    }
    views.push(view);
  }
  for (const [mb, t] of tunnels) {
    if (!seen.has(mb)) {
      t.stop();
      tunnels.delete(mb);
    }
  }
  set({ hosts: views });
  void watchLoopbackPermission();
  startProbing();
}

/** Takes a longer valid list from a host (a change another device made). */
async function syncFrom(mailbox: string) {
  const t = tunnels.get(mailbox);
  const sys = st.sys;
  if (!t || !sys) return;
  try {
    const r = await tunnelFetch(t, "/_sys/list");
    if (!r.ok) return;
    const j: { entries: Entry[] } = await r.json();
    if (j.entries.length <= sys.entries.length) return;
    await verifyList(j.entries);
    const me = keys && j.entries.length ? (await verifyList(j.entries)).members.some((m) => m.kind === "device" && m.dh.every((x, i) => x === keys!.dh.pub[i])) : false;
    if (!me) return; // this device was removed: keep what we have; the hosts refuse it anyway
    await adopt({ ...sys, entries: j.entries });
  } catch {
    /* next time */
  }
}

function tunnelOf(label: string): HostTunnel | undefined {
  const h = st.hosts.find((x) => x.label === label);
  return h ? tunnels.get(h.ref.mailbox) : undefined;
}

/** A host's /_sys/ call through its tunnel (flows.ts). */
export async function sysCall(host: HostRef, path: string, body?: unknown): Promise<any> {
  const t = tunnels.get(host.mailbox);
  if (!t) throw new Error("no tunnel to " + host.name);
  if (!(await waitOpen(t, 8000))) throw new Error(`${host.name} is not connected${t.why ? ": " + t.why : ""}`);
  const init: RequestInit = { signal: AbortSignal.timeout(20000) };
  if (body !== undefined) Object.assign(init, { method: "POST", body: JSON.stringify(body), headers: { "Content-Type": "application/json" } });
  const r = await tunnelFetch(t, path, init);
  return r.json();
}

/** /h/<label>/<rest> → the host's tunnel and the gateway's own path. */
function route(path: string): { t: HostTunnel; rest: string } | null {
  const m = /^\/h\/([^/]+)(\/.*)?$/.exec(path);
  if (!m) return null;
  const t = tunnelOf(decodeURIComponent(m[1]));
  return t ? { t, rest: m[2] || "/" } : null;
}

const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

async function waitOpen(t: HostTunnel, ms: number): Promise<boolean> {
  for (let i = 0; i < ms / 50 && t.state !== "open"; i++) await new Promise((r) => setTimeout(r, 50));
  return t.state === "open";
}

/** The gateway's /hosts, from the system's hosts. */
async function hostsAnswer(): Promise<Response> {
  const rows = await Promise.all(
    st.hosts.map(async (h) => {
      const t = tunnels.get(h.ref.mailbox);
      if (!t || !(await waitOpen(t, 6000))) return { name: h.label, reachable: false, error: t?.why || "not connected", agents: [] };
      try {
        const r = await tunnelFetch(t, "/agents", { signal: AbortSignal.timeout(8000) });
        if (!r.ok) return { name: h.label, reachable: false, error: `the gateway answered ${r.status}`, agents: [] };
        const a = await r.json();
        return {
          name: h.label,
          reachable: true,
          rfdRevision: a.rfdRevision,
          home: a.home,
          agents: a.agents ?? [],
          version: a.version,
          release: a.release,
          // the host's agent detection (hosts.ts Detection)
          defaultAgent: a.defaultAgent,
          failed: a.failed,
          agentSetup: a.agentSetup,
          install: a.install,
          detected: a.detected,
          updates: a.updates,
        };
      } catch (e) {
        return { name: h.label, reachable: false, error: String(e), agents: [] };
      }
    }),
  );
  return json({ self: "", hosts: rows }); // no host is the app's own
}

const DESK_KEY = "dun-acp.hostless.desk.";
const FAV_KEY = "dun-acp.hostless.favorites";

/** The desk's own calls when hostless. */
export async function hfetch(path: string, init: RequestInit = {}): Promise<Response> {
  const u = new URL(path, location.href);
  const p = u.pathname;
  const r = route(p);
  if (r) return tunnelFetch(r.t, r.rest + u.search, init);
  if (p.startsWith("/h/")) return json({ error: "no such host in this system" }, 404);
  if (p === "/hosts") return hostsAnswer();
  if (p === "/auth/info") return json({ oidc: false, session: false });
  if (p === "/favorites") {
    // The person's favorites (nav/favorites.ts): this browser's, with no gateway of its own.
    if ((init.method ?? "GET").toUpperCase() === "PUT") {
      localStorage.setItem(FAV_KEY, String(init.body ?? ""));
      return new Response(String(init.body ?? ""), { headers: { "Content-Type": "application/json" } });
    }
    return new Response(localStorage.getItem(FAV_KEY) ?? '{"favorites":[]}', { headers: { "Content-Type": "application/json" } });
  }
  if (p === "/desks") return json(Object.keys(localStorage).filter((k) => k.startsWith(DESK_KEY)).map((k) => k.slice(DESK_KEY.length)));
  if (p.startsWith("/desks/")) {
    const key = DESK_KEY + decodeURIComponent(p.slice(7));
    const m = (init.method ?? "GET").toUpperCase();
    if (m === "PUT") {
      localStorage.setItem(key, String(init.body ?? ""));
      return new Response(null, { status: 204 });
    }
    if (m === "DELETE") {
      localStorage.removeItem(key);
      return new Response(null, { status: 204 });
    }
    const v = localStorage.getItem(key);
    return v === null ? new Response("no such desk", { status: 404 }) : new Response(v, { headers: { "Content-Type": "application/json" } });
  }
  return fetch(path, init);
}

/** A WebSocket to url: through a host's tunnel when it names /h/<host>/. */
export function hsocket(url: string, protocols?: string | string[]): WebSocket {
  const u = new URL(url, location.href);
  const r = route(u.pathname);
  if (!r) return new WebSocket(url, protocols);
  const ps = protocols === undefined ? [] : Array.isArray(protocols) ? protocols : [protocols];
  return watchSocket(new TunnelSocket(url, r.t, r.rest + u.search, ps), "tunnel-ws") as unknown as WebSocket; // the debug panel (debug/)
}

/** Drops every relay connection (they reconnect and resume): the "reconnect" check. */
export function dropAll() {
  for (const t of tunnels.values()) t.drop();
}

/** A host's view by its desk label (/h/<label>/), for the side bar and the Hosts window. */
export function hostByLabel(label: string): HostView | undefined {
  return st.hosts.find((h) => h.label === label);
}

