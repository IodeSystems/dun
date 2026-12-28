// The desk in a headless Chrome, driven over raw CDP: what a person sees
// (the accessibility tree in the viewport) and does (tap, type, press).
// Shared by bin/ux-desk's walk driver (walk.mjs) and its trial browser
// (browse.mjs); moved here from walk.mjs unchanged.
//
//   const b = await openBrowser({ chrome, profile, cdp, size: "WxH", out, base, vars, setup, walkSetup })
//   b.act(action) · b.snapshot(n, id) · b.axVisible() · b.describe(nodes) · b.tap(node) · b.press(key) · b.quiet() · b.setup()
import { spawn } from "node:child_process";
import { readFileSync, writeFileSync, mkdirSync } from "node:fs";
import path from "node:path";
import { EventEmitter } from "node:events";

export async function openBrowser(opt) {
  const QUIET_MS = 600; // a step's picture waits for this long with no change
  const QUIET_MAX_MS = 8000; // and no longer: a clock that ticks never goes quiet
  const KEYBOARD_PX = 336; // "keyboard": "up": a phone's on-screen keyboard, the view this much shorter

    const [W, H] = opt.size.split("x").map(Number);
    const phone = W <= 700;
    const subst = (s) => (typeof s === "string" ? s.replace(/\$\{(\w+)\}/g, (_, k) => (opt.vars || {})[k] ?? "") : s);

  // ---- Chrome: started here when --chrome is given, else already listening on --cdp
  let chromeProc = null;
  const CDP = opt.cdp || 9222;
  if (opt.chrome) {
    chromeProc = spawn(
      opt.chrome,
      [
        "--headless=new",
        `--remote-debugging-port=${CDP}`,
        "--remote-debugging-address=127.0.0.1",
        "--no-sandbox", // the container is the sandbox; Chrome's own needs user namespaces it does not have
        "--disable-dev-shm-usage",
        "--no-first-run",
        "--no-default-browser-check",
        "--disable-background-networking",
        "--disable-component-update",
        "--disable-sync",
        "--hide-scrollbars",
        "--force-color-profile=srgb",
        "--lang=en-US",
        `--user-data-dir=${opt.profile || path.join(opt.out, ".prof")}`,
        `--window-size=${W},${H}`,
        "about:blank",
      ],
      { stdio: "ignore" },
    );
    const kill = () => {
      try {
        chromeProc.kill("SIGKILL");
      } catch {}
    };
    process.on("exit", kill);
  }

  // The CDP port opens a moment after Chrome starts and says nothing when it
  // does: asking again is the only way to know.
  async function pages() {
    const deadline = Date.now() + 30000;
    for (;;) {
      try {
        const r = await fetch(`http://127.0.0.1:${CDP}/json/list`);
        const list = await r.json();
        const p = list.find((t) => t.type === "page");
        if (p) return p;
      } catch {}
      if (Date.now() > deadline) throw new Error("Chrome's debugging port did not open");
      await new Promise((r) => setTimeout(r, 100)); // no event to wait on: the port is not up yet
    }
  }

  const target = await pages();
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  const bus = new EventEmitter();
  bus.setMaxListeners(100);
  let nextId = 0;
  const pending = new Map();
  ws.onmessage = (m) => {
    const msg = JSON.parse(m.data);
    if (msg.id !== undefined && pending.has(msg.id)) {
      const { res, rej } = pending.get(msg.id);
      pending.delete(msg.id);
      msg.error ? rej(new Error(msg.error.message)) : res(msg.result);
    } else if (msg.method) bus.emit(msg.method, msg.params);
  };
  await new Promise((r, j) => ((ws.onopen = r), (ws.onerror = j)));
  const cdp = (method, params = {}) =>
    new Promise((res, rej) => {
      const id = ++nextId;
      pending.set(id, { res, rej });
      ws.send(JSON.stringify({ id, method, params }));
    });
  const evaluate = async (expression) => {
    const r = await cdp("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };

  await cdp("Page.enable");
  await cdp("Runtime.enable");
  await cdp("DOM.enable");
  await cdp("Accessibility.enable");
  await cdp("Emulation.setDeviceMetricsOverride", { width: W, height: H, deviceScaleFactor: phone ? 2 : 1, mobile: phone });
  if (phone) await cdp("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 5 });
  await cdp("Emulation.setTimezoneOverride", { timezoneId: "UTC" }).catch(() => {});

  // ---- changes in the page: every mutation is an event the waits wake on
  // The observer is put in each document as it loads, and reports through a
  // binding, so a wait sleeps until the page changes.
  await cdp("Runtime.addBinding", { name: "__uxChanged" });
  const observer = `(() => { if (window.__uxObs) return; window.__uxObs = new MutationObserver(() => window.__uxChanged && window.__uxChanged(""));
    const go = () => window.__uxObs.observe(document, {subtree: true, childList: true, characterData: true, attributes: true});
    document.documentElement ? go() : addEventListener("DOMContentLoaded", go); })()`;
  await cdp("Page.addScriptToEvaluateOnNewDocument", { source: observer });
  let lastChange = Date.now();
  bus.on("Runtime.bindingCalled", (p) => {
    if (p.name === "__uxChanged") {
      lastChange = Date.now();
      bus.emit("changed");
    }
  });
  bus.on("Page.frameNavigated", () => {
    lastChange = Date.now();
    bus.emit("changed");
  });
  // changed resolves on the page's next change, or after ms.
  const changed = (ms) =>
    new Promise((r) => {
      const t = setTimeout(() => (bus.off("changed", f), r(false)), ms);
      const f = () => (clearTimeout(t), bus.off("changed", f), r(true));
      bus.on("changed", f);
    });

  // until(test, ms, what): look, and look again at each change, until test
  // holds (its value) or ms passes (an error naming what).
  async function until(test, ms, what) {
    const deadline = Date.now() + ms;
    for (;;) {
      const v = await test();
      if (v) return v;
      const left = deadline - Date.now();
      if (left <= 0) throw new Error(`waited ${Math.round(ms / 1000)} s for ${what}`);
      await changed(Math.min(left, 1000)); // a change, or a second: a style change (a timer, an animation) is not a mutation
    }
  }

  // quiet: the page has not changed for QUIET_MS (QUIET_MAX_MS at most).
  async function quiet() {
    const start = Date.now();
    for (;;) {
      const since = Date.now() - lastChange;
      if (since >= QUIET_MS || Date.now() - start >= QUIET_MAX_MS) return;
      await changed(QUIET_MS - since);
    }
  }

  // ---- what the person can see: the accessibility tree, in the viewport
  // Each node the tree does not ignore, with its role and name, kept when its
  // box is on screen; the text runs (StaticText) are what is written there.
  const SKIP_ROLES = new Set(["none", "ListMarker", "generic", "InlineTextBox", "LineBreak", "presentation", "RootWebArea", "paragraph", "group", "Section", "LayoutTable", "LayoutTableRow", "LayoutTableCell"]);

  async function axVisible(anywhere = false) {
    const { nodes } = await cdp("Accessibility.getFullAXTree");
    const byId = new Map(nodes.map((n) => [n.nodeId, n]));
    const out = [];
    const boxes = new Map();
    const boxOf = async (backend) => {
      if (backend === undefined) return null;
      if (boxes.has(backend)) return boxes.get(backend);
      let b = null;
      try {
        const { model } = await cdp("DOM.getBoxModel", { backendNodeId: backend });
        const q = model.border;
        const xs = [q[0], q[2], q[4], q[6]],
          ys = [q[1], q[3], q[5], q[7]];
        b = { x: Math.min(...xs), y: Math.min(...ys), w: Math.max(...xs) - Math.min(...xs), h: Math.max(...ys) - Math.min(...ys) };
      } catch {}
      boxes.set(backend, b);
      return b;
    };
    // unhidden: nothing else is drawn over it (a menu, a window, its
    // backdrop): the topmost thing at one of a few points of it is it, or
    // inside it, or what holds it.
    const hidden = new Map();
    const unhidden = async (backend) => {
      if (backend === undefined) return true;
      if (hidden.has(backend)) return hidden.get(backend);
      let ok = true;
      try {
        const { object } = await cdp("DOM.resolveNode", { backendNodeId: backend });
        const r = await cdp("Runtime.callFunctionOn", {
          objectId: object.objectId,
          returnByValue: true,
          functionDeclaration: `function () {
            const el = this.nodeType === 3 ? this.parentElement : this;
            if (!el || !el.getBoundingClientRect) return true;
            const b = el.getBoundingClientRect();
            const x0 = Math.max(b.left, 0), x1 = Math.min(b.right, innerWidth), y0 = Math.max(b.top, 0), y1 = Math.min(b.bottom, innerHeight);
            if (x1 <= x0 || y1 <= y0) return false;
            for (const [fx, fy] of [[0.5, 0.5], [0.2, 0.5], [0.8, 0.5], [0.5, 0.2], [0.5, 0.8]]) {
              const hit = document.elementFromPoint(x0 + (x1 - x0) * fx, y0 + (y1 - y0) * fy);
              if (hit && (hit === el || el.contains(hit) || hit.contains(el))) return true;
            }
            return false;
          }`,
        });
        ok = r.result.value !== false;
        await cdp("Runtime.releaseObject", { objectId: object.objectId }).catch(() => {});
      } catch {}
      hidden.set(backend, ok);
      return ok;
    };
    const onScreen = (b) => b && b.w > 0 && b.h > 0 && (anywhere || (b.x < W && b.y < H && b.x + b.w > 0 && b.y + b.h > 0));
    const root = nodes.find((n) => !n.parentId) || nodes[0];
    // covered: the name of the control this node is inside; its text runs
    // say it again, and are left out.
    const walkNode = async (n, depth, covered, within) => {
      if (!n) return;
      const role = n.role?.value || "";
      const name = (n.name?.value || "").replace(/\s+/g, " ").trim();
      let d = depth;
      let cov = covered;
      if (role === "StaticText" && name && covered.includes(name.toLowerCase())) {
        // said by the control it is in
      } else if (!n.ignored && !SKIP_ROLES.has(role)) {
        // A text run's box is its parent's when it has none of its own.
        let b = await boxOf(n.backendDOMNodeId);
        if (!b && role === "StaticText" && n.parentId) b = await boxOf(byId.get(n.parentId)?.backendDOMNodeId);
        if (onScreen(b) && (name || role !== "StaticText") && (anywhere || (await unhidden(n.backendDOMNodeId ?? byId.get(n.parentId)?.backendDOMNodeId)))) {
          const props = {};
          for (const p of n.properties || []) props[p.name] = p.value?.value;
          out.push({ role, name, within, y: Math.round(b.y), x: Math.round(b.x), depth, props, value: n.value?.value, backend: n.backendDOMNodeId, box: b });
          d = depth + 1;
          if (name && role !== "StaticText" && role !== "heading") cov = covered + "\n" + name.toLowerCase();
        }
      }
      const inside = d > depth && name && role !== "StaticText" ? [...within, name.toLowerCase()] : within;
      for (const c of n.childIds || []) await walkNode(byId.get(c), d, cov, inside);
    };
    await walkNode(root, 0, "", []);
    return out;
  }

  // The words of a role, as a person would say them.
  const ROLE_WORD = {
    StaticText: "",
    LabelText: "",
    button: "button",
    link: "link",
    textbox: "text box",
    searchbox: "search box",
    checkbox: "check box",
    radio: "choice",
    combobox: "drop-down",
    heading: "heading",
    tab: "tab",
    menuitem: "menu item",
    option: "option",
    listitem: "item",
    list: "list",
    img: "picture",
    image: "picture",
    dialog: "window",
    alertdialog: "window",
    navigation: "navigation",
    main: "main area",
    banner: "top bar",
    complementary: "side area",
    status: "status",
    alert: "alert",
    switch: "switch",
    separator: "",
    region: "area",
    article: "item",
    toolbar: "toolbar",
    menu: "menu",
    tablist: "tabs",
    tabpanel: "",
    form: "",
    log: "",
    figure: "picture",
    code: "",
    emphasis: "",
    strong: "",
    time: "",
    insertion: "",
    deletion: "",
    sectionheader: "",
    sectionfooter: "",
    contentinfo: "",
  };

  function describe(nodes) {
    const lines = [];
    const controls = [];
    let lastText = "";
    for (const n of nodes) {
      const word = n.role in ROLE_WORD ? ROLE_WORD[n.role] : n.role;
      const pad = "  ".repeat(Math.min(n.depth, 8));
      if (n.role === "StaticText") {
        if (n.name && n.name !== lastText) lines.push(pad + n.name);
        lastText = n.name;
        continue;
      }
      const bits = [];
      if (n.props.checked === "true" || n.props.checked === true) bits.push("checked");
      if (n.props.pressed === "true" || n.props.pressed === true) bits.push("pressed");
      if (n.props.selected === true) bits.push("selected");
      if (n.props.expanded === true) bits.push("open");
      if (n.props.expanded === false) bits.push("closed");
      if (n.props.disabled === true) bits.push("not available");
      if (n.props.focused === true) bits.push("has the cursor");
      let line = "";
      if (word && n.name) line = `[${word}] ${n.name}`;
      else if (word) line = `[${word}]`;
      else if (n.name) line = n.name;
      if (!line) continue;
      if (n.value && n.role !== "StaticText" && n.value !== n.name) line += ` — holds: "${String(n.value).slice(0, 200)}"`;
      if (bits.length) line += ` (${bits.join(", ")})`;
      lines.push(pad + line);
      lastText = n.name;
      if (["button", "link", "textbox", "searchbox", "checkbox", "radio", "combobox", "tab", "menuitem", "option", "switch"].includes(n.role) && n.name)
        controls.push(`[${word}] ${n.name}`);
    }
    return { lines, controls };
  }

  // ---- finding a control, as the person does: by what it is called
  const CLICKABLE = new Set(["button", "link", "menuitem", "tab", "option", "checkbox", "radio", "switch", "listitem", "treeitem", "row", "textbox", "searchbox", "combobox", "StaticText", "heading", "article"]);
  function spec(x) {
    return typeof x === "string" ? { name: x } : x;
  }
  function matches(n, s) {
    if (s.role && n.role !== s.role) return false;
    if (s.in && !n.within.some((w) => w.includes(subst(s.in).toLowerCase()))) return false;
    if (!s.role && !CLICKABLE.has(n.role)) return false;
    if (s.name === undefined) return true;
    const want = subst(s.name).toLowerCase();
    const got = n.name.toLowerCase();
    return s.exact ? got === want : got.includes(want);
  }
  // find looks on the whole page: what is below the fold the person scrolls to.
  async function find(s) {
    const all = await axVisible(true);
    const hits = all.filter((n) => matches(n, s));
    // A named control beats the text inside it.
    hits.sort((a, b) => (a.role === "StaticText") - (b.role === "StaticText"));
    return hits[s.nth || 0] || null;
  }
  const label = (s) => (s.role ? `${ROLE_WORD[s.role] || s.role} "${subst(s.name)}"` : `"${subst(s.name)}"`) + (s.in ? ` in "${subst(s.in)}"` : "");

  const visible = (b) => b.y >= 0 && b.y + Math.min(b.h, 40) <= H && b.x >= 0 && b.x < W;

  // tapPoint: where tap touches n.
  const tapPoint = (n) => ({ x: n.box.x + n.box.w / 2, y: n.box.y + Math.min(n.box.h / 2, 20) });

  // onTop: what is at n's tap point is n, or inside it, or what holds it: not
  // a pane drawn over it, nor the part of a scrolled list that clips it.
  async function onTop(n) {
    const { x, y } = tapPoint(n);
    try {
      const { object } = await cdp("DOM.resolveNode", { backendNodeId: n.backend });
      const r = await cdp("Runtime.callFunctionOn", {
        objectId: object.objectId,
        returnByValue: true,
        arguments: [{ value: x }, { value: y }],
        functionDeclaration: `function (x, y) {
          const el = this.nodeType === 3 ? this.parentElement : this;
          const hit = document.elementFromPoint(x, y);
          return !el || !hit || hit === el || el.contains(hit) || hit.contains(el);
        }`,
      });
      await cdp("Runtime.releaseObject", { objectId: object.objectId }).catch(() => {});
      return r.result.value !== false;
    } catch {
      return true;
    }
  }

  // reach: n scrolled into view when it is not, or when what is at its tap
  // point is something else (a tap there would open that); what the person
  // did, or null.
  async function reach(n) {
    if (visible(n.box) && (await onTop(n))) return null;
    await cdp("DOM.scrollIntoViewIfNeeded", { backendNodeId: n.backend });
    await quiet();
    const was = n.box;
    const again = (await axVisible()).find((m) => m.backend === n.backend);
    if (again) n.box = again.box;
    if (Math.abs(n.box.y - was.y) < 1) return null; // not moved up or down: it was there (what was over it went, as a drawer that slid in)
    return `scrolled to "${n.name.slice(0, 60)}"`;
  }

  // settled: n where it is now, once its box holds still (a drawer sliding
  // in, a row that appears above it, moves it after it was found).
  async function settled(n) {
    for (let i = 0; i < 10; i++) {
      await quiet();
      await new Promise((r) => setTimeout(r, 120)); // a slide is no mutation: look again a beat later
      const again = (await axVisible()).find((m) => m.backend === n.backend);
      if (!again) return;
      const same = ["x", "y", "w", "h"].every((k) => Math.abs(again.box[k] - n.box[k]) < 1);
      n.box = again.box;
      if (same) return;
    }
  }

  async function tap(n) {
    const { x, y } = tapPoint(n);
    if (phone) {
      await cdp("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y }] });
      await cdp("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    } else {
      await cdp("Input.dispatchMouseEvent", { type: "mouseMoved", x, y });
      await cdp("Input.dispatchMouseEvent", { type: "mousePressed", x, y, button: "left", clickCount: 1 });
      await cdp("Input.dispatchMouseEvent", { type: "mouseReleased", x, y, button: "left", clickCount: 1 });
    }
  }

  const KEYS = {
    Enter: { code: "Enter", keyCode: 13, text: "\r" },
    Tab: { code: "Tab", keyCode: 9 },
    Escape: { code: "Escape", keyCode: 27 },
    Backspace: { code: "Backspace", keyCode: 8 },
    ArrowDown: { code: "ArrowDown", keyCode: 40 },
    ArrowUp: { code: "ArrowUp", keyCode: 38 },
    ArrowLeft: { code: "ArrowLeft", keyCode: 37 },
    ArrowRight: { code: "ArrowRight", keyCode: 39 },
    Space: { code: "Space", keyCode: 32, text: " ", key: " " },
  };
  async function press(name) {
    const k = KEYS[name];
    if (!k) throw new Error("no key " + name);
    const base = { key: k.key || name, code: k.code, windowsVirtualKeyCode: k.keyCode, nativeVirtualKeyCode: k.keyCode };
    await cdp("Input.dispatchKeyEvent", { type: k.text ? "keyDown" : "rawKeyDown", ...base, text: k.text, unmodifiedText: k.text });
    await cdp("Input.dispatchKeyEvent", { type: "keyUp", ...base });
  }

  // A node the page replaced between finding it and acting on it (a list
  // redrawn by a poll): CDP says "Node is detached from document". The act
  // finds it again after the page's next change, DETACH_TRIES times in all,
  // each retry logged; another error, or the last try's, stops the step.
  const DETACH_TRIES = 3;
  const detached = (e) => /Node is detached from document|No node with given id|Could not find node with given id/.test(String(e?.message ?? e));
  async function onNode(findIt, use, what) {
    for (let i = 1; ; i++) {
      const n = await findIt();
      try {
        return await use(n);
      } catch (e) {
        if (!detached(e) || i >= DETACH_TRIES) throw e;
        console.error(`walk.mjs: ${what}: ${e.message}; finding it again (retry ${i} of ${DETACH_TRIES - 1})`);
        await changed(2000); // the page's next change, which replaced it (or 2 s)
        await quiet();
      }
    }
  }

  const said = (a, fallback) => a.say || fallback;
  const tapWord = phone ? "tapped" : "clicked";

  async function act(a) {
    // "if": this action is for one kind of screen only.
    if (a.if === "phone" && !phone) return null;
    if (a.if === "desktop" && phone) return null;
    const ms = a.timeout_ms || 20000;
    // "optional": a control the screen may or may not show; tapped when it is
    // there now, else nothing is done.
    if (a.optional && a.click !== undefined) {
      const s = spec(a.click);
      return onNode(
        () => find(s),
        async (n) => {
          if (!n) return null;
          await tap(n);
          return said(a, `${tapWord} "${n.name}"`);
        },
        label(s),
      );
    }
    if (a.open !== undefined) {
      const loaded = new Promise((r) => bus.once("Page.loadEventFired", r));
      await cdp("Page.navigate", { url: new URL(subst(a.open), opt.base).href });
      await loaded;
      return said(a, "opened the desk in the browser");
    }
    if (a.click !== undefined) {
      const s = spec(a.click);
      return onNode(
        () => until(() => find(s), ms, label(s) + " to tap"),
        async (n) => {
          const scrolled = await reach(n);
          await settled(n);
          await tap(n);
          if (scrolled && !a.say) return `${scrolled}, then ${tapWord} "${n.name}"`;
          return said(a, `${tapWord} ${n.role === "StaticText" ? "" : (ROLE_WORD[n.role] || n.role) + " "}"${n.name}"`);
        },
        label(s),
      );
    }
    if (a.right_click !== undefined) {
      // A context menu by the mouse's right button; a phone has no right button.
      if (phone) throw new Error('"right_click" is for a desktop: give it "if": "desktop"');
      const s = spec(a.right_click);
      return onNode(
        () => until(() => find(s), ms, label(s) + " to right-click"),
        async (n) => {
          await reach(n);
          await settled(n);
          const { x, y } = tapPoint(n);
          await cdp("Input.dispatchMouseEvent", { type: "mouseMoved", x, y });
          await cdp("Input.dispatchMouseEvent", { type: "mousePressed", x, y, button: "right", clickCount: 1 });
          await cdp("Input.dispatchMouseEvent", { type: "mouseReleased", x, y, button: "right", clickCount: 1 });
          return said(a, `right-clicked "${n.name}"`);
        },
        label(s),
      );
    }
    if (a.type !== undefined) {
      const text = subst(a.type);
      await cdp("Input.insertText", { text });
      return said(a, `typed "${text}"`);
    }
    if (a.key !== undefined) {
      await press(a.key);
      return said(a, `pressed ${a.key}`);
    }
    if (a.wait_for !== undefined && a.optional) {
      // "optional": waited for, and the walk goes on when it does not come
      const { optional, ...rest } = a;
      try {
        return await act(rest);
      } catch {
        return `waited for ${JSON.stringify(a.wait_for)}, which did not come`;
      }
    }
    if (a.wait_for !== undefined) {
      const s = spec(a.wait_for);
      if (!s.role && typeof a.wait_for === "string" && a.count > 1) {
        // "count": until the text is on screen that many times (a second answer in the same words)
        const want = subst(a.wait_for).toLowerCase();
        await until(async () => (await axVisible(true)).filter((n) => n.name.toLowerCase().includes(want)).length >= a.count || null, ms, `"${subst(a.wait_for)}" ${a.count} times on screen`);
        return a.say || null;
      }
      if (!s.role && typeof a.wait_for === "string") {
        const want = subst(a.wait_for).toLowerCase();
        return onNode(
          () => until(async () => (await axVisible(true)).find((n) => n.name.toLowerCase().includes(want)), ms, `"${subst(a.wait_for)}" on screen`),
          async (n) => a.say || (await reach(n)),
          `"${subst(a.wait_for)}"`,
        );
      }
      return onNode(
        () => until(() => find({ ...s, role: s.role || undefined }), ms, label(s) + " on screen"),
        async (n) => a.say || (await reach(n)),
        label(s),
      );
    }
    if (a.scroll !== undefined) {
      // "scroll": the list moved until the thing so named is at the screen's top, as a person's swipe up
      const want = subst(a.scroll).toLowerCase();
      return onNode(
        () => until(async () => (await axVisible(true)).find((n) => n.name.toLowerCase().includes(want)), ms, `"${subst(a.scroll)}" to scroll to`),
        async (n) => {
          const { object } = await cdp("DOM.resolveNode", { backendNodeId: n.backend });
          await cdp("Runtime.callFunctionOn", {
            objectId: object.objectId,
            functionDeclaration: `function () { (this.nodeType === 3 ? this.parentElement : this).scrollIntoView({ block: "start" }); }`,
          });
          await cdp("Runtime.releaseObject", { objectId: object.objectId }).catch(() => {});
          await quiet();
          return said(a, `scrolled down to "${n.name.slice(0, 60)}"`);
        },
        `"${subst(a.scroll)}"`,
      );
    }
    if (a.keyboard !== undefined) {
      // "keyboard": the on-screen keyboard up (the view 336px shorter, as a phone's) or down
      if (a.keyboard !== "up" && a.keyboard !== "down") throw new Error(`"keyboard": "up" or "down", not ${JSON.stringify(a.keyboard)}`);
      const h = a.keyboard === "up" ? H - KEYBOARD_PX : H;
      await cdp("Emulation.setDeviceMetricsOverride", { width: W, height: h, deviceScaleFactor: phone ? 2 : 1, mobile: phone });
      // until the page's view is that tall and it has drawn twice since (its resize handlers ran, then React's render)
      await until(() => evaluate(`Math.round(window.visualViewport ? visualViewport.height : innerHeight) === ${h}`), ms, `the view to be ${h}px tall`);
      await evaluate(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => r(true))))`);
      await quiet();
      return said(a, a.keyboard === "up" ? "the keyboard came up" : "the keyboard went down");
    }
    if (a.measure !== undefined) {
      // "measure": the phone shell's regions, in CSS pixels (docs/dun-acp.md "The phone shell"):
      // the chrome above the content and each region's height; a fail when the
      // chrome is above "chrome_max". "content": a selector for the content's
      // top on a screen not in the shell (a before). "title_chars": the bar's
      // title replaced by that many characters first (a layout probe), to
      // check it stays one line and the icons stay.
      const m = await evaluate(`(() => {
        const box = (e) => e ? e.getBoundingClientRect() : null;
        const shell = document.querySelector("[data-shell]");
        const n = ${JSON.stringify(a.title_chars || 0)};
        const t = shell && shell.querySelector(".shTitle");
        if (n && t) t.textContent = "x".repeat(n);
        const r = {};
        for (const k of ["bar", "tabs", "content", "foot"]) {
          const e = shell && shell.querySelector("[data-region=" + k + "]");
          const b = box(e);
          r[k] = b && getComputedStyle(e).display !== "none" ? Math.round(b.height) : 0;
        }
        const top = shell ? box(shell.querySelector("[data-region=content]")) : box(document.querySelector(${JSON.stringify(a.content || "")} || "main"));
        r.chrome = top ? Math.round(top.top) : -1;
        r.view = Math.round(window.visualViewport ? visualViewport.height : innerHeight);
        r.shell = !!shell;
        if (t) {
          const lh = parseFloat(getComputedStyle(t).lineHeight) || 20;
          r.titleLines = Math.round(t.getBoundingClientRect().height / lh);
          const bar = shell.querySelector("[data-region=bar]");
          const bs = [...bar.querySelectorAll("button")];
          r.barButtons = bs.length;
          const on = (b) => { const x = b.getBoundingClientRect(); return Math.min(x.right, innerWidth) - Math.max(x.left, 0) >= 16; }; // at least 16px of it on screen
          r.barShown = bs.filter(on).length;
          r.barOff = bs.filter((b) => !on(b)).map((b) => { const x = b.getBoundingClientRect(); return (b.getAttribute("aria-label") || b.textContent) + " " + Math.round(x.left) + "-" + Math.round(x.right); });
        }
        return r;
      })()`);
      writeFileSync(path.join(opt.out, `measure-${(a.label || "shell").replace(/[^\w-]/g, "_")}.json`), JSON.stringify(m, null, 2) + "\n");
      const said1 = `measured: chrome above the content ${m.chrome}px (bar ${m.bar}, tabs ${m.tabs}), content ${m.content}px, foot ${m.foot}px, view ${m.view}px` + (m.titleLines !== undefined ? `; title ${m.titleLines} line(s), ${m.barShown} of ${m.barButtons} bar buttons on screen` : "");
      if (a.chrome_max !== undefined && (m.chrome < 0 || m.chrome > a.chrome_max)) throw new Error(`${said1}: above ${a.chrome_max}px`);
      if (a.title_chars && (m.titleLines !== 1 || m.barShown < m.barButtons)) throw new Error(`${said1}: the title is not one line, or it pushed a button off`);
      return said1;
    }
    if (a.wait_gone !== undefined) {
      const want = subst(a.wait_gone).toLowerCase();
      await until(async () => !(await axVisible()).some((n) => n.name.toLowerCase().includes(want)), ms, `"${subst(a.wait_gone)}" to go`);
      return a.say || null;
    }
    throw new Error("an action this driver does not know: " + JSON.stringify(a));
  }

  async function snapshot(n, id) {
    await quiet();
    const stem = `${String(n).padStart(2, "0")}-${id}`;
    const { data } = await cdp("Page.captureScreenshot", { format: "png", captureBeyondViewport: false });
    writeFileSync(path.join(opt.out, stem + ".png"), Buffer.from(data, "base64"));
    const { lines, controls } = describe(await axVisible());
    const where = phone ? `a phone screen, ${W}×${H}` : `a browser window, ${W}×${H}`;
    let txt = `On ${where}. What could be seen, top to bottom (a word in [brackets] is what kind of thing it is: a button, a link, a text box):\n\n`;
    txt += lines.join("\n") + "\n";
    // One entry a name; a name on several controls says how many (two composers' Send: a click by name takes the first, "in" picks one).
    const times = new Map();
    for (const c of controls) times.set(c, (times.get(c) || 0) + 1);
    if (controls.length) txt = `What you could press or type into: ${[...times].map(([c, k]) => (k > 1 ? `${c} (${k} of them)` : c)).join(" · ")}\n\n` + txt;
    writeFileSync(path.join(opt.out, stem + ".txt"), txt);
    return { n, label: id, png: stem + ".png", txt: stem + ".txt" };
  }

  // ---- setup, out of sight
  async function setup() {
    if (!opt.setup && !(opt.walkSetup && opt.walkSetup.posts)) return;
    const s = opt.setup ? JSON.parse(readFileSync(opt.setup, "utf8")) : {};
    const loaded = new Promise((r) => bus.once("Page.loadEventFired", r));
    await cdp("Page.navigate", { url: new URL("/", opt.base).href });
    await loaded;
    const post = async (p, body) =>
      evaluate(`fetch(${JSON.stringify(p)}, {method: "POST", credentials: "same-origin", headers: {"content-type": "application/json"}, body: ${JSON.stringify(body)}})
        .then(async (r) => r.ok ? "" : r.status + " " + await r.text())`);
    if (s.token) {
      const e = await post("/login", s.token);
      if (e) throw new Error("setup: /login: " + e);
    }
    // The setup's posts, then the walk's own (its setup.posts: e.g. the folders Sam has marked as projects).
    for (const r of [...(s.posts || []), ...((opt.walkSetup && opt.walkSetup.posts) || [])]) {
      const e = await post(r.path, JSON.stringify(r.body).replace(/\$\{(\w+)\}/g, (_, k) => opt.vars[k] ?? ""));
      if (e) throw new Error(`setup: ${r.path}: ${e}`);
    }
    await cdp("Page.navigate", { url: "about:blank" });
  }

  return { cdp, evaluate, ws, bus, W, H, phone, subst, until, quiet, changed, axVisible, describe, ROLE_WORD, CLICKABLE, matches, find, label,
    visible, reach, settled, tap, press, KEYS, onNode, act, snapshot, setup, tapWord };
}
