// The live cross-implementation test: this desk code against the Go host
// (internal/hostlink/interop, built here with go). The desk creates a
// system, issues a pairing code through the Go relay; the Go host claims it
// (CPace between @noble/curves and filippo.io/cpace), checks the desk's
// signed entries and TOTP code, and goes on the relay; then the desk opens
// a Noise tunnel to it (WebCrypto against agentkit/securelink), calls its gateway
// over HTTP and a WebSocket, drops the connection and resumes. Skipped
// when no go toolchain is found.

import { afterAll, describe, expect, it } from "vitest";
import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { existsSync, mkdtempSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { fromB64 } from "./bytes";
import { generate } from "./devkey";
import { createSystem, issuerPending, hostsOf, type SysOps } from "./flows";
import { issue } from "./pair";
import { hotp, totpCounter } from "./system";
import { HostTunnel, RESUME_REDIAL_MS, TunnelSocket, tunnelFetch, type MsgSocket } from "./tunnel";
import { RTCFailure } from "./rtc";

const repo = resolve(__dirname, "../../..");
const goBin = [process.env.GO, join(homedir(), ".local/go/bin/go"), "/usr/local/go/bin/go", "go"].find((g) => g && (g === "go" ? spawnSync("go", ["version"]).status === 0 : existsSync(g)));

let proc: ChildProcess | null = null;
afterAll(() => {
  proc?.stdin?.end();
  proc?.kill();
});

const until = async (f: () => boolean, ms = 10000) => {
  for (let t = 0; t < ms; t += 20) {
    if (f()) return;
    await new Promise((r) => setTimeout(r, 20));
  }
  throw new Error("timed out");
};

describe.skipIf(!goBin)("live against the Go host", () => {
  it("pairs, tunnels, and resumes", { timeout: 180_000 }, async () => {
    const out = join(mkdtempSync(join(tmpdir(), "dun-interop-")), "interop");
    const b = spawnSync(goBin!, ["build", "-o", out, "./internal/hostlink/interop"], { cwd: repo, encoding: "utf8", env: { ...process.env, GOWORK: "off" } }); // the repo's own go.mod: a go.work above the checkout is not this build's
    expect(b.status, b.stderr).toBe(0);
    proc = spawn(out, [], { stdio: ["pipe", "pipe", "inherit"] });
    const lines = createInterface({ input: proc.stdout! })[Symbol.asyncIterator]();
    const nextLine = async () => JSON.parse((await lines.next()).value as string);
    const { relay } = await nextLine();

    const { keys } = await generate();
    expect(keys.extractable).toBe(false); // node's WebCrypto has Ed25519 and X25519
    let { sys, secret } = await createSystem("Interop", "vitest", keys, relay);

    const iss = await issue(relay);
    proc.stdin!.write(JSON.stringify({ code: iss.code }) + "\n");
    const ch = await iss.accept();
    const call: SysOps = {
      change: async () => {
        throw new Error("no hosts yet");
      },
      logAt: async () => {
        throw new Error("no hosts yet");
      },
      carry: async () => {},
    };
    const pending = await issuerPending(ch, sys, keys, call, async (s) => {
      sys = s;
    });
    expect(pending.hello.kind).toBe("host");
    expect(pending.hello.name).toBe("gohost");
    const code = await hotp(secret, totpCounter(Date.now() / 1000));
    sys = await pending.confirm({ totp: code });
    expect(sys.totpPending).toBeUndefined();
    const [host] = await hostsOf(sys);
    expect(host.name).toBe("gohost");

    const ready = await nextLine();
    expect(ready.mailbox).toBe(host.mailbox);
    expect(fromB64(ready.dh)).toEqual(host.dh);
    (globalThis as any).__interop = { keys, host, relay }; // the next test's

    const url = relay.replace(/^http/, "ws") + "/relay/dev/" + host.mailbox;
    const t = new HostTunnel({ url, hostDH: host.dh, device: keys.dh });
    const agents = await (await tunnelFetch(t, "/agents")).json();
    expect(agents.host).toBe("gohost");
    // The host keeps the system's log (docs/relay.md "The desk's calls"): its view names both.
    const view = await (await tunnelFetch(t, "/_sys/state")).json();
    expect(view.name).toBe("Interop");
    expect(view.members.length).toBe(2);

    const ws = new TunnelSocket("tunnel:/echo", t, "/echo");
    ws.binaryType = "arraybuffer";
    const got: string[] = [];
    ws.onmessage = (e) => got.push(typeof e.data === "string" ? e.data : `bin:${(e.data as ArrayBuffer).byteLength}`);
    await until(() => ws.readyState === 1);
    ws.send("one");
    ws.send(new Uint8Array(200_000)); // fragments
    await until(() => got.length === 2);
    expect(got).toEqual(["one", "bin:200000"]);

    // The relay connection drops; the tunnel reconnects, a new handshake,
    // and the session resumes: the WebSocket inside never closed.
    let closed = false;
    ws.onclose = () => (closed = true);
    t.drop();
    ws.send("while away");
    await until(() => got.length === 3);
    expect(got[2]).toBe("while away");
    expect(closed).toBe(false);
    expect(t.state).toBe("open");
    t.stop();
  });

  // docs/relay.md "As built (direct: loopback)": the same session moves to
  // the host's loopback listener and back, its WebSocket never closing.
  it("moves to the direct path and falls back to the relay", { timeout: 60_000 }, async () => {
    const { keys, host, relay } = (globalThis as any).__interop as { keys: Awaited<ReturnType<typeof generate>>["keys"]; host: { mailbox: string; dh: Uint8Array }; relay: string };
    let directUp = true; // what the app's direct() says: the listener is there
    let addr = "";
    const paths: string[] = [];
    const t = new HostTunnel({
      url: relay.replace(/^http/, "ws") + "/relay/dev/" + host.mailbox,
      hostDH: host.dh,
      device: keys.dh,
      direct: () => (addr ? (directUp ? addr : addr.replace(/:\d+\//, ":1/")) : null),
      onPath: (p, a) => paths.push(a ? `${p}:${a.ok ? "ok" : "fail"}` : p),
    });
    await until(() => t.state === "open");
    expect(t.path).toBe("relay"); // no address known yet
    // The address comes inside the tunnel.
    const p = await (await tunnelFetch(t, "/_sys/paths")).json();
    expect(p.v).toBe(1);
    expect(p.loopback.hosts[0]).toBe("127.0.0.1");
    addr = `ws://127.0.0.1:${p.loopback.port}/tunnel/${p.loopback.nonce}`;

    const ws = new TunnelSocket("tunnel:/echo", t, "/echo");
    const got: string[] = [];
    let closed = false;
    ws.onmessage = (e) => got.push(String(e.data));
    ws.onclose = () => (closed = true);
    await until(() => ws.readyState === 1);
    ws.send("relayed");
    await until(() => got.length === 1);

    // An address from an earlier run of the host: a 404, the relay kept.
    expect(await t.tryDirect(addr.replace(/tunnel\/.*/, "tunnel/stale-nonce-00"))).not.toBeNull();
    expect(t.path).toBe("relay");
    ws.send("still relayed");
    await until(() => got.length === 2);

    // Direct.
    expect(await t.tryDirect()).toBeNull();
    expect(t.path).toBe("direct");
    expect(t.state).toBe("open");
    ws.send("direct");
    await until(() => got.length === 3);

    // The direct path drops, and the listener is gone: the tunnel tries it,
    // falls back to the relay, and the session resumes with what was sent
    // meanwhile.
    directUp = false;
    t.drop();
    ws.send("while falling back");
    await until(() => got.length === 4 && t.state === "open");
    expect(t.path).toBe("relay");

    // Back again.
    directUp = true;
    expect(await t.tryDirect()).toBeNull();
    expect(t.path).toBe("direct");
    ws.send("direct again");
    await until(() => got.length === 5);

    // The person prefers the relay: the session moves back.
    expect(await t.toRelay()).toBeNull();
    expect(t.path).toBe("relay");
    ws.send("relayed by choice");
    await until(() => got.length === 6);

    // The page comes back after a phone froze it: the transport (direct
    // again) is let go of at once and the session goes on over the relay,
    // the stream open throughout; a short absence keeps the transport.
    expect(await t.tryDirect()).toBeNull();
    t.resume(1000);
    expect(t.path).toBe("direct");
    t.resume(RESUME_REDIAL_MS);
    ws.send("after the page came back");
    await until(() => got.length === 7 && t.state === "open");
    expect(t.path).toBe("relay");

    expect(got).toEqual(["relayed", "still relayed", "direct", "while falling back", "direct again", "relayed by choice", "after the page came back"]);
    expect(closed).toBe(false);
    expect(paths).toContain("direct:ok");
    expect(paths).toContain("relay:fail"); // a failed direct attempt, the relay path kept
    t.stop();
  });

  // docs/relay.md "As built (direct: WebRTC)": the tunnel's WebRTC path,
  // as far as node goes (it has no RTCPeerConnection; the end to end runs
  // the real one in Chrome against pion). The signalling call travels
  // inside the tunnel; a failed attempt keeps the relay; a transport that
  // arrives open (as a data channel does) takes the session, and when it
  // drops the session falls back to the relay with what was sent meanwhile.
  it("moves onto the WebRTC path's transport and falls back to the relay", { timeout: 60_000 }, async () => {
    const { keys, host, relay } = (globalThis as any).__interop as { keys: Awaited<ReturnType<typeof generate>>["keys"]; host: { mailbox: string; dh: Uint8Array }; relay: string };
    const paths: string[] = [];
    const t = new HostTunnel({
      url: relay.replace(/^http/, "ws") + "/relay/dev/" + host.mailbox,
      hostDH: host.dh,
      device: keys.dh,
      onPath: (p, a) => paths.push(a ? `${p}:${a.path}:${a.ok ? "ok" : "fail"}` : p),
      onState: (s) => s === "open" && opens++,
    });
    let opens = 0; // a move is no new open (docs/relay.md "What counts as lost")
    await until(() => t.state === "open");
    const p = await (await tunnelFetch(t, "/_sys/paths")).json();
    expect(p.webrtc).toEqual({ v: 1 });
    const bad = await tunnelFetch(t, "/_sys/rtc", { method: "POST", body: JSON.stringify({ v: 1, sdp: "not sdp" }), headers: { "Content-Type": "application/json" } });
    expect(bad.status).toBe(400);
    expect((await bad.json()).error).toMatch(/offer/);

    const ws = new TunnelSocket("tunnel:/echo", t, "/echo");
    const got: string[] = [];
    let closed = false;
    ws.onmessage = (e) => got.push(String(e.data));
    ws.onclose = () => (closed = true);
    await until(() => ws.readyState === 1);

    // ICE failed: the relay path stays.
    expect(await t.tryRTC(async () => Promise.reject(new RTCFailure("ice_failed", "ICE failed: no pair answered")))).toMatch(/ICE failed/);
    expect(t.path).toBe("relay");
    ws.send("relayed");
    await until(() => got.length === 1);

    // A transport that arrives open: here a WebSocket to the host's
    // loopback listener, opened first, standing in for the data channel.
    const addr = `ws://127.0.0.1:${p.loopback.port}/tunnel/${p.loopback.nonce}`;
    let carrier: WebSocket | null = null;
    const opened = (): Promise<MsgSocket> =>
      new Promise((resolve, reject) => {
        const w = new WebSocket(addr);
        w.binaryType = "arraybuffer";
        w.onopen = () => ((carrier = w), resolve(w as unknown as MsgSocket));
        w.onerror = () => reject(new Error("no listener"));
      });
    expect(await t.tryRTC(opened)).toBeNull();
    expect(t.path).toBe("webrtc");
    ws.send("over webrtc");
    await until(() => got.length === 2);
    expect(opens).toBe(1);

    // A renegotiation (a network change): the new channel replaces the
    // old, the stream carries on, and it is no new open.
    const first = carrier!;
    expect(await t.tryRTC(opened, undefined, true)).toBeNull();
    expect(carrier).not.toBe(first);
    ws.send("renegotiated");
    await until(() => got.length === 3);
    expect(opens).toBe(1);

    // It drops: the session falls back to the relay and resumes.
    carrier!.close();
    ws.send("while falling back");
    await until(() => got.length === 4 && t.state === "open");
    expect(t.path).toBe("relay");
    expect(opens).toBe(2); // lost, then open again
    ws.send("relayed again");
    await until(() => got.length === 5);
    expect(got).toEqual(["relayed", "over webrtc", "renegotiated", "while falling back", "relayed again"]);
    expect(closed).toBe(false);
    expect(paths).toContain("relay:webrtc:fail");
    expect(paths).toContain("webrtc:webrtc:ok");
    t.stop();
  });
});
