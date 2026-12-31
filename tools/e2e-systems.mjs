// End to end for several systems in one browser (docs/relay.md "Several
// systems", "Isolation: proving nothing mixes"): its own hostless relay,
// one host per system, and one headless Chrome over raw CDP. Each system
// at its own origin, <label>.localhost:<port>; the apex (localhost:<port>)
// the landing page.
//
//   1. The landing page makes Alpha: its own origin, its authenticator,
//      its first host (the number dun-acp pair prints typed, then the
//      code). Alpha's switcher makes Beta (kept in Alpha's
//      switcher: the one declared crossing, a name and an address).
//   2. Each origin seeded with canaries: a browser one in its storage, and
//      one planted in its host (Devices: Prove isolation).
//   3. Prove isolation, both ways, from the Devices window: the other
//      system's host canary and browser canary are in none of this
//      system's hosts, nor in this origin's storage.
//   4. The browser half, checked from outside the pages: every storage
//      key and value of each origin (localStorage, sessionStorage,
//      IndexedDB, Cache Storage, cookies), every BroadcastChannel message
//      and every request (URL, headers, body; WebSocket frames) each page
//      made carries none of the other system's canaries, id, label or
//      authenticator secret; the apex holds no system's at all, but for
//      the list the person kept there; the switcher's list is the only
//      place another system's label is, and Ctrl+K offers it only as
//      "Switch to <name>".
//   5. The lock: a reload shows only the name and the unlock and opens no
//      tunnel; the authenticator's code unlocks it; Lock locks it again.
//   6. Joining from other desks: Add a device's QR is its link with
//      &scan=1. A second Chrome (its own profile: the corp desk's
//      browser) opens the copied link: the Join form, the code filled,
//      nothing claimed until Join; then by its landing page's Join one I
//      have, Join, its number shown (the forward number, in place of the
//      key); Alpha asks for it, with no key. It cancels: Alpha's dialog
//      says it gave up, Close only. A new code, the copied link, Join:
//      Alpha takes the number typed, then approves with the code. Alpha's browser gets a passkey (a CDP virtual
//      authenticator). A third Chrome opens the QR's link: it joins with
//      no press and waits with no form: its number and name, Cancel; Alpha
//      takes that number typed and approves with the passkey (a
//      48-byte challenge: the change's hash and 16 bytes). Neither code is in any request, frame, storage
//      or address of the joining browsers after; the second browser's
//      apex keeps only Alpha's name and address.
//   7. The reverse join: a fourth Chrome's landing page, Join one I have,
//      Show a code to scan: it waits on its slot, then the QR naming its
//      relay. Alpha's Add a device, Scan its code, its camera a picture of
//      that QR (a canvas stream: the desk's decoder reads it); the fourth
//      asks Join Alpha?, joins at Alpha's origin and shows the number;
//      Alpha types it and approves with the passkey ("This device showed
//      you its code").
//
//   CHROME=<chrome> node tools/e2e-systems.mjs <dun-acp> <desk dist> <work dir> <shots dir>
//
// <desk dist> sits beside the desk's node_modules (uqr, the QR encoder).
// make e2e-systems builds both and runs it under a memory cap. Ports
// 27800 (the relay), 27811 and 27812 (the hosts), 27890 and 27891 (the Chromes' CDP; the second, third and fourth Chrome in turn),
// all on 127.0.0.1. It kills only the processes it started; no secret is
// printed. Exit 1 on a failure.
import { spawn } from "node:child_process";
import { createHmac } from "node:crypto";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";

const [bin, desk, D, shots] = process.argv.slice(2).map((p) => path.resolve(p));
if (!shots) {
  console.error("usage: node tools/e2e-systems.mjs <dun-acp> <desk dist> <work dir> <shots dir>");
  process.exit(2);
}
// The desk's QR encoder, to check the QR Add a device draws is the link with scan=1.
const { renderSVG } = await import(pathToFileURL(path.join(desk, "..", "node_modules", "uqr", "dist", "index.mjs")).href);
const chrome = process.env.CHROME || "google-chrome";
const R = 27800;
const APEX = `http://localhost:${R}`;
const RELAY = `http://127.0.0.1:${R}`;
const CDP = 27890;
mkdirSync(shots, { recursive: true });
for (const d of ["relay", "h-alpha", "h-beta", "prof", "prof2", "prof3", "prof4"]) rmSync(`${D}/${d}`, { recursive: true, force: true });
mkdirSync(D, { recursive: true });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const log = (...a) => console.log(...a);
const procs = [];
const logs = {};
const check = (c, what) => {
  if (!c) throw new Error("check failed: " + what);
  log("ok:", what);
};
let checked = 0;
const must = (c, what) => {
  if (!c) throw new Error("check failed: " + what);
  checked++;
};
const run = (name, args, env) => {
  const out = `${D}/${name}.log`;
  writeFileSync(out, "");
  logs[name] = "";
  const p = spawn(bin, args, { env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
  const add = (b) => {
    logs[name] += b.toString();
    writeFileSync(out, b, { flag: "a" });
  };
  p.stdout.on("data", add);
  p.stderr.on("data", add);
  procs.push(p);
  return p;
};
// stop: SIGTERM, then SIGKILL if it has not exited in 10 s (a teardown bound: a run that
// failed must not leave its gateways on their fixed ports for the next run). It names
// the process that needed SIGKILL, since a gateway should exit on SIGTERM.
const stop = (p) => new Promise((r) => {
  if (p.exitCode !== null || p.signalCode !== null) return r();
  const t = setTimeout(() => { console.error(`stop: ${p.spawnargs.slice(1, 3).join(" ")} (pid ${p.pid}) ignored SIGTERM for 10s; SIGKILL`); p.kill("SIGKILL"); }, 10000);
  p.once("exit", () => { clearTimeout(t); r(); });
  p.kill("SIGTERM");
});

// The authenticator (RFC 6238): each 30 s step used once per system (hosts refuse a replay).
const b32 = (s) => {
  const A = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = 0,
    v = 0;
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
      await sleep(500);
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

// Every BroadcastChannel message a page sends or gets, to the test (a CDP binding).
const RECORD_BC = `(() => {
  const B = window.BroadcastChannel;
  if (!B || !window.__e2eBC) return;
  const say = (dir, ch, data) => { try { window.__e2eBC(JSON.stringify({ origin: location.origin, dir, ch, data: typeof data === "string" ? data : JSON.stringify(data) })); } catch {} };
  window.BroadcastChannel = class extends B {
    constructor(n) { super(n); this.addEventListener("message", (e) => say("in", n, e.data)); }
    postMessage(m) { say("out", this.name, m); return super.postMessage(m); }
  };
  // Each passkey the page asks for: create or get, and its challenge's length.
  const C = navigator.credentials;
  if (C && window.__e2eWA) for (const op of ["create", "get"]) {
    const f = C[op].bind(C);
    C[op] = (o) => { try { window.__e2eWA(JSON.stringify({ op, challenge: o?.publicKey?.challenge?.byteLength ?? -1 })); } catch {} return f(o); };
  }
})();`;

// Everything an origin keeps, as text (run in the page).
const DUMP = `(async () => {
  const out = [];
  for (const [n, s] of [["localStorage", localStorage], ["sessionStorage", sessionStorage]]) for (let i = 0; i < s.length; i++) { const k = s.key(i); out.push([n + "[" + k + "]", k + "\\n" + s.getItem(k)]); }
  out.push(["cookies", document.cookie]);
  const flat = (v, o) => {
    if (v == null) return;
    if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") o.push(String(v));
    else if (v instanceof ArrayBuffer || ArrayBuffer.isView(v)) { const u = new Uint8Array(v.buffer ?? v, v.byteOffset ?? 0, v.byteLength); o.push(btoa(String.fromCharCode(...u)), [...u].map((x) => x.toString(16).padStart(2, "0")).join("")); }
    else if (typeof CryptoKey !== "undefined" && v instanceof CryptoKey) o.push("CryptoKey");
    else if (typeof v === "object") for (const [k, x] of Object.entries(v)) { o.push(k); flat(x, o); }
  };
  for (const d of await indexedDB.databases()) {
    const db = await new Promise((res) => { const r = indexedDB.open(d.name); r.onsuccess = () => res(r.result); r.onerror = () => res(null); });
    if (!db) continue;
    for (const st of db.objectStoreNames) {
      const [ks, vs] = await new Promise((res) => { const t = db.transaction(st); const os = t.objectStore(st); const k = os.getAllKeys(); const v = os.getAll(); t.oncomplete = () => res([k.result, v.result]); });
      ks.forEach((k, i) => { const o = []; flat(k, o); flat(vs[i], o); out.push(["indexedDB " + d.name + "/" + st + "[" + String(k) + "]", o.join("\\n")]); });
    }
    db.close();
  }
  for (const n of await caches.keys()) { const c = await caches.open(n); out.push(["cache " + n, (await c.keys()).map((r) => r.url).join("\\n")]); }
  return out;
})()`;

// ---- the browser over CDP: one Chrome, one page
async function browser(port = CDP, prof = "prof") {
  const p = spawn(chrome, ["--headless=new", `--remote-debugging-port=${port}`, "--no-sandbox", `--user-data-dir=${D}/${prof}`, "--no-first-run", "about:blank"], { stdio: "ignore" });
  procs.push(p);
  let list;
  for (let i = 0; i < 100 && !list; i++) {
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
  const b = { proc: p, errs: [], requests: [], frames: [], sockets: [], bc: [], webauthn: [] };
  const docOf = new Map();
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data);
    const pr = m.params;
    if (m.method === "Runtime.exceptionThrown") b.errs.push("exception: " + (pr.exceptionDetails.exception?.description ?? pr.exceptionDetails.text));
    if (m.method === "Runtime.bindingCalled" && pr.name === "__e2eBC") b.bc.push(JSON.parse(pr.payload));
    if (m.method === "Runtime.bindingCalled" && pr.name === "__e2eWA") b.webauthn.push(JSON.parse(pr.payload));
    if (m.method === "Network.requestWillBeSent") {
      const origin = (() => {
        try {
          return new URL(pr.documentURL).origin;
        } catch {
          return "";
        }
      })();
      b.requests.push({ origin, url: pr.request.url, headers: JSON.stringify(pr.request.headers), body: pr.request.postData ?? "" });
    }
    if (m.method === "Network.webSocketCreated") {
      docOf.set(pr.requestId, pr.initiator?.url ?? "");
      b.sockets.push({ url: pr.url, at: Date.now() });
    }
    if (m.method === "Network.webSocketFrameSent") b.frames.push({ ws: pr.requestId, payload: pr.response.payloadData });
    if (m.id && waiting.has(m.id)) {
      waiting.get(m.id)(m);
      waiting.delete(m.id);
    }
  };
  b.cdp = (method, params = {}) =>
    new Promise((res, rej) => {
      const i = ++id;
      waiting.set(i, (m) => (m.error ? rej(new Error(method + ": " + m.error.message)) : res(m.result)));
      ws.send(JSON.stringify({ id: i, method, params }));
    });
  b.js = async (expr) => {
    const r = await b.cdp("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error("js: " + JSON.stringify(r.exceptionDetails).slice(0, 400));
    return r.result.value;
  };
  b.shot = async (n) => {
    const { data } = await b.cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(`${shots}/${n}.png`, Buffer.from(data, "base64"));
  };
  b.waitFor = async (expr, what, ms = 20000) => {
    for (let t = 0; t < ms; t += 150) {
      if (await b.js(expr).catch(() => false)) return log("ok:", what);
      await sleep(150);
    }
    await b.shot("fail-" + what.replace(/\W+/g, "_").slice(0, 60)).catch(() => {});
    const ctx = await b.js(`(document.querySelector('main, .sysCard, .sysDialog, #root')?.innerText || '').slice(0, 600)`).catch(() => "");
    throw new Error(`timed out: ${what} [${ctx}] ${b.errs.join(" | ").slice(0, 600)}`);
  };
  b.click = async (sel) => {
    const r = await b.js(`(() => { const e = ${sel}; if (!e) return null; e.scrollIntoView({block:'nearest'}); const r = e.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; })()`);
    if (!r) throw new Error("no element: " + sel);
    for (const type of ["mouseMoved", "mousePressed", "mouseReleased"]) await b.cdp("Input.dispatchMouseEvent", { type, x: r.x, y: r.y, button: "left", clickCount: 1 });
    await sleep(120);
  };
  b.set = (sel, v) =>
    b.js(`(() => { const el = ${sel}; const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype; Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, ${JSON.stringify(v)}); el.dispatchEvent(new Event('input', { bubbles: true })); return true; })()`);
  b.go = async (url) => {
    await b.cdp("Page.navigate", { url });
    await sleep(300);
  };
  await b.cdp("Page.enable");
  await b.cdp("Runtime.enable");
  await b.cdp("Network.enable");
  await b.cdp("Runtime.addBinding", { name: "__e2eBC" });
  await b.cdp("Runtime.addBinding", { name: "__e2eWA" });
  await b.cdp("Page.addScriptToEvaluateOnNewDocument", { source: RECORD_BC });
  await b.cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  return b;
}
const anyBtn = (text) => `[...document.querySelectorAll('button')].find(b => b.textContent.trim() === ${JSON.stringify(text)})`;
const btn = (text) => `[...document.querySelectorAll('button')].find(b => b.textContent.trim() === ${JSON.stringify(text)} && !b.disabled)`;
const hasText = (t) => `document.body.innerText.includes(${JSON.stringify(t)})`;

let B;
const sys = {};

/** A new system from where the page is (the landing page, or a desk's switcher): its desk, authenticator and first host. */
async function makeSystem(name, hname, port) {
  await B.set(`document.querySelector('#newSysName')`, name);
  await B.click(btn("Make it"));
  await B.waitFor(`/^[0-9a-f]{32}\\.localhost$/.test(location.hostname) && !!document.querySelector('#sysName')`, `${name}: its own origin, asked its names`);
  const label = await B.js(`location.hostname.split('.')[0]`);
  check((await B.js(`document.querySelector('#sysName').value`)) === name, `${name}: the name came along`);
  check((await B.js(`location.hash`)) === "", `${name}: the fragment with its id was taken off the address`);
  await B.set(`document.querySelector('#devName')`, "Chrome");
  await B.click(btn("Next"));
  await B.waitFor(`!!document.querySelector('.sysSecret')`, `${name}: the authenticator's key`);
  const secret = (await B.js(`document.querySelector('.sysSecret').textContent`)).replace(/\s/g, "");
  const totp = authenticator(b32(secret));
  await B.set(`document.querySelector('#totp')`, await totp());
  await B.click(btn("Create the system"));
  await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, `${name}: its desk, with the switcher`);
  check((await B.js(`document.querySelector('.sysSwitchName').textContent`)) === name, `${name}: the switcher names it`);
  const id = await B.js(`new Promise((res) => { const r = indexedDB.open('dun-relay'); r.onsuccess = () => { const t = r.result.transaction(r.result.objectStoreNames[0]); const g = t.objectStore(r.result.objectStoreNames[0]).get('system'); g.onsuccess = () => res(g.result?.id ?? g.result?.reach?.id ?? ''); }; r.onerror = () => res(''); })`);
  // Its first host.
  mkdirSync(`${D}/${hname}`, { recursive: true });
  // The New host window (tiles/NewHost.tsx): a system with no host opens it on its own.
  await B.waitFor(`!!document.querySelector('.nhLine') || !!${btn("Add a host")}`, `${name}: the New host window, or Add a host`);
  if (!(await B.js(`!!document.querySelector('.nhLine')`))) await B.click(btn("Add a host"));
  await B.waitFor(`!!document.querySelector('.nhLine')`, `${name}: the install line`);
  const code = (await B.js(`document.querySelector('.nhLine').textContent`)).match(/--pair (\S+)/)[1];
  const env = { DUN_ACP_HOME: `${D}/${hname}` };
  const pr = run(`pair-${hname}`, ["pair", code, "--relay", RELAY, "--name", hname], env);
  const paired = new Promise((r) => (pr.exitCode !== null ? r(pr.exitCode) : pr.once("exit", r)));
  // The forward number (increment d): dun-acp pair prints it; the New host window asks for it before the code.
  await B.waitFor(`!!document.querySelector('#nhNumber')`, `${name}: ${hname} asks to join (its number first)`, 30000);
  const printed = () => /Type this number on the other device: (\d\d)\n/.exec(logs[`pair-${hname}`]);
  for (let i = 0; i < 200 && !printed(); i++) await sleep(150); // its stdout, read as it comes
  const said = printed();
  check(!!said, `${name}: dun-acp pair ${hname} prints the number`);
  check(!(await B.js(`!!document.querySelector('#nhCode')`)), `${name}: no code asked before the number`);
  await B.set(`document.querySelector('#nhNumber')`, said[1]);
  await B.waitFor(`!![...document.querySelectorAll('.nhForm button')].find((b) => b.textContent.trim() === "Next" && !b.disabled)`, "Next is enabled");
  await B.click(`[...document.querySelectorAll('.nhForm button')].find((b) => b.textContent.trim() === "Next" && !b.disabled)`);
  await B.waitFor(`!!document.querySelector('#nhCode')`, `${name}: ${hname}'s number matched (the first host: the code)`, 30000);
  await B.set(`document.querySelector('#nhCode')`, await totp());
  await B.click(btn("Add the host"));
  await B.waitFor(`document.querySelector('[data-step=approve]')?.dataset.state === 'ok'`, `${name}: ${hname} is in the system`, 30000);
  check((await paired) === 0, `dun-acp pair ${hname} exited 0`);
  run(hname, ["serve", "--relay", RELAY, "--name", hname, "--addr", `127.0.0.1:${port}`, "--detect=false", "--desk", desk], env);
  for (let i = 0; i < 200 && !/on the relay/.test(logs[hname]); i++) await sleep(150);
  check(/on the relay/.test(logs[hname]), `${hname} is on the relay`);
  sys[name] = { name, label, url: `http://${label}.localhost:${R}`, secret, totp, id, host: hname };
  return sys[name];
}

const openDevices = async () => {
  if (!(await B.js(`!!document.querySelector('.dv')`))) {
    await B.click(`document.querySelector('.sysSwitchCur')`);
    await B.click(btn("Devices…"));
  }
  await B.waitFor(`!!document.querySelector('.dv')`, "the Devices window");
  if (!(await B.js(`!!document.querySelector('.dvProve')`))) await B.click(`[...document.querySelectorAll('.dv .hwHd')].find(b => b.textContent.includes('Prove isolation'))`);
};

/** Plants a canary at this system's host (retried until the host is on), and a browser canary in this origin's storage. */
async function seed(s) {
  await openDevices();
  for (let i = 0; i < 40; i++) {
    await B.click(btn("Plant a canary"));
    await sleep(500);
    if (await B.js(`!!document.querySelector('.dvProve code')`)) break;
  }
  s.hostCanary = await B.js(`document.querySelector('.dvProve code')?.textContent ?? ''`);
  check(/^dun-canary-[0-9a-f]{32}$/.test(s.hostCanary), `${s.name}: a canary planted at ${s.host}`);
  s.browserCanary = "dun-canary-" + [...crypto.getRandomValues(new Uint8Array(16))].map((x) => x.toString(16).padStart(2, "0")).join("");
  await B.js(`localStorage.setItem('e2e.seed', ${JSON.stringify(s.browserCanary)}); sessionStorage.setItem('e2e.seed', ${JSON.stringify(s.browserCanary)}); true`);
}

/** Prove isolation from this system's Devices window: the other system's canaries are nowhere here. */
async function prove(here, other) {
  await openDevices();
  await B.set(`document.querySelector('#dvCanary')`, `${other.hostCanary} ${other.browserCanary}`);
  await B.click(btn("Look for it"));
  await B.waitFor(`!!document.querySelector('.dvResult')`, `${here.name}: the look for ${other.name}'s canaries answered`, 30000);
  const text = await B.js(`document.querySelector('.dvResult').innerText`);
  check(/Isolated: nothing of it is here/.test(text) && text.includes(`${here.host}: not found`) && /This browser, at this address: not found/.test(text), `${here.name}: Prove isolation finds none of ${other.name}'s canaries (its host and this origin): ${text.replace(/\n/g, " / ")}`);
  // And its own host canary IS found by its own host: the look works.
  await B.set(`document.querySelector('#dvCanary')`, here.hostCanary);
  await B.click(btn("Look for it"));
  await B.waitFor(`document.querySelector('.dvResult')?.innerText.includes('FOUND')`, `${here.name}: its own canary is found at ${here.host} (the check can fail)`, 30000);
}

/** The needles of system s: what no other origin may carry. */
const needles = (s) => [s.hostCanary, s.browserCanary, s.label, s.id, s.secret].filter(Boolean);
const forms = (n) => {
  const u = Buffer.from(n, "utf8");
  const out = [n, u.toString("base64").replace(/=+$/, ""), u.toString("hex")];
  if (/^[0-9a-f]+$/.test(n) && n.length % 2 === 0) out.push(Buffer.from(n, "hex").toString("base64").replace(/=+$/, ""));
  return out.filter((f) => f.length >= 8);
};
const carries = (text, n) => forms(n).some((f) => text.includes(f));

let ok = false;
try {
  run("relay", ["serve", "--hostless", "--addr", `127.0.0.1:${R}`, "--desk", desk], { DUN_ACP_HOME: `${D}/relay` });
  for (let i = 0; i < 100; i++) {
    if (await fetch(`${RELAY}/healthz`).then((r) => r.ok).catch(() => false)) break;
    await sleep(100);
  }
  B = await browser();

  // 1. The landing page, then Alpha.
  await B.go(APEX + "/");
  await B.waitFor(`!!${btn("Make a new one")}`, "the landing page");
  check(!(await B.js(`!!document.querySelector('.sysSwitchCur, nav.sidenav')`)), "the landing page runs no desk");
  await B.shot("01-landing");
  check(await B.js(`!!${btn("Join one I have")}`), "the landing page offers Join one I have");
  await B.click(btn("Make a new one"));
  const A = await makeSystem("Alpha", "h-alpha", 27811);
  await B.shot("02-alpha");
  // Beta, from Alpha's switcher, kept there.
  await B.click(`document.querySelector('.sysSwitchCur')`);
  await B.click(btn("Add a system…"));
  await B.click(btn("Make a new one"));
  await B.waitFor(`!!document.querySelector('#newSysName')`, "Alpha's switcher: a new system");
  const Bs = await makeSystem("Beta", "h-beta", 27812);
  check(A.label !== Bs.label, "two systems, two origins");
  await B.shot("03-beta");

  // 2. Seed both.
  await seed(Bs);
  await B.go(A.url + "/");
  await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, "back to Alpha (still unlocked: fresh)", 20000).catch(async () => {
    // Alpha may be locked now (a reload): unlock it with the code.
    await B.waitFor(`!!document.querySelector('#unlockCode')`, "Alpha: locked");
    await B.set(`document.querySelector('#unlockCode')`, await A.totp());
    await B.waitFor(`!!${btn("Unlock")}`, "Unlock is enabled"); // the code is set by script; the button enables on the next render
    await B.click(btn("Unlock"));
    await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, "Alpha: unlocked", 30000);
  });
  await seed(A);

  // Alpha's switcher lists Beta by name, and Ctrl+K offers only "Switch to Beta".
  await B.click(`document.querySelector('.sysSwitchCur')`);
  check(await B.js(`[...document.querySelectorAll('.sysSwitchRow')].some(r => r.textContent.trim() === 'Beta')`), "Alpha's switcher lists Beta by name");
  await B.click(`document.querySelector('.sysSwitchCur')`);
  await B.cdp("Input.dispatchKeyEvent", { type: "keyDown", key: "k", code: "KeyK", modifiers: 2, windowsVirtualKeyCode: 75 });
  await B.cdp("Input.dispatchKeyEvent", { type: "keyUp", key: "k", code: "KeyK", modifiers: 2, windowsVirtualKeyCode: 75 });
  await B.waitFor(`document.body.innerText.includes('Switch to Beta')`, "Ctrl+K: Switch to Beta");
  const palette = await B.js(`(document.querySelector('[role=dialog], .switcher')?.innerText || document.body.innerText)`);
  check(!carries(palette, Bs.hostCanary) && !palette.includes(Bs.label) && !palette.includes(Bs.host), "Ctrl+K shows nothing of Beta but its name");
  await B.cdp("Input.dispatchKeyEvent", { type: "keyDown", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
  await B.cdp("Input.dispatchKeyEvent", { type: "keyUp", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });

  // 3. Prove isolation, both ways.
  await prove(A, Bs);
  await B.shot("04-alpha-proved");
  await B.go(Bs.url + "/");
  await B.waitFor(`!!document.querySelector('.sysSwitchCur') || !!document.querySelector('#unlockCode')`, "Beta");
  if (await B.js(`!!document.querySelector('#unlockCode')`)) {
    await B.set(`document.querySelector('#unlockCode')`, await Bs.totp());
    await B.waitFor(`!!${btn("Unlock")}`, "Unlock is enabled"); // the code is set by script; the button enables on the next render
    await B.click(btn("Unlock"));
    await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, "Beta: unlocked", 30000);
  }
  await prove(Bs, A);
  await B.shot("05-beta-proved");

  // 4. The browser half, from outside: each origin's storage, then every request, frame and message.
  const allowed = { [A.url]: { where: "localStorage[dun.systems]", may: [Bs.label] }, [Bs.url]: { where: "localStorage[dun.systems]", may: [] }, [APEX]: { where: "localStorage[dun.systems]", may: [A.label, Bs.label] } };
  for (const [origin, mine, others] of [
    [A.url, A, [Bs]],
    [Bs.url, Bs, [A]],
    [APEX, null, [A, Bs]],
  ]) {
    await B.go(origin + "/");
    await B.waitFor(`document.readyState === 'complete'`, `${origin}: loaded`);
    const dump = await B.js(DUMP);
    for (const o of others)
      for (const n of needles(o))
        for (const [where, text] of dump) {
          if (where === allowed[origin].where && allowed[origin].may.includes(n)) continue;
          must(!carries(text, n), `${origin}: ${where} carries something of ${o.name} (${n === o.secret ? "its secret" : n.slice(0, 14) + "…"})`);
        }
    log(`ok: ${origin}: ${dump.length} stored items, none with ${others.map((o) => o.name).join(" or ")}'s canaries, id, label or secret${allowed[origin].may.length ? " (labels only in the switcher's list)" : ""}`);
    if (!mine) check(!dump.some(([w]) => /^indexedDB/.test(w)), "the apex keeps no system in IndexedDB");
    // The search can fail: it finds this origin's own canary and id.
    else check(dump.some(([, t]) => carries(t, mine.browserCanary)) && dump.some(([w, t]) => /^indexedDB/.test(w) && carries(t, mine.id)), `${mine.name}: the dump finds its own canary and id (the search can fail)`);
  }
  for (const s of [A, Bs]) {
    const other = s === A ? Bs : A;
    const reqs = B.requests.filter((r) => r.origin === s.url);
    check(reqs.length > 0, `${s.name}: its requests recorded (${reqs.length})`);
    for (const r of reqs) for (const n of needles(other)) must(!carries(r.url + r.headers + r.body, n), `${s.name}'s request ${r.url.slice(0, 80)} carries something of ${other.name}`);
    const bc = B.bc.filter((m) => m.origin === s.url);
    for (const m of bc) for (const n of needles(other)) must(!carries(m.data, n), `${s.name}'s BroadcastChannel ${m.ch} message carries something of ${other.name}`);
    log(`ok: ${s.name}: ${reqs.length} requests and ${bc.length} BroadcastChannel messages, none with ${other.name}'s`);
  }
  for (const f of B.frames) for (const s of [A, Bs]) for (const n of [s.hostCanary, s.browserCanary, s.secret]) must(!carries(f.payload, n), "a WebSocket frame carries a canary or a secret in the clear");
  log(`ok: ${B.frames.length} WebSocket frames, none with a canary or a secret in the clear (${checked} checks)`);

  // 5. The lock: Lock, then a reload: only its name and the unlock, and no tunnel until it is unlocked.
  await B.go(Bs.url + "/");
  await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, "Beta (its ticket kept for this tab)", 30000);
  await B.click(`document.querySelector('.sysSwitchCur')`);
  await B.click(btn("Lock"));
  await B.waitFor(`!!document.querySelector('#unlockCode')`, "Lock locks it");
  await B.go(Bs.url + "/");
  await B.waitFor(`!!document.querySelector('#unlockCode')`, "Beta, reloaded: still locked");
  const before = B.sockets.length;
  await sleep(1500);
  const lockedText = await B.js(`document.body.innerText`);
  check(lockedText.includes("Beta") && !lockedText.includes(Bs.host) && !(await B.js(`!!document.querySelector('nav.sidenav')`)), "locked: the name and the unlock only");
  check(!B.sockets.slice(before).some((s) => /\/relay\/dev\//.test(s.url)), "locked: no tunnel opened");
  await B.shot("06-locked");
  await B.set(`document.querySelector('#unlockCode')`, "000000");
  await B.waitFor(`!!${btn("Unlock")}`, "Unlock is enabled"); // the code is set by script; the button enables on the next render
  await B.click(btn("Unlock"));
  await B.waitFor(hasText("not right"), "a wrong code is refused");
  await B.set(`document.querySelector('#unlockCode')`, await Bs.totp());
  await B.waitFor(`!!${btn("Unlock")}`, "Unlock is enabled"); // the code is set by script; the button enables on the next render
  await B.click(btn("Unlock"));
  await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, "the code unlocks it", 30000);
  await B.shot("07-unlocked");

  // 6. Joining Alpha from other desks' browsers: the copied link waits for Join (the code approves), the QR's joins at once (the passkey approves).
  const alpha = async (what) => {
    await B.go(A.url + "/");
    await B.waitFor(`!!document.querySelector('.sysSwitchCur') || !!document.querySelector('#unlockCode') || !!${btn("Unlock")}`, `Alpha, ${what}`);
    if (await B.js(`!!document.querySelector('.sysSwitchCur')`)) return;
    if (await B.js(`!!document.querySelector('#unlockCode')`)) await B.set(`document.querySelector('#unlockCode')`, await A.totp());
    await B.waitFor(`!!${btn("Unlock")}`, "Unlock is enabled"); // the code is set by script; the button enables on the next render
    await B.click(btn("Unlock"));
    await B.waitFor(`!!document.querySelector('.sysSwitchCur')`, "Alpha: unlocked", 30000);
  };
  const qrOf = (text) => /<path[^>]* d="([^"]+)"/.exec(renderSVG(text, { ecc: "M", border: 2 }))[1];
  /** Alpha's Add a device: the link shown and copied (no scan), the code, and the QR's link (scan=1), checked against the QR drawn. */
  const addDevice = async (shot) => {
    await B.waitFor(`!!${btn("Add a device")}`, "Alpha: Add a device"); // the desk's windows come back after the switcher
    await B.click(btn("Add a device"));
    await B.waitFor(`!!document.querySelector('[aria-label="The link to open"]')`, "Alpha's Add a device: the link");
    const link = await B.js(`document.querySelector('[aria-label="The link to open"]').textContent`);
    const code = await B.js(`document.querySelector('[aria-label="The code"]').textContent`);
    check(link === `${A.url}/#join=${code}` && new URL(link).search === "", "the link is Alpha's origin with the code in the fragment, no query, no scan");
    const scan = `${link}&scan=1`;
    const drawn = await B.js(`/<path[^>]* d="([^"]+)"/.exec(document.querySelector('.sysDialog .sysQR')?.innerHTML ?? '')?.[1] ?? ''`);
    check(drawn !== "" && drawn === qrOf(scan), "its QR is the link with &scan=1");
    await B.shot(shot);
    return { link, code, scan };
  };
  /** Neither the code nor any of its words in text. */
  // A code leaks as itself or as any two of its words in a row, under any separator. One word alone is
  // not a leak: code words are ordinary words ("shell", "ember") that record text holds anyway.
  const notIn = (codes) => (text) => codes.every((c) => {
    if (text.includes(c)) return false;
    const w = c.split("-").slice(1);
    return w.slice(1).every((b, i) => !new RegExp(`${w[i]}[^a-z0-9]{0,3}${b}`, "i").test(text));
  });
  /** A joining browser keeps none of codes: its address, and every storage of the apex and Alpha's origin. */
  const keepsNone = async (b, name, codes) => {
    check(notIn(codes)(await b.js(`location.href`)), `the code is not in the ${name} browser's address`);
    for (const origin of [APEX, A.url]) {
      await b.go(origin + "/");
      await b.waitFor(`document.readyState === 'complete'`, `the ${name} browser at ${origin}`);
      for (const [where, text] of await b.js(DUMP)) must(notIn(codes)(text), `the ${name} browser's ${origin} ${where} keeps a code`);
      if (origin === APEX && b === C) check((await b.js(`localStorage.getItem('dun.systems')`)) === JSON.stringify([{ name: "Alpha", url: A.url }]), "the second browser's apex keeps Alpha's name and address only");
    }
  };
  const inDialog = (t) => `!!document.querySelector('.sysDialog')?.innerText.includes(${JSON.stringify(t)})`;
  // A join waiting for approval: words only (no field, no Join), this device's number and name, Cancel.
  const waitingOf = `(document.querySelector('.sysJoinWait')?.innerText ?? '')`;
  const numberOf = `(document.querySelector('[aria-label="The number to type on the other device"] .mono')?.textContent ?? '')`;
  const numbered = `${waitingOf}.includes('Waiting for the other device to approve.') && /^\\d\\d$/.test(${numberOf})`;
  const formGone = `!document.querySelector('.sysMake input, .sysMake form') && !${btn("Join")} && !!${btn("Cancel")}`;
  /** The waiting view's lines, exactly (the forward number in place of the key); returns this device's number and name. */
  const waits = async (b, who) => {
    const number = await b.js(numberOf);
    const lines = (await b.js(`[...document.querySelectorAll('.sysJoinWait p')].map((p) => p.textContent)`)) ?? [];
    const name = /^This device: (.+)\. You can rename it in Devices later\.$/.exec(lines[2] ?? "")?.[1] ?? "";
    check(/^\d\d$/.test(number) && name !== "", `${who} shows its number: ${number}, and its name: ${name}`);
    check(lines.length === 3 && lines[0] === "Waiting for the other device to approve." && lines[1] === `Type this number on the other device: ${number}`, `${who}: the words the person reads, no key`);
    check(await b.js(formGone), `${who}: no field and no Join while it waits; Cancel`);
    return { number, name };
  };
  /** Alpha asks for the forward join's number (no reverse words, no key); typed, Next. */
  const typeNumber = async (who, number) => {
    await B.waitFor(`!!document.querySelector('#joinNumber') && ${inDialog(`Type the number shown on ${who}.`)}`, `Alpha asks for ${who}'s number`, 30000);
    check(!(await B.js(inDialog("This device showed you its code"))) && !(await B.js(inDialog("Its key:"))), "Alpha: the forward words, no key");
    await B.set(`document.querySelector('#joinNumber')`, number);
    await B.click(`[...document.querySelectorAll('.sysDialog button')].find((b) => b.textContent.trim() === "Next" && !b.disabled)`); // the dialog's, not the tour's
  };

  // 6a. The copied link, opened as is: the Join form, the code filled, and nothing claimed until Join.
  await alpha("to add a device");
  const J1 = await addDevice("08-add-device-link");
  const C = await browser(CDP + 1, "prof2");
  await C.go(J1.link);
  await C.waitFor(`location.origin === ${JSON.stringify(A.url)} && !!document.querySelector('#joinCode')`, "the copied link at the second browser: Join this system");
  check((await C.js(`location.href`)) === A.url + "/" && (await C.js(`document.querySelector('#joinCode').value`)) === J1.code, "the code taken off the address, and filled in");
  await sleep(2000); // a negative: a scanned join starts on mount; nothing to wait on when none does
  check((await C.js(waitingOf)) === "" && (await C.js(`!!${btn("Join")}`)) && !(await B.js(hasText("wants to join"))), "the copied link waits for Join: nothing claimed, nothing at Alpha");
  await C.shot("09-copied-link-waits");
  // Join one I have, from the second browser's landing page, with the same link (unclaimed): Join, then it gives up (Cancel); Alpha says so.
  await C.go(APEX + "/");
  await C.waitFor(`!!${btn("Join one I have")}`, "the second browser's landing page");
  await C.click(btn("Join one I have"));
  await C.set(`document.querySelector('#joinLink')`, J1.link);
  await C.set(`document.querySelector('#joinName')`, "Alpha");
  await C.click(btn("Join"));
  await C.waitFor(`location.origin === ${JSON.stringify(A.url)} && !!document.querySelector('#joinCode')`, "the second browser at Alpha's origin: Join this system");
  check((await C.js(`location.href`)) === A.url + "/" && (await C.js(`document.querySelector('#joinCode').value`)) === J1.code, "the code taken off the address, and filled in");
  check((await C.js(waitingOf)) === "" && (await C.js(`!!${btn("Join")}`)), "Join one I have's hand-off waits for Join");
  await C.click(btn("Join"));
  await C.waitFor(numbered, "the second browser waits for the other device, its number shown", 30000);
  const { name: nameC } = await waits(C, "the second browser");
  await B.waitFor(`!!document.querySelector('#joinNumber') && ${inDialog(`Type the number shown on ${nameC}.`)}`, "Alpha: the new device asks for its number", 30000);
  check(!(await B.js(inDialog("Its key:"))), "Alpha: no key to compare");
  await B.shot("09b-forward-number");
  await C.click(btn("Cancel"));
  await C.waitFor(`!!document.querySelector('#joinCode') && !!${btn("Join")} && !document.querySelector('.sysMake .err')`, "the second browser's Cancel: the form again, no error");
  await B.waitFor(inDialog(`${nameC} gave up the join.`), "Alpha's dialog: it gave up the join", 30000);
  check((await B.js(`JSON.stringify([...document.querySelectorAll('.sysDialog button')].map((b) => b.textContent.trim()))`)) === '["Close"]' && !(await B.js(`!!document.querySelector('#approveCode, #joinNumber')`)), "Alpha: Close only, nothing to approve");
  await B.shot("10a-gave-up");
  await B.click(btn("Close"));
  // Again, with a new code, by the copied link and the Join press: the code approves.
  const J1b = await addDevice("10b-add-device-again");
  await C.go("about:blank"); // a new load: the same address with another fragment would not reload the page
  await C.go(J1b.link);
  await C.waitFor(`!!document.querySelector('#joinCode') && document.querySelector('#joinCode').value === ${JSON.stringify(J1b.code)}`, "the second browser: the new link, the code filled");
  await C.click(btn("Join"));
  await C.waitFor(numbered, "the second browser waits again, its number shown", 30000);
  const { number: numC } = await waits(C, "the second browser, again");
  await typeNumber(nameC, numC);
  await B.waitFor(`!!document.querySelector('#approveCode')`, "Alpha: the number matched; it asks to be approved (the code)", 30000);
  check(await B.js(inDialog(`Device ${nameC} wants to join Alpha.`)), "Alpha: the forward approval's words");
  await B.set(`document.querySelector('#approveCode')`, await A.totp());
  await B.click(btn("Add the device"));
  await C.waitFor(`!!document.querySelector('.sysSwitchCur')`, "the second browser is in Alpha: its desk", 30000);
  await B.waitFor(hasText("is in the system"), "Alpha: the device is in");
  check((await C.js(`document.querySelector('.sysSwitchName').textContent`)) === "Alpha", "the second browser's switcher names Alpha");
  await C.shot("10-joined");
  await keepsNone(C, "second", [J1.code, J1b.code]);
  check(C.errs.length === 0, "no page errors in the second browser: " + JSON.stringify(C.errs).slice(0, 600));

  // 6b. A passkey on Alpha's browser (a virtual authenticator over CDP), kept by a change the code approves.
  await B.cdp("WebAuthn.enable", { enableUI: false });
  const { authenticatorId } = await B.cdp("WebAuthn.addVirtualAuthenticator", { options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  await alpha("to add a passkey");
  await openDevices();
  await B.waitFor(`!!${btn("Add a passkey")}`, "Alpha's Devices: Add a passkey");
  await B.click(btn("Add a passkey"));
  await B.waitFor(`!!document.querySelector('#approveCode') && !!${anyBtn("Keep the passkey")}`, "Alpha: the passkey made, keeping it asks the code", 30000);
  await B.set(`document.querySelector('#approveCode')`, await A.totp());
  await B.click(btn("Keep the passkey"));
  await B.waitFor(hasText("This device has a passkey for Alpha."), "Alpha's browser has a passkey", 30000);
  const signs = async () => (await B.cdp("WebAuthn.getCredentials", { authenticatorId })).credentials.reduce((n, c) => n + c.signCount, 0);
  check((await B.cdp("WebAuthn.getCredentials", { authenticatorId })).credentials.length === 1, "one credential in the virtual authenticator");

  // 6c. The QR's link (scan=1) in a third browser: it joins with no Join press, shows its key; Alpha shows the same under its name; the passkey approves.
  await C.cdp("Browser.close").catch(() => {});
  await new Promise((r) => (C.proc.exitCode !== null || C.proc.signalCode !== null ? r() : C.proc.once("exit", r)));
  await alpha("to add a device by the QR");
  const J2 = await addDevice("11-add-device-qr");
  const Dv = await browser(CDP + 1, "prof3");
  await Dv.go(J2.scan);
  await Dv.waitFor(`location.origin === ${JSON.stringify(A.url)} && ${numbered}`, "the scanned link joins at once: waiting for the other device, its number shown", 30000);
  const { number: numD, name: nameD } = await waits(Dv, "the third browser");
  check((await Dv.js(`location.href`)) === A.url + "/", "the code and scan taken off the address");
  await Dv.shot("12-scan-waiting");
  await typeNumber(nameD, numD);
  await B.waitFor(inDialog(`Device ${nameD} wants to join Alpha.`), `Alpha: the number matched; ${nameD} asks to be approved`, 30000);
  check(!(await B.js(inDialog("Its key:"))), "Alpha: no key to compare");
  check(!(await B.js(`!!document.querySelector('#approveCode')`)), "Alpha approves with its passkey: no code asked");
  await B.shot("13-scan-approve");
  const before6 = await signs();
  const gets = B.webauthn.length;
  await B.click(btn("Add the device"));
  await Dv.waitFor(`!!document.querySelector('.sysSwitchCur')`, "the third browser is in Alpha: its desk", 30000);
  await B.waitFor(hasText("is in the system"), "Alpha: the device is in");
  check((await signs()) > before6, "the passkey signed the approval");
  const asked = B.webauthn.slice(gets).filter((w) => w.op === "get");
  check(asked.length === 1 && asked[0].challenge === 48, `the passkey's challenge is the change's hash and 16 bytes: 48 bytes (${asked.map((w) => w.challenge).join(", ")})`);
  check((await Dv.js(`document.querySelector('.sysSwitchName').textContent`)) === "Alpha", "the third browser's switcher names Alpha");
  await Dv.shot("14-scan-joined");

  // The codes are nowhere they must not be: the third browser's address and storage, and every request and frame.
  const codes = [J1.code, J1b.code, J2.code];
  await keepsNone(Dv, "third", codes);
  for (const b of [B, C, Dv]) for (const r of b.requests) must(notIn(codes)(r.url + r.headers + r.body), `a request carries a code: ${r.url.slice(0, 80)}`);
  for (const b of [B, C, Dv]) for (const f of b.frames) must(!codes.some((c) => f.payload.includes(c)), "a WebSocket frame carries a code");
  log(`ok: the codes in none of ${B.requests.length + C.requests.length + Dv.requests.length} requests, ${B.frames.length + C.frames.length + Dv.frames.length} frames, nor the joining browsers' storage`);
  check(Dv.errs.length === 0, "no page errors in the third browser: " + JSON.stringify(Dv.errs).slice(0, 600));
  await Dv.cdp("Browser.close").catch(() => {});
  await new Promise((r) => (Dv.proc.exitCode !== null || Dv.proc.signalCode !== null ? r() : Dv.proc.once("exit", r)));

  // 6d. The reverse join (docs/relay.md "Either side shows the code"): a fourth browser's landing page shows a code;
  // Alpha scans it in Add a device (its camera is a picture of that QR: the desk's decoder reads it), sends the join
  // link; the fourth browser confirms Join Alpha?, joins at Alpha's origin and shows the number; Alpha types it,
  // and approves with the passkey under the reverse join's words.
  const E = await browser(CDP + 1, "prof4");
  await E.go(APEX + "/");
  await E.waitFor(`!!${btn("Join one I have")}`, "the fourth browser's landing page");
  await E.click(btn("Join one I have"));
  await E.click(btn("Show a code to scan"));
  const qrSel = `document.querySelector('[aria-label="The code to scan"]')`;
  await E.waitFor(`!!${qrSel}?.querySelector('svg')`, "the fourth browser shows a code to scan", 30000);
  check((await E.js(`document.querySelector('[aria-label="The relay"]').textContent`)).startsWith(`Relay: localhost:${R}.`), "it names its relay");
  check(E.frames.length === 1 && /^\{"t":"wait","slot":"[0-9a-f]{32}"\}$/.test(E.frames[0].payload), "it waited on its slot before the QR: one frame, the slot's id");
  await E.shot("15-show-a-code");
  const rect = await E.js(`(() => { const r = ${qrSel}.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height }; })()`);
  const { data: picture } = await E.cdp("Page.captureScreenshot", { format: "png", clip: { ...rect, scale: 1 } });
  await alpha("to scan a code");
  // Alpha's camera: the picture of the fourth browser's QR, as a video stream.
  await B.js(`(() => {
    const src = "data:image/png;base64,${picture}";
    const cam = async () => {
      const img = new Image();
      img.src = src;
      await img.decode();
      const c = document.createElement("canvas");
      c.width = img.width + 40; c.height = img.height + 40;
      const g = c.getContext("2d");
      const draw = () => { g.fillStyle = "white"; g.fillRect(0, 0, c.width, c.height); g.drawImage(img, 20, 20); requestAnimationFrame(draw); };
      draw();
      return c.captureStream(15);
    };
    Object.defineProperty(navigator, "mediaDevices", { value: { getUserMedia: cam }, configurable: true });
    return true;
  })()`);
  await B.waitFor(`!!${btn("Add a device")}`, "Alpha: Add a device");
  await B.click(btn("Add a device"));
  await B.waitFor(`!!${btn("Scan its code")}`, "Alpha's Add a device: Scan its code");
  await B.click(btn("Scan its code"));
  await B.waitFor(inDialog("Sent. On the new device, choose Join."), "Alpha read the code and sent the join link", 30000);
  await E.waitFor(hasText("Join Alpha?"), "the fourth browser: Join Alpha?", 30000);
  check((await E.js(`JSON.stringify([...document.querySelectorAll('.sysButtons button')].map((b) => b.textContent))`)) === '["Cancel","Join"]', "Cancel left, Join right");
  await E.shot("16-join-alpha");
  await E.click(btn("Join"));
  const numSel = `document.querySelector('[aria-label="The number to type on the other device"] .mono')`;
  await E.waitFor(`location.origin === ${JSON.stringify(A.url)} && /^\\d\\d$/.test(${numSel}?.textContent ?? '')`, "the fourth browser joins at Alpha's origin and shows the number", 30000);
  const number = await E.js(`${numSel}.textContent`);
  check((await E.js(`location.href`)) === A.url + "/", "the code taken off the address");
  check(!(await E.js(hasText("It shows this device's key"))), "the number in place of the key");
  await E.shot("17-number");
  await B.waitFor(`!!document.querySelector('#joinNumber')`, "Alpha asks for the number", 30000);
  check(await B.js(inDialog("This device showed you its code. Type the number shown on")), "Alpha's words: this device showed you its code");
  await B.shot("18-type-number");
  await B.set(`document.querySelector('#joinNumber')`, number);
  await B.click(`[...document.querySelectorAll('.sysDialog button')].find((b) => b.textContent.trim() === "Next" && !b.disabled)`); // the dialog's, not the tour's
  await B.waitFor(inDialog("to Alpha? This device showed you its code."), "Alpha: the approval names the reverse join", 30000);
  check(!(await B.js(`!!document.querySelector('#approveCode')`)), "Alpha approves with its passkey");
  await B.click(btn("Add the device"));
  await E.waitFor(`!!document.querySelector('.sysSwitchCur')`, "the fourth browser is in Alpha: its desk", 30000);
  await B.waitFor(hasText("is in the system"), "Alpha: the reverse-joined device is in");
  await E.shot("19-reverse-joined");
  await E.go(APEX + "/");
  await E.waitFor(`document.readyState === 'complete'`, "the fourth browser's apex");
  check((await E.js(`localStorage.getItem('dun.systems')`)) === JSON.stringify([{ name: "Alpha", url: A.url }]), "the fourth browser's apex keeps Alpha's name and address only");
  for (const f of E.frames) must(!f.payload.includes("#pair=") && !f.payload.includes("#join="), "a WebSocket frame carries a link");
  check(E.errs.length === 0, "no page errors in the fourth browser: " + JSON.stringify(E.errs).slice(0, 600));
  await E.cdp("Browser.close").catch(() => {});
  check(B.errs.length === 0, "no page errors: " + JSON.stringify(B.errs).slice(0, 600));
  ok = true;
} catch (e) {
  console.error("FAILED:", e.message);
  await B?.shot("fail").catch(() => {});
} finally {
  // Browser.close is bounded too: a browser that does not answer must not keep the processes up.
  await Promise.race([B?.cdp("Browser.close").catch(() => {}), new Promise((r) => setTimeout(r, 10000))]);
  await Promise.all(procs.map(stop));
  process.exit(ok ? 0 : 1);
}
