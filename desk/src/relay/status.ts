// Why a host is down, and what fixes it (docs/relay.md "When a host is
// down"; Carl 2026-12-11: "my host exists but is disabled, and I cannot
// get to the invite", "not being able to remove a host, or a dead host",
// "Or fix a dead host"). Pure: what the app, the relay and the host told
// it in, one status out, with its cause in words and one action per fix.
// The side bar's host row, the Hosts window and the host's details all
// show this, so they never disagree.

import type { Admission, SeenHost } from "./admit";
import type { TunnelCause, TunnelState } from "./tunnel";

export type Cause =
  | "ok"
  | "connecting"
  | "not_admitted" // the invite-only relay does not admit the system
  | "admission_unknown" // the admission check failed: the way in stays offered
  | "revoked" // the relay's operator removed the system from the relay
  | "removed" // a device of the system removed the host
  | "offline" // the host is not on the relay
  | "refused" // the host's list differs: it refused this device's handshake
  | "outdated" // the host's dun-acp is too old for this app
  | "relay_down" // the relay itself did not answer
  | "token" // gateway mode: the host's gateway refused hosts.json's token
  | "unreachable"; // gateway mode: the host's gateway did not answer

export type Fix =
  | { kind: "redeem" } // redeem an invite (the System dialog)
  | { kind: "repair" } // pair it again: a code and the line to run on it
  | { kind: "restart"; lines: CommandLine[] } // restart its service
  | { kind: "update"; lines: CommandLine[] } // update its dun-acp
  | { kind: "retry" } // dial now, past the backoff
  | { kind: "sync" } // take the system's list from another host
  | { kind: "remove" } // remove it from the system (TOTP)
  | { kind: "unlist" } // gateway mode: remove it from hosts.json
  | { kind: "token" }; // gateway mode: the token_file to fix

export interface CommandLine {
  label: string;
  line: string;
}

export interface HostStatus {
  cause: Cause;
  /** The host cannot be used now. */
  down: boolean;
  /** A few words for its row ("Offline: last seen 3 h ago"). */
  label: string;
  /** What happened and why, a sentence or two. */
  detail: string;
  /** The fixes, the likeliest first. */
  fixes: Fix[];
  /** Something to know though it works (the direct path failed; it is old). */
  note?: string;
}

/** What is known of a host, from the app (hostless) or the gateway's /hosts. */
export interface StatusInput {
  mode: "hostless" | "gateway";
  now: number;
  name: string;
  // hostless
  admission?: Admission | null;
  admissionError?: string;
  /** The serving relay is invite-only (/relay/info). */
  inviteOnly?: boolean;
  /** wasOpen: it has been open in this page (connecting now is a lost link); slowMs: the host is slow to answer (tunnel.ts SLOW_MS). */
  tunnel?: { state: TunnelState; why: string; cause: TunnelCause; wasOpen?: boolean; slowMs?: number };
  /** The direct path's state and why ("failed", "blocked", …). */
  direct?: { state: string; why: string };
  /** What the relay says of the host's mailbox. */
  seen?: SeenHost;
  /** Since when the relay knows (it keeps last seen in memory). */
  relayStarted?: number;
  /** When this browser last reached the host (ms), 0 never. */
  lastReached?: number;
  /** The host's OS (runtime.GOOS) as it last said, "" not known. */
  os?: string;
  /** The host's dun-acp version, "" not known. */
  version?: string;
  /** The host answered without /_sys/paths (older than the direct path). */
  old?: boolean;
  // gateway
  reachable?: boolean;
  error?: string;
}

/** "5 s", "3 min", "2 h", "4 days" ago. */
export function ago(at: number, now: number): string {
  const s = Math.max(0, Math.round((now - at) / 1000));
  if (s < 60) return `${s} s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} h ago`;
  return `${Math.round(h / 24)} days ago`;
}

function when(at: number): string {
  const d = new Date(at);
  return d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** The lines that restart dun-acp's user service, for its OS ("" not known: both). */
export function restartLines(os = "", unit = "dun-acp"): CommandLine[] {
  const linux = { label: "Linux (systemd)", line: `systemctl --user restart ${unit}` };
  const mac = { label: "macOS (launchd)", line: `launchctl kickstart -k gui/$(id -u)/com.iodesystems.${unit}` };
  if (os === "linux") return [linux];
  if (os === "darwin") return [mac];
  return [linux, mac];
}

/** The lines that update dun-acp on the host, and restart it. */
export function updateLines(os = ""): CommandLine[] {
  return [{ label: "Update (a signed release; it restarts the service)", line: "dun-acp update" }, ...restartLines(os).map((l) => ({ ...l, label: "If it did not restart: " + l.label }))];
}

/** The line that pairs an installed host again, and the install line for a machine without dun-acp. */
export function repairLines(code: string, relay: string): CommandLine[] {
  return [
    { label: "dun-acp is installed on it", line: `dun-acp pair ${code} --relay ${relay}` },
    { label: "dun-acp is not installed (or to reinstall)", line: `curl -fsSL ${relay}/install.sh | sh -s -- --pair ${code} --relay ${relay}` },
  ];
}

/** When the host was last seen, by the relay or this browser, in words ("" not known). */
export function lastSeenWords(i: Pick<StatusInput, "seen" | "lastReached" | "relayStarted" | "now">): string {
  const relay = i.seen?.seen ?? 0;
  const mine = i.lastReached ?? 0;
  const at = Math.max(relay, mine);
  if (at > 0) return `last seen ${ago(at, i.now)} (${when(at)})${relay >= mine ? "" : ", by this browser"}`;
  if (i.relayStarted) return `not seen since the relay started (${when(i.relayStarted)})`;
  return "";
}

/** A host's status from what is known of it. */
export function hostStatus(i: StatusInput): HostStatus {
  return i.mode === "gateway" ? gatewayStatus(i) : hostlessStatus(i);
}

function hostlessStatus(i: StatusInput): HostStatus {
  const t = i.tunnel;
  const open = t?.state === "open";
  const adm = i.admission;
  const restart: Fix = { kind: "restart", lines: restartLines(i.os) };
  // The system first: no host works until it is fixed.
  if (adm?.revoked)
    return {
      cause: "revoked",
      down: true,
      label: "Removed from this relay",
      detail: "The relay's operator removed this system from this relay: its hosts and devices cannot use it, and it cannot be admitted again. Forget it in the System dialog, or run your own relay (dun-acp serve --hostless).",
      fixes: [],
    };
  if ((adm && adm.invite && !adm.admitted) || (!open && t?.cause === "not_admitted"))
    return {
      cause: "not_admitted",
      // Reached directly (the same machine), it works; the relay still refuses it.
      down: !open,
      label: "Not admitted",
      detail: "This relay is invite-only and does not admit this system, so it refuses its hosts" + (open ? ` (${i.name} is reached directly, on this machine, for now)` : "") + ". Redeem an invite from the relay's operator: the system is admitted with every host and device it has, and the hosts get back on within half a minute.",
      note: open ? "not admitted by the relay: reached directly only" : undefined,
      fixes: [{ kind: "redeem" }],
    };
  if (!adm && i.admissionError && i.inviteOnly && !open)
    return {
      cause: "admission_unknown",
      down: true,
      label: "The relay's admission check failed",
      detail: `The app could not ask the relay whether it admits this system (${i.admissionError}). If it is not admitted, redeem an invite: the redemption itself says whether it is needed.`,
      fixes: [{ kind: "redeem" }, { kind: "retry" }],
    };
  if (i.seen?.removed || (!open && t?.cause === "removed"))
    return {
      cause: "removed",
      down: true,
      label: "Removed from the system",
      detail: `Another device of this system removed ${i.name}${i.seen?.removed ? ` (${when(i.seen.removed)})` : ""}; this browser has not taken the new list yet. Try again takes it from another host; remove it here if none is on.`,
      fixes: [{ kind: "sync" }, { kind: "remove" }],
    };
  if (open) {
    const notes: string[] = [];
    const slow = Math.round((t?.slowMs ?? 0) / 1000);
    if (slow > 0) notes.push(`slow to answer (${slow} s)`);
    if (i.old) notes.push(`its dun-acp${i.version ? " " + i.version : ""} is older than this app: update it for the direct path and the newest fixes`);
    if (i.direct && (i.direct.state === "failed" || i.direct.state === "blocked")) notes.push(`reached through the relay; the direct path ${i.direct.state === "blocked" ? "is blocked" : "failed"}${i.direct.why ? ": " + i.direct.why : ""}`);
    return { cause: "ok", down: false, label: "Connected", detail: slow > 0 ? `${i.name} has not acknowledged what this desk sent ${slow} s ago. The link is kept: a slow host is not a lost one, and only the link's end redials.` : `${i.name} is connected.`, fixes: i.old ? [{ kind: "update", lines: updateLines(i.os) }] : [], note: notes.join("; ") || undefined };
  }
  const seen = lastSeenWords(i);
  switch (t?.cause) {
    case "relay_down":
      return {
        cause: "relay_down",
        down: true,
        label: "The relay does not answer",
        detail: `The relay ${t.why ? `(${t.why}) ` : ""}does not answer, so no host can be reached through it. Check this device's network; if it is the relay, its operator has to bring it back. Hosts on this machine still work on the direct path.`,
        fixes: [{ kind: "retry" }],
      };
    case "refused":
      return {
        cause: "refused",
        down: true,
        label: "Refuses this device: its list differs",
        detail: `${i.name} is on the relay but refused this device's tunnel: its copy of the system's list does not have this device (it was paired into another system, its system.json was replaced, or it removed this device). Pair it again, or remove it.`,
        fixes: [{ kind: "repair" }, { kind: "retry" }, { kind: "remove" }],
      };
    case "version":
      return {
        cause: "outdated",
        down: true,
        label: "Its dun-acp is too old for this app",
        detail: `${i.name} answered with another tunnel version${i.version ? ` (dun-acp ${i.version})` : ""}: update dun-acp on it.`,
        fixes: [{ kind: "update", lines: updateLines(i.os) }, { kind: "retry" }],
      };
    case "offline":
      return {
        cause: "offline",
        down: true,
        label: `Offline${seen ? ": " + seen : ""}`,
        detail: `${i.name} is not connected to the relay${seen ? ` (${seen})` : ""}: its machine is off or asleep, dun-acp stopped, or it lost its network. Restart dun-acp on it; if it was reinstalled or lost its keys, pair it again; if it is gone for good, remove it.`,
        fixes: [restart, { kind: "retry" }, { kind: "repair" }, { kind: "remove" }],
      };
  }
  if (t?.state === "closed") return { cause: "offline", down: true, label: "Closed", detail: `The tunnel to ${i.name} is closed.`, fixes: [{ kind: "retry" }] };
  // A link that was open and ended: one line, its cause after.
  const lost = t?.wasOpen && t.state === "connecting";
  const why = t?.why && t.why !== "reconnecting" ? t.why : "";
  return {
    cause: "connecting",
    down: false,
    label: lost ? `Lost: redialing${why ? ` (${why})` : ""}` : t?.why ? `Connecting: ${t.why}` : "Connecting…",
    detail: `Connecting to ${i.name}${t?.why ? ` (${t.why})` : ""}${seen ? `; ${seen}` : ""}.`,
    fixes: [{ kind: "retry" }],
  };
}

function gatewayStatus(i: StatusInput): HostStatus {
  if (i.reachable) return { cause: "ok", down: false, label: "Connected", detail: `${i.name} answers.`, fixes: [] };
  const err = i.error ?? "";
  if (/refused the token/.test(err))
    return {
      cause: "token",
      down: true,
      label: "Refuses the token in hosts.json",
      detail: `${i.name}'s gateway answers but refuses the token hosts.json gives it: put its current token (run dun-acp token on it) in the file its token_file names.`,
      fixes: [{ kind: "token" }, { kind: "retry" }, { kind: "unlist" }],
    };
  return {
    cause: "unreachable",
    down: true,
    label: `Unreachable${err ? ": " + err : ""}`,
    detail: `${i.name}'s gateway does not answer${err ? ` (${err})` : ""}: the machine is off, dun-acp stopped, or the address in hosts.json is wrong. Restart dun-acp on it; if it is gone, remove it from hosts.json.`,
    fixes: [{ kind: "restart", lines: restartLines(i.os) }, { kind: "retry" }, { kind: "unlist" }],
  };
}
