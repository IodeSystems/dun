// Messages sent while the agent works (docs/dun-acp.md, "Messages while
// the agent works"). Each is the person's message at the log's end, queued, until the
// agent has it: into the running turn as `_session/steering` when the
// agent takes it (dun: delivered with the turn's next tool result, or as
// the next turn's input, and says so), else held here and sent as the next
// prompt when the turn ends. Pure, so it can be tested.

import type { Item, Note } from "./session";

export interface Queued {
  id: string;
  text: string;
  atts: any[]; // attached content blocks (attach.ts)
  // queued: held by the desk for the turn's end; sending: the steering
  // request is on its way; steered: the agent has it and has not given it
  // to the model yet (it says when: _dun/steering).
  state: "queued" | "sending" | "steered";
}

/** What the agent says it does with steering (initialize's
 *  agentCapabilities._meta["dun/steering"]; internal/acp/steer.go). */
export interface SteerCaps {
  notifications: boolean; // says delivered / withdrawn (_dun/steering)
  unsteer: boolean; // takes _session/unsteer
}

export function steerCaps(init: any): SteerCaps {
  const m = init?.agentCapabilities?._meta?.["dun/steering"];
  return { notifications: !!m?.notifications, unsteer: !!m?.unsteer };
}

/** How a message is sent: as a prompt (no turn runs), into the running
 *  turn, or held for its end, and why it is held. */
export type Route = { how: "prompt" } | { how: "steer" } | { how: "queue"; why: "image" | "refused" | "stopping" };

/** steer: whether the agent takes steering (false once it answered -32601;
 *  undefined while not known, which is tried). stopping: the turn is being
 *  stopped, so what is sent waits for the next prompt. */
export function route(working: boolean, steer: boolean | undefined, atts: any[], stopping = false): Route {
  if (!working) return { how: "prompt" };
  if (stopping) return { how: "queue", why: "stopping" };
  // Steering carries text: dun takes no images in it (docs/acp.md).
  if (atts.some((b) => b?.type === "image")) return { how: "queue", why: "image" };
  if (steer === false) return { how: "queue", why: "refused" };
  return { how: "steer" };
}

/** A message's content blocks: its text, then what is attached. */
export function blocksOf(text: string, atts: any[]): any[] {
  return [...(text.trim() ? [{ type: "text", text }] : []), ...atts];
}

/**
 * The held messages as one prompt: their texts, apart by a blank line,
 * then everything attached, in order. One prompt, not one per message:
 * they were written as one train of thought while the agent worked, and
 * the agent should read them together (dun likewise gives the messages
 * queued in a turn to the model at once); one per message would spend a
 * turn answering each and the next would arrive mid-answer.
 */
export function merged(qs: { text: string; atts: any[] }[]): { text: string; atts: any[] } {
  return {
    text: qs
      .map((q) => q.text.trim())
      .filter(Boolean)
      .join("\n\n"),
    atts: qs.flatMap((q) => q.atts),
  };
}

/** The ones the desk holds for the turn's end. */
export function held(qs: Queued[]): Queued[] {
  return qs.filter((q) => q.state === "queued");
}

/** The ones the log does not have: a message is delivered once an item
 *  carries its id (its qid), whichever way that item came (the live
 *  steered echo, a reload's replay of the gateway's log, the next prompt).
 *  The same array when none is, so a render keeps it. */
export function undelivered(qs: Queued[], items: Item[]): Queued[] {
  if (qs.length === 0) return qs;
  const ids = new Set(items.flatMap((it) => (it.kind === "user" && it.qid ? [it.qid] : [])));
  const left = qs.filter((q) => !ids.has(q.id));
  return left.length === qs.length ? qs : left;
}

export function without(qs: Queued[], id: string): Queued[] {
  return qs.filter((q) => q.id !== id);
}

export function withState(qs: Queued[], id: string, state: Queued["state"]): Queued[] {
  return qs.map((q) => (q.id === id ? { ...q, state } : q));
}

/** A steered message as the gateway logs it (internal/acpgw/steer.go): one
 *  user_message_chunk per block, marked with its part and id. */
export function steeredNotes(sessionId: string, blocks: any[], id?: string): Note[] {
  return blocks.map((content, part) => ({
    method: "session/update",
    params: { sessionId, update: { sessionUpdate: "user_message_chunk", content, _meta: { "dunacp/steered": id ? { part, id } : { part } } } },
  }));
}

/** A short line for a queued message: its text's first line, and what is
 *  attached. */
export function preview(q: Queued): string {
  const line = q.text.trim().split("\n")[0] ?? "";
  const n = q.atts.length;
  return [line, n ? `📎 ${n}` : ""].filter(Boolean).join(" · ");
}

export function queuedId(): string {
  return "q-" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
}
