// A screen state applied on load, for the graphs' renders (docs/graphs/README.md
// "States"): bin/graph-view --render opens the desk at /#ux=<json> and this
// puts it straight into the state a graph node names, from the fixture's
// data, with no clicks replayed. Built in only when VITE_UX_STATE=1 (the
// sandbox's own build, bin/ux-desk render, served with dun-acp serve
// --desk): main.tsx imports it behind that flag, so a release build, which
// never sets it, has none of it (Vite drops the branch and the chunk).
//
// The selection: {view: "asks"|"old", context, ask, item, panel, text, focus}
//   view     the Asks view or the desk (the old view)
//   context  a context (a marked folder) by its title
//   ask      an ask (Asks view: its title or first words; old view: a
//            session's first words, or a waiting proposal's or question's words)
//   item     the item in focus: a file's name, "step N", "proposal", a Started here chat's title
//   panel    asks: "discuss" | "how" | "new-ask"
//            old:  "session" | "picker" | "files" | "editor" | "queue"
//   text     a draft in the composer of the state's session
//   focus    "composer": the cursor in that composer
// When it is applied, <html data-ux-state="ready">; when it cannot be,
// data-ux-state="error: <why>". window.__uxState resolves to the same word.

import { defaultAgentOf, sessionKey } from "./hosts";
import * as store from "./store";
import { PLANS_WIN } from "./store";
import * as drafts from "./drafts";
import { pickFolder } from "./FolderPicker";
import { openFile, openFiles } from "./editor/open";
import { openPrevious } from "./SessionList";
import { refreshPlans, plansNow, onPlans, isProposal } from "./plans/plans";
import { askKey } from "./plans/waitqueue";
import { projectsOf, refreshProjects } from "./projects/api";
import { loggedNow, onLogged, refreshLogged, type Logged } from "./recent";
import { refreshYours } from "./yourasks/yourasks";
import { setAsksView } from "./asks/toggle";
import type { Ask, Context, Item } from "./asks/model";
import { asksFromModels } from "./model/asks";
import { modelOf, onModelChange, readModel, type HostModel } from "./model/store";
import { contextKey, go, startAsk } from "./asks/data";

export interface Selection {
  view?: "asks" | "old";
  context?: string;
  ask?: string;
  item?: string;
  panel?: string;
  text?: string;
  focus?: string;
}

const WAIT_MS = 20_000;

/** The selection in this page's address, or undefined. */
export function selectionOf(hash: string): Selection | undefined {
  const m = /[#&]ux=([^&]*)/.exec(hash);
  if (!m) return undefined;
  return JSON.parse(decodeURIComponent(m[1]));
}

const norm = (s: string) => s.trim().toLowerCase();
const starts = (s: string | undefined, want: string) => !!s && norm(s).startsWith(norm(want));
const base = (p: string) => p.slice(p.lastIndexOf("/") + 1);

let resolveDone: (w: string) => void = () => {};
const done = new Promise<string>((r) => (resolveDone = r));

function finish(word: string) {
  document.documentElement.dataset.uxState = word;
  resolveDone(word);
}

/** Applies the address's selection, once the data it names is loaded. */
export function startUxState() {
  (window as any).__uxState = done;
  let sel: Selection | undefined;
  try {
    sel = selectionOf(location.hash);
  } catch (e) {
    return finish("error: the selection is not JSON: " + (e as Error).message);
  }
  if (!sel) return finish("ready");
  setAsksView(sel.view === "asks");
  void apply(sel).then(finish, (e) => finish("error: " + ((e as Error).message || String(e))));
}

/** Resolves when test gives a value (looked at again on every change of the store, the plans or the sessions listed), or throws why after WAIT_MS. */
function until<T>(test: () => T | undefined, why: () => string, ms = WAIT_MS): Promise<T> {
  return new Promise((res, rej) => {
    const offs: (() => void)[] = [];
    const end = () => offs.forEach((f) => f());
    const look = () => {
      let v: T | undefined;
      try {
        v = test();
      } catch {
        v = undefined;
      }
      if (v !== undefined) {
        end();
        res(v);
      }
    };
    offs.push(store.subscribe(look), onPlans(look), onLogged(look), onModelChange(look));
    const t = setInterval(look, 250); // the projects and Your asks say nothing when they load
    const d = setTimeout(() => (end(), rej(new Error(why()))), ms);
    offs.push(() => clearInterval(t), () => clearTimeout(d));
    look();
  });
}

function hostsReady(): string[] | undefined {
  const st = store.get();
  if (!st.authed) return undefined;
  const hs = st.hosts.filter((h) => h.reachable).map((h) => h.name);
  return hs.length ? hs : undefined;
}

function contexts(hosts: string[]): Context[] {
  const out: Context[] = [];
  for (const h of hosts) for (const n of projectsOf(h)?.projects ?? []) if (!n.missing) out.push({ host: h, path: n.path, title: n.title || n.name });
  return out;
}

function asksNow(hosts: string[]): Ask[] {
  const cs = contexts(hosts);
  const ms: Record<string, HostModel> = {};
  for (const h of hosts) {
    const m = modelOf(h);
    if (m) ms[h] = m;
  }
  return asksFromModels(cs, ms);
}

async function apply(sel: Selection) {
  const hosts = await until(hostsReady, () => "no host answered");
  // each state starts from a clear desk: the browser keeps the windows an
  // earlier state opened (the desk's layout is saved), and closing one only hides it
  for (const id of Object.keys(store.get().wins)) store.closeWin(id);
  for (const h of hosts) {
    void refreshProjects(h, true);
    void refreshLogged(h, true);
    void refreshPlans(h, true);
    void refreshYours(h, true);
    void readModel(h, true);
  }
  const ctx = sel.context
    ? await until(
        () => contexts(hosts).find((c) => norm(c.title) === norm(sel.context!) || base(c.path) === sel.context),
        () => `no context "${sel.context}" (there are: ${contexts(hosts).map((c) => c.title).join(", ") || "none"})`,
      )
    : undefined;
  if (sel.view === "asks") await applyAsks(sel, hosts, ctx);
  else await applyOld(sel, hosts, ctx);
  if (sel.focus === "composer") {
    const box = await until(
      () => [...document.querySelectorAll<HTMLTextAreaElement>("textarea")].filter((t) => t.offsetParent && !t.disabled).pop(),
      () => "no composer on screen",
    );
    box.focus();
  }
  return "ready";
}

/** The session the state's composer is: its key, once it is loaded. */
function draftInto(key: string, text: string | undefined) {
  if (text) drafts.setDraft(key, text);
}

async function applyAsks(sel: Selection, hosts: string[], ctx: Context | undefined) {
  if (ctx) go({ context: contextKey(ctx), ask: "", open: "", discuss: "", fresh: "" });
  if (sel.panel === "new-ask") {
    if (!ctx) throw new Error("a new ask needs its context");
    const key = await startAsk(ctx);
    if (!key) throw new Error("the new ask's session did not start");
    await until(() => (store.get().sessions[key] ? true : undefined), () => "the new ask's session did not load");
    draftInto(key, sel.text);
    return;
  }
  if (!sel.ask) return;
  const a = await until(
    () => asksNow(hosts).find((x) => (!ctx || (x.context?.host === ctx.host && x.context?.path === ctx.path)) && (starts(x.title, sel.ask!) || starts(x.words, sel.ask!))),
    () => `no ask "${sel.ask}"${ctx ? " in " + ctx.title : ""} (there are: ${asksNow(hosts).map((x) => x.title).join(" | ") || "none"})`,
  );
  let focus = "";
  if (sel.item && sel.item !== "proposal") {
    go({ ask: a.key, open: "", discuss: "" }); // its chat open first
    focus = await until(
      () => {
        const x = asksNow(hosts).find((y) => y.key === a.key);
        if (!x) return undefined;
        const m = /^step (\S+)$/.exec(sel.item!);
        if (m) return x.steps.some((s) => s.step.id === m[1]) ? "step:" + m[1] : undefined;
        const all: Item[] = [...x.items, ...(x.children ?? []), ...x.steps.flatMap((s) => s.items)]; // a Started here line by its title
        const it = all.find((i) => (i.ref && base(i.ref) === sel.item) || i.title === sel.item);
        return it ? (it.kind === "ask" && it.ask ? "ask:" + it.ask.id : "item:" + it.key) : undefined;
      },
      () => `no item "${sel.item}" in the ask "${a.title}"`,
    );
  }
  // the main pane: the item open, its discussion, else the ask's chat ("how": the chat is how it went)
  go({ ask: a.key, open: sel.panel === "discuss" || sel.panel === "how" ? "" : focus, discuss: sel.panel === "discuss" ? focus : "" });
  if (sel.text) draftInto(sessionKey(a.root.host, a.root.open.agent, a.root.open.sessionId), sel.text);
}

async function applyOld(sel: Selection, hosts: string[], ctx: Context | undefined) {
  const host = ctx?.host ?? hosts[0];
  const agent = defaultAgentOf(store.hostInfo(host))?.name ?? "";
  switch (sel.panel ?? "") {
    case "":
      return;
    case "picker":
      pickFolder({ host, agent, cwd: ctx?.path ?? store.homeOf(host), how: "new" });
      return;
    case "files":
      if (!ctx) throw new Error("files need a context");
      openFiles(host, ctx.path);
      return;
    case "editor": {
      if (!ctx || !sel.item) throw new Error("an editor needs a context and an item (the file)");
      openFiles(host, ctx.path);
      openFile(host, ctx.path.replace(/\/+$/, "") + "/" + sel.item, { how: "tab" });
      return;
    }
    case "queue": {
      const a = await until(
        () => plansNow().asks.find((x) => !sel.ask || starts(x.question, sel.ask) || starts(x.use, sel.ask) || (isProposal(x) && x.artifacts.some((f) => starts(f.label, sel.ask!)))),
        () => `no waiting ask "${sel.ask ?? ""}" (there are: ${plansNow().asks.map((x) => x.question || x.use).join(" | ") || "none"})`,
      );
      store.openQueue(askKey(a), "new");
      return;
    }
    case "session": {
      if (!ctx) throw new Error("a session needs a context");
      const named = (r: Logged) => !sel.ask || starts(r.prompt, sel.ask) || starts(r.title, sel.ask) || starts(r.line, sel.ask);
      const rows = () => Object.values(loggedNow()).flat().filter((r) => r.host === ctx.host && !r.sessionId.includes("."));
      const l = await until(
        // the context's own first, then one in a folder under it (a stream an ask there started, its worktree)
        () => rows().find((r) => r.cwd === ctx.path && named(r)) ?? rows().find((r) => r.cwd.startsWith(ctx.path.replace(/\/+$/, "") + "/") && named(r)),
        () => `no session "${sel.ask ?? ""}" in ${ctx.title}`,
      );
      openPrevious(l, "new");
      const key = await until(
        () => Object.keys(store.get().sessions).find((k) => k.startsWith(l.host + "/") && k.endsWith("/" + l.sessionId)),
        () => "the session did not open",
      );
      // a session with a pending ask brings Waiting on you up over it: the
      // state is the session's own window, as its row in the side bar opens it
      await until(() => (store.get().wins[PLANS_WIN] ? true : undefined), () => "", plansNow().asks.length ? 5000 : 0).catch(() => undefined);
      store.backToChat(key);
      draftInto(key, sel.text);
      return;
    }
  }
  throw new Error(`no panel "${sel.panel}" in the old view`);
}
