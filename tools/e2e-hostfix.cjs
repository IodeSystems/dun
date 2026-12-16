// End to end: a dead or disabled host, understood, fixed and removed
// (docs/relay.md "When a host is down", "Removing a host or a device").
// It runs its own relay (the hostless app) and two hosts on its own ports
// and homes, and drives the app in headless Chrome:
//
//   1. an open relay: the landing page (localhost:27600) makes a system at
//      its own origin (<label>.localhost:27600), its desk with the
//      switcher; the New host window pairs two hosts (h1 with the code,
//      h2 approved in the Approve window);
//   2. the relay restarts invite-only: the hosts' rows say "offline", the
//      tooltip "Not admitted", and "Redeem an invite" on hover; redeemed
//      from there, they are back;
//   3. h2 is killed: its row says offline (the tooltip: Offline), and
//      Details has last seen and the restart line;
//   4. h2 is removed, approved with the authenticator's code (the Approve
//      window: a teardown): gone from the list, the relay dropped it;
//      restarted, h2 is refused as removed and backs off hourly; dun-acp
//      system says so;
//   5. gateway mode: h1's own desk with a dead host in hosts.json: its
//      status, and Remove from hosts.json.
//
//   node tools/e2e-hostfix.cjs <dun-acp> <desk dist> <work dir> <screenshot dir>
//   (PLAYWRIGHT: a playwright-core package; CHROME: a chrome-headless-shell)
//
// Ports 27600 (relay), 27611 and 27612 (hosts). It kills only the
// processes it started. Steps print ok/FAIL; exit 1 on any FAIL.
const { spawn, execFileSync } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const path = require("path");
const { chromium } = require(process.env.PLAYWRIGHT || "playwright-core");

const [bin, desk, work, shots] = process.argv.slice(2).map((p) => path.resolve(p));
const RELAY = "http://127.0.0.1:27600";
const APEX = "http://localhost:27600"; // the landing page; each system at <label>.localhost:27600
fs.mkdirSync(shots, { recursive: true });
const home = (n) => {
  const d = path.join(work, n);
  fs.mkdirSync(d, { recursive: true });
  return d;
};
const procs = new Set();
const logs = {};
function run(name, args, homeDir) {
  const p = spawn(bin, args, { env: { ...process.env, DUN_ACP_HOME: homeDir }, stdio: ["ignore", "pipe", "pipe"] });
  logs[name] = logs[name] || "";
  const add = (b) => (logs[name] += b.toString());
  p.stdout.on("data", add);
  p.stderr.on("data", add);
  procs.add(p);
  p.on("exit", () => procs.delete(p));
  return p;
}
const stop = (p) => new Promise((r) => (p.exitCode !== null ? r() : (p.once("exit", r), p.kill("SIGTERM"))));
const until = async (what, f, ms = 30000) => {
  for (const t0 = Date.now(); Date.now() - t0 < ms; ) {
    if (await f()) return;
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error("timed out: " + what);
};

// TOTP (RFC 6238), each 30 s step used once (hosts refuse a replay).
let secret = null;
let lastStep = 0;
function b32(s) {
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
}
async function code() {
  let step = Math.floor(Date.now() / 30000);
  while (step <= lastStep) {
    await new Promise((r) => setTimeout(r, 500));
    step = Math.floor(Date.now() / 30000);
  }
  lastStep = step;
  const c = Buffer.alloc(8);
  c.writeBigUInt64BE(BigInt(step));
  const h = crypto.createHmac("sha1", secret).update(c).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}

let failed = 0;
(async () => {
  const rh = home("relay"), h1h = home("h1"), h2h = home("h2"), op = home("op");
  const opKey = path.join(op, "op.key");
  const pub = execFileSync(bin, ["relay", "keygen", "--key", opKey], { env: { ...process.env, DUN_ACP_HOME: op } }).toString().trim().split("\n").pop();
  let relay = run("relay", ["serve", "--hostless", "--addr", "127.0.0.1:27600", "--desk", desk], rh);
  await until("the relay", async () => (await fetch(RELAY + "/healthz").catch(() => null))?.ok);

  const b = await chromium.launch(process.env.CHROME ? { executablePath: process.env.CHROME } : {});
  const ctx = await b.newContext({ viewport: { width: 1280, height: 860 } });
  ctx.setDefaultTimeout(20000);
  const p = await ctx.newPage();
  const errors = [];
  p.on("pageerror", (e) => errors.push(String(e)));
  const shot = (n) => p.screenshot({ path: path.join(shots, n + ".png") });
  const step = async (name, fn) => {
    console.log("...  ", name);
    try {
      let t;
      await Promise.race([fn(), new Promise((_, no) => (t = setTimeout(() => no(new Error("the step took over 3 min")), 180000)))]).finally(() => clearTimeout(t));
      console.log("ok   ", name);
    } catch (e) {
      failed++;
      console.log("FAIL ", name, String(e).split("\n")[0]);
      await shot("fail-" + name.replace(/\W+/g, "_")).catch(() => {});
    }
  };
  const row = (h) => p.getByRole("group", { name: "Host " + h });
  // A row's tooltip says why a host is down; its fixes show on hover.
  const tip = (r) => r.locator(".navHostHead").getAttribute("title");
  const fix = async (r, name) => {
    await r.locator(".navHostHead").hover();
    await r.getByRole("button", { name, exact: true }).click();
  };
  const hosts = {};

  // The New host window (tiles/NewHost.tsx): the install line's code; the
  // first host is approved with the code in its own form, a later one in
  // the Approve window. Then the window is closed, for the next.
  async function addHost(name, port, homeDir, first) {
    await p.getByRole("button", { name: "Add a host", exact: true }).first().click();
    const line = await p.locator(".nhLine").first().textContent({ timeout: 15000 });
    const pairCode = /--pair (\S+)/.exec(line)[1];
    const pairing = run("pair-" + name, ["pair", pairCode, "--relay", RELAY, "--name", name], homeDir);
    await p.locator(first ? "#nhCode" : "form.approve #approveCode").fill(await code(), { timeout: 30000 });
    await p.getByRole("button", { name: "Add the host", exact: true }).click();
    await p.locator('[data-step="approve"][data-state="ok"]').waitFor({ timeout: 30000 });
    await new Promise((r) => (pairing.exitCode !== null ? r() : pairing.once("exit", r)));
    if (pairing.exitCode !== 0) throw new Error("dun-acp pair: " + logs["pair-" + name]);
    await p.locator('section.tile[data-win="newhost"] button[aria-label="Close"]').click();
    hosts[name] = run(name, ["serve", "--addr", "127.0.0.1:" + port, "--name", name, "--detect=false", "--desk", desk], homeDir);
    await until(name + " on the relay", () => /on the relay/.test(logs[name]));
  }

  await step("create a system on an open relay: the landing page, its own origin, the switcher", async () => {
    await p.goto(APEX + "/");
    await p.getByRole("button", { name: "Add a system", exact: true }).click();
    await p.locator("#newSysName").fill("Personal");
    await p.getByRole("button", { name: "Make it", exact: true }).click();
    await p.waitForURL(/^http:\/\/[0-9a-f]{32}\.localhost:27600\//, { timeout: 15000 });
    await p.locator("#devName").fill("Chrome on Mac");
    await p.getByRole("button", { name: "Next" }).click();
    secret = b32(await p.locator(".sysSecret").textContent());
    await p.locator("#totp").fill(await code());
    await p.getByRole("button", { name: "Create the system" }).click();
    await p.locator(".sysSwitchCur").waitFor({ timeout: 15000 });
    const named = (await p.locator(".sysSwitchName").textContent()).trim();
    if (named !== "Personal") throw new Error("the switcher names " + named);
  });
  await step("pair two hosts", async () => {
    await addHost("h1", 27611, h1h, true);
    await addHost("h2", 27612, h2h, false);
    for (const h of ["h1", "h2"]) await until(h + "'s row up", async () => (await row(h).locator(".navDot.up").count()) > 0, 40000);
    await shot("00-two-hosts");
  });

  await step("the relay goes invite-only: each host row says why (Not admitted), with the invite on it", async () => {
    await stop(relay);
    relay = run("relay", ["serve", "--hostless", "--addr", "127.0.0.1:27600", "--desk", desk, "--invite-key", pub], rh);
    await until("the relay again", async () => (await fetch(RELAY + "/healthz").catch(() => null))?.ok);
    await p.reload();
    await until("h1's row: Not admitted", async () => /Not admitted/.test((await tip(row("h1")).catch(() => "")) || ""), 30000);
    await row("h1").locator(".navHostHead").hover();
    await row("h1").getByRole("button", { name: "Redeem an invite", exact: true }).waitFor();
    await shot("01-not-admitted-on-the-row");
  });
  await step("redeem from the host row: the hosts come back", async () => {
    const invite = execFileSync(bin, ["relay", "invite", "--key", opKey, "--user", "carl", "--email", "carl@example.com", "--name", "Carl"], { env: { ...process.env, DUN_ACP_HOME: op } }).toString().trim().split("\n").pop();
    await fix(row("h1"), "Redeem an invite");
    await p.locator("#redeemInvite").fill(invite);
    await shot("02-redeem-form");
    await p.getByRole("button", { name: "Redeem", exact: true }).click();
    await p.getByText("this system is admitted").waitFor({ timeout: 15000 });
    await p.getByRole("button", { name: "Done" }).click();
    for (const h of ["h1", "h2"]) await until(h + " back", async () => (await row(h).locator(".navDot.up").count()) > 0, 90000);
    await shot("03-admitted-hosts-back");
  });

  await step("kill h2: its row says offline; Details has last seen and the restart line", async () => {
    await stop(hosts.h2);
    await until("h2's row: offline", async () => (await row("h2").locator(".navDot.off").count()) > 0 && /Offline/.test((await tip(row("h2"))) || ""), 40000);
    await shot("04-offline-row");
    await fix(row("h2"), "Details of h2");
    const dlg = p.getByRole("dialog", { name: "Host h2" });
    await dlg.getByText(/last seen .* ago/).first().waitFor();
    await dlg.getByText("systemctl --user restart dun-acp", { exact: true }).waitFor();
    await shot("05-offline-details");
  });
  await step("remove the dead h2, approved with the authenticator's code: gone, and the relay dropped it", async () => {
    const dlg = p.getByRole("dialog", { name: "Host h2" });
    await dlg.getByRole("button", { name: "Remove host…" }).click();
    await dlg.locator("form.approve #approveCode").fill(await code());
    await shot("06-remove-confirm");
    await dlg.getByRole("button", { name: "Remove", exact: true }).click();
    await p.getByText("The relay dropped it").waitFor({ timeout: 20000 });
    await shot("07-removed");
    await p.getByRole("button", { name: "Done" }).click();
    await until("h2 gone from the side bar", async () => (await row("h2").count()) === 0);
    await until("the relay's log", () => /dropped 1 members/.test(logs.relay));
    await shot("08-h2-gone");
  });
  await step("h2, restarted, is refused as removed and backs off hourly", async () => {
    hosts.h2 = run("h2b", ["serve", "--addr", "127.0.0.1:27612", "--name", "h2", "--detect=false"], h2h);
    await until("h2's refusal", () => /removed from its system/.test(logs.h2b) && /every 1h0m0s, not every 30 s/.test(logs.h2b));
    if (!/refused: its system removed it/.test(logs.relay)) throw new Error("the relay did not refuse it as removed");
    const sys = execFileSync(bin, ["system"], { env: { ...process.env, DUN_ACP_HOME: h2h } }).toString();
    fs.writeFileSync(path.join(shots, "h2-dun-acp-system.txt"), sys);
    if (!/removed: the relay .* says a device of this system removed this host/.test(sys)) throw new Error("dun-acp system: " + sys);
    await stop(hosts.h2);
  });

  await step("gateway mode: a dead host in hosts.json, its status, Remove from hosts.json", async () => {
    await stop(hosts.h1);
    const tok = path.join(h1h, "gone.token");
    fs.writeFileSync(tok, "x\n");
    fs.writeFileSync(path.join(h1h, "hosts.json"), JSON.stringify({ hosts: { old: { url: "http://127.0.0.1:27613", token_file: "gone.token" } } }, null, 2));
    hosts.h1 = run("h1b", ["serve", "--addr", "127.0.0.1:27611", "--name", "h1", "--detect=false", "--relay", "off", "--desk", desk], h1h);
    await until("h1's gateway", async () => (await fetch("http://127.0.0.1:27611/healthz").catch(() => null)) !== null);
    const token = execFileSync(bin, ["token"], { env: { ...process.env, DUN_ACP_HOME: h1h } }).toString().trim();
    const g = await ctx.newPage();
    await g.goto("http://127.0.0.1:27611/");
    await g.locator("input").first().fill(token);
    await g.keyboard.press("Enter");
    const old = g.getByRole("group", { name: "Host old" });
    await until("old's row: offline, unreachable", async () => (await old.locator(".navDot.off").count()) > 0 && /Unreachable/.test((await old.locator(".navHostHead").getAttribute("title").catch(() => "")) || ""), 20000);
    await g.screenshot({ path: path.join(shots, "09-gateway-dead-host.png") });
    await old.locator(".navHostHead").hover();
    await old.getByRole("button", { name: "Details of old", exact: true }).click();
    await g.getByRole("button", { name: "Remove from hosts.json…" }).click();
    await g.screenshot({ path: path.join(shots, "10-gateway-unlist-confirm.png") });
    await g.getByRole("button", { name: "Remove", exact: true }).click();
    await until("old gone", async () => (await g.getByRole("group", { name: "Host old" }).count()) === 0);
    const f = JSON.parse(fs.readFileSync(path.join(h1h, "hosts.json"), "utf8"));
    if (Object.keys(f.hosts).length) throw new Error("hosts.json: " + JSON.stringify(f));
    await g.screenshot({ path: path.join(shots, "11-gateway-after.png") });
  });

  if (errors.length) {
    failed++;
    console.log("FAIL  page errors:", errors.join(" | "));
  }
  await b.close();
  for (const [n, l] of Object.entries(logs)) fs.writeFileSync(path.join(shots, `log-${n}.txt`), l);
  await Promise.all([...procs].map(stop));
  process.exit(failed ? 1 : 0);
})().catch(async (e) => {
  console.log("FAIL ", String(e));
  await Promise.all([...procs].map(stop));
  process.exit(1);
});
