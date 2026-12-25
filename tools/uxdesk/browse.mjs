// bin/ux-desk trial's browser: one headless Chrome on the desk, kept open,
// that an agent drives a command at a time and only by what is on screen
// (docs/ux-desk.md "Trials"). It runs in the container.
//
//   node --experimental-websocket browse.mjs serve --sock S --out DIR --base URL --size WxH --setup SETUP.json [--view asks|old]
//   node browse.mjs send --sock S <command> [argument]
//
// The commands (each one a step: a picture NN-<cmd>.png, a line in
// commands.jsonl):
//   look              what is on screen: its text, top to bottom, and the picture's path
//   click "<text>"    the control (else the text) on screen with that name:
//                     an exact name first, then one that contains it;
//                     click "<text>" "#2" is the second of those that match
//                     as well, top to bottom
//   type "<text>"     typed into what has the cursor
//   key <Key>         Enter, Tab, Escape, Backspace, ArrowUp/Down/Left/Right, Space, PageUp/PageDown
//   back              the browser's Back
//   scroll down|up    the page under the middle of the screen, a screen's worth
//   done "<words>"    the driver's word that it is finished (ends the trial)
//   wait "<text>"     until the screen shows text (90 s at most): a goal's
//                     script waits on the machine as a person looks again
// and, the harness's own, never a step: "text" (the screen's text, for a
// check), "quit".
//
//   node --experimental-websocket browse.mjs render --jobs JOBS.json --out DIR --base URL --setup SETUP.json --chrome C
//
// serve also puts the budgets' recorder (budget.mjs) in the page: what
// the screen shows, frame by frame, into DIR/budget.jsonl, for `ux check
// open-to-screen|change-to-screen|flaps` (tools/ux/budget.go).
//
// render (bin/ux-desk render, for bin/graph-view --render): each job is a
// graph node's state at one size, {out, hash, size, replay}: the desk opened
// at /<hash> (#ux=<selection>: desk/src/uxstate.ts puts it in the state),
// then the job's replay commands, if any (the fallback, as a trial does
// them), then its picture at DIR/<out>. DIR/results.jsonl: {out, ok, why}.
import { createServer, connect } from "node:net";
import { writeFileSync, appendFileSync, mkdirSync, rmSync, readFileSync } from "node:fs";
import path from "node:path";
import { openBrowser } from "./browser.mjs";
import { recordBudgets } from "./budget.mjs";

const [mode, ...rest] = process.argv.slice(2);

if (mode === "send") {
  const i = rest.indexOf("--sock");
  const sock = rest[i + 1];
  const words = rest.filter((_, j) => j !== i && j !== i + 1);
  const c = connect(sock);
  let buf = "";
  c.on("data", (d) => (buf += d));
  c.on("end", () => {
    const r = JSON.parse(buf || '{"ok":false,"out":"no answer from the browser"}');
    process.stdout.write(r.out.endsWith("\n") ? r.out : r.out + "\n");
    process.exit(r.ok ? 0 : 1);
  });
  c.on("error", (e) => {
    console.error("the trial's browser is not running: " + e.message);
    process.exit(2);
  });
  c.end(JSON.stringify({ cmd: words[0] || "", arg: words.slice(1).join(" ") }));
} else if (mode === "serve") {
  await serve();
} else if (mode === "render") {
  await render();
} else {
  console.error("browse.mjs serve … | send --sock S <command> [argument]");
  process.exit(2);
}

async function serve() {
  const opt = { vars: {} };
  for (let i = 0; i < rest.length; i++) {
    const a = rest[i];
    const v = () => rest[++i];
    if (a === "--sock") opt.sock = v();
    else if (a === "--out") opt.out = v();
    else if (a === "--base") opt.base = v();
    else if (a === "--size") opt.size = v();
    else if (a === "--setup") opt.setup = v();
    else if (a === "--chrome") opt.chrome = v();
    else if (a === "--profile") opt.profile = v();
    else if (a === "--cdp") opt.cdp = Number(v());
    else if (a === "--view") opt.view = v();
    else if (a === "--asks-data") opt.asksData = v(); // the Asks view's list's states traced (desk/src/model/trace.ts); the view reads only the hosts' models now, so the value ("model") is kept for older callers only
    else throw new Error("browse.mjs: unknown argument " + a);
  }
  mkdirSync(opt.out, { recursive: true });
  const b = await openBrowser(opt);
  await b.setup();
  await recordBudgets(b, path.join(opt.out, "budget.jsonl"));
  // The desk, as the person left it: open, the tips closed, in the view the trial is of.
  await b.act({ open: "/" });
  if (opt.asksData) {
    await b.evaluate(`localStorage.setItem("dun-acp.asksTrace", "1")`);
    await b.act({ open: "/" });
  }
  // The switch's two sides: "Asks" (the side bar's first row, with its count
  // when something needs you: "Asks 1 needs you"; the empty screen's
  // "Switch to Asks") and "Sessions" (the Asks view's rail); before the
  // rename, "Asks view" and "Desk view".
  const SESSIONS = [{ role: "button", name: "Sessions", exact: true }, { role: "button", name: "Desk view", exact: true }];
  const TO_ASKS = [{ role: "button", name: "Switch to Asks", exact: true }, { role: "button", name: "Asks view" }, { role: "button", name: "Asks", exact: true }, { role: "button", name: "Asks " }];
  const any = async (specs, ms) => {
    const deadline = Date.now() + ms;
    for (;;) {
      for (const s of specs) if (await b.find(s)) return s;
      if (Date.now() > deadline) return null;
      await b.changed(1000);
    }
  };
  await any([...TO_ASKS, ...SESSIONS], 30000);
  await b.act({ click: { name: "Skip", role: "button" }, optional: true });
  if (opt.view === "asks" && !(await any(SESSIONS, 0))) {
    const to = await any(TO_ASKS, 5000);
    if (to) await b.act({ click: to });
    await any(SESSIONS, 20000);
  }
  if (opt.view === "old") {
    const s = await any(SESSIONS, 0);
    if (s) await b.act({ click: s });
  }
  await b.quiet();

  let n = 0;
  const log = path.join(opt.out, "commands.jsonl");
  writeFileSync(log, "");
  const picture = async (stem) => {
    await b.quiet();
    const { data } = await b.cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(path.join(opt.out, stem + ".png"), Buffer.from(data, "base64"));
    return stem + ".png";
  };

  const { run, screenText } = runner(b);

  let busy = Promise.resolve();
  const server = createServer({ allowHalfOpen: true }, (c) => {
    let buf = "";
    c.on("data", (d) => (buf += d));
    c.on("end", () => {
      busy = busy.then(async () => {
        let req;
        try {
          req = JSON.parse(buf);
        } catch {
          c.end(JSON.stringify({ ok: false, out: "bad request" }));
          return;
        }
        if (req.cmd === "text") return c.end(JSON.stringify({ ok: true, out: await screenText() }));
        if (req.cmd === "quit") {
          c.end(JSON.stringify({ ok: true, out: "bye" }), () => process.exit(0));
          return;
        }
        n++;
        let r;
        const t0 = Date.now();
        try {
          r = await run(req);
        } catch (e) {
          r = { ok: false, out: "the browser: " + (e.message || e) };
        }
        const t1 = Date.now();
        const stem = `${String(n).padStart(2, "0")}-${(req.cmd || "x").replace(/[^a-z]/g, "")}`;
        let png = "";
        try {
          png = await picture(stem);
        } catch {}
        if (req.cmd === "look") writeFileSync(path.join(opt.out, stem + ".txt"), r.out + "\n");
        if (opt.asksData) writeFileSync(path.join(opt.out, "asks-trace.json"), String(await b.evaluate("JSON.stringify(globalThis.__dunAsksTrace || [])").catch(() => "[]")));
        appendFileSync(log, JSON.stringify({ n, cmd: req.cmd, arg: req.arg || "", ok: r.ok, out: r.out, png, ms: Date.now() - t0, t0, t1, done: !!r.done }) + "\n");
        c.end(JSON.stringify({ ok: r.ok, out: r.out + (png ? `\n(picture: ${png})` : "") }));
      });
    });
  });
  rmSync(opt.sock, { force: true });
  server.listen(opt.sock, () => console.error("browse.mjs: ready on " + opt.sock));
}

// runner(b): the trial's commands on browser b (look, click, type, key, back, scroll, done).
function runner(b) {
  const screenText = async () => b.describe(await b.axVisible()).lines.join("\n");
  // onScreen: the nodes a person can see now (the viewport, nothing drawn over them).
  const pick = async (text, nth = 1) => {
    const want = text.toLowerCase().trim();
    const nodes = (await b.axVisible()).filter((x) => b.CLICKABLE.has(x.role) && x.name);
    const score = (x) => {
      const nm = x.name.toLowerCase();
      const exact = nm === want ? 0 : nm.startsWith(want) ? 1 : nm.includes(want) ? 2 : 9;
      return exact * 2 + (x.role === "StaticText" ? 1 : 0);
    };
    const hits = nodes.filter((x) => score(x) < 18).sort((p, q) => score(p) - score(q));
    const best = hits.filter((x) => hits.length && score(x) === score(hits[0]));
    return { hit: best[nth - 1], count: hits.length, same: best.length };
  };

  const run = async ({ cmd, arg }) => {
    const unq = (s) => s.replace(/^"(.*)"$/s, "$1").replace(/^'(.*)'$/s, "$1");
    const a = unq((arg || "").trim());
    switch (cmd) {
      case "look":
        return { ok: true, out: (await screenText()) || "(nothing on screen)" };
      case "click": {
        if (!a) return { ok: false, out: 'click needs the text of what to click: click "Send"' };
        const m = (arg || "").trim().match(/^(.*\S)\s+#(\d+)$/s);
        const text = m ? unq(m[1]) : a;
        const { hit, count, same } = await pick(text, m ? Number(m[2]) : 1);
        if (!hit && m && same) return { ok: false, out: `only ${same} on screen match "${text}" as well` };
        if (!hit) return { ok: false, out: `nothing on screen is called "${text}" (look shows what is there)` };
        await b.reach(hit); // one at the fold's edge: a tap at its middle would land below the screen
        await b.tap(hit);
        await b.quiet();
        const word = b.ROLE_WORD[hit.role] ? `[${b.ROLE_WORD[hit.role]}] ` : "";
        return { ok: true, out: `clicked ${word}"${hit.name}"` + (count > 1 ? ` (the best of ${count} that match${same > 1 ? `; ${same} as well: #2 for the next` : ""})` : "") };
      }
      case "type": {
        if (!a) return { ok: false, out: 'type needs the text: type "hello"' };
        const editable = await b.evaluate(`(() => { const e = document.activeElement; return !!e && (e.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(e.tagName)); })()`);
        if (!editable) return { ok: false, out: "nothing has the cursor: click a text box first" };
        await b.cdp("Input.insertText", { text: a });
        await b.quiet();
        return { ok: true, out: `typed "${a}"` };
      }
      case "key": {
        const k = a || "Enter";
        if (k === "PageDown" || k === "PageUp") return run({ cmd: "scroll", arg: k === "PageDown" ? "down" : "up" });
        if (!b.KEYS[k]) return { ok: false, out: `no key ${k}: ${Object.keys(b.KEYS).join(", ")}, PageUp, PageDown` };
        await b.press(k);
        await b.quiet();
        return { ok: true, out: `pressed ${k}` };
      }
      case "back":
        await b.evaluate("history.back()");
        await b.quiet();
        return { ok: true, out: "went back" };
      case "scroll": {
        const dy = (a === "up" ? -1 : 1) * Math.round(b.H * 0.8);
        await b.cdp("Input.dispatchMouseEvent", { type: "mouseWheel", x: b.W / 2, y: b.H / 2, deltaX: 0, deltaY: dy });
        await b.quiet();
        return { ok: true, out: `scrolled ${a === "up" ? "up" : "down"}` };
      }
      case "done":
        return { ok: true, out: "done: " + (a || "(no words)"), done: true };
      case "wait": {
        if (!a) return { ok: false, out: 'wait needs the text to wait for: wait "Approve"' };
        const want = a.toLowerCase();
        const until = Date.now() + 90000;
        while (!(await screenText()).toLowerCase().includes(want)) {
          if (Date.now() > until) return { ok: false, out: `"${a}" was not on screen in 90 s` };
          await b.changed(1000); // the page's next change, or a second
        }
        await b.quiet();
        return { ok: true, out: `"${a}" is on screen` };
      }
    }
    return { ok: false, out: `no command "${cmd}": look, click "<text>", type "<text>", key <Key>, back, scroll down|up, done "<words>"` };
  };

  return { run, screenText };
}

async function render() {
  const opt = {};
  for (let i = 0; i < rest.length; i++) {
    const a = rest[i];
    const v = () => rest[++i];
    if (a === "--jobs") opt.jobs = v();
    else if (a === "--out") opt.out = v();
    else if (a === "--base") opt.base = v();
    else if (a === "--setup") opt.setup = v();
    else if (a === "--chrome") opt.chrome = v();
    else throw new Error("browse.mjs render: unknown argument " + a);
  }
  const jobs = JSON.parse(readFileSync(opt.jobs, "utf8"));
  const results = path.join(opt.out, "results.jsonl");
  const browsers = new Map(); // a browser a size: the phone's emulation is set when it opens
  let port = 9300;
  const browserFor = async (size) => {
    if (!browsers.has(size)) {
      const b = await openBrowser({ size, out: opt.out, base: opt.base, setup: opt.setup, chrome: opt.chrome, cdp: port, profile: path.join(opt.out, ".prof-" + port) });
      port++;
      await b.setup();
      // a first visit's own business (the tips, what the desk opens by
      // itself) happens here, not over the first state: the desk once, then quiet
      const warm = new Promise((r) => b.bus.once("Page.loadEventFired", r));
      await b.cdp("Page.navigate", { url: new URL("/", opt.base).href });
      await warm;
      await b.quiet();
      await b.act({ click: { name: "Skip", role: "button" }, optional: true });
      await b.quiet();
      await b.act({ click: { name: "Skip", role: "button" }, optional: true });
      browsers.set(size, b);
    }
    return browsers.get(size);
  };
  const LOAD_MS = 45000;
  const record = (out, ok, why) => {
    appendFileSync(results, JSON.stringify({ out, ok, why }) + "\n");
    console.error(`browse.mjs render: ${ok ? "ok  " : "FAIL"} ${out}${why ? ": " + why : ""}`);
  };
  for (const job of jobs) {
    // the pictures this job takes: each "shot <out>" along its replay, and its out
    const outs = (job.replay || []).filter((l) => l.startsWith("shot ")).map((l) => l.slice(5).trim());
    if (job.out) outs.push(job.out);
    const taken = new Set();
    try {
      const b = await browserFor(job.size);
      const shot = async (out) => {
        await b.quiet();
        const { data } = await b.cdp("Page.captureScreenshot", { format: "png" });
        mkdirSync(path.dirname(path.join(opt.out, out)), { recursive: true });
        writeFileSync(path.join(opt.out, out), Buffer.from(data, "base64"));
        rmSync(path.join(opt.out, out.replace(/\.png$/, ".not-reached.png")), { force: true });
        taken.add(out);
        record(out, true, "");
      };
      await b.cdp("Page.navigate", { url: "about:blank" });
      const loaded = new Promise((r) => b.bus.once("Page.loadEventFired", r));
      await b.cdp("Page.navigate", { url: new URL("/" + job.hash, opt.base).href });
      await loaded;
      // the state's word: "ready", or "error: <why>" (uxstate.ts)
      const word = await b.evaluate(`Promise.race([
        new Promise((r) => { const t = () => (window.__uxState ? window.__uxState.then(r) : setTimeout(t, 50)); t(); }),
        new Promise((r) => setTimeout(() => r("error: the desk did not say (is it the sandbox's build, VITE_UX_STATE=1?)"), ${LOAD_MS})),
      ])`);
      if (word !== "ready") throw new Error("the selection: " + String(word).replace(/^error: /, ""));
      await b.act({ click: { name: "Skip", role: "button" }, optional: true }); // the first visit's tips
      const { run, screenText } = runner(b);
      for (const line of job.replay || []) {
        // "phone <step>": a step the phone's layout needs (a panel behind a tap), at that size only
        const ph = /^phone\s+(.*)$/s.exec(line.trim());
        if (ph && !b.phone) continue;
        const m = /^(\w+)\s*(.*)$/s.exec(ph ? ph[1] : line.trim());
        if (m[1] === "shot") {
          await shot(m[2]);
          continue;
        }
        if (m[1] === "until") {
          // the replay's wait: the text on screen (a reply, a state the data reaches)
          const until = Date.now() + 90000;
          while (!(await screenText()).includes(m[2])) {
            if (Date.now() > until) throw new Error(`replay \`${line}\`: not on screen in 90 s`);
            await new Promise((r) => setTimeout(r, 500));
          }
          continue;
        }
        // a click waits for its control (a window still opening), up to 20 s
        let r = await run({ cmd: m[1], arg: m[2] });
        for (const until = Date.now() + 20000; !r.ok && m[1] === "click" && Date.now() < until; ) {
          await new Promise((res) => setTimeout(res, 500));
          await b.act({ click: { name: "Skip", role: "button" }, optional: true }); // the tips, come up late
          r = await run({ cmd: m[1], arg: m[2] });
        }
        if (!r.ok) throw new Error(`replay \`${line}\`: ${r.out}`);
      }
      if (job.out) await shot(job.out);
    } catch (e) {
      // the screen where it stopped, beside where the picture would be: why it was not reached
      const left = outs.filter((o) => !taken.has(o));
      try {
        const b = await browserFor(job.size);
        const { data } = await b.cdp("Page.captureScreenshot", { format: "png" });
        if (left.length) {
          mkdirSync(path.dirname(path.join(opt.out, left[0])), { recursive: true });
          writeFileSync(path.join(opt.out, left[0].replace(/\.png$/, ".not-reached.png")), Buffer.from(data, "base64"));
        }
      } catch {
        /* no browser: the reason is all there is */
      }
      for (const out of left) record(out, false, e.message || String(e));
    }
  }
  process.exit(0);
}
