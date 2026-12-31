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
import { hostsOf, membersOf, upgrade, type ApprovalGate, type HostRef, type LocalSystem, type MemberRec, type SysOps } from "./flows";
import { admission, confirmCode, drop, redeem, seen as relaySeen, sendCode, vouch, type Admission, type SeenHost, type Who } from "./admit";
import { b64, equal, fromB64, type Bytes } from "./bytes";
import { relaySystemID } from "./system";
import { headsOf, settingText, type Ask, type LogCopy } from "./log";
import * as calls from "./syscalls";
import { SysError, type Answer, type Approval, type Approved, type HostLink, type SystemView, type Ticket } from "./syscalls";
import { own as ownBy, scope, withSystem, type Scoped, type Sys } from "./sysscope";
import { kpCall, type KPRecord } from "./keypart";
import type { FlowDeps } from "./keypartflow";
import { usePasskey } from "./passkey";
import { isSealed, open as openSealed, seal, vaultKey } from "./vault";
import { HostTunnel, TunnelSocket, tunnelFetch, type TunnelCause, type TunnelPath, type TunnelState } from "./tunnel";
import { openRTC, supported as rtcSupported, type RTCAnswer, type RTCOffer } from "./rtc";
import { afterAttempt, afterDrop, afterNetworkChange, connectionChanged, freshRTC, idleRTC, rtcBackoff, rtcWhyNot, type NetKind, type RTCView } from "./pathplan";
import { watchSocket } from "../debug/instrument";
import type { SentJoin } from "../shell/systems";
import { apexOrigin, placeOf } from "../shell/origin";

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
  /** Its tunnel has been open in this page: connecting now is a lost link redialing. */
  wasOpen: boolean;
  /** How long the host has been slow to answer (ms; 0: it is not; tunnel.ts SLOW_MS). */
  slowMs: number;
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
  /** setup: no system in this browser yet; locked: one, until a passkey or the code unlocks it; ready: unlocked. */
  phase: "setup" | "locked" | "ready";
  sys: LocalSystem | null;
  /** The system as its hosts last said (GET /_sys/state), null before any answered. */
  view: SystemView | null;
  /** This page's system label (<label>.<apex>), "" on an apex or any other address. */
  label: string;
  /** A new system this page was sent to make (shell/systems.ts newSystem): its id (base64url) and name. */
  create: { id: string; name: string } | null;
  /** A join code this page was sent (shell/systems.ts joinLink, the address's #join=), kept in memory only until the join uses it; scan: from the QR, it joins at once. */
  join: SentJoin | null;
  /**
   * The lock: locked (the record sealed, no tunnel), unlocking, open
   * (unlocked: the wrap in memory), fresh (made or joined here, not
   * locked since), none (no host of it can lock yet).
   */
  lock: { state: "locked" | "unlocking" | "open" | "fresh" | "none"; why: string; until: number; name: string; passkey: boolean };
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
  view: null,
  label: "",
  create: null,
  join: null,
  lock: { state: "fresh", why: "", until: 0, name: "", passkey: false },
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
/** The new system this page was sent to make (main.tsx), or none. */
export const setCreate = (c: HostlessState["create"]) => set({ create: c });
/** The join code this page was sent (main.tsx), or none once used. */
export const setJoin = (j: SentJoin | null) => set({ join: j });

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

/**
 * What IndexedDB keeps of the system once it has been unlocked: what the
 * locked page needs (the name it shows, and the hosts' keys to reach one
 * to unlock at), and the rest sealed under the unlock's wrap (vault.ts).
 */
interface SealedRecord {
  v: 2;
  sealed: true;
  reach: { id: string; name: string; relay: string; hosts: { key: string; dh: string }[]; passkey?: string; keepOnClose?: boolean };
  box: string;
}

let vault: CryptoKey | null = null; // the wrap's key, while unlocked
let sealedReach: SealedRecord["reach"] | null = null;
let pendingClear: LocalSystem | null = null; // a record kept in the clear, sealed by the first unlock

/** This page's system label, from its hostname (<label>.<apex>), else "". */
export function pageLabel(hostname = location.hostname): string {
  const m = /^([0-9a-f]{32})\./.exec(hostname);
  return m ? m[1] : "";
}

/** Whether this origin holds a system (a record, sealed or not), without opening it. */
export async function holdsSystem(): Promise<boolean> {
  // Not opened where there is none: opening would make the database, and
  // the apex keeps nothing (docs/relay.md "The landing page").
  if (typeof indexedDB.databases === "function" && !(await indexedDB.databases()).some((d) => d.name === "dun-relay")) return false;
  return !!(await idbGet<unknown>("system").catch(() => undefined));
}

const reachOf = (sys: LocalSystem): SealedRecord["reach"] => ({
  id: sys.id,
  name: sys.name,
  relay: sys.relay,
  hosts: sys.members.filter((m) => m.kind === "host").map((m) => ({ key: m.key, dh: m.dh })),
  passkey: sys.passkey,
  keepOnClose: settingText(st.view?.settings?.["lock.close"]) === "0",
});

/**
 * Loads the system this browser holds; false when there is none yet (or
 * it is locked). A system with a host is locked on every load: nothing
 * but its name, and no tunnel, until unlock(); a ticket kept from this
 * tab's unlock (a reload) unlocks it again at once.
 */
export async function load(): Promise<boolean> {
  set({ label: pageLabel() });
  const raw = await idbGet<any>("system");
  if (!raw) {
    set({ phase: "setup" });
    return false;
  }
  await deviceKeys();
  let name: string;
  if (raw.sealed) {
    sealedReach = (raw as SealedRecord).reach;
    name = sealedReach.name;
  } else {
    const sys = await upgrade(raw);
    if (!sys.members.some((m) => m.kind === "host")) {
      // No host yet: nothing to unlock at; the record is this device's create only.
      await adopt(sys, false, "fresh");
      return true;
    }
    // Kept in the clear (from before the lock): locked now; the first unlock seals it.
    pendingClear = sys;
    sealedReach = reachOf(sys);
    name = sys.name;
  }
  set({ phase: "locked", relaySys: await relaySystemID(sealedReach.id), lock: { state: "locked", why: "", until: 0, name, passkey: !!sealedReach.passkey } });
  const t = keptTicket();
  if (t) await unlock({ ticket: t }).catch(() => {});
  return st.phase === "ready";
}

/** Keeps sys as this browser's system and connects to its hosts (lock: how it came to be open here). */
export async function adopt(sys: LocalSystem, persist = true, lock?: HostlessState["lock"]["state"]) {
  if (persist) await saveSystem(sys);
  set({ sys, phase: "ready", relaySys: await relaySystemID(sys.id), lock: { ...st.lock, state: lock ?? (st.lock.state === "locked" || st.lock.state === "unlocking" ? "fresh" : st.lock.state), name: sys.name } });
  void refreshAdmission();
  await connectHosts();
  void refreshSeen();
  startIdle();
}

/** Writes the system's record: sealed while unlocked, else in the clear (no host yet, or made here and not unlocked since). */
async function saveSystem(sys: LocalSystem) {
  if (!vault) return idbPut("system", sys);
  const reach = reachOf(sys);
  sealedReach = reach;
  const r: SealedRecord = { v: 2, sealed: true, reach, box: await seal(vault, JSON.stringify(sys), "system") };
  await idbPut("system", r);
}

/**
 * Asks the system's relay whether it admits the system. A failed check
 * keeps its reason (admissionError): the screens still offer to redeem an
 * invite, and the redemption says whether one is needed.
 */
export async function refreshAdmission() {
  const sys = st.sys;
  if (!sys) return;
  await takeAdmission((async () => admission(sys.relay, await relaySystemID(sys.id), (await deviceKeys()).sign))());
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
    const r = await relaySeen(sys.relay, st.relaySys || (await relaySystemID(sys.id)), mbs, inviteOnly ? (await deviceKeys()).sign : undefined);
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
 * After a host or a device was revoked (an approved removal, from the
 * Approve window): the relay is told (an invite-only one drops it,
 * closing a removed host's link); a removed host that is not on, on an
 * open relay, is given the log that removes it when it is next on; this
 * browser forgets what it kept of a removed host. Revoking this device
 * itself is leaveSystem.
 */
export async function afterRevoke(m: MemberRec): Promise<{ relay: string }> {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  const k = await deviceKeys();
  let relay = "";
  try {
    const d = await drop(sys.relay, st.relaySys || (await relaySystemID(sys.id)), k.sign, [fromB64(m.key)]);
    relay = d.open ? "open" : "dropped";
  } catch (e) {
    relay = "failed: " + (e instanceof Error ? e.message : String(e));
  }
  let next: LocalSystem = { ...sys, members: sys.members.filter((x) => x.key !== m.key) };
  if (m.kind === "host") {
    const mb = (await hostsOf({ members: [m] }))[0].mailbox;
    if (relay === "open" && tunnels.get(mb)?.state !== "open") next = { ...next, notices: [...(next.notices ?? []).filter((n) => n.mailbox !== mb), { name: m.name, key: m.key, dh: m.dh, mailbox: mb }] };
    localStorage.removeItem(DIRECT_KEY + mb);
    localStorage.removeItem(PREFER_KEY + mb);
    localStorage.removeItem(REACHED_KEY + mb);
    localStorage.removeItem(OS_KEY + mb);
  }
  if (m.kind === "device" && m.key === b64(k.sign.pub)) return { relay }; // leaveSystem forgets
  await adopt(next);
  return { relay };
}

/** This device left its system (its own removal, approved): it forgets it here. */
export async function leaveSystem() {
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
        const log = await currentLog();
        const r = await (await tunnelFetch(t, "/_sys/gossip", { method: "POST", body: JSON.stringify({ system: sys.id, heads: await headsOf(log), seq: 0, checkpoint: log.checkpoint, entries: log.entries }), headers: { "Content-Type": "application/json" }, signal: AbortSignal.timeout(10000) })).json();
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
  return membersOf(sys)
    .map((m) => m.key)
    .filter((key) => !equal(key, k.sign.pub));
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
  await redeem(sys.relay, invite, await relaySystemID(sys.id), k.sign, await otherMembers(sys), who);
  await refreshAdmission();
  dropAll();
}

/** Has the relay mail a code to confirm the user's email (email: a new one; "" the waiting or unconfirmed one again). */
export async function sendEmailCode(email = "", name = "") {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  await sendCode(sys.relay, await relaySystemID(sys.id), (await deviceKeys()).sign, email, name);
  await refreshAdmission();
}

/** Confirms the mailed code. */
export async function confirmEmailCode(code: string) {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  await confirmCode(sys.relay, await relaySystemID(sys.id), (await deviceKeys()).sign, code);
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
  await vouch(sys.relay, await relaySystemID(sys.id), k.sign, members);
}

/** This device's signing key: its public half (base64) and a signature over msg (a trust run's grant: the domain and the canonical bytes). */
export async function deviceSign(msg: Uint8Array): Promise<{ pub: string; sig: Uint8Array }> {
  const k = (await deviceKeys()).sign;
  return { pub: b64(k.pub), sig: await k.sign(msg) };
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
  vault = null;
  sealedReach = null;
  forgetTicket();
  set({ sys: null, view: null, hosts: [], phase: "setup", relaySys: "", admission: null, admissionError: "", seen: {}, relayStarted: 0, dialog: null, lock: { state: "fresh", why: "", until: 0, name: "", passkey: false } });
}

/**
 * Forget, for a system its relay removed (docs/relay.md "Invite-only
 * relays"): forget deletes the system and this device's keys from this
 * origin, then the page goes to the app's page (the apex) to make or join
 * another. Off a system's origin it reloads at the root.
 */
export async function forgetHere(go: (href: string) => void = (h) => location.assign(h)) {
  await forget();
  const p = placeOf();
  go(p.kind === "system" ? apexOrigin(p.apex) + "/" : "/");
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
  // Only a change of the connection's type: its rtt and downlink
  // estimates move every few seconds, and each renegotiated a working
  // WebRTC channel (docs/relay.md "A network change").
  const conn = (navigator as any).connection as { type?: string; addEventListener?: (t: string, f: () => void) => void } | undefined;
  let connType = conn?.type;
  if (conn?.addEventListener)
    conn.addEventListener("change", () => {
      const was = connType;
      connType = conn.type;
      if (connectionChanged(was, connType)) networkChanged();
    });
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
  const refs = await hostsOf(sys);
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
          wasOpen: t?.everOpen ?? false,
          slowMs: t?.slowMs ?? 0,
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
          patchHost(mb, (h) => ({ state: s, why: why ?? "", cause: tt?.cause ?? h.cause, path: tt?.path ?? h.path, handshakeMs: { ...(tt?.handshakeMs ?? {}) }, wasOpen: tt?.everOpen ?? h.wasOpen }));
          if (s === "open" || was === "open") reached(mb); // opened, or the last moment it was
          if (s === "open") {
            void unlockAt(mb).then(() => {
              void syncFrom(mb);
              void learnPaths(mb);
            });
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
        onSlow: (ms) => patchHost(mb, () => ({ slowMs: ms })),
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

/** Takes what a host says the system is now (a change another device made): its name, members and settings. */
async function syncFrom(mailbox: string) {
  const t = tunnels.get(mailbox);
  const sys = st.sys;
  if (!t || !sys) return;
  let r: Answer;
  try {
    r = await callTunnel(t, "/_sys/state");
  } catch {
    return; // next time
  }
  if (r.status === 423) return lockedByHost();
  if (r.status !== 200 || !r.body?.members) return;
  const v = r.body as SystemView;
  if (v.id !== sys.id) return; // another system's host: the hosts refuse it anyway
  const k = await deviceKeys();
  const members: MemberRec[] = v.members.map((m) => ({ kind: m.kind, key: m.key, dh: m.dh, name: m.name }));
  if (!members.some((m) => m.kind === "device" && m.key === b64(k.sign.pub))) return; // this device was removed: keep what we have; the hosts refuse it
  set({ view: v });
  const same = sys.name === v.name && JSON.stringify(sys.members) === JSON.stringify(members);
  if (same && (!sys.entries || v.legacy)) return;
  const next: LocalSystem = { ...sys, name: v.name, members };
  if (!v.legacy) delete next.entries;
  if (same) {
    await saveSystem(next);
    set({ sys: next });
    return;
  }
  await adopt(next);
}

/** Asks every open host what the system is now. */
export function refreshView() {
  for (const [mb, t] of tunnels) if (t.state === "open") void syncFrom(mb);
}

function tunnelOf(label: string): HostTunnel | undefined {
  const h = st.hosts.find((x) => x.label === label);
  return h ? tunnels.get(h.ref.mailbox) : undefined;
}

/** A call on a tunnel: its status and JSON (a GET without a body, else a POST). */
async function callTunnel(t: HostTunnel, path: string, body?: unknown): Promise<Answer> {
  const init: RequestInit = { signal: AbortSignal.timeout(20000) };
  if (body !== undefined) Object.assign(init, { method: "POST", body: JSON.stringify(body), headers: { "Content-Type": "application/json" } });
  const r = await tunnelFetch(t, path, init);
  let j: any = null;
  try {
    j = await r.json();
  } catch {
    j = null;
  }
  return { status: r.status, body: j };
}

/** A host's /_sys/ call through its tunnel, once it is open and this device unlocked there. */
export async function hostCall(host: HostRef, path: string, body?: unknown): Promise<Answer> {
  const t = tunnels.get(host.mailbox);
  if (!t) throw new Error("no tunnel to " + host.name);
  if (!(await waitOpen(t, 8000))) throw new Error(`${host.name} is not connected${t.why ? ": " + t.why : ""}`);
  await unlocking.get(host.mailbox);
  const r = await callTunnel(t, path, body);
  if (r.status === 423) lockedByHost();
  return r;
}

const link = (h: HostRef): HostLink => ({ name: h.name, mailbox: h.mailbox, call: (path, body) => hostCall(h, path, body) });
const isOpen = (mailbox: string) => tunnels.get(mailbox)?.state === "open";

/**
 * Runs f with this system (a fresh type for it: sysscope.ts), its hosts
 * (those with an open tunnel first) and its id.
 */
export async function withSys<R>(f: <S>(sys: Sys<S>, hosts: Scoped<S, HostLink>[], id: string) => Promise<R>): Promise<R> {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  const label = st.relaySys || (await relaySystemID(sys.id));
  const refs = await hostsOf(sys);
  refs.sort((a, b) => Number(isOpen(b.mailbox)) - Number(isOpen(a.mailbox)));
  return withSystem(label, (s) => f(s, refs.map((h) => scope(s, link(h))), sys.id));
}

/** A change on its way: drafted, checked, signed and proposed at a host; approve() sends the approval there. */
export interface ChangeHandle {
  /** The proposed change's hash (base64): what a split-key ceremony's ref names. */
  hash: string;
  summary: string;
  needs: string[];
  /** The host it waits at: its name and mailbox. */
  host: string;
  at: string;
  /** The log has it already (needs empty): its fate. */
  done: calls.Fate | null;
  /** Sends the approval (after gate, when given: past the passkey or the code, before the request). */
  approve(how: "passkey" | { totp: string }, gate?: ApprovalGate): Promise<{ approved: Approved; approval: Approval }>;
}

/**
 * Starts a change to the system (docs/relay.md "Every change is
 * approved"): drafts ask at a host that is on (not avoid when another is:
 * the host being removed), checks the draft, signs and proposes it. A
 * host's refusal is its answer (not asked of another); a broken tunnel,
 * or a host that is behind, and the next is tried.
 */
export async function startChange(ask: Ask, avoid?: string, only?: string): Promise<ChangeHandle> {
  const k = await deviceKeys();
  return withSys(async (sys, hosts, id) => {
    // only: the one host it must be approved at (a trust run's approval is
    // its own host's: docs/dun-acp.md "Trust: the one elevation"), by its
    // system name or its mailbox.
    const on = hosts.filter((h) => isOpen(h.mailbox) && (!only || h.mailbox === only || h.name === only));
    const order = [...on.filter((h) => h.mailbox !== avoid), ...on.filter((h) => h.mailbox === avoid)];
    if (!order.length && only) throw new SysError(503, `${only} is not on to approve the change: it has to be approved at ${only} itself. Bring it back, then try again.`);
    if (!order.length) throw new SysError(503, hosts.length ? "No host of this system is on to approve the change: bring one back (restart dun-acp on it), then try again." : "This system has no host yet: add one first.");
    let last: unknown = null;
    for (const h of order) {
      const p = await calls.propose(sys, h, ask, id, k.sign).catch((e: unknown) => {
        last = e;
        return null;
      });
      if (!p) {
        if (last instanceof SysError && last.status < 500 && last.status !== 409) throw last;
        continue;
      }
      return {
        hash: p.hash,
        summary: p.summary,
        needs: p.needs,
        host: h.name,
        at: h.mailbox,
        done: p.needs.length ? null : p.fate,
        async approve(how, gate) {
          const approval: Approval = how === "passkey" ? { passkey: await usePasskey(p.challenge ?? "", p.credential) } : how;
          const release = gate ? await gate() : null;
          let approved: Approved;
          try {
            approved = await calls.approve(sys, h, p, approval);
          } catch (e) {
            // A 4xx: the host refused it, nothing changed. Else (a broken
            // tunnel) the host may have taken it.
            if (release) await release(e instanceof SysError && e.status >= 400 && e.status < 500);
            throw e;
          }
          refreshView();
          return { approved, approval };
        },
      };
    }
    throw last instanceof Error ? last : new Error("no host of the system answered");
  });
}

/** The log as a host of the system has it (its whole copy; mailbox: that host's), else what this device carries. */
async function currentLog(mailbox?: string): Promise<LogCopy> {
  return withSys(async (sys, hosts, id) => {
    for (const h of hosts) {
      if ((mailbox && h.mailbox !== mailbox) || !isOpen(h.mailbox)) continue;
      try {
        return await calls.logOf(sys, h, id);
      } catch {
        /* another */
      }
    }
    if (mailbox) throw new Error("that host did not answer with its log");
    return st.sys?.log ?? { entries: [] };
  });
}

/** The log's copy, for History's details and Apply again (null: no host answered). */
export async function logCopy(): Promise<LogCopy | null> {
  const l = await currentLog().catch(() => null);
  return l && (l.entries?.length || l.checkpoint) ? l : null;
}

/** flows.SysOps: the pairing's changes, through this system's hosts. */
export const sysOps: SysOps = {
  async change(ask, a, gate) {
    const c = await startChange(ask);
    if (c.done) throw new Error(`the system has it already (${c.done.status})`);
    const r = await c.approve("totp" in a ? a : "passkey", gate);
    return { approved: r.approved, at: c.at };
  },
  logAt: (mailbox) => currentLog(mailbox),
  async carry(log) {
    await withSys(async (sys, hosts, id) => {
      const heads = await headsOf(log);
      await Promise.allSettled(hosts.filter((h) => isOpen(h.mailbox)).map((h) => calls.gossip(sys, h, { system: id, heads, seq: 0, checkpoint: log.checkpoint, entries: log.entries })));
    });
  },
};

/** The system's History (GET /_sys/history) from a host that is on. */
export async function fetchHistory(): Promise<calls.HistoryItem[]> {
  return withSys(async (sys, hosts) => {
    let last: unknown = new Error("No host of this system is on to say its history.");
    for (const h of hosts.filter((x) => isOpen(x.mailbox)))
      try {
        return await calls.history(sys, h);
      } catch (e) {
        last = e;
      }
    throw last;
  });
}

/** The split key's flows at the primary (its mailbox): keypart there, and a change proposed there (keypartflow.ts). */
export function keypartAt(mailbox: string): FlowDeps {
  return {
    call: (route, body, method) =>
      withSys(async (sys, hosts) => {
        const h = hosts.find((x) => x.mailbox === mailbox);
        if (!h) throw new Error("the primary host is not in this system");
        return kpCall(ownBy(sys, h))(route, body, method);
      }),
    propose: async (ask) => ({ hash: (await startChange(ask, undefined, mailbox)).hash }),
  };
}

/** The split key's events at host (its mailbox), whether it is the primary, and the system's split key (GET /_sys/keypart/history). */
export async function keypartHistory(mailbox: string): Promise<{ history: KPRecord[]; primary: boolean; host: string; split?: { host: string; key_id: string; group: string } }> {
  return withSys(async (sys, hosts) => {
    const h = hosts.find((x) => x.mailbox === mailbox);
    if (!h) throw new Error("that host is not in this system");
    return kpCall(ownBy(sys, h))("/history", undefined, "GET");
  });
}

/** "Prove isolation": plants a canary at a host of this system that is on. */
export async function plantCanary(): Promise<{ canary: string; host: string }> {
  return withSys(async (sys, hosts) => {
    const h = hosts.find((x) => isOpen(x.mailbox));
    if (!h) throw new Error("No host of this system is on to plant it in.");
    return { canary: await calls.plant(sys, h), host: h.name };
  });
}

/** "Prove isolation": every host of this system that is on looks for the canaries in its home and its log. */
export async function lookForCanaries(canaries: string[]): Promise<{ host: string; found: { canary: string; where: string }[]; error?: string; files?: number }[]> {
  return withSys(async (sys, hosts) =>
    Promise.all(
      hosts
        .filter((x) => isOpen(x.mailbox))
        .map(async (h) => {
          try {
            const r = await calls.lookFor(sys, h, canaries);
            return { host: h.name, found: r.report.found ?? [], files: r.report.files };
          } catch (e) {
            return { host: h.name, found: [], error: e instanceof Error ? e.message : String(e) };
          }
        }),
    ),
  );
}

/**
 * A new passkey for this device in this system: a register challenge from
 * a host, the browser's WebAuthn create, the host's check. Its answer is
 * the setting to approve (Approve: op set), and the credential's id.
 */
export async function newPasskey(make: (challenge: string, rps: string[]) => Promise<{ client_data_json: string; attestation_object: string; id: string }>): Promise<{ subject: string; value: string; id: string }> {
  return withSys(async (sys, hosts) => {
    const h = hosts.find((x) => isOpen(x.mailbox));
    if (!h) throw new Error("No host of this system is on to check the passkey.");
    const c = await calls.challenge(sys, h, "register");
    const made = await make(c.challenge, c.rp);
    const d = await calls.registerPasskey(sys, h, made.client_data_json, made.attestation_object);
    return { ...d, id: made.id };
  });
}

/** Keeps (or forgets) this device's passkey's id, to ask for it by id at the next unlock. */
export async function keepPasskey(id: string | undefined) {
  const sys = st.sys;
  if (!sys) return;
  const next = { ...sys };
  if (id) next.passkey = id;
  else delete next.passkey;
  await saveSystem(next);
  set({ sys: next, lock: { ...st.lock, passkey: !!id } });
}

// ---- the lock (docs/relay.md "Locked until unlocked")

const TICKET_KEY = "dun.unlock.ticket";
const unlocking = new Map<string, Promise<void>>(); // by mailbox: the tunnel's unlock, which every call on it waits for
let ticket: Ticket | null = null;

function keptTicket(): Ticket | null {
  for (const s of [sessionStorage, localStorage]) {
    try {
      const t = JSON.parse(s.getItem(TICKET_KEY) ?? "null") as Ticket | null;
      if (t && t.expires > Date.now()) return t;
      s.removeItem(TICKET_KEY);
    } catch {
      /* none */
    }
  }
  return null;
}

function keepTicket(t: Ticket) {
  ticket = t;
  // Kept for this tab (a reload unlocks again); across closing the browser only when the system says so (lock.close "0").
  const across = sealedReach?.keepOnClose || settingText(st.view?.settings?.["lock.close"]) === "0";
  (across ? localStorage : sessionStorage).setItem(TICKET_KEY, JSON.stringify(t));
}

function forgetTicket() {
  ticket = null;
  sessionStorage.removeItem(TICKET_KEY);
  localStorage.removeItem(TICKET_KEY);
}

/** A tunnel just opened: unlock this device at its host with the ticket the unlock gave (every call on it waits). */
function unlockAt(mailbox: string): Promise<void> {
  const t = tunnels.get(mailbox);
  if (!t || !ticket) return Promise.resolve();
  const tk = ticket;
  const p = callTunnel(t, "/_sys/unlock", { ticket: tk })
    .then((r) => {
      if (r.status === 401 && tk === ticket && st.view?.lock.enforced) lockedByHost(); // locked since, at that host: unlock again
    })
    .catch(() => {});
  unlocking.set(mailbox, p);
  return p;
}

/**
 * Unlocks this system on this device: at the first of its hosts that
 * answers (one tunnel, opened for it, the only one while locked), with
 * the passkey, the authenticator's code, or this tab's ticket. The host
 * releases the wrap; the record is opened with it; then the desk connects
 * to every host, each unlocked with the ticket.
 */
export async function unlock(how: "passkey" | { totp: string } | { ticket: Ticket }): Promise<void> {
  const reach = sealedReach;
  if (!reach) throw new Error("nothing to unlock");
  set({ lock: { ...st.lock, state: "unlocking", why: "" } });
  const k = await deviceKeys();
  const refs = await hostsOf({ members: reach.hosts.map((h) => ({ kind: "host" as const, key: h.key, dh: h.dh, name: "" })) });
  const label = st.relaySys || (await relaySystemID(reach.id));
  let last = "No host of this system answered. Is one of them on?";
  try {
    for (const ref of refs) {
      const t = new HostTunnel({ url: relayWS(reach.relay, ref.mailbox), hostDH: ref.dh, device: k.dh });
      try {
        if (!(await waitOpen(t, 8000))) continue;
        const got = await withSystem(label, async (sys) => {
          const h = scope(sys, { name: "a host", mailbox: ref.mailbox, call: (path: string, body?: unknown) => callTunnel(t, path, body) } as HostLink);
          let req: Parameters<typeof calls.unlock>[2];
          if (how === "passkey") {
            const c = await calls.challenge(sys, h, "unlock");
            req = { passkey: await usePasskey(c.challenge, reach.passkey) };
          } else req = how;
          return calls.unlock(sys, h, req);
        });
        await opened(got.wrap, got.ticket);
        return;
      } catch (e) {
        if (e instanceof SysError && e.status === 404 && pendingClear) {
          // A host from before the lock: it cannot unlock, and nothing of this system is sealed yet.
          const sys = pendingClear;
          pendingClear = null;
          await adopt(sys, false, "none");
          onUnlocked();
          return;
        }
        if (e instanceof SysError && (e.status === 401 || e.status === 429 || e.status === 403)) throw e; // its answer: not asked of another
        last = e instanceof Error ? e.message : String(e);
      } finally {
        t.stop();
      }
    }
    throw new Error(last);
  } catch (e) {
    set({ lock: { ...st.lock, state: "locked", why: e instanceof Error ? e.message : String(e) } });
    if (typeof how === "object" && "ticket" in how) forgetTicket();
    throw e;
  }
}

/** A host released the wrap: open the record with it (or take the clear one and seal it), keep the ticket, connect. */
async function opened(wrap: string, t: Ticket) {
  vault = await vaultKey(fromB64(wrap));
  keepTicket(t);
  let sys: LocalSystem | null = pendingClear;
  pendingClear = null;
  if (!sys) {
    const raw = await idbGet<SealedRecord>("system");
    const text = raw?.sealed ? await openSealed(vault, raw.box, "system") : null;
    if (text) sys = JSON.parse(text) as LocalSystem;
    else if (sealedReach) {
      // Sealed under another wrap (the authenticator was reset since): what the locked page kept; the hosts say the rest.
      const r = sealedReach;
      const k = await deviceKeys();
      sys = { v: 2, id: r.id, name: r.name, relay: r.relay, deviceName: "this device", passkey: r.passkey, members: [{ kind: "device", key: b64(k.sign.pub), dh: b64(k.dh.pub), name: "this device" }, ...r.hosts.map((h, i) => ({ kind: "host" as const, key: h.key, dh: h.dh, name: `host-${i + 1}` }))] };
      localStorage.removeItem(FAV_KEY);
      for (const key of Object.keys(localStorage)) if (key.startsWith(DESK_KEY)) localStorage.removeItem(key);
    }
  }
  if (!sys) throw new Error("nothing to open");
  set({ lock: { state: "open", why: "", until: t.expires, name: sys.name, passkey: !!sys.passkey } });
  await adopt(sys, true, "open");
  onUnlocked();
}

const unlockedHooks: (() => void)[] = [];
/** Calls f each time the system is unlocked (store.ts boots the desk then). */
export function onUnlock(f: () => void) {
  unlockedHooks.push(f);
}
function onUnlocked() {
  for (const f of unlockedHooks) f();
}

/**
 * Locks this system here (the person's Lock, the idle time, or a host
 * saying it is locked): each host it reaches is told (with lock.enforce
 * its tunnel closes), the ticket and the wrap go, and the page starts
 * again, locked, holding nothing it opened.
 */
export async function lockNow(tellHosts = true) {
  if (tellHosts)
    await Promise.allSettled([...tunnels.values()].filter((t) => t.state === "open").map((t) => Promise.race([callTunnel(t, "/_sys/lock", {}), new Promise((r) => setTimeout(r, 3000))])));
  forgetTicket();
  vault = null;
  reload();
}

/** The page starts again (lockNow); tests swap it. */
export let reload = () => location.reload();
export const testReload = (f: () => void) => (reload = f);

let lockedOnce = false;
function lockedByHost() {
  if (lockedOnce || st.lock.state === "locked" || st.lock.state === "unlocking") return;
  lockedOnce = true;
  void lockNow(false);
}

/** The idle time before the app locks itself, in ms (the system's lock.idle, minutes; "0" never; 30 by default). */
export function idleMs(settings = st.view?.settings): number {
  const v = settingText(settings?.["lock.idle"]);
  if (v === "0") return 0;
  const n = Number(v);
  return (Number.isFinite(n) && n > 0 ? n : 30) * 60_000;
}

let idleTimer: ReturnType<typeof setInterval> | undefined;
let lastActive = Date.now();
function startIdle() {
  if (idleTimer || typeof window === "undefined") return;
  const touch = () => (lastActive = Date.now());
  for (const e of ["pointerdown", "keydown", "wheel", "touchstart"]) window.addEventListener(e, touch, { passive: true, capture: true });
  idleTimer = setInterval(() => {
    const ms = idleMs();
    if (!ms || st.lock.state === "none" || !st.sys?.members.some((m) => m.kind === "host")) return;
    if (Date.now() - lastActive > ms) void lockNow();
  }, 15_000);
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
        // The host's /agents answer whole, as the gateway's /hosts row
        // embeds it (hosts.go HostStatus); the name is the app's for it.
        return { ...a, name: h.label, reachable: true, agents: a.agents ?? [] };
      } catch (e) {
        return { name: h.label, reachable: false, error: String(e), agents: [] };
      }
    }),
  );
  return json({ self: "", hosts: rows }); // no host is the app's own
}

const DESK_KEY = "dun-acp.hostless.desk.";
const FAV_KEY = "dun-acp.hostless.favorites";
const PIN_KEY = "dun-acp.hostless.pinned";
const OPENED_KEY = "dun-acp.hostless.opened";

/** Keeps a value of the desk's in this browser: sealed under the unlock's wrap while it is open (vault.ts), else as it is. */
async function putKept(key: string, v: string) {
  localStorage.setItem(key, vault ? await seal(vault, v, key) : v);
}

/** A value putKept kept; null when there is none, or it is sealed and cannot be opened now. */
async function getKept(key: string): Promise<string | null> {
  const v = localStorage.getItem(key);
  if (v === null || !isSealed(v)) return v;
  return vault ? openSealed(vault, v, key) : null;
}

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
    // The person's favorites (nav/favorites.ts): this browser's, with no gateway of its own; sealed while unlocked.
    if ((init.method ?? "GET").toUpperCase() === "PUT") {
      await putKept(FAV_KEY, String(init.body ?? ""));
      return new Response(String(init.body ?? ""), { headers: { "Content-Type": "application/json" } });
    }
    return new Response((await getKept(FAV_KEY)) ?? '{"favorites":[]}', { headers: { "Content-Type": "application/json" } });
  }
  if (p === "/pinned") {
    // The person's pins (pinned.ts): this browser's, as the favorites are.
    if ((init.method ?? "GET").toUpperCase() === "PUT") {
      await putKept(PIN_KEY, String(init.body ?? ""));
      return new Response(String(init.body ?? ""), { headers: { "Content-Type": "application/json" } });
    }
    return new Response((await getKept(PIN_KEY)) ?? '{"pinned":[]}', { headers: { "Content-Type": "application/json" } });
  }
  if (p === "/opened") {
    // What the person opened from each chat (artifact/opened.ts): this browser's, as the pins are.
    if ((init.method ?? "GET").toUpperCase() === "PUT") {
      await putKept(OPENED_KEY, String(init.body ?? ""));
      return new Response(String(init.body ?? ""), { headers: { "Content-Type": "application/json" } });
    }
    return new Response((await getKept(OPENED_KEY)) ?? '{"opened":[]}', { headers: { "Content-Type": "application/json" } });
  }
  if (p === "/desks") return json(Object.keys(localStorage).filter((k) => k.startsWith(DESK_KEY)).map((k) => k.slice(DESK_KEY.length)));
  if (p.startsWith("/desks/")) {
    const key = DESK_KEY + decodeURIComponent(p.slice(7));
    const m = (init.method ?? "GET").toUpperCase();
    if (m === "PUT") {
      await putKept(key, String(init.body ?? ""));
      return new Response(null, { status: 204 });
    }
    if (m === "DELETE") {
      localStorage.removeItem(key);
      return new Response(null, { status: 204 });
    }
    const v = await getKept(key);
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

