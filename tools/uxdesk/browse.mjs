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
// and, the harness's own, never a step: "text" (the screen's text, for a
// check), "quit".
import { createServer, connect } from "node:net";
import { writeFileSync, appendFileSync, mkdirSync, rmSync } from "node:fs";
import path from "node:path";
import { openBrowser } from "./browser.mjs";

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
    else throw new Error("browse.mjs: unknown argument " + a);
  }
  mkdirSync(opt.out, { recursive: true });
  const b = await openBrowser(opt);
  await b.setup();
  // The desk, as the person left it: open, the tips closed, in the view the trial is of.
  await b.act({ open: "/" });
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
  const screenText = async () => b.describe(await b.axVisible()).lines.join("\n");
  const picture = async (stem) => {
    await b.quiet();
    const { data } = await b.cdp("Page.captureScreenshot", { format: "png" });
    writeFileSync(path.join(opt.out, stem + ".png"), Buffer.from(data, "base64"));
    return stem + ".png";
  };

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
    }
    return { ok: false, out: `no command "${cmd}": look, click "<text>", type "<text>", key <Key>, back, scroll down|up, done "<words>"` };
  };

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
        const stem = `${String(n).padStart(2, "0")}-${(req.cmd || "x").replace(/[^a-z]/g, "")}`;
        let png = "";
        try {
          png = await picture(stem);
        } catch {}
        if (req.cmd === "look") writeFileSync(path.join(opt.out, stem + ".txt"), r.out + "\n");
        appendFileSync(log, JSON.stringify({ n, cmd: req.cmd, arg: req.arg || "", ok: r.ok, out: r.out, png, ms: Date.now() - t0, done: !!r.done }) + "\n");
        c.end(JSON.stringify({ ok: r.ok, out: r.out + (png ? `\n(picture: ${png})` : "") }));
      });
    });
  });
  rmSync(opt.sock, { force: true });
  server.listen(opt.sock, () => console.error("browse.mjs: ready on " + opt.sock));
}
