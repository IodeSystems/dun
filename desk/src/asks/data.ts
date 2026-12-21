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
import { asksOf, askKeyOf, type Ask, type Context, type SessionText } from "./model";

/** How often the open view reads the sessions and plans again: an answer, a step's end, shows at this pace. */
export const LIVE_MS = 4_000;

// ---- the route

export interface Route {
  /** The context shown: "<host>\n<path>" ("" the first). */
  context: string;
  /** The ask open (its key), "" the list. */
  ask: string;
  /** The item in focus in it ("ask:<id>", "step:<id>", "item:<key>", "yours:<id>"), "" its first need's. */
  focus: string;
  /** Its chat (How it went) unfolded. */
  chat: boolean;
}

let route: Route = { context: "", ask: "", focus: "", chat: false };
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

// ---- the asks started from this page, until the host lists them

let started: Logged[] = [];

/** Starts an ask in context c: a new root session in its folder, with words as its first message. Its key, or undefined when it did not start. */
export async function startAsk(c: Context, words: string): Promise<string | undefined> {
  const text = words.trim();
  if (!text || !c.path) return undefined;
  const agent = defaultAgentOf(store.hostInfo(c.host))?.name ?? "";
  const sid = await store.startSession(c.host, agent, c.path, "new");
  if (!sid) return undefined;
  const s = store.get().sessions[sessionKey(c.host, agent, sid)];
  store.send(sessionKey(c.host, agent, sid), text);
  started = [...started, { host: c.host, agent: s?.agent ?? agent, sessionId: sid, cwd: c.path, prompt: text, updated: new Date().toISOString(), size: 0, live: true, state: "busy" }];
  for (const f of subs) f();
  void refreshLogged(c.host, true);
  return askKeyOf(c.host, sid);
}

// ---- what is read

/** The words of the loaded sessions of a tree: their agent's messages, and the files their tools wrote. */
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

const textCache = new WeakMap<Session, SessionText>();

/** Every context and ask, kept current while the view shows (live: read every LIVE_MS). */
export function useAsks(live: boolean): { contexts: Context[]; asks: Ask[] } {
  const hosts = store.useStore((s) => s.hosts);
  const reachable = hosts.filter((h) => h.reachable).map((h) => h.name);
  const projects = useProjects(reachable);
  const logged = useLogged({ hosts });
  const { plans, asks } = usePlans({ hosts });
  const yours = useYours({ hosts });
  const sessions = store.useStore((s) => s.sessions);
  useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => started,
  );
  const key = reachable.join("\n");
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
    const contexts: Context[] = [];
    for (const h of reachable)
      for (const n of projects[h]?.projects ?? []) if (!n.missing) contexts.push({ host: h, path: n.path, title: n.title || n.name });
    const rows = Object.values(logged).flat();
    const listed = new Set(rows.map((r) => r.host + "\n" + r.sessionId));
    const pending = started.filter((r) => !listed.has(r.host + "\n" + r.sessionId));
    if (pending.length !== started.length) queueMicrotask(() => (started = started.filter((r) => !listed.has(r.host + "\n" + r.sessionId)))); // the host lists them now
    const texts: Record<string, SessionText> = {};
    for (const [k, s] of Object.entries(sessions)) {
      let t = textCache.get(s);
      if (!t) textCache.set(s, (t = textOf(s)));
      texts[k] = t;
    }
    return { contexts, asks: asksOf({ contexts, logged: [...rows, ...pending], plans, asks, yours, texts }) };
  }, [projects, logged, plans, asks, yours, sessions, started, key]);
}
