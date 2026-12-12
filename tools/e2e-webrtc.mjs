// End to end for the direct path over WebRTC (docs/relay.md "As built
// (direct: WebRTC)"): its own relay (hostless, with its STUN responder), a
// host with its loopback listener off (--direct-port -1, so WebRTC is the
// shortest path), and headless Chrome, on one box. The host's and the
// browser's candidates are this machine's LAN and VPN addresses.
//
//   A. The app on http://127.0.0.1: connects through the relay, then moves
//      to WebRTC by itself; a prompt and a terminal work over it while the
//      relay's byte counters stand still and it has no device channel; the
//      terminal echo's latency, relayed against direct; "Always use the
//      relay" moves the live session to the relay and back; the data
//      channel closed under the session: it falls back to the relay with
//      the terminal intact, then returns to WebRTC by itself (the backoff);
//      the debug panel's Network tab shows the path.
//   B. The app on https under a name Chrome treats as public (a self-signed
//      front, --ip-address-space-overrides): what Local Network Access does
//      to WebRTC to a LAN address.
//
//   CHROME=<chrome> node tools/e2e-webrtc.mjs <dun-acp> <desk dist> <fake agent> <work dir> <shots dir>
//
// The fake agent is acpgw's test binary (ACPGW_FAKE_AGENT=1). <work dir>
// needs key.pem and cert.pem (self-signed, for app.test) for B. Ports
// 27700-27799 on 127.0.0.1 (UDP 27778: the STUN responder). It kills only
// the processes it started; secrets are never printed. Exit 1 on a failure.
import { spawn } from "node:child_process";
import { createHmac } from "node:crypto";
import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import http from "node:http";
import https from "node:https";
import net from "node:net";
import path from "node:path";

const [bin, desk, fake, D, shots] = process.argv.slice(2).map((p) => path.resolve(p));
const chrome = process.env.CHROME || "google-chrome";
mkdirSync(shots, { recursive: true });
const RA = 27700, HA = 27711, STUN = 27778; // relay A, host A, relay A's STUN (udp)
const RB = 27720, FB = 27721, HB = 27731; // relay B, its https front, host B
const originA = `http://127.0.0.1:${RA}`;
const originB = `https://app.test:${FB}`;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const procs = [];
const log = (...a) => console.log(...a);
const results = {};
const check = (c, what) => {
  if (!c) throw new Error("check failed: " + what);
  log("ok:", what);
};

for (const d of ["relayAhome", "relayBhome", "hostA", "hostB", "profA", "profB", "proj"]) rmSync(`${D}/${d}`, { recursive: true, force: true });
mkdirSync(`${D}/proj`, { recursive: true });
const mtoken = "metrics-" + Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2);
writeFileSync(`${D}/mtoken`, mtoken, { mode: 0o600 });

const run = (name, cmd, args, env) => {
  const out = `${D}/${name}.log`;
  writeFileSync(out, "");
  const p = spawn(cmd, args, { env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
  p.stdout.on("data", (b) => writeFileSync(out, b, { flag: "a" }));
  p.stderr.on("data", (b) => writeFileSync(out, b, { flag: "a" }));
  procs.push(p);
  log(name, "pid", p.pid);
  return p;
};
const stop = (p) => new Promise((r) => (p.exitCode !== null || p.signalCode !== null ? r() : (p.once("exit", r), p.kill("SIGTERM"))));

const b32 = (s) => {
  const A = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = 0, v = 0;
  const out = [];
  for (const c of s.replace(/[\s=]/g, "").toUpperCase()) {
    v = (v << 5) | A.indexOf(c);
    bits += 5;
    if (bits >= 8) {
      out.push((v >>> (bits - 8)) & 255);
      bits -= 8;
    }
  }
  return Buffer.from(out);
};
const authenticator = (secret) => {
  let last = 0;
  return async () => {
    let step = Math.floor(Date.now() / 30000);
    while (step <= last) {
      await sleep(1000);
      step = Math.floor(Date.now() / 30000);
    }
    last = step;
    const c = Buffer.alloc(8);
    c.writeBigUInt64BE(BigInt(step));
    const h = createHmac("sha1", secret).update(c).digest();
    const o = h[19] & 15;
    return String((h.readUInt32BE(o) & 0x7fffffff) % 1e6).padStart(6, "0");
  };
};

// Every RTCPeerConnection and data channel the page makes, so the test can
// close one under a live session (what a lost network does, sooner).
const RECORD_RTC = `(() => {
  const P = window.RTCPeerConnection;
  if (!P) return;
  window.__pcs = []; window.__dcs = [];
  window.RTCPeerConnection = class extends P {
    constructor(...a) { super(...a); window.__pcs.push(this); }
    createDataChannel(...a) { const d = super.createDataChannel(...a); window.__dcs.push(d); return d; }
  };
})();`;

// ---- a browser over CDP
async function browser(name, port, extra = []) {
  const p = spawn(chrome, ["--headless=new", `--remote-debugging-port=${port}`, "--no-sandbox", `--user-data-dir=${D}/${name}`, ...extra, "about:blank"], { stdio: "ignore" });
  procs.push(p);
  log("browser", name, "pid", p.pid);
  let list;
  for (let i = 0; i < 80 && !list; i++) {
    try {
      list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
    } catch {
      await sleep(100);
    }
  }
  const ws = new WebSocket(list.find((t) => t.type === "page").webSocketDebuggerUrl);
  await new Promise((r) => (ws.onopen = r));
  let id = 0;
  const waiting = new Map();
  const errs = [];
  const netlog = [];
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data);
    if (m.method === "Runtime.exceptionThrown") errs.push("exception: " + (m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text));
    if (m.method === "Runtime.consoleAPICalled" && m.params.type === "error") errs.push("console.error: " + m.params.args.map((a) => a.value ?? a.description).join(" ").slice(0, 300));
    if (m.method === "Log.entryAdded") netlog.push(m.params.entry.text);
    if (m.id && waiting.has(m.id)) {
      waiting.get(m.id)(m);
      waiting.delete(m.id);
    }
  };
  const cdp = (method, params = {}) =>
    new Promise((res, rej) => {
      const i = ++id;
      waiting.set(i, (m) => (m.error ? rej(new Error(method + ": " + m.error.message)) : res(m.result)));
      ws.send(JSON.stringify({ id: i, method, params }));
    });
  const js = async (expr) => {
    const r = await cdp("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error("js: " + JSON.stringify(r.exceptionDetails).slice(0, 400));
    return r.result.value;
  };
  const b = {
    proc: p,
    cdp,
    js,
    errs,
    netlog,
    shot: async (n) => {
      const { data } = await cdp("Page.captureScreenshot", { format: "png" });
      writeFileSync(`${shots}/${n}.png`, Buffer.from(data, "base64"));
      log("shot", `${shots}/${n}.png`);
    },
    waitFor: async (expr, what, ms = 15000) => {
      for (let t = 0; t < ms; t += 100) {
        if (await js(expr).catch(() => false)) return log(`ok (${name}):`, what);
        await sleep(100);
      }
      const ctx = await js(`(document.querySelector('.sysDialog, .sysCard')?.textContent || '').slice(0, 600)`).catch(() => "");
      throw new Error(`timed out (${name}): ${what} [${ctx}] ${errs.join(" | ").slice(0, 600)}`);
    },
    click: async (sel) => {
      const r = await js(`(() => { const e = ${sel}; if (!e) return null; e.scrollIntoView({block:'nearest'}); const b = e.getBoundingClientRect(); return { x: b.x + b.width / 2, y: b.y + b.height / 2 }; })()`);
      if (!r) throw new Error("no element: " + sel);
      for (const type of ["mouseMoved", "mousePressed", "mouseReleased"]) await cdp("Input.dispatchMouseEvent", { type, x: r.x, y: r.y, button: "left", clickCount: 1 });
      await sleep(150);
    },
    set: (sel, v) =>
      js(`(() => { const el = ${sel}; const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype; Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, ${JSON.stringify(v)}); el.dispatchEvent(new Event('input', { bubbles: true })); return true; })()`),
  };
  await cdp("Page.enable");
  await cdp("Runtime.enable");
  await cdp("Log.enable");
  await cdp("Page.addScriptToEvaluateOnNewDocument", { source: RECORD_RTC });
  await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  return b;
}
const btn = (text, scope = "document") => `[...${scope}.querySelectorAll('button')].find(b => b.textContent.trim() === ${JSON.stringify(text)} && !b.disabled)`;
const agentCount = `document.querySelectorAll('section.tile.focused .msg.agent').length`;
const say = async (b, msg) => {
  await b.set(`document.querySelector('section.tile.focused .composer textarea')`, msg);
  await sleep(50);
  await b.js(`document.querySelector('section.tile.focused .cSend:not(.stop)').click()`);
};
const termScreen = `[...document.querySelectorAll('.xterm-rows')].map(r => r.innerText).join('\\n')`;
const key = (b, ch) => b.cdp("Input.dispatchKeyEvent", { type: "keyDown", key: ch, text: ch, unmodifiedText: ch }).then(() => b.cdp("Input.dispatchKeyEvent", { type: "keyUp", key: ch }));
const enter = async (b) => {
  await b.cdp("Input.dispatchKeyEvent", { type: "keyDown", key: "Enter", code: "Enter", windowsVirtualKeyCode: 13, text: "\r" });
  await b.cdp("Input.dispatchKeyEvent", { type: "keyUp", key: "Enter", code: "Enter", windowsVirtualKeyCode: 13 });
};
const termType = async (b, text) => {
  await b.js(`document.querySelector('.xterm-helper-textarea').focus()`);
  for (const ch of text) await key(b, ch);
  await enter(b);
};
async function terminal(B, word) {
  await termType(B, `echo ${word}-$((6*7))`);
  await B.waitFor(`${termScreen}.includes('${word}-42')`, "the terminal: " + word, 15000);
}

// The terminal's echo: from the Enter key reaching the page to the shell's
// answer on screen (a round trip host and back, plus the shell), n times.
async function echoLatency(B, tag, n = 15) {
  const ms = [];
  for (let i = 0; i < n; i++) {
    const word = `${tag}${i}x`;
    await B.js(`document.querySelector('.xterm-helper-textarea').focus()`);
    for (const ch of `echo ${word}`) await key(B, ch);
    await sleep(100);
    await B.js(`(() => {
      window.__lat = new Promise((resolve) => {
        const ta = document.querySelector('.xterm-helper-textarea');
        const want = ${JSON.stringify(word)};
        const seen = () => [...document.querySelectorAll('.xterm-rows')].map(r => r.innerText).join('\\n').split(want).length - 1;
        const before = seen();
        ta.addEventListener('keydown', (e) => {
          if (e.key !== 'Enter') return;
          const t0 = performance.now();
          const obs = new MutationObserver(() => { if (seen() >= before + 1) { obs.disconnect(); resolve(performance.now() - t0); } });
          obs.observe(document.querySelector('.xterm-rows'), { subtree: true, childList: true, characterData: true });
        }, { once: true, capture: true });
      });
      return true;
    })()`);
    await enter(B);
    ms.push(await B.js(`Promise.race([window.__lat, new Promise((r) => setTimeout(() => r(-1), 5000))])`));
  }
  const ok = ms.filter((x) => x >= 0).sort((a, b) => a - b);
  const med = ok[Math.floor(ok.length / 2)];
  return { n: ok.length, median: Math.round(med * 10) / 10, min: Math.round(ok[0] * 10) / 10, max: Math.round(ok[ok.length - 1] * 10) / 10 };
}

const startRelay = async (name, port, pub, home, extra = []) => {
  const p = run(name, bin, ["serve", "--hostless", "--addr", `127.0.0.1:${port}`, "--public-url", pub, "--metrics-token-file", `${D}/mtoken`, "--desk", desk, ...extra], { DUN_ACP_HOME: `${D}/${home}` });
  for (let i = 0; i < 50; i++) {
    if (await fetch(`http://127.0.0.1:${port}/healthz`).then((r) => r.ok).catch(() => false)) break;
    await sleep(100);
  }
  return p;
};
const hostEnv = (h) => ({ DUN_ACP_HOME: `${D}/${h}`, PATH: process.env.PATH });

async function createSystem(B, origin, sysName, devName) {
  await B.cdp("Page.navigate", { url: origin });
  await B.waitFor(`!!${btn("Create a system")}`, "the first visit");
  await B.click(btn("Create a system"));
  await B.waitFor(`!!document.querySelector('#sysName')`, "the names");
  await B.set(`document.querySelector('#sysName')`, sysName);
  await B.set(`document.querySelector('#devName')`, devName);
  await B.click(btn("Next"));
  await B.waitFor(`!!document.querySelector('.sysQR svg')`, "the authenticator's QR");
  await B.js(`document.querySelector('.sysCard details').open = true`);
  const totp = authenticator(b32(await B.js(`document.querySelector('.sysSecret').textContent`)));
  await B.set(`document.querySelector('#totp')`, await totp());
  await B.click(btn("Create the system"));
  await B.waitFor(`!!document.querySelector('nav.sidenav') && !!document.querySelector('.sysNav')`, "the desk, with the system " + sysName, 20000);
  return totp;
}

async function addHost(B, totp, name, home, port, pairVia, serveArgs = []) {
  mkdirSync(`${D}/${home}`, { recursive: true });
  writeFileSync(`${D}/${home}/agents.json`, JSON.stringify({ agent_servers: { fake: { command: fake, env: { ACPGW_FAKE_AGENT: "1" } } } }));
  await B.click(btn("Add a host"));
  await B.waitFor(`!!document.querySelector('.sysLine')`, "the install line");
  const code = (await B.js(`document.querySelector('.sysLine').textContent`)).match(/--pair (\S+)/)[1];
  const p = run(`pair-${name}`, bin, ["pair", code, "--relay", pairVia, "--name", name], hostEnv(home));
  const done = new Promise((r) => p.on("exit", r));
  await B.waitFor(`!!document.querySelector('#addTotp')`, `host ${name} asks to join`, 30000);
  await B.set(`document.querySelector('#addTotp')`, await totp());
  await B.click(btn("Add the host"));
  await B.waitFor(`document.querySelector('.sysDialog').textContent.includes('is in the system')`, `${name} is in the system`, 20000);
  check((await done) === 0, `dun-acp pair ${name} exited 0`);
  await B.click(btn("Done"));
  return run(`host-${name}`, bin, ["serve", "--relay", pairVia, "--name", name, "--addr", `127.0.0.1:${port}`, "--detect=false", "--desk", desk, ...serveArgs], hostEnv(home));
}

async function seesAgent(B, host, ms = 60000) {
  for (let t = 0; t < ms; t += 1000) {
    if (await B.js(`[...document.querySelectorAll('.navHostName')].some(e => e.textContent === ${JSON.stringify(host)}) && !!document.querySelector('.navHost .navAgent')`)) break;
    await B.js(`document.querySelector('.navSec button[aria-label="Check the hosts again"]')?.click()`);
    await sleep(1000);
  }
  await B.waitFor(`!!document.querySelector('.navHost .navAgent')`, `host ${host} and its agent in the side bar`, 2000);
}

const badge = `(document.querySelector('.navHost .pathBadge')?.textContent || '')`;
const dialogText = `(document.querySelector('.sysDialog')?.textContent || '')`;

async function newSession(B) {
  await B.click(`document.querySelector('.navAgent')`);
  await B.waitFor(`!!document.querySelector('.picker')`, "the folder picker");
  await B.set(`document.querySelector('.pkPath input')`, `${D}/proj`);
  await sleep(100);
  await B.js(`[...document.querySelectorAll('.pkFoot button.primary')].find(x => x.textContent.includes('Start session here')).click()`);
  await B.waitFor(`!!document.querySelector('section.tile.focused .composer textarea')`, "a session tile", 20000);
  await sleep(800);
}

async function prompt(B, word) {
  await B.click(`document.querySelector('.navSess')`).catch(() => {});
  await B.waitFor(`!!document.querySelector('section.tile.focused .composer textarea')`, "the session tile");
  const n = await B.js(agentCount);
  await say(B, "echo " + word);
  try {
    // The fake agent answers each prompt (with "hi"): a round trip.
    await B.waitFor(`${agentCount} > ${n}`, "a prompt's round trip: " + word, 20000);
  } catch (e) {
    await B.shot("fail-" + word);
    log("tile:", (await B.js(`(document.querySelector('section.tile.focused')?.innerText || '').slice(-600)`)).replace(/\n/g, " | "));
    throw e;
  }
}

const metrics = async (origin) => (await fetch(`${origin}/metrics`, { headers: { Authorization: "Bearer " + mtoken } })).text();
const metric = (m, name) => Number((m.match(new RegExp("^" + name.replace(/[{}"]/g, (c) => "\\" + c) + " (\\d+)$", "m")) || [])[1] ?? NaN);
const relayed = (m) => metric(m, "dun_relay_bytes_to_host_total") + metric(m, "dun_relay_bytes_to_device_total");

async function openPathDialog(B) {
  await B.click(`document.querySelector('.navHost .pathBadge')`);
  await B.waitFor(`!!document.querySelector('.sysDialog .pathList')`, "the connection dialog");
}
const closeDialog = (B) => B.click(btn("Close"));

function httpsFront(port, to) {
  const srv = https.createServer({ key: readFileSync(`${D}/key.pem`), cert: readFileSync(`${D}/cert.pem`) }, (q, s) => {
    const up = http.request({ host: "127.0.0.1", port: to, method: q.method, path: q.url, headers: { ...q.headers, "x-forwarded-proto": "https", "x-forwarded-host": q.headers.host } }, (r) => {
      s.writeHead(r.statusCode, r.headers);
      r.pipe(s);
    });
    up.on("error", () => s.destroy());
    q.pipe(up);
  });
  srv.on("upgrade", (q, sock, head) => {
    const c = net.connect(to, "127.0.0.1", () => {
      let h = `${q.method} ${q.url} HTTP/1.1\r\n`;
      for (let i = 0; i < q.rawHeaders.length; i += 2) h += `${q.rawHeaders[i]}: ${q.rawHeaders[i + 1]}\r\n`;
      c.write(h + "X-Forwarded-Proto: https\r\n\r\n");
      if (head?.length) c.write(head);
      sock.pipe(c).pipe(sock);
    });
    c.on("error", () => sock.destroy());
    sock.on("error", () => c.destroy());
  });
  srv.listen(port, "127.0.0.1");
  return srv;
}

let ok = false;
let front;
try {
  // ================= A: the app on http://127.0.0.1 (loopback page: no Local Network Access)
  if (!process.env.ONLY_B) {
    await startRelay("relayA", RA, originA, "relayAhome", ["--stun-addr", `127.0.0.1:${STUN}`]);
    const info = await (await fetch(originA + "/relay/info")).json();
    check(JSON.stringify(info.stun) === JSON.stringify([`stun:127.0.0.1:${STUN}`]), "/relay/info names the relay's STUN responder");
    const A = await browser("profA", 9471);
    const totpA = await createSystem(A, originA, "Vay", "Chrome on Linux");
    await addHost(A, totpA, "desk", "hostA", HA, originA, ["--direct-port", "-1"]);
    await seesAgent(A, "desk");
    await A.waitFor(`${badge}.startsWith('direct')`, "the host moves to WebRTC by itself", 30000);
    results.badge = await A.js(badge);
    results.relayLogFirst = readFileSync(`${D}/relayA.log`, "utf8").split("\n").filter((l) => /device channel/.test(l)).slice(0, 6);
    check(/on the direct path over WebRTC \((lan|vpn|loopback)\)/.test(readFileSync(`${D}/host-desk.log`, "utf8")), "the host says a device is on WebRTC, and on what network");
    await A.shot("A01-sidebar-direct-webrtc");
    await openPathDialog(A);
    const dt = await A.js(dialogText);
    check(/Straight to this host over WebRTC/.test(dt), "the dialog says direct over WebRTC in plain words");
    check(/STUN: stun:127\.0\.0\.1:27778/.test(dt), "the dialog names the STUN server");
    results.dialog = dt.slice(0, 700);
    await A.shot("A02-dialog-webrtc");
    await closeDialog(A);

    // A session and a terminal over WebRTC, while the relay's counters stand still.
    await newSession(A);
    await A.click(`document.querySelector('.navHostHead button[aria-label^="Terminal"]')`);
    await A.waitFor(`!!document.querySelector('.xterm-helper-textarea')`, "a terminal", 20000);
    await terminal(A, "warm");
    const m0 = await metrics(originA);
    check(metric(m0, "dun_relay_devices_connected") === 0, "no device channel open at the relay while on WebRTC");
    await prompt(A, "webrtc-canary-prompt");
    await terminal(A, "webrtc-term");
    results.direct = await echoLatency(A, "d");
    const m1 = await metrics(originA);
    check(relayed(m1) === relayed(m0), `no session bytes crossed the relay while on WebRTC (${relayed(m0)} → ${relayed(m1)})`);
    results.relayBytesWhileDirect = relayed(m1) - relayed(m0);
    await A.shot("A03-webrtc-session-and-terminal");

    // The debug panel's Network tab.
    await A.click(`[...document.querySelectorAll('button.navFootBtn')].find(b => (b.title || '').startsWith('The debug panel'))`);
    await sleep(800);
    const hasPanel = await A.js(`!!document.querySelector('.dbgTable') || [...document.querySelectorAll('button')].some(b => b.textContent.trim() === 'Network')`);
    if (hasPanel) {
      await A.js(`[...document.querySelectorAll('button')].find(b => b.textContent.trim() === 'Network')?.click()`);
      await sleep(400);
      results.debugTunnels = await A.js(`(document.querySelector('.dbgTable')?.innerText || '').slice(0, 500)`);
      await A.shot("A04-debug-network");
      await A.click(`[...document.querySelectorAll('button.navFootBtn')].find(b => (b.title || '').startsWith('The debug panel'))`);
    } else results.debugTunnels = "(the panel did not open by its shortcut)";

    // Always use the relay: the live session moves to the relay, intact; and back.
    await openPathDialog(A);
    await A.click(`document.querySelector('.pathPrefer input')`);
    await A.waitFor(`${dialogText}.includes(': relayed')`, "prefer the relay: relayed", 20000);
    await closeDialog(A);
    const m2a = await metrics(originA);
    await terminal(A, "relayed-term");
    results.relay = await echoLatency(A, "r");
    const m2 = await metrics(originA);
    check(relayed(m2) > relayed(m2a), `relayed: the relay carries the session (${relayed(m2a)} → ${relayed(m2)})`);
    check(!/gone|Reconnecting|reconnecting/.test(await A.js(termScreen)), "the terminal carried on across the move to the relay");
    await A.shot("A05-prefer-relay");
    await openPathDialog(A);
    await A.click(`document.querySelector('.pathPrefer input')`);
    await A.waitFor(`${dialogText}.includes(': direct')`, "the relay no longer preferred: direct again", 30000);
    await closeDialog(A);

    // The data channel closes under the live session: the tunnel falls
    // back to the relay, the terminal intact; WebRTC comes back by itself.
    const m3a = await metrics(originA);
    const t0 = Date.now();
    await A.js(`window.__dcs.filter(d => d.readyState === 'open').forEach(d => d.close())`);
    await A.waitFor(`${badge} === 'relayed'`, "the channel closed: relayed", 15000);
    results.fallbackMs = Date.now() - t0;
    await terminal(A, "fallback-term");
    check(!/gone|Reconnecting|reconnecting/.test(await A.js(termScreen)), "the terminal carried on across the fallback");
    const m3 = await metrics(originA);
    check(relayed(m3) > relayed(m3a), `fallen back: the relay carries the session (${relayed(m3a)} → ${relayed(m3)})`);
    await A.shot("A06-fallback-relayed");
    await openPathDialog(A);
    results.dialogFallback = (await A.js(dialogText)).slice(0, 600);
    await closeDialog(A);
    const t1 = Date.now();
    await A.waitFor(`${badge}.startsWith('direct')`, "WebRTC again by itself after the backoff", 40000);
    results.backToDirectMs = Date.now() - t1;
    await terminal(A, "back-term");
    await prompt(A, "back-canary");
    await A.shot("A07-direct-again");
    results.handshake = await A.js(`(document.querySelector('.navHost .pathBadge')?.title || '')`);
    check(A.errs.length === 0, "no page errors in A: " + JSON.stringify(A.errs).slice(0, 600));
    const rl = readFileSync(`${D}/relayA.log`, "utf8");
    check(!/a=candidate|ice-ufrag|192\.168\.|10\.100\./.test(rl), "the relay's log names no candidate or address");
    await A.cdp("Browser.close").catch(() => {});
    await stop(A.proc);
  }

  // ================= B: https, public to Chrome: what Local Network Access does to WebRTC.
  if (!process.env.ONLY_A) {
    front = httpsFront(FB, RB);
    await startRelay("relayB", RB, originB, "relayBhome");
    const B = await browser("profB", 9472, ["--ignore-certificate-errors", "--host-resolver-rules=MAP app.test 127.0.0.1", `--ip-address-space-overrides=127.0.0.1:${FB}=public`]);
    const totpB = await createSystem(B, originB, "Vay-https", "Chrome (https)");
    await addHost(B, totpB, "mac", "hostB", HB, `http://127.0.0.1:${RB}`, ["--direct-port", "-1"]);
    await seesAgent(B, "mac");
    results.lnaPerm = await B.js(`Promise.all(['loopback-network','local-network'].map(n => navigator.permissions.query({name: n}).then(p => n + ':' + p.state, e => n + ': throws'))).then(a => a.join(', '))`);
    let directB = true;
    try {
      await B.waitFor(`${badge}.startsWith('direct')`, "https, public: WebRTC to a LAN address", 30000);
    } catch {
      directB = false;
    }
    results.httpsPublic = { direct: directB, badge: await B.js(badge), title: await B.js(`(document.querySelector('.navHost .pathBadge')?.title || '')`), console: B.netlog.filter((l) => /LOCAL_NETWORK|local network|ICE|WebRTC/i.test(l)).slice(0, 4) };
    await B.shot("B01-https-public");
    await openPathDialog(B);
    await B.shot("B02-https-public-dialog");
    results.httpsDialog = (await B.js(dialogText)).slice(0, 600);
    await closeDialog(B);
    await B.cdp("Browser.close").catch(() => {});
    await stop(B.proc);
  }
  ok = true;
} catch (e) {
  console.error("FAILED:", e.message);
} finally {
  front?.close();
  writeFileSync(`${shots}/results.json`, JSON.stringify(results, null, 2));
  log("results:", JSON.stringify(results, null, 2));
  await Promise.all(procs.map(stop));
  log("stopped", procs.map((p) => p.pid).join(" "));
  process.exit(ok ? 0 : 1);
}
