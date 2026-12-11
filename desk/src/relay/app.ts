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
import { hostsOf, type HostRef, type LocalSystem } from "./flows";
import { admission, redeem, vouch } from "./admit";
import type { Bytes } from "./bytes";
import { relaySystemID, verifyList, type Entry } from "./system";
import { HostTunnel, TunnelSocket, tunnelFetch, type TunnelState } from "./tunnel";

export interface HostView {
  label: string; // the desk's name for it: /h/<label>/
  ref: HostRef;
  state: TunnelState;
  why: string;
}

export type Dialog = null | { kind: "addHost" } | { kind: "addDevice" } | { kind: "system" };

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
  /** The serving relay is invite-only (/relay/info): creating a system takes an invite. */
  invite: boolean;
  /** The system's relay id (acpsys.RelaySystemID), what an invite-only relay knows it by. */
  relaySys: string;
  /** What the system's relay says of it (null: not asked yet, or it did not answer). */
  admission: { invite: boolean; admitted: boolean; revoked?: boolean } | null;
}

let st: HostlessState = { on: null, phase: "setup", sys: null, hosts: [], dialog: null, extractable: false, publicURL: "", version: "", release: false, invite: false, relaySys: "", admission: null };
const subs = new Set<() => void>();
const set = (p: Partial<HostlessState>) => {
  st = { ...st, ...p };
  for (const f of subs) f();
};

export const get = () => st;
export function useHostless<T>(sel: (s: HostlessState) => T): T {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => sel(st),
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
      invite: j?.invite === true,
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
}

/** Asks the system's relay whether it admits the system. */
export async function refreshAdmission() {
  const sys = st.sys;
  if (!sys) return;
  try {
    set({ admission: await admission(sys.relay, await relaySystemID(sys.entries[0].system)) });
  } catch {
    set({ admission: null });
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
export async function redeemInvite(invite: string) {
  const sys = st.sys;
  if (!sys) throw new Error("no system");
  const k = await deviceKeys();
  await redeem(sys.relay, invite, await relaySystemID(sys.entries[0].system), k.sign, await otherMembers(sys));
  await refreshAdmission();
  dropAll();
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
  for (const t of tunnels.values()) t.stop();
  tunnels.clear();
  await idbDelete("system");
  await idbDelete("device");
  keys = null;
  set({ sys: null, hosts: [], phase: "setup", relaySys: "", admission: null });
}

const tunnels = new Map<string, HostTunnel>(); // by mailbox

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
    const view: HostView = { label, ref, state: t?.state ?? "connecting", why: t?.why ?? "" };
    if (!t) {
      t = new HostTunnel({
        url: relayWS(sys.relay, ref.mailbox),
        hostDH: ref.dh,
        device: k.dh,
        onState: (s, why) => {
          set({ hosts: st.hosts.map((h) => (h.ref.mailbox === ref.mailbox ? { ...h, state: s, why: why ?? "" } : h)) });
          if (s === "open") void syncFrom(ref.mailbox);
        },
      });
      tunnels.set(ref.mailbox, t);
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
        };
      } catch (e) {
        return { name: h.label, reachable: false, error: String(e), agents: [] };
      }
    }),
  );
  return json({ self: "", hosts: rows }); // no host is the app's own
}

const DESK_KEY = "dun-acp.hostless.desk.";

/** The desk's own calls when hostless. */
export async function hfetch(path: string, init: RequestInit = {}): Promise<Response> {
  const u = new URL(path, location.href);
  const p = u.pathname;
  const r = route(p);
  if (r) return tunnelFetch(r.t, r.rest + u.search, init);
  if (p.startsWith("/h/")) return json({ error: "no such host in this system" }, 404);
  if (p === "/hosts") return hostsAnswer();
  if (p === "/auth/info") return json({ oidc: false, session: false });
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
  return new TunnelSocket(url, r.t, r.rest + u.search, ps) as unknown as WebSocket;
}

/** Drops every relay connection (they reconnect and resume): the "reconnect" check. */
export function dropAll() {
  for (const t of tunnels.values()) t.drop();
}

