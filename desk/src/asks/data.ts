// The Asks view's data: what it reads (the hosts' projects, sessions,
// plans and the person's asks) put through model.ts, the route (the
// context, the ask and the item in focus), and starting an ask.

import { useEffect, useMemo, useSyncExternalStore } from "react";
import { defaultAgentOf, sessionKey } from "../hosts";
import { refreshPlans, usePlans } from "../plans/plans";
import { useProjects } from "../projects/api";
import { refreshLogged, useLogged, type Logged } from "../recent";
import type { Session } from "../session";
import * as store from "../store";
import { useYours } from "../yourasks/yourasks";
import { loadPinned, pin, unpin, usePinned } from "../pinned";
import { addedItem, asksOf, type Ask, type Context, type Item, type SessionText } from "./model";
import { asksFromModels } from "../model/asks";
import { useModels } from "../model/store";
import { asksOnModel } from "../model/switch";
import { begin, changesNow, freshNow, update, useChanges, type Change, type Fresh } from "../model/changes";

/** How often the open view reads the sessions and plans again: an answer, a step's end, shows at this pace. */
export const LIVE_MS = 4_000;

// ---- the route

export interface Route {
  /** The context shown: "<host>\n<path>" ("" the first). */
  context: string;
  /** The ask open (its key), "" the list. */
  ask: string;
  /** An item opened in the main pane in place of the ask's chat ("ask:<id>", "step:<id>", "item:<key>", "yours:<id>"), "" none: the chat. */
  open: string;
  /** An item's discussion in the main pane in place of the ask's chat (the item's key as open's), "" none. */
  discuss: string;
  /** The phone's: the plan and artifacts, over the chat. */
  sheet?: boolean;
  /** A new ask being written: its session's key, its chat open (New ask). */
  fresh?: string;
}

let route: Route = { context: "", ask: "", open: "", discuss: "" };
const subs = new Set<() => void>();

export function go(r: Partial<Route>) {
  route = { ...route, ...r };
  for (const f of subs) f();
}

export const routeNow = () => route;

export function useRoute(): Route {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => route,
  );
}

export const contextKey = (c: Pick<Context, "host" | "path">) => c.host + "\n" + c.path;

// ---- new asks: a session's chat, the standard one, until its first message makes it an ask the host lists

// A new ask is one of the desk's changes (model/changes.ts, kind "new"):
// pending under the id the device made until the host lists it.
export type { Fresh } from "../model/changes";

const LAST = "dun-acp.asksLast."; // + host: the folder its last new ask started in

/** The folder host's last new ask started in, "" none (round 2 of desk-asks-view: the phone picked it again for every ask). */
export function lastFolder(host: string): string {
  try {
    return localStorage.getItem(LAST + host) ?? "";
  } catch {
    return "";
  }
}

/** Where the phone's New ask starts: the host's last folder when it is still a context, else the first context. */
export function newAskIn(contexts: Context[], host: string): Context | undefined {
  const last = lastFolder(host);
  return contexts.find((c) => c.host === host && c.path === last) ?? contexts.find((c) => c.host === host) ?? contexts[0];
}

/** Starts a new ask in context c: a new root session in its folder, its chat open at once (store.startSession: the session starts behind it); the first message sent there is the ask (Carl 2026-12-21: no box of the view's own). Its session's key, or undefined when it did not start. */
export async function startAsk(c: Context): Promise<string | undefined> {
  if (!c.path) return undefined;
  try {
    localStorage.setItem(LAST + c.host, c.path);
  } catch {
    /* a browser that keeps nothing: the first folder each time */
  }
  const agent = defaultAgentOf(store.hostInfo(c.host))?.name ?? "";
  const sid = await store.startSession(c.host, agent, c.path, "new");
  if (!sid) return undefined;
  const key = Object.keys(store.get().sessions).find((k) => k.startsWith(c.host + "/") && k.endsWith("/" + sid)) ?? sessionKey(c.host, agent, sid);
  begin({ host: c.host, id: sid, kind: "new", what: "new ask", fresh: { host: c.host, agent: store.get().sessions[key]?.agent ?? agent, sessionId: sid, cwd: c.path, at: new Date().toISOString() } });
  go({ context: contextKey(c), fresh: key, ask: "", open: "", discuss: "", sheet: false }); // its context shown: a New ask from another context's line moves there
  return key;
}

// A new ask's session an older host named itself as it started
// (store.ts rekey): its chat stays open under the host's id.
store.onRekey((from, to) => {
  const s = store.get().sessions[to];
  if (s) for (const c of changesNow()) if (c.fresh && sessionKey(c.fresh.host, c.fresh.agent, c.fresh.sessionId) === from) update(c.n, (x) => ({ ...x, id: s.id, fresh: { ...x.fresh!, sessionId: s.id } }));
  if (route.fresh === from) go({ fresh: to });
});

/** The first words of session s, "" before any. */
export function firstWords(s: Session | undefined): string {
  const u = s?.items.find((i) => i.kind === "user" && !i.auto);
  return u && "text" in u ? u.text.trim() : "";
}

// ---- the discussions opened on this page: an item's focus key to its discussion's session key

let discussions: Record<string, string> = {};
const dsubs = new Set<() => void>();
export function noteDiscussion(focus: string, key: string | undefined) {
  if (!key || discussions[focus] === key) return;
  discussions = { ...discussions, [focus]: key };
  for (const f of dsubs) f();
}
export function useDiscussions(): Record<string, string> {
  return useSyncExternalStore(
    (f) => {
      dsubs.add(f);
      return () => dsubs.delete(f);
    },
    () => discussions,
  );
}

// ---- what is read

/** A session's words: its agent's messages, and the files its tools wrote (a discussion's new version of its file). */
export function textOf(s: Session): SessionText {
  const said: string[] = [];
  for (const it of s.items) if (it.kind === "agent" && it.text) said.push(it.text);
  const wrote: string[] = [];
  for (const t of Object.values(s.tools)) {
    if (t.kind !== "edit" && !/^(write|edit)\b/i.test(t.title) && !t.content.some((c) => c.type === "diff")) continue;
    for (const l of t.locations) if (l.path && !wrote.includes(l.path)) wrote.push(l.path);
    for (const c of t.content) if (c.type === "diff" && c.path.startsWith("/") && !c.path.includes("/.dun/") && !wrote.includes(c.path)) wrote.push(c.path);
    const p = t.rawInput?.path ?? t.rawInput?.file_path;
    if (typeof p === "string" && p.startsWith("/") && !wrote.includes(p)) wrote.push(p);
  }
  return { said, wrote };
}

/** The new asks whose first message is sent and that the host does not list yet (listed: "<host>\n<session id>"), as rows. */
export function pendingRows(fs: Fresh[], listed: Set<string>, sessions: Record<string, Session>): Logged[] {
  const out: Logged[] = [];
  for (const f of fs) {
    if (listed.has(f.host + "\n" + f.sessionId)) continue;
    const words = firstWords(sessions[sessionKey(f.host, f.agent, f.sessionId)]);
    if (words) out.push({ host: f.host, agent: f.agent, sessionId: f.sessionId, cwd: f.cwd, prompt: words, updated: f.at, size: 0, live: true, state: "busy" });
  }
  return out;
}

/**
 * asks with the desk's own changes laid over them (model/changes.ts): an
 * ask whose chat, or one of whose questions, a change of this desk names
 * is pending on it (what was asked; failed, why, and its Retry), over
 * whatever its host's record says.
 */
export function overlayChanges(asks: Ask[], changes: Change[]): Ask[] {
  const mine = changes.filter((c) => c.kind !== "new");
  if (!mine.length) return asks;
  return asks.map((a) => {
    const ids = new Set<string>([a.root.id, a.root.open.sessionId]);
    for (const n of a.needs) if (n.kind === "ask") ids.add("q:" + n.ask.id);
    const c = [...mine].reverse().find((x) => x.host === a.host && ids.has(x.id));
    return c ? { ...a, pending: { what: c.what, error: c.error, retry: c.retry } } : a;
  });
}

/** The contexts: every reachable host's projects, flat. */
function contextsOf(reachable: string[], projects: ReturnType<typeof useProjects>): Context[] {
  const contexts: Context[] = [];
  for (const h of reachable) for (const n of projects[h]?.projects ?? []) if (!n.missing) contexts.push({ host: h, path: n.path, title: n.title || n.name });
  return contexts;
}

/**
 * Every context and ask, kept current while the view shows: from the hosts'
 * models when the switch is on (model/switch.ts; pushed, nothing polled),
 * else from the lists (live: read every LIVE_MS). The switch is read once,
 * at load: one path for the page's life.
 */
export const useAsks: (live: boolean) => { contexts: Context[]; asks: Ask[] } = asksOnModel() ? useModelAsks : useListAsks;

/** The Asks view's data from the hosts' models (model/store.ts): what the hosts decided, drawn. */
function useModelAsks(): { contexts: Context[]; asks: Ask[] } {
  const hosts = store.useStore((s) => s.hosts);
  const reachable = hosts.filter((h) => h.reachable).map((h) => h.name);
  const projects = useProjects(reachable);
  const models = useModels(reachable);
  const changes = useChanges();
  const sessions = store.useStore((s) => s.sessions);
  const key = reachable.join("\n");
  return useMemo(() => {
    const contexts = contextsOf(reachable, projects);
    const asks = asksFromModels(contexts, Object.fromEntries(Object.entries(models).filter(([h]) => reachable.includes(h))));
    // A new ask not listed yet: its row, until its chat is in the model.
    const listed = new Set<string>();
    for (const a of asks) for (const n of a.tree) listed.add(a.host + "\n" + n.open.sessionId).add(a.host + "\n" + n.id);
    const pending = pendingRows(freshNow(), listed, sessions);
    return { contexts, asks: overlayChanges(pending.length ? [...asksOf({ contexts, logged: pending, plans: [], asks: [], yours: [] }), ...asks] : asks, changes) };
  }, [projects, models, sessions, changes, key]);
}

/** The Asks view's data from the lists (the old path, beside the new until the trials pass). */
function useListAsks(live: boolean): { contexts: Context[]; asks: Ask[] } {
  const hosts = store.useStore((s) => s.hosts);
  const reachable = hosts.filter((h) => h.reachable).map((h) => h.name);
  const projects = useProjects(reachable);
  const logged = useLogged({ hosts });
  const { plans, asks, closed, finished } = usePlans({ hosts });
  const yours = useYours({ hosts });
  const changes = useChanges();
  const sessions = store.useStore((s) => s.sessions);
  const key = reachable.join("\n");
  // A turn's end can be a new ask or proposal: read the plans now, not at
  // the next tick, so the list never files a waiting approval under Done
  // (round 1: "a status lie").
  const ends = Object.values(sessions).filter((s) => !s.working).length;
  useEffect(() => {
    for (const h of key.split("\n")) if (h) void refreshPlans(h, true);
  }, [ends, key]);
  useEffect(() => {
    if (!live) return;
    const t = setInterval(() => {
      if (document.visibilityState !== "visible") return;
      for (const h of key.split("\n"))
        if (h) {
          void refreshPlans(h, true);
          void refreshLogged(h, true);
        }
    }, LIVE_MS);
    return () => clearInterval(t);
  }, [key, live]);
  return useMemo(() => {
    const contexts = contextsOf(reachable, projects);
    // A row the host lists with no first words yet (a new ask, titled by its folder): its words from its loaded chat.
    const rows = Object.values(logged)
      .flat()
      .map((r) => {
        if (r.prompt) return r;
        const w = firstWords(sessions[sessionKey(r.host, r.agent, r.sessionId)]);
        return w ? { ...r, prompt: w } : r;
      })
      .filter((r) => r.prompt || !freshNow().some((f) => f.host === r.host && f.sessionId === r.sessionId)); // a new ask not asked yet: its "New ask · writing…" row, not a Done one
    // A new ask whose first message is sent, until the host lists it.
    const pending = pendingRows(freshNow(), new Set(rows.map((r) => r.host + "\n" + r.sessionId)), sessions);
    return { contexts, asks: overlayChanges(asksOf({ contexts, logged: [...rows, ...pending], plans: [...plans, ...finished], asks, closed, yours }), changes) };
  }, [projects, logged, plans, finished, asks, closed, yours, sessions, changes, key]);
}

// ---- what the person added to an ask's artifacts ("+ artifacts" on a file
// or link in its chat): kept on the gateway with the pins (pinned.ts,
// <home>/pinned.json: state, not config), so every device sees them; a
// section per ask, the file's path or the link as the key.

/** The pins' section of ask a's added artifacts. */
export const addedSection = (a: Pick<Ask, "host" | "root">) => "ask-artifacts:" + a.host + "/" + a.root.id;

let pinsRead = false;

/** Ask a's added artifacts, as items (read from the gateway once a page asks). */
export function useAdded(a: Pick<Ask, "host" | "root"> | undefined): Item[] {
  const pins = usePinned(a ? addedSection(a) : "");
  useEffect(() => {
    if (a && !pinsRead) {
      pinsRead = true;
      void loadPinned();
    }
  }, [!!a]);
  return useMemo(() => (a ? pins.map((p) => addedItem(a.root, p.key)) : []), [pins, a?.root]);
}

/** Adds ref (a file's absolute path, a link) to ask a's artifacts. */
export const addArtifact = (a: Pick<Ask, "host" | "root" | "title">, ref: string) => pin({ section: addedSection(a), key: ref, host: a.host, title: a.title });

/** Takes ref off ask a's artifacts. */
export const removeArtifact = (a: Pick<Ask, "host" | "root">, ref: string) => unpin(addedSection(a), ref);
