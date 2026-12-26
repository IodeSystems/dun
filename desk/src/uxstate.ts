// A screen state applied on load, for the graphs' renders (docs/graphs/README.md
// "States"): bin/graph-view --render opens the desk at /#ux=<json> and this
// puts it straight into the state a graph node names, from the fixture's
// data, with no clicks replayed. Built in only when VITE_UX_STATE=1 (the
// sandbox's own build, bin/ux-desk render, served with dun-acp serve
// --desk): main.tsx imports it behind that flag, so a release build, which
// never sets it, has none of it (Vite drops the branch and the chunk).
//
// The selection: {view: "old", context, ask, item, panel, text, focus}
//   view     the desk ("old": the name from when the Asks view stood beside
//            it; that view is gone, docs/notes/desk-asks.md phase g)
//   context  a context (a marked folder) by its title
//   ask      a session's first words, or a waiting proposal's or question's words
//   item     the editor's file
//   panel    "session" | "picker" | "files" | "editor" | "queue"
//   text     a draft in the composer of the state's session
//   focus    "composer": the cursor in that composer
// When it is applied, <html data-ux-state="ready">; when it cannot be,
// data-ux-state="error: <why>". window.__uxState resolves to the same word.

import { defaultAgentOf } from "./hosts";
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
import type { Context } from "./asks/model";
import { onModelChange, readModel } from "./model/store";

export interface Selection {
  view?: "old";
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
  if (sel.view && sel.view !== "old") return finish(`error: no view "${sel.view}" (the Asks view is gone; the desk is "old")`);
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
  await applyOld(sel, hosts, ctx);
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
