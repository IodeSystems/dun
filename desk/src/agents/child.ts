// One sub-agent's conversation (docs/dun-acp.md "A sub-agent's chat"): dun's
// engine child N of an owner session, as the bridge offers it
// (internal/acp/childview.go): _dun/agent/view sends its history, then each
// new entry, as _dun/agent notifications, until _dun/agent/leave;
// _dun/agent/tell is a message to it (its next input). The desk keeps each
// viewed child's conversation as a Session built from the same
// session/update shapes a session/load streams, so its rows draw as a
// session's. Not kept in the store's state: a view is live only, asked for
// again whenever its window shows.

import { sessionKey } from "../hosts";
import { applyNotes, newSession, type Session } from "../session";

/** A sub-agent: an owner session ("" child) or one of its engine's children. */
export interface AgentRef {
  host: string;
  agent: string;
  sessionId: string;
  cwd: string;
  child: number;
}

export interface ChildView {
  /** Its conversation as a session's (items and tools). */
  s: Session;
  /** Its brief, the task it was given. */
  prompt?: string;
  /** The title_for_user line of the call that spawned it, when the bridge saw one. */
  title?: string;
  /** The engine's answer to the person's last message (told, queued, or why not). */
  told?: string;
  /** Its history came. */
  loaded: boolean;
}

/** The key of child n of the session parentKey (hosts.ts sessionKey). */
export const childKey = (parentKey: string, n: number) => `${parentKey}#${n}`;

/** The key of the session ref is a child of. */
export const parentOf = (r: Pick<AgentRef, "host" | "agent" | "sessionId">) => sessionKey(r.host, r.agent, r.sessionId);

/** Its title line: the spawning call's title_for_user, else its brief's first line, else its number. */
export function childTitle(v: Pick<ChildView, "title" | "prompt"> | undefined, n: number): string {
  const t = v?.title?.trim();
  if (t) return t;
  const p = v?.prompt?.trim().split("\n")[0]?.trim();
  if (p) return p.length > 120 ? p.slice(0, 120).trimEnd() + "…" : p;
  return `Sub-agent ${n}`;
}

let views: Record<string, ChildView> = {};
const subs = new Set<() => void>();

function emit() {
  for (const f of subs) f();
}

export function subscribe(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

export const viewOf = (key: string): ChildView | undefined => views[key];

/** Starts keeping key's conversation (its window shows); its history replaces what was kept. */
export function want(key: string, ref: AgentRef) {
  if (views[key]) return;
  views = { ...views, [key]: { s: newSession(ref.sessionId + "#" + ref.child, ref.agent, ref.cwd, ref.host), loaded: false } };
  emit();
}

/**
 * A _dun/agent notification of the session parentKey: a history (the view
 * opened, or opened again) starts its conversation afresh; entries add to
 * it; told is the engine's answer to a message. One for a child no window
 * keeps is dropped.
 */
export function onNote(parentKey: string, p: any) {
  const n = typeof p?.agent === "number" ? p.agent : 0;
  const key = childKey(parentKey, n);
  const v = views[key];
  if (!v) return;
  let next: ChildView = { ...v };
  if (p.history) {
    const base = newSession(v.s.id, v.s.agent, v.s.cwd, v.s.host, v.s.workspace);
    next = { ...next, s: base, loaded: true, prompt: typeof p.prompt === "string" ? p.prompt : v.prompt, title: typeof p.title === "string" && p.title ? p.title : v.title };
  }
  const ups = Array.isArray(p.updates) ? p.updates : [];
  if (ups.length) next.s = applyNotes(next.s, ups.map((u: any) => ({ method: "session/update", params: { update: u } })), p.history ? undefined : Date.now());
  if (typeof p.told === "string") next.told = p.told;
  views = { ...views, [key]: next };
  emit();
}

/** Tests only. */
export function resetForTest() {
  views = {};
}
