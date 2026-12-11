// The Projects view's model (ProjectsView.tsx): which sessions belong to
// which project, and what each node shows. Pure, so it is tested.
//
// A session belongs to the deepest project whose folder holds its cwd,
// however it was started (the desk, the tool, dund's or Claude's own
// sessions listed from the host), and to the project that lists it as its
// own (started for it), whatever its cwd says.

import type { NodeSession, ProjectNode } from "./api";

export type SessState = "working" | "waiting" | "idle" | "ended";

export interface SessRef {
  host: string;
  agent: string;
  sessionId: string;
  cwd: string;
  title: string;
  state: SessState;
  /** The desk holds it (its key); else opening it loads it. */
  key?: string;
  /** Who started it, for one the gateway does not hold (dund's, Claude's). */
  source?: string;
  updated?: number;
}

/** A gateway's state of a node's session, as the desk shows states. */
export function gatewayState(s: NodeSession["state"]): SessState {
  switch (s) {
    case "working":
      return "working";
    case "asking":
      return "waiting";
    case "idle":
    case "asleep":
      return "idle";
    default:
      return "ended";
  }
}

export const within = (dir: string, p: string) => {
  const d = dir.replace(/\/+$/, "") || "/";
  return p === d || p.startsWith(d === "/" ? "/" : d + "/");
};

export function walk(ns: ProjectNode[] | undefined, f: (n: ProjectNode, parent?: ProjectNode) => void, parent?: ProjectNode) {
  for (const n of ns ?? []) {
    f(n, parent);
    walk(n.children, f, n);
  }
}

export function findNode(ns: ProjectNode[], path: string): ProjectNode | undefined {
  let out: ProjectNode | undefined;
  walk(ns, (n) => {
    if (n.path === path) out = n;
  });
  return out;
}

/** The deepest node holding path, if any. */
export function ownerOf(ns: ProjectNode[], path: string): ProjectNode | undefined {
  let best: ProjectNode | undefined;
  walk(ns, (n) => {
    if (within(n.path, path) && (!best || n.path.length > best.path.length)) best = n;
  });
  return best;
}

const refKey = (r: { agent: string; sessionId: string }) => `${r.agent}/${r.sessionId}`;

/**
 * Each node's sessions, by its path: those it lists (the gateway's state,
 * or the desk's when the desk holds it) and every other session whose cwd
 * is in it and in no deeper node. Each session once, under one node; the
 * working and waiting first, then the newest.
 */
export function sessionsByNode(ns: ProjectNode[], host: string, refs: SessRef[]): Map<string, SessRef[]> {
  const out = new Map<string, SessRef[]>();
  const placed = new Set<string>();
  const known = new Map(refs.filter((r) => r.host === host).map((r) => [refKey(r), r]));
  const add = (path: string, r: SessRef) => {
    const k = refKey(r);
    if (placed.has(k)) return;
    placed.add(k);
    out.set(path, [...(out.get(path) ?? []), r]);
  };
  walk(ns, (n) => {
    for (const s of n.sessions ?? []) {
      const desk = known.get(refKey(s));
      add(n.path, desk ?? { host, agent: s.agent, sessionId: s.sessionId, cwd: n.path, title: n.title, state: gatewayState(s.state) });
    }
  });
  for (const r of known.values()) {
    const o = ownerOf(ns, r.cwd);
    if (o) add(o.path, r);
  }
  const rank: Record<SessState, number> = { waiting: 0, working: 1, idle: 2, ended: 3 };
  for (const [k, l] of out) out.set(k, [...l].sort((a, b) => rank[a.state] - rank[b.state] || (b.updated ?? 0) - (a.updated ?? 0)));
  return out;
}

export type Mark = "done" | "stalled" | "finishing" | "waiting" | "working" | "idle" | "active";

/** What a node's row shows at its end, and its sessions' counts. */
export function nodeMark(n: ProjectNode, sessions: SessRef[] = []): { mark: Mark; live: number; total: number; word: string } {
  const live = sessions.filter((s) => s.state === "working" || s.state === "waiting").length;
  const total = sessions.filter((s) => s.state !== "ended").length;
  const waiting = sessions.some((s) => s.state === "waiting");
  let mark: Mark;
  if (n.status === "done") mark = "done";
  else if (waiting) mark = "waiting"; // a teardown asking is waiting on you first
  else if (n.status === "finishing") mark = n.teardown?.stalled ? "stalled" : "finishing";
  else if (live > 0) mark = "working";
  else if (total > 0) mark = "idle";
  else mark = "active";
  const word = {
    done: "done",
    stalled: "teardown didn't finish",
    finishing: "finishing",
    waiting: n.status === "finishing" ? "finishing: waiting on you" : "waiting on you",
    working: "working",
    idle: "idle",
    active: "active",
  }[mark];
  return { mark, live, total, word };
}

/** A node's children: those still open, and the done ones (collapsed). */
export function splitDone(ns: ProjectNode[] | undefined): [ProjectNode[], ProjectNode[]] {
  const open: ProjectNode[] = [];
  const done: ProjectNode[] = [];
  for (const n of ns ?? []) (n.status === "done" ? done : open).push(n);
  done.sort((a, b) => (b.done ?? "").localeCompare(a.done ?? ""));
  return [open, done];
}

/** The nodes to show, in order, with their depth: open ones, and a "Done (n)" row per parent, opened when asked. */
export type Row = { kind: "node"; n: ProjectNode; depth: number } | { kind: "done"; parent: string; count: number; depth: number; open: boolean };

export function rows(ns: ProjectNode[], openDone: Set<string>, collapsed: Set<string>, depth = 0, parent = ""): Row[] {
  const [open, done] = depth === 0 ? [ns, [] as ProjectNode[]] : splitDone(ns);
  const out: Row[] = [];
  const node = (n: ProjectNode) => {
    out.push({ kind: "node", n, depth });
    if (!collapsed.has(n.path)) out.push(...rows(n.children ?? [], openDone, collapsed, depth + 1, n.path));
  };
  open.forEach(node);
  if (done.length) {
    const isOpen = openDone.has(parent);
    out.push({ kind: "done", parent, count: done.length, depth, open: isOpen });
    if (isOpen) done.forEach(node);
  }
  return out;
}

/** The slug a prompt gives (the gateway's own rule, internal/acpgw/projects.go slugOf), shown while it is asked. */
export function slugPreview(prompt: string): string {
  const stop = new Set("a an the to and or of for in on with please can you we i it is be that this our my so at by from let lets should could would want need".split(" "));
  let first = prompt.trim();
  const cut = first.search(/[\n.?!]/);
  if (cut > 0) first = first.slice(0, cut);
  const words = first.toLowerCase().replace(/['’]/g, "").split(/[^a-z0-9]+/).filter(Boolean);
  let kept = words.filter((w) => !stop.has(w));
  if (!kept.length) kept = words;
  const out: string[] = [];
  let n = 0;
  for (const w of kept) {
    if (out.length === 5 || n + w.length + out.length > 40) break;
    out.push(w);
    n += w.length;
  }
  if (!out.length && kept.length) out.push(kept[0].slice(0, 40));
  return out.join("-") || "goal";
}

export const validSlug = (s: string) => s.length <= 64 && /^[a-z0-9]+([._-][a-z0-9]+)*$/.test(s);
