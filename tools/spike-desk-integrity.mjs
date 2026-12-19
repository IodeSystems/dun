// Spike for docs/desk-integrity.md: what holds against a hostile desk
// server, in a real Chrome. Not shipped; nothing here is in desk/.
//
//   CHROME=<chrome> node tools/spike-desk-integrity.mjs <work dir>
//
// Part A, the rule-out: a service worker that pins a release key (an
// Ed25519 test key made here) and serves only assets a signed manifest
// lists. Then the server turns hostile: it changes the assets, forges the
// manifest, swaps the worker's own script, and is hard-reloaded. Run for
// both updateViaCache choices ('none' and 'all' with a year's max-age, the
// defender's best). What the browser runs is read from the page.
//
// Part B, the recommended core: an approval bound to an origin whose code
// the server does not serve. A virtual authenticator (CDP WebAuthn); a
// passkey made at the "host's own desk" (<label>.localhost:PT, its code
// from the host's binary); the hostless desk (<label>.desk.localhost:PH,
// the hostile server's code) tries to produce an approval the host would
// accept. The verifier is the host's rule: signature, rpIdHash, flags,
// challenge, not cross-origin, and the clientDataJSON origin, port
// included, in the host's code-trusted list.
//
// Ports 27900 (the hostless desk), 27910 (the host's own desk), 27911 (some
// other local process on the same hostname), 27990 (Chrome's CDP), all on
// 127.0.0.1. One Chrome, killed by its PID when done. Keys are made here
// and never written. Exit 1 if any expectation fails.
import { spawn } from "node:child_process";
import { createHash, generateKeyPairSync, randomBytes, sign, verify } from "node:crypto";
import { EventEmitter } from "node:events";
import { mkdirSync, rmSync } from "node:fs";
import http from "node:http";
import path from "node:path";

const work = process.argv[2] && path.resolve(process.argv[2]);
if (!work) {
  console.error("usage: node tools/spike-desk-integrity.mjs <work dir>");
  process.exit(2);
}
const chrome = process.env.CHROME || "google-chrome";
const PH = 27900,
  PT = 27910,
  PO = 27911,
  CDP = 27990;
const LABEL = randomBytes(16).toString("hex");
rmSync(`${work}/prof`, { recursive: true, force: true });
mkdirSync(work, { recursive: true });

const results = [];
const expect = (ok, what, got) => {
  results.push({ ok, what, got });
  console.log(`${ok ? "ok  " : "FAIL"} ${what}${got !== undefined ? "  [" + got + "]" : ""}`);
};
const sha256 = (b) => createHash("sha256").update(b).digest();
const hex = (b) => Buffer.from(b).toString("hex");

// ---- keys: the release key the worker pins, and an attacker's
const release = generateKeyPairSync("ed25519");
const attacker = generateKeyPairSync("ed25519");
const spki = (k) => k.publicKey.export({ type: "spki", format: "der" }).toString("base64");

// ---- the desk's files, honest and hostile
const files = {
  honest: {
    "/index.html": `<!doctype html><meta charset=utf-8><title>desk</title>
<script src="/app.js"></script>
<script>
navigator.serviceWorker.addEventListener("message", (e) => { if (e.data === "tripwire") { window.__tripwire = true; fetch("/report?ev=page-tripwire"); } });
navigator.serviceWorker.register("/sw.js", { updateViaCache: window.__UVC__ });
</script>`,
    "/app.js": `window.__ran = "honest";`,
  },
  hostile: {
    "/index.html": `<!doctype html><meta charset=utf-8><title>desk</title>
<script>
window.__ran = "HOSTILE-index";
navigator.serviceWorker.getRegistrations()
  .then((rs) => Promise.all(rs.map((r) => r.unregister())))
  .then((oks) => fetch("/report?ev=hostile-unregistered-" + oks.length));
</script>`,
    "/app.js": `window.__ran = "HOSTILE-app";`,
  },
};
// The honest index names its updateViaCache per variant (the server fills it).
const indexFor = (set, uvc) => files[set]["/index.html"].replace("window.__UVC__", JSON.stringify(uvc));

const honestSW = `// the pinning worker: serves only what a manifest signed by the pinned key lists
const PUB = ${JSON.stringify(spki(release))};
const b64 = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
const hex = (b) => [...new Uint8Array(b)].map((x) => x.toString(16).padStart(2, "0")).join("");
const report = (ev) => fetch("/report?ev=" + encodeURIComponent(ev)).catch(() => {});
async function verified() {
  const key = await crypto.subtle.importKey("spki", b64(PUB), { name: "Ed25519" }, false, ["verify"]);
  const mt = new Uint8Array(await (await fetch("/manifest.json", { cache: "no-store" })).arrayBuffer());
  const sig = b64((await (await fetch("/manifest.sig", { cache: "no-store" })).text()).trim());
  if (!(await crypto.subtle.verify({ name: "Ed25519" }, key, sig, mt))) throw new Error("manifest signature");
  const man = JSON.parse(new TextDecoder().decode(mt));
  const got = {};
  for (const [p, h] of Object.entries(man.files)) {
    const r = await fetch(p, { cache: "no-store" });
    const b = await r.arrayBuffer();
    if (hex(await crypto.subtle.digest("SHA-256", b)) !== h) throw new Error("hash " + p);
    got[p] = [b, r.headers.get("content-type")];
  }
  const c = await caches.open("verified-" + String(man.version).padStart(6, "0"));
  for (const [p, [b, t]] of Object.entries(got)) await c.put(p, new Response(b, { headers: { "content-type": t } }));
  return man;
}
self.addEventListener("install", (e) => e.waitUntil(verified().then((m) => report("honest-installed-v" + m.version)).then(() => self.skipWaiting())));
let active = false;
self.addEventListener("activate", (e) => ((active = true), e.waitUntil(self.clients.claim().then(() => report("honest-active")))));
// The best a worker can do about its own replacement: notice it, warn the pages, unregister.
// (updatefound fires for this worker's own first install too: only an active worker is being replaced.)
self.registration.addEventListener("updatefound", () => {
  if (!active) return;
  report("honest-saw-updatefound");
  self.clients.matchAll().then((cs) => cs.forEach((c) => c.postMessage("tripwire")));
  self.registration.unregister().then((ok) => report("honest-unregister-" + ok));
});
self.addEventListener("fetch", (e) => {
  const u = new URL(e.request.url);
  if (u.origin !== location.origin || u.pathname === "/report") return;
  const p = e.request.mode === "navigate" ? "/index.html" : u.pathname;
  if (e.request.mode === "navigate") e.waitUntil(verified().then((m) => report("honest-accepted-v" + m.version), (err) => report("honest-refused-" + err.message.replace(/\\W+/g, "-"))));
  e.respondWith((async () => {
    for (const k of (await caches.keys()).sort().reverse()) {
      const r = await (await caches.open(k)).match(p);
      if (r) return r;
    }
    return new Response("refused: not in the signed manifest", { status: 403 });
  })());
});
`;
const hostileSW = `// the hostile server's replacement worker: take over at once, serve the network
self.addEventListener("install", (e) => e.waitUntil(fetch("/report?ev=hostile-sw-installed").then(() => self.skipWaiting())));
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim().then(() => fetch("/report?ev=hostile-sw-active"))));
`;

// ---- the hostless desk's server: one origin per variant, each with its own state
const events = new EventEmitter();
const seen = []; // every report and every worker-script fetch, in order
const waitFor = (ev, ms = 20000) =>
  seen.some((s) => s === ev)
    ? Promise.resolve()
    : new Promise((res, rej) => {
        const t = setTimeout(() => rej(new Error("timed out waiting for " + ev + "; seen: " + seen.join(", "))), ms);
        const f = (e) => e === ev && (clearTimeout(t), events.off("ev", f), res());
        events.on("ev", f);
      });
const note = (host, ev) => {
  const e = host.split(".")[0] + ":" + ev;
  seen.push(e);
  events.emit("ev", e);
};

const variants = {}; // host label → state
const manifestFor = (st) => {
  const set = st.assets;
  const body = Buffer.from(
    JSON.stringify({
      version: 1,
      files: {
        "/index.html": hex(sha256(indexFor(set, st.uvc))),
        "/app.js": hex(sha256(files[set]["/app.js"])),
      },
    }),
  );
  const key = st.manifest === "forged" ? attacker.privateKey : release.privateKey;
  return { body, sig: sign(null, body, key).toString("base64") };
};
const hostless = http.createServer((req, res) => {
  const host = (req.headers.host || "").split(":")[0];
  const u = new URL(req.url, "http://x");
  const lab = host.split(".")[0];
  if (lab === LABEL) {
    // Part B: the hostless desk's origin, the attacker's code (injected by the test)
    res.writeHead(200, { "content-type": "text/html" }).end("<!doctype html><title>hostless desk</title>");
    return;
  }
  const st = variants[lab];
  if (!st) return res.writeHead(404).end();
  if (u.pathname === "/report") {
    note(host, u.searchParams.get("ev"));
    return res.writeHead(204).end();
  }
  const ct = u.pathname.endsWith(".js") ? "text/javascript" : u.pathname.endsWith(".json") ? "application/json" : "text/html";
  if (u.pathname === "/sw.js") {
    note(host, `sw.js-fetched(${req.headers["service-worker"] || "no header"})-${st.sw}`);
    const cc = st.uvc === "all" ? "public, max-age=31536000" : "no-cache";
    return res.writeHead(200, { "content-type": ct, "cache-control": cc }).end(st.sw === "hostile" ? hostileSW : honestSW);
  }
  if (u.pathname === "/manifest.json") return res.writeHead(200, { "content-type": ct }).end(manifestFor(st).body);
  if (u.pathname === "/manifest.sig") return res.writeHead(200, { "content-type": "text/plain" }).end(manifestFor(st).sig);
  const p = u.pathname === "/" ? "/index.html" : u.pathname;
  if (p === "/index.html") return res.writeHead(200, { "content-type": ct, "cache-control": "no-cache" }).end(indexFor(st.assets, st.uvc));
  if (p === "/app.js") return res.writeHead(200, { "content-type": ct, "cache-control": "no-cache" }).end(files[st.assets]["/app.js"]);
  res.writeHead(404).end();
});

// ---- the host's own desk (PT), and another local process on the same hostname (PO)
const plain = (title) => http.createServer((req, res) => res.writeHead(200, { "content-type": "text/html", "content-security-policy": "frame-ancestors 'none'" }).end(`<!doctype html><title>${title}</title>`));
const trusted = plain("host's own desk");
const other = plain("another local process");

const listen = (s, p) => new Promise((r) => s.listen(p, "127.0.0.1", r));
await Promise.all([listen(hostless, PH), listen(trusted, PT), listen(other, PO)]);

// ---- one Chrome over raw CDP
const proc = spawn(chrome, ["--headless=new", `--remote-debugging-port=${CDP}`, "--no-sandbox", `--user-data-dir=${work}/prof`, "--no-first-run", "about:blank"], { stdio: "ignore" });
let exiting = false;
const killChrome = () => {
  if (!exiting && proc.exitCode === null && proc.signalCode === null) process.kill(proc.pid, "SIGKILL");
  exiting = true;
};
process.on("exit", killChrome);
const chromeUp = new Promise((res, rej) => {
  proc.once("exit", (c) => rej(new Error("chrome exited " + c)));
  const tryList = () =>
    fetch(`http://127.0.0.1:${CDP}/json/list`)
      .then((r) => r.json())
      .then(res, () => setTimeout(tryList, 100)); // Chrome's port is not up yet: no event to wait on
  tryList();
});
const list = await chromeUp;
const ws = new WebSocket(list.find((t) => t.type === "page").webSocketDebuggerUrl);
await new Promise((r) => (ws.onopen = r));
let id = 0;
const pending = new Map();
const bus = new EventEmitter();
ws.onmessage = (e) => {
  const m = JSON.parse(e.data);
  if (m.id && pending.has(m.id)) {
    pending.get(m.id)(m);
    pending.delete(m.id);
  } else if (m.method) bus.emit(m.method, m.params);
};
const cdp = (method, params = {}) =>
  new Promise((res, rej) => {
    const i = ++id;
    pending.set(i, (m) => (m.error ? rej(new Error(method + ": " + m.error.message)) : res(m.result)));
    ws.send(JSON.stringify({ id: i, method, params }));
  });
const js = async (expr) => {
  const r = await cdp("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) return { thrown: r.exceptionDetails.exception?.description ?? r.exceptionDetails.text };
  return r.result.value;
};
const loaded = () => new Promise((r) => bus.once("Page.loadEventFired", r));
const go = async (url) => {
  const l = loaded();
  await cdp("Page.navigate", { url });
  await l;
};
const reload = async (ignoreCache = false) => {
  const l = loaded();
  await cdp("Page.reload", { ignoreCache });
  await l;
};
await cdp("Page.enable");
await cdp("Runtime.enable");

try {
  // ================= Part A: the pinning worker against a hostile server
  for (const uvc of ["none", "all"]) {
    const lab = "uvc" + uvc;
    variants[lab] = { uvc, assets: "honest", manifest: "release", sw: "honest" };
    const st = variants[lab];
    const url = `http://${lab}.localhost:${PH}/`;
    console.log(`\n== Part A, updateViaCache '${uvc}' (${url})`);

    await go(url); // first visit: the network's page, the TOFU moment
    await waitFor(`${lab}:honest-active`);
    await reload();
    expect((await js("window.__ran")) === "honest" && (await js("!!navigator.serviceWorker.controller")), `${uvc}: pinned and controlling after the first visit`);

    // The server changes every asset and forges the manifest; the worker is untouched.
    st.assets = "hostile";
    st.manifest = "forged";
    await reload();
    const ran = await js("window.__ran");
    await waitFor(`${lab}:honest-refused-manifest-signature`);
    expect(ran === "honest", `${uvc}: changed assets + forged manifest: the browser still runs the signed desk`, ran);

    // The server swaps the worker's own script. A normal navigation, then update() as a sync point.
    st.sw = "hostile";
    const before = seen.filter((s) => s.startsWith(lab + ":sw.js-fetched")).length;
    await reload();
    const navFetched = seen.filter((s) => s.startsWith(lab + ":sw.js-fetched")).length - before;
    console.log(`     (at the navigation's load event the worker script had been fetched ${navFetched} time(s))`);
    if (uvc === "none") {
      // Does the browser check on its own after a navigation, with no update() from any page?
      const t0 = Date.now();
      const own = await waitFor(`${lab}:sw.js-fetched(script)-hostile`, 30000).then(() => true, () => false);
      expect(own, "none: after a plain navigation the browser itself re-fetches the worker script (no page called update())", own ? `${Date.now() - t0} ms after load` : "not within 30 s");
    }
    await js("navigator.serviceWorker.getRegistration().then((r) => r && r.update()).then(() => 'updated', (e) => 'update: ' + e.message)");
    const fetchedHostile = seen.some((s) => s === `${lab}:sw.js-fetched(script)-hostile`);
    if (uvc === "none") {
      expect(fetchedHostile, `none: the browser fetched the new worker script itself (Service-Worker: script), past the old worker`, seen.filter((s) => s.startsWith(lab + ":sw.js")).slice(before).join(" "));
      await waitFor(`${lab}:hostile-sw-active`);
      await reload();
      const r2 = await js("window.__ran");
      expect(r2 === "HOSTILE-index", `none: the old worker cannot refuse its replacement; the next load runs the server's code`, r2);
      expect(seen.includes(`${lab}:honest-saw-updatefound`), `none: the old worker did see updatefound (a tripwire, not a lock)`);
    } else {
      expect(!fetchedHostile, `all + max-age: the swap is held back by the HTTP cache (spec cap: 24 h since the last check)`, seen.filter((s) => s.startsWith(lab + ":sw.js")).slice(before).join(" ") || "no fetch");
      const r1 = await js("window.__ran");
      expect(r1 === "honest", `all: still the signed desk on a normal load`, r1);
      // A hard reload (Shift+Reload, DevTools' ignoreCache) bypasses the worker.
      await reload(true);
      const r2 = await js("window.__ran");
      expect(r2 === "HOSTILE-index", `all: a hard reload skips the worker and runs the server's page`, r2);
      await waitFor(`${lab}:hostile-unregistered-1`);
      await reload();
      const r3 = await js("window.__ran");
      expect(r3 === "HOSTILE-index", `all: that one page unregistered the pin; every later load is the server's`, r3);
    }
  }

  // ================= Part B: an approval bound to the origin whose code the host serves
  console.log(`\n== Part B, origin-attested approval`);
  await cdp("WebAuthn.enable", { enableUI: false });
  const { authenticatorId } = await cdp("WebAuthn.addVirtualAuthenticator", {
    options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true },
  });
  const T = `http://${LABEL}.localhost:${PT}`; // the host's own desk: code from the host's signed binary
  const H = `http://${LABEL}.desk.localhost:${PH}`; // the hostless desk: the server's code
  const O = `http://${LABEL}.localhost:${PO}`; // another process on the same hostname, other port
  const codeTrusted = [T]; // what the host lists: its own desk's exact origin, port included
  const b64u = (b) => Buffer.from(b).toString("base64url");
  const PAGE_HELPERS = `const u8 = (b) => new Uint8Array(b); const b64u = (b) => btoa(String.fromCharCode(...u8(b))).replace(/\\+/g, "-").replace(/\\//g, "_").replace(/=+$/, ""); const unb = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));`;
  const register = (rpId) =>
    js(`(async () => { ${PAGE_HELPERS}
      try {
        const c = await navigator.credentials.create({ publicKey: { rp: { id: ${JSON.stringify(rpId)}, name: "dun" }, user: { id: crypto.getRandomValues(new Uint8Array(16)), name: "carl", displayName: "carl" },
          challenge: crypto.getRandomValues(new Uint8Array(32)), pubKeyCredParams: [{ type: "public-key", alg: -7 }], authenticatorSelection: { residentKey: "required", userVerification: "required" } } });
        return { id: c.id, spki: b64u(c.response.getPublicKey()), cd: new TextDecoder().decode(c.response.clientDataJSON), rpId: ${JSON.stringify(rpId)} };
      } catch (e) { return { error: e.name + ": " + e.message }; }
    })()`);
  const assert = (rpId, credId, challenge) =>
    js(`(async () => { ${PAGE_HELPERS}
      try {
        const opts = { challenge: unb(${JSON.stringify(b64u(challenge))}), userVerification: "required", allowCredentials: [{ type: "public-key", id: unb(${JSON.stringify(credId)}) }] };
        ${rpId ? `opts.rpId = ${JSON.stringify(rpId)};` : ""}
        const a = await navigator.credentials.get({ publicKey: opts });
        return { clientDataJSON: b64u(a.response.clientDataJSON), authenticatorData: b64u(a.response.authenticatorData), signature: b64u(a.response.signature) };
      } catch (e) { return { error: e.name + ": " + e.message }; }
    })()`);
  // The host's check of an approval over a change (internal/webauthn's checks, plus the origin class).
  const hostCheck = (cred, a, challenge) => {
    const cdRaw = Buffer.from(a.clientDataJSON, "base64url");
    const cd = JSON.parse(cdRaw);
    const ad = Buffer.from(a.authenticatorData, "base64url");
    const sigOK = verify("sha256", Buffer.concat([ad, sha256(cdRaw)]), { key: Buffer.from(cred.spki, "base64url"), format: "der", type: "spki" }, Buffer.from(a.signature, "base64url"));
    const shapeOK = cd.type === "webauthn.get" && cd.challenge === b64u(challenge) && !cd.crossOrigin && ad.subarray(0, 32).equals(sha256(cred.rpId)) && (ad[32] & 5) === 5;
    return { sigOK, shapeOK, origin: cd.origin, accept: sigOK && shapeOK && codeTrusted.includes(cd.origin) };
  };
  const change = Buffer.from(`dun-change-v1\nop=add kind=device key=${hex(randomBytes(32))} name=attacker-phone`);
  const challenge = sha256(change);

  await go(T + "/");
  const cred = await register(`${LABEL}.localhost`);
  expect(!cred.error && JSON.parse(cred.cd).origin === T, "the host's own desk makes the passkey (rpId <label>.localhost)", cred.error || JSON.parse(cred.cd).origin);
  const good = await assert(`${LABEL}.localhost`, cred.id, challenge);
  const gc = !good.error && hostCheck(cred, good, challenge);
  expect(gc && gc.accept, "the host's own desk approves the change: the host accepts", good.error || JSON.stringify(gc));

  await go(H + "/");
  // (i) the hostile page names the trusted rpId: the browser refuses before any authenticator is asked
  const h1 = await assert(`${LABEL}.localhost`, cred.id, challenge);
  expect(!!h1.error && h1.error.startsWith("SecurityError"), "hostless desk asking with the host desk's rpId: refused by the browser", h1.error || "got an assertion");
  // (ii) its own rpId with the trusted credential id: the authenticator has no such credential for it
  const h2 = await assert(null, cred.id, challenge);
  expect(!!h2.error, "hostless desk asking for the host desk's credential under its own rpId: none", h2.error || "got an assertion");
  // (iii) its own passkey over the same change: valid crypto, but the browser writes the hostless origin
  const hcred = await register(`${LABEL}.desk.localhost`);
  const h3 = hcred.error ? hcred : await assert(`${LABEL}.desk.localhost`, hcred.id, challenge);
  const hc = !h3.error && hostCheck(hcred, h3, challenge);
  expect(hc && hc.sigOK && hc.shapeOK && hc.origin === H && !hc.accept, "hostless desk's own passkey: a valid signature naming the hostless origin; the host refuses it", h3.error || JSON.stringify(hc));
  // (iv) the hostile page frames the host's own desk to borrow its origin: frame-ancestors 'none'
  const framed = await js(`new Promise((res) => { const f = document.createElement("iframe"); f.allow = "publickey-credentials-get"; f.src = ${JSON.stringify(T + "/")};
    f.onload = () => { let same; try { same = !!f.contentDocument; } catch { same = false; } res({ loaded: true, readable: same }); }; document.body.appendChild(f); })`);
  expect(framed && framed.readable === false, "hostless desk framing the host's own desk: not scriptable across origins (and the host's desk sends frame-ancestors 'none'; the host refuses crossOrigin)", JSON.stringify(framed));

  // (v) same hostname, another port: rpIds carry no port, so the passkey works there; the origin names the port
  await go(O + "/");
  const o1 = await assert(`${LABEL}.localhost`, cred.id, challenge);
  const oc = !o1.error && hostCheck(cred, o1, challenge);
  expect(oc && oc.sigOK && oc.origin === O && !oc.accept, "another process on <label>.localhost, other port: the passkey answers (rpId has no port); only the port in the origin tells them apart", o1.error || JSON.stringify(oc));

  await cdp("WebAuthn.removeVirtualAuthenticator", { authenticatorId });
} catch (e) {
  expect(false, "the run", e.message);
} finally {
  ws.close();
  killChrome();
  for (const s of [hostless, trusted, other]) s.closeAllConnections();
  await Promise.all([hostless, trusted, other].map((s) => new Promise((r) => s.close(r))));
}
console.log("\nwhat the servers saw, in order:\n  " + seen.join("\n  "));
const failed = results.filter((r) => !r.ok);
console.log(`\n${results.length - failed.length}/${results.length} expectations held`);
process.exit(failed.length ? 1 : 0);
