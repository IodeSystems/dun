// Which way to a host, and when to try a shorter one (docs/relay.md "The
// shortest path", "As built (direct: WebRTC)"). Pure: the app (app.ts)
// keeps the state and asks these.
//
// The order is loopback (the same machine), then WebRTC (any network the
// two share), then the relay. A tunnel starts on whatever connects first
// (the relay, usually, or loopback when the browser lets the app reach
// this machine), and moves up in the background. A move takes the whole
// session: the tunnel's frames are numbered and resent, so every stream
// inside (an agent's ACP connection, a terminal, a browser view) carries
// on across it, and nothing is left behind on the longer path. When a
// short path drops, the tunnel goes back down (loopback, else the relay)
// at once, and the app tries the short one again later, backing off.

import type { TunnelPath } from "./tunnel";

/** The network a direct (WebRTC) connection runs over. */
export type NetKind = "" | "loopback" | "lan" | "vpn" | "internet";

/**
 * A host's WebRTC path as the app knows it: none (the host offers none:
 * older, or serve --webrtc=false); unsupported (this browser has no
 * WebRTC); off (the person prefers the relay); standby (on the loopback
 * path, which is shorter); untried; trying; connected; failed.
 */
export type RTCState = "none" | "unsupported" | "off" | "standby" | "untried" | "trying" | "connected" | "failed";

export interface RTCView {
  state: RTCState;
  why: string;
  /** The connected (or last connected) pair's network. */
  kind: NetKind;
  /** When it was last tried (ms since the epoch), 0 never. */
  at: number;
  /** Consecutive failed attempts. */
  fails: number;
  /** The last attempt's time to connect, handshake included (ms). */
  ms: number;
}

export const freshRTC = (): RTCView => ({ state: "untried", why: "", kind: "", at: 0, fails: 0, ms: 0 });

/** How long after n failed attempts the next one waits: 5 s, doubling, at most 5 min. */
export function rtcBackoff(n: number): number {
  return n <= 0 ? 0 : Math.min(5000 * 2 ** (n - 1), 5 * 60000);
}

export interface RTCInput {
  /** The tunnel is open (the offer goes through it). */
  open: boolean;
  path: TunnelPath;
  preferRelay: boolean;
  /** The host announced WebRTC (/_sys/paths). */
  offered: boolean;
  /** This browser has RTCPeerConnection. */
  supported: boolean;
  rtc: RTCView;
  now: number;
}

/** What the app shows for the WebRTC path when it is not connected over it. */
export function idleRTC(i: Omit<RTCInput, "now" | "open">): Pick<RTCView, "state" | "why"> {
  if (i.preferRelay) return { state: "off", why: "you chose the relay for this host" };
  if (!i.supported) return { state: "unsupported", why: "this browser has no WebRTC" };
  if (!i.offered) return { state: "none", why: "the host offers no WebRTC path (an older dun-acp, or serve --webrtc=false)" };
  if (i.path === "direct") return { state: "standby", why: "on the loopback path, which is shorter" };
  if (i.rtc.state === "failed") return { state: "failed", why: i.rtc.why };
  if (i.rtc.state === "trying") return { state: "trying", why: "" };
  return { state: "untried", why: "" };
}

/**
 * Whether to try WebRTC now: null to try, else why not. asked: the person
 * clicked (past the backoff).
 */
export function rtcWhyNot(i: RTCInput, asked = false): string | null {
  if (!i.open) return "the tunnel is not open";
  if (i.preferRelay) return "you chose the relay";
  if (!i.supported) return "no WebRTC in this browser";
  if (!i.offered) return "the host offers none";
  if (i.path === "direct") return "on loopback already";
  if (i.path === "webrtc") return "on WebRTC already";
  if (i.rtc.state === "trying") return "busy";
  if (!asked && i.rtc.fails > 0 && i.now - i.rtc.at < rtcBackoff(i.rtc.fails)) return "backing off";
  return null;
}

/** How long a WebRTC connection stays up before it counts as a success: a shorter one that drops adds a failure. */
export const STABLE_MS = 60000;

/**
 * The view after an attempt ended. A connection keeps the failures before
 * it until it has stayed up STABLE_MS (afterDrop): one that forms and drops
 * at once backs off like one that never formed.
 */
export function afterAttempt(v: RTCView, a: { ok: boolean; why: string; ms: number }, now: number, kind: NetKind = ""): RTCView {
  return a.ok ? { ...v, state: "connected", why: "", kind: kind || v.kind, at: now, ms: a.ms } : { ...v, state: "failed", why: a.why || "no answer", at: now, fails: v.fails + 1, ms: a.ms };
}

/** The view after the WebRTC path dropped under a live session (the tunnel falls back). */
export function afterDrop(v: RTCView, why: string, now: number): RTCView {
  // A drop after STABLE_MS up is one failure (5 s): the network may have
  // changed (a Wi-Fi switch), and the next attempt finds the new pair. A
  // sooner one adds a failure: a path that forms and drops waits longer
  // each time (5, 10, 20 s, …).
  const stable = v.state === "connected" && now - v.at >= STABLE_MS;
  return { ...v, state: "failed", why: why || "the direct connection dropped", at: now, fails: stable ? 1 : v.fails + 1 };
}

/**
 * Whether navigator.connection's change is a network change: its type
 * moved (an interface change; Chrome reports type on Android and
 * ChromeOS). Its rtt and downlink estimates move all the time and say
 * nothing about the path: each was a renegotiation until 2026-12-28.
 */
export function connectionChanged(was: string | undefined, now: string | undefined): boolean {
  return now !== undefined && now !== was;
}

/** On a network change: try again at once, past the backoff. */
export function afterNetworkChange(v: RTCView): RTCView {
  return { ...v, fails: 0 };
}

/** An address's kind by its literal (when the host did not say). */
export function kindOfAddress(a: string): NetKind {
  const ip = a.replace(/^\[|\]$/g, "").toLowerCase();
  if (!ip) return "";
  if (ip === "::1" || /^127\./.test(ip)) return "loopback";
  const v4 = /^(\d+)\.(\d+)\.(\d+)\.(\d+)$/.exec(ip);
  if (v4) {
    const [a1, a2] = [Number(v4[1]), Number(v4[2])];
    if (a1 === 100 && a2 >= 64 && a2 < 128) return "vpn"; // carrier-grade NAT space: Tailscale
    if (a1 === 10 || (a1 === 172 && a2 >= 16 && a2 < 32) || (a1 === 192 && a2 === 168) || (a1 === 169 && a2 === 254)) return "lan";
    return "internet";
  }
  if (ip.endsWith(".local")) return "lan"; // an mDNS name: on this link
  if (/^f[cd]/.test(ip) || /^fe[89ab]/.test(ip)) return "lan";
  if (ip.includes(":")) return "internet";
  return "";
}

/**
 * The kind of the connected pair from its remote candidate: the host's
 * own word on its address (the answer's nets), else a server-reflexive or
 * relayed address is the internet, else the address's literal.
 */
export function netKind(remote: { type: string; address: string }, nets: Record<string, string> = {}): NetKind {
  const k = nets[remote.address];
  if (k === "lan" || k === "vpn" || k === "loopback" || k === "internet") return k;
  if (remote.type === "srflx" || remote.type === "relay") return "internet";
  return kindOfAddress(remote.address);
}

/** The label beside a host: local (this machine), direct (WebRTC), relayed. */
export function pathLabel(path: TunnelPath): "local" | "direct" | "relayed" {
  return path === "direct" ? "local" : path === "webrtc" ? "direct" : "relayed";
}

/** A connected WebRTC pair's network in words. */
export function kindWords(k: NetKind): string {
  return k === "lan" ? "LAN" : k === "vpn" ? "VPN" : k === "internet" ? "internet" : k === "loopback" ? "this machine" : "";
}

/** The WebRTC path in a few words, for the debug panel: "connected (LAN, 180 ms)", "failed: ICE failed …". */
export function rtcWords(v: RTCView): string {
  const k = kindWords(v.kind);
  if (v.state === "connected") return `connected${k || v.ms ? ` (${[k, v.ms ? v.ms + " ms" : ""].filter(Boolean).join(", ")})` : ""}`;
  return v.why ? `${v.state}: ${v.why}${v.fails > 1 ? ` (${v.fails} in a row)` : ""}` : v.state;
}
