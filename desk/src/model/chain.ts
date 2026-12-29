// A chat's chain up, from the host's model (docs/product.md "Title bar,
// middle"): each chat above it to its ask's main chat, by the record's
// parent, hosted or spawned. A stream another chat started in another
// folder (dun_subproject; docs/notes/stream-children.md, phase b) has
// one, as a hosted sub-agent does. A host whose model does not know the
// chat (an older one, a model not read yet) gives none: the caller falls
// back to the id's shape (address.ts subOf, the one shape read).

import { useMemo } from "react";
import { subOf } from "../address";
import { folderName } from "../hosts";
import { useModels, type Rec } from "./store";

/** One chat above: its model id, its name, and how its window opens. */
export interface Up {
  id: string;
  title: string;
  agent: string;
  sessionId: string;
  cwd: string;
}

interface ChatBody {
  agent?: string;
  open_id?: string;
  cwd?: string;
  title?: string;
  parent?: { id: string };
}

/** The record of the chat that agent's session sessionId is: its model id, its id behind a rebuilt log (open_id), or "<agent>:<session>". */
function recOf(recs: Map<string, Rec>, agent: string, sessionId: string): Rec | undefined {
  const own = recs.get(sessionId) ?? recs.get(agent + ":" + sessionId);
  if (own?.type === "chat") return own;
  for (const r of recs.values()) if (r.type === "chat" && (r.body as ChatBody)?.open_id === sessionId && ((r.body as ChatBody).agent ?? agent) === agent) return r;
  return undefined;
}

const MAX_DEPTH = 32; // a loop in the records ends here, never hangs

/**
 * The desk's one parent read of a chat record (increment 6a): its parent
 * (proto.Chat.Parent, its row's SpawnedBy); a record from an older host
 * that names none for a sub-agent's id ("<parent>.<n>") through the one
 * shape read, address.ts subOf.
 */
export function chatParent(id: string, c: { parent?: { id: string } } | undefined): string | undefined {
  return c?.parent?.id || subOf(id)?.parent;
}

/** The chain above agent's session sessionId, its ask's main chat first and its parent last; [] when the model names no parent. */
export function chainOf(recs: Map<string, Rec> | undefined, agent: string, sessionId: string): Up[] {
  if (!recs) return [];
  let r = recOf(recs, agent, sessionId);
  const out: Up[] = [];
  const seen = new Set<string>(r ? [r.id] : []);
  while (r && out.length < MAX_DEPTH) {
    const pid = chatParent(r.id, r.body as ChatBody);
    const p = pid && !seen.has(pid) ? recs.get(pid) : undefined;
    if (!p || p.type !== "chat") break;
    seen.add(p.id);
    const b = (p.body ?? {}) as ChatBody;
    out.unshift({
      id: p.id,
      title: b.title || folderName(b.cwd ?? "") || p.id,
      agent: b.agent ?? agent,
      sessionId: b.open_id || p.id,
      cwd: b.cwd ?? "",
    });
    r = p;
  }
  return out;
}

/** How many chats name agent's session sessionId's chat as their parent (chatParent): its children. */
export function kidsOf(recs: Map<string, Rec> | undefined, agent: string, sessionId: string): number {
  const r = recs && recOf(recs, agent, sessionId);
  if (!r) return 0;
  let n = 0;
  for (const x of recs.values()) if (x.type === "chat" && x.id !== r.id && chatParent(x.id, x.body as ChatBody) === r.id) n++;
  return n;
}

/**
 * Every chat under agent's session sessionId by chatParent, deepest first:
 * what closing or deleting it takes with it (the cascade; docs/sessions.md
 * "The cascade"), for the person's confirmation to list.
 */
export function descendantsOf(recs: Map<string, Rec> | undefined, agent: string, sessionId: string): Up[] {
  const r = recs && recOf(recs, agent, sessionId);
  if (!recs || !r) return [];
  const out: Up[] = [];
  const seen = new Set<string>([r.id]);
  const walk = (id: string, depth: number) => {
    if (depth >= MAX_DEPTH) return;
    for (const x of recs.values()) {
      if (x.type !== "chat" || seen.has(x.id) || chatParent(x.id, x.body as ChatBody) !== id) continue;
      seen.add(x.id);
      walk(x.id, depth + 1);
      const b = (x.body ?? {}) as ChatBody;
      out.push({ id: x.id, title: b.title || folderName(b.cwd ?? "") || x.id, agent: b.agent ?? agent, sessionId: b.open_id || x.id, cwd: b.cwd ?? "" });
    }
  };
  walk(r.id, 0);
  return out;
}

/** descendantsOf, from host's model as it is now. */
export function useDescendants(host: string, agent: string, sessionId: string): Up[] {
  const models = useModels(host ? [host] : []);
  const recs = models[host]?.recs;
  return useMemo(() => descendantsOf(recs, agent, sessionId), [recs, agent, sessionId]);
}

/** kidsOf, from host's model as it is now. */
export function useKids(host: string, agent: string, sessionId: string): number {
  const models = useModels(host ? [host] : []);
  const recs = models[host]?.recs;
  return useMemo(() => kidsOf(recs, agent, sessionId), [recs, agent, sessionId]);
}

/** chainOf, from host's model as it is now (read on first use, kept current by its pushes). */
export function useChain(host: string, agent: string, sessionId: string): Up[] {
  const models = useModels(host ? [host] : []);
  const recs = models[host]?.recs;
  return useMemo(() => chainOf(recs, agent, sessionId), [recs, agent, sessionId]);
}
