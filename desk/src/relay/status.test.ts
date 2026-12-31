// Why a host is down, per cause, and the fixes offered (status.ts).

import { describe, expect, it } from "vitest";
import { ago, hostStatus, lastSeenWords, repairLines, restartLines, type StatusInput } from "./status";

const now = Date.UTC(2026, 11, 11, 18, 0, 0);
const base: StatusInput = { mode: "hostless", now, name: "desktop", admission: { invite: true, admitted: true }, inviteOnly: true };
const kinds = (i: StatusInput) => hostStatus(i).fixes.map((f) => f.kind);

describe("a host's status", () => {
  it("is connected when its tunnel is open, with notes for an old host or a failed direct path", () => {
    const s = hostStatus({ ...base, tunnel: { state: "open", why: "", cause: "" } });
    expect(s).toMatchObject({ cause: "ok", down: false, fixes: [] });
    const old = hostStatus({ ...base, tunnel: { state: "open", why: "", cause: "" }, old: true, version: "v0.18.0", direct: { state: "failed", why: "no answer on this machine" } });
    expect(old.note).toContain("v0.18.0 is older than this app");
    expect(old.note).toContain("the direct path failed: no answer on this machine");
    expect(kinds({ ...base, tunnel: { state: "open", why: "", cause: "" }, old: true })).toEqual(["update"]);
  });

  it("says in one line what the link does: slow to answer while open, lost and redialing once it ended, connecting before it first opened", () => {
    const slow = hostStatus({ ...base, tunnel: { state: "open", why: "", cause: "", wasOpen: true, slowMs: 12_000 } });
    expect(slow).toMatchObject({ cause: "ok", down: false, note: "slow to answer (12 s)" });
    expect(slow.detail).toContain("12 s ago");
    expect(hostStatus({ ...base, tunnel: { state: "open", why: "", cause: "", slowMs: 0 } }).note).toBeUndefined();
    expect(hostStatus({ ...base, tunnel: { state: "connecting", why: "reconnecting", cause: "", wasOpen: true } }).label).toBe("Lost: redialing");
    expect(hostStatus({ ...base, tunnel: { state: "connecting", why: "the direct connection (WebRTC) stopped answering", cause: "", wasOpen: true } }).label).toBe("Lost: redialing (the direct connection (WebRTC) stopped answering)");
    expect(hostStatus({ ...base, tunnel: { state: "connecting", why: "", cause: "" } }).label).toBe("Connecting…");
  });

  it("puts the system's admission first: not admitted offers the invite, on the host's row", () => {
    const s = hostStatus({ ...base, admission: { invite: true, admitted: false }, tunnel: { state: "offline", why: "", cause: "not_admitted" } });
    expect(s).toMatchObject({ cause: "not_admitted", down: true, label: "Not admitted" });
    expect(kinds({ ...base, admission: { invite: true, admitted: false } })).toEqual(["redeem"]);
    // Reached directly (the same machine), it works: not down, but the invite is still offered.
    const direct = hostStatus({ ...base, admission: { invite: true, admitted: false }, tunnel: { state: "open", why: "", cause: "" } });
    expect(direct).toMatchObject({ cause: "not_admitted", down: false, note: "not admitted by the relay: reached directly only" });
    expect(direct.fixes.map((f) => f.kind)).toEqual(["redeem"]);
    // The tunnel's 4403 alone (the admission not asked yet) says the same.
    expect(hostStatus({ ...base, admission: null, tunnel: { state: "offline", why: "", cause: "not_admitted" } }).cause).toBe("not_admitted");
  });

  it("still offers the invite when the admission check failed", () => {
    const s = hostStatus({ ...base, admission: null, admissionError: "the relay answered 502", tunnel: { state: "connecting", why: "", cause: "" } });
    expect(s.cause).toBe("admission_unknown");
    expect(s.detail).toContain("the relay answered 502");
    expect(s.fixes.map((f) => f.kind)).toEqual(["redeem", "retry"]);
    // Not on an open relay, and not once the host is on.
    expect(hostStatus({ ...base, inviteOnly: false, admission: null, admissionError: "x", tunnel: { state: "connecting", why: "", cause: "" } }).cause).toBe("connecting");
    expect(hostStatus({ ...base, admission: null, admissionError: "x", tunnel: { state: "open", why: "", cause: "" } }).cause).toBe("ok");
  });

  it("says when the operator removed the system from the relay; Forget is in the System dialog, not on the row", () => {
    const s = hostStatus({ ...base, admission: { invite: true, admitted: false, revoked: true } });
    expect(s).toMatchObject({ cause: "revoked", down: true, label: "Removed from this relay", fixes: [] });
  });

  it("is offline with when it was last seen and the restart line for its OS", () => {
    const seen = now - 3 * 3600_000;
    const s = hostStatus({ ...base, tunnel: { state: "offline", why: "the host is not connected to the relay", cause: "offline" }, seen: { online: false, seen }, os: "linux" });
    expect(s.cause).toBe("offline");
    expect(s.label).toMatch(/^Offline: last seen 3 h ago/);
    expect(kinds({ ...base, tunnel: { state: "offline", why: "", cause: "offline" } })).toEqual(["restart", "retry", "repair", "remove"]);
    const restart = s.fixes[0];
    expect(restart.kind === "restart" && restart.lines.map((l) => l.line)).toEqual(["systemctl --user restart dun-acp"]);
    const mac = hostStatus({ ...base, tunnel: { state: "offline", why: "", cause: "offline" }, os: "darwin" }).fixes[0];
    expect(mac.kind === "restart" && mac.lines[0].line).toBe("launchctl kickstart -k gui/$(id -u)/com.iodesystems.dun-acp");
    // The OS not known: both lines.
    expect(restartLines("").length).toBe(2);
  });

  it("uses this browser's last reach when the relay has none, and says the relay restarted", () => {
    expect(lastSeenWords({ now, lastReached: now - 120_000 })).toMatch(/^last seen 2 min ago .*, by this browser$/);
    expect(lastSeenWords({ now, relayStarted: now - 60_000 })).toMatch(/^not seen since the relay started/);
    expect(lastSeenWords({ now, seen: { online: false, seen: now - 5000 }, lastReached: now - 60_000 })).toMatch(/^last seen 5 s ago \([^)]*\)$/);
    expect(ago(now - 3 * 86400_000, now)).toBe("3 days ago");
  });

  it("tells a removed host, a refused handshake, an old host and a dead relay apart", () => {
    expect(hostStatus({ ...base, seen: { online: false, removed: now - 1000 }, tunnel: { state: "offline", why: "", cause: "removed" } })).toMatchObject({ cause: "removed", down: true });
    expect(kinds({ ...base, tunnel: { state: "offline", why: "", cause: "removed" } })).toEqual(["sync", "remove"]);
    const refused = hostStatus({ ...base, tunnel: { state: "offline", why: "", cause: "refused" } });
    expect(refused.cause).toBe("refused");
    expect(refused.detail).toContain("its copy of the system's list does not have this device");
    expect(refused.fixes.map((f) => f.kind)).toEqual(["repair", "retry", "remove"]);
    const old = hostStatus({ ...base, tunnel: { state: "offline", why: "", cause: "version" } });
    expect(old.cause).toBe("outdated");
    expect(old.fixes[0].kind === "update" && old.fixes[0].lines[0].line).toBe("dun-acp update");
    expect(hostStatus({ ...base, tunnel: { state: "connecting", why: "the relay did not answer", cause: "relay_down" } })).toMatchObject({ cause: "relay_down", down: true });
    expect(hostStatus({ ...base, tunnel: { state: "connecting", why: "", cause: "" } })).toMatchObject({ cause: "connecting", down: false });
  });

  it("gives the exact pairing lines, installed or not", () => {
    expect(repairLines("7-guitar-orbit-velvet", "https://app.example")).toEqual([
      { label: "dun-acp is installed on it", line: "dun-acp pair 7-guitar-orbit-velvet --relay https://app.example" },
      { label: "dun-acp is not installed (or to reinstall)", line: "curl -fsSL https://app.example/install.sh | sh -s -- --pair 7-guitar-orbit-velvet --relay https://app.example" },
    ]);
  });
});

describe("a gateway's host (hosts.json)", () => {
  const g: StatusInput = { mode: "gateway", now, name: "box" };
  it("is connected, unreachable with its restart line and Remove from hosts.json, or refusing its token", () => {
    expect(hostStatus({ ...g, reachable: true }).cause).toBe("ok");
    const down = hostStatus({ ...g, reachable: false, error: "dial tcp 10.0.0.9:7477: connect: connection refused", os: "linux" });
    expect(down).toMatchObject({ cause: "unreachable", down: true });
    expect(down.fixes.map((f) => f.kind)).toEqual(["restart", "retry", "unlist"]);
    const tok = hostStatus({ ...g, reachable: false, error: "401 Unauthorized: its gateway refused the token in hosts.json" });
    expect(tok.cause).toBe("token");
    expect(tok.fixes.map((f) => f.kind)).toEqual(["token", "retry", "unlist"]);
  });
});
