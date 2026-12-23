// The budgets' recorder (docs/product.md "Phase 0", step 6;
// docs/notes/budgets.md): put in every document the trial's browser opens,
// it writes what the screen shows, frame by frame, to a JSONL file, and
// `ux check open-to-screen|change-to-screen|flaps` (tools/ux/budget.go)
// reads it after the run. The desk is not changed for it: the recorder
// only reads the page.
//
// After each batch of changes to the page, at the next frame, one line
// with the fields that changed since the last one (a field left out is
// as it was):
//
//   t      when the frame was read, just before its paint: epoch ms (the container's one clock: dun's
//          transcripts are on it too)
//   href   the address (path, query, hash)
//   screen what screen it is, as the person can tell: the list's title,
//          the open ask's, the current row, the crumb back (the desk keeps
//          its route in its store, not the address)
//   comp   the composer: "<n>:1" ready (shown, enabled, writable), "<n>:0"
//          shown but not ready, "" none; n names the element (a new one is
//          a new screen's)
//   title  the open ask's title
//   rows   the Asks list: [[title, group, state], …] top to bottom
//   steps  the plan's steps on screen: [[title, mark], …]
//   needs  what the needs bar says, "" none
//   add    the text lines that came on the page; del those that went
// and, at each click the page gets: {t, click: "<its words>"}.
import { appendFileSync, writeFileSync } from "node:fs";

const PAGE = `(() => {
  if (window.__uxBudgetOn || !/^https?:$/.test(location.protocol)) return;
  window.__uxBudgetOn = true;
  const send = (o) => { try { window.__uxBudget(JSON.stringify(o)); } catch (e) {} };
  const norm = (s) => (s || "").replace(/\\s+/g, " ").trim();
  const ids = new WeakMap();
  let nid = 0;
  const idOf = (el) => { if (!ids.has(el)) ids.set(el, ++nid); return ids.get(el); };
  const shown = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0 || r.bottom <= 0 || r.right <= 0 || r.top >= innerHeight || r.left >= innerWidth) return false;
    const st = getComputedStyle(el);
    return st.visibility !== "hidden" && st.display !== "none";
  };
  const composer = () => {
    const all = [...document.querySelectorAll("textarea, [contenteditable=''], [contenteditable='true']")].filter(shown);
    const el = all.find((e) => e.closest("main")) || all[0];
    if (!el) return "";
    const ready = !el.disabled && !el.readOnly && el.getAttribute("aria-disabled") !== "true";
    return idOf(el) + ":" + (ready ? 1 : 0);
  };
  const firstText = (el) => {
    if (!el) return "";
    for (const n of el.childNodes) if (n.nodeType === 3 && norm(n.textContent)) return norm(n.textContent);
    return norm(el.textContent);
  };
  const KEEP = new Set(["asksRow", "on", "wrap"]);
  const rows = () => [...document.querySelectorAll(".asksRow")].filter(shown).map((el) => [
    norm((el.querySelector(".asksRowTitle") || el).textContent),
    (el.closest("section[aria-label], nav[aria-label], div[aria-label]") || { getAttribute: () => "" }).getAttribute("aria-label") || "",
    [...el.classList].filter((c) => !KEEP.has(c)).join(" "),
  ]);
  const steps = () => [...document.querySelectorAll(".asksStep")].filter(shown).map((el) => [
    firstText(el.querySelector(".asksLineText, .asksStepTitle")),
    [...el.classList].filter((c) => c !== "asksStep" && c !== "asksLine").join(" "),
  ]);
  const title = () => norm((document.querySelector(".asksAskTitle") || {}).textContent);
  const screen = () => [".asksListTitle", ".asksAskTitle", "[aria-current]", ".asksCrumb"]
    .map((q) => [...document.querySelectorAll(q)].filter(shown).map((el) => norm((el.querySelector(".asksRowTitle, .asksCtxName") || el).textContent).slice(0, 80)).join(" + ")).join(" | ");
  const needs = () => { const el = document.querySelector(".asksNeedsBar"); return el && shown(el) ? norm(el.textContent).slice(0, 200) : ""; };
  let last = {};
  let lines = new Set();
  // read at the frame, just before it is painted: now, not the frame's
  // start (a click handled in the same frame is before it)
  const snap = () => {
    const o = { t: Math.round((performance.timeOrigin + performance.now()) * 10) / 10 };
    const now = { href: location.pathname + location.search + location.hash, screen: screen(), comp: composer(), title: title(), rows: JSON.stringify(rows()), steps: JSON.stringify(steps()), needs: needs() };
    let any = false;
    for (const k in now) if (now[k] !== last[k]) { o[k] = k === "rows" || k === "steps" ? JSON.parse(now[k]) : now[k]; any = true; }
    last = now;
    const text = new Set(((document.body && document.body.innerText) || "").split("\\n").map((l) => norm(l).slice(0, 400)).filter(Boolean));
    const add = [...text].filter((l) => !lines.has(l)), del = [...lines].filter((l) => !text.has(l));
    lines = text;
    if (add.length) { o.add = add; any = true; }
    if (del.length) { o.del = del; any = true; }
    if (any) send(o);
  };
  let due = false;
  const soon = () => { if (!due) { due = true; requestAnimationFrame(() => { due = false; snap(); }); } };
  const watch = () => {
    new MutationObserver(soon).observe(document, { subtree: true, childList: true, characterData: true, attributes: true });
    addEventListener("hashchange", soon);
    addEventListener("popstate", soon);
    soon();
  };
  document.documentElement ? watch() : addEventListener("DOMContentLoaded", watch);
  addEventListener("click", (e) => {
    const el = e.target && e.target.closest ? e.target.closest("button, a, [role], li") || e.target : e.target;
    send({ t: Math.round((performance.timeOrigin + e.timeStamp) * 10) / 10, click: norm(el && el.textContent).slice(0, 120) });
  }, true);
})()`;

// recordBudgets(b, file): the recorder in every document b opens from now
// on, its lines appended to file.
export async function recordBudgets(b, file) {
  writeFileSync(file, "");
  await b.cdp("Runtime.addBinding", { name: "__uxBudget" });
  b.bus.on("Runtime.bindingCalled", (p) => {
    if (p.name === "__uxBudget") appendFileSync(file, p.payload + "\n");
  });
  await b.cdp("Page.addScriptToEvaluateOnNewDocument", { source: PAGE });
}
