// bin/ux-desk's walk driver: a person at the desk, in a headless Chrome,
// driven over raw CDP (the approach of tools/spike-desk-integrity.mjs).
// It runs inside the isolation container (tools/uxdesk/Dockerfile).
//
//   node --experimental-websocket walk.mjs --walk W.json --out DIR --result R.json
//        --cdp PORT --base URL --size WxH [--var NAME=VALUE]... [--setup SETUP.json]
//
// A walk is steps; a step is actions, then one moment kept: NN-<id>.png
// (the screen as the person saw it) and NN-<id>.txt (what they could see
// on it, read from the accessibility tree: roles, names, the text inside
// the viewport, top to bottom; never the DOM's tags, ids or class names).
//
// Actions (each may carry "say": what the person did, in their words):
//   {"open": "/"}                                 load the desk at this path
//   {"click": "Discuss"}                          the control with this name
//   {"click": {"name": "Discuss", "role": "button", "exact": true, "nth": 0,
//              "in": "Waiting on you"}}       "in": inside the area so named
//   {"right_click": "team-post.md"}               its context menu (a desktop's; the spec as click's)
//   {"type": "words"}                             type into what has focus
//   {"key": "Enter"}                              Enter, Tab, Escape, Backspace, ArrowDown, …
//   {"wait_for": "text"}                          until the text is on screen
//   {"wait_for": {"name": "Answer", "role": "button"}}
//   {"wait_for": "text", "count": 2}              until it is on screen twice
//   {"wait_gone": "text"}                         until it is not
//   {"scroll": "text"}                            swiped up until the text is at the screen's top
//   {"keyboard": "up"}                            the on-screen keyboard up (the view 336px shorter); "down"
//   {"measure": "shell", "chrome_max": 84}        the phone shell's regions (docs/dun-acp.md "The phone
//                                                 shell"): chrome above the content, each region's
//                                                 height, into measure-<label>.json; a fail above
//                                                 chrome_max. "content": the content's selector on a
//                                                 screen not in the shell; "title_chars": N, the
//                                                 bar's title N characters first (a layout probe);
//                                                 "label": the file's name
//   (any wait: "timeout_ms", default 20000)
//   "if": "phone" | "desktop"   the action is for that screen only
//   "optional": true            (a click) tapped only when it is there now;
//                               (a wait) waited for, and the walk goes on
//                               when it does not come (the step says so)
// A step may carry "if" too: the whole step, its picture with it, is for
// that screen only (a phone's back and forth).
//
// Waits are event-based: the page reports each change to the document
// (a MutationObserver) and the driver looks again; no fixed sleeps. Before
// a step's picture the page must be quiet (no change for QUIET_MS) so the
// picture is what stayed on screen, not a frame of a transition.
//
// --setup runs before the first step, through the gateway's own routes and
// out of the person's sight (the brief's notes say what it did): it signs
// this browser in (POST /login with the token, as the desk's sign-in does)
// and sets up the model (POST /setup-model), because the person has used
// the desk before. Nothing it does is a picture.
//
// The result is ttyrec's shape ({ok, error, steps: [{id, ok, error, did}]})
// plus marks ([{n, label, png, txt}]), which tools/ux assemble reads.

import { readFileSync, writeFileSync, mkdirSync } from "node:fs";
import { openBrowser } from "./browser.mjs";

// ---- arguments
const argv = process.argv.slice(2);
const opt = { vars: {} };
for (let i = 0; i < argv.length; i++) {
  const a = argv[i];
  const v = () => argv[++i];
  if (a === "--walk") opt.walk = v();
  else if (a === "--out") opt.out = v();
  else if (a === "--result") opt.result = v();
  else if (a === "--cdp") opt.cdp = Number(v());
  else if (a === "--base") opt.base = v();
  else if (a === "--size") opt.size = v();
  else if (a === "--setup") opt.setup = v();
  else if (a === "--chrome") opt.chrome = v();
  else if (a === "--profile") opt.profile = v();
  else if (a === "--var") {
    const [k, ...rest] = v().split("=");
    opt.vars[k] = rest.join("=");
  } else {
    console.error("walk.mjs: unknown argument " + a);
    process.exit(2);
  }
}
for (const k of ["walk", "out", "result", "base", "size"]) {
  if (!opt[k]) {
    console.error(`walk.mjs: need --${k}`);
    process.exit(2);
  }
}
const walk = JSON.parse(readFileSync(opt.walk, "utf8"));
mkdirSync(opt.out, { recursive: true });
const b = await openBrowser({ ...opt, walkSetup: walk.setup });
const { act, snapshot, setup, ws } = b;

// ---- the walk
const result = { ok: true, error: "", steps: [], marks: [] };
const done = () => {
  writeFileSync(opt.result, JSON.stringify(result, null, 2) + "\n");
};
try {
  await setup();
} catch (e) {
  result.ok = false;
  result.error = String(e.message || e);
  done();
  process.exit(1);
}
let n = 0;
for (const step of walk.steps) {
  if ((step.if === "phone" && !b.phone) || (step.if === "desktop" && b.phone)) continue;
  n++;
  const rec = { id: step.id, ok: true, error: "", did: [] };
  result.steps.push(rec);
  try {
    for (const a of step.actions || []) {
      const d = await act(a);
      if (d) rec.did.push(d);
    }
  } catch (e) {
    rec.ok = false;
    rec.error = String(e.message || e);
    result.ok = false;
    result.error = `step ${step.id}: ${rec.error}`;
  }
  try {
    result.marks.push(await snapshot(n, step.id));
  } catch (e) {
    rec.ok = false;
    rec.error = (rec.error ? rec.error + "; " : "") + "no picture: " + (e.message || e);
    result.ok = false;
  }
  console.error(`ux-desk: ${String(n).padStart(2, "0")} ${step.id} ${rec.ok ? "ok" : "STOPPED: " + rec.error}`);
  if (!rec.ok) break;
}
done();
ws.close();
process.exit(result.ok ? 0 : 1);
