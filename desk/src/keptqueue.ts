// The composer's queue, kept on this device until the host has each
// message (docs/product.md tenet 9 "Instant", Phase 0 step 5): what the
// person sends before the session is ready, or while a turn runs, waits in
// the session's queue (queue.ts); this keeps it in localStorage, so a
// reload, a crash or a closed tab loses none of it, and none of it is sent
// twice. Two lists per session:
//   queued: held by the desk, not sent yet (editable, removable); in a
//           chat not made yet, one marked steered was said as its first
//           message (store.sayPending) and is sent nowhere again;
//   sent:   sent as a prompt the host has not answered yet: after a
//           reload, one the session's log shows is dropped, one it does not
//           is queued again.
// store.ts writes it as the queue changes and reads it as the session's
// record is made; nothing here talks to a host.

import type { Item } from "./session";
import type { Queued } from "./queue";

const PREFIX = "dun-acp.queue.";

export interface Sent {
  id: string;
  text: string;
  atts: any[];
}

export interface Kept {
  queued: Queued[];
  sent: Sent[];
}

const none = (): Kept => ({ queued: [], sent: [] });

/** What this device keeps for session key. */
export function readKept(key: string): Kept {
  try {
    const v = JSON.parse(localStorage.getItem(PREFIX + key) ?? "null");
    if (!v || typeof v !== "object") return none();
    const queued = Array.isArray(v.queued) ? v.queued.filter((q: any) => q && typeof q.id === "string" && typeof q.text === "string").map((q: any): Queued => ({ id: q.id, text: q.text, atts: Array.isArray(q.atts) ? q.atts : [], state: q.state === "steered" ? "steered" : "queued" })) : [];
    const sent = Array.isArray(v.sent) ? v.sent.filter((q: any) => q && typeof q.id === "string" && typeof q.text === "string").map((q: any): Sent => ({ id: q.id, text: q.text, atts: Array.isArray(q.atts) ? q.atts : [] })) : [];
    return { queued, sent };
  } catch {
    return none();
  }
}

/** Keeps k for session key (removed when empty). */
export function writeKept(key: string, k: Kept) {
  try {
    if (k.queued.length === 0 && k.sent.length === 0) localStorage.removeItem(PREFIX + key);
    else localStorage.setItem(PREFIX + key, JSON.stringify({ queued: k.queued.map(({ id, text, atts, state }) => ({ id, text, atts, ...(state === "steered" ? { state } : {}) })), sent: k.sent }));
  } catch {
    /* a browser that keeps nothing (or is full): the queue lives for the page */
  }
}

/** Moves what is kept for key to key to (a session the host named anew). */
export function moveKept(from: string, to: string) {
  const k = readKept(from);
  writeKept(from, none());
  writeKept(to, k);
}

/** The queue after a reload: what was held, then each message sent that
 *  the session's log (items, as the host replayed it) does not have, in
 *  order, held again. One the log has was delivered: it is not sent twice. */
export function reconcile(k: Kept, items: Item[]): Queued[] {
  const said = items.flatMap((it) => (it.kind === "user" && !it.auto ? [it.text.trim()] : []));
  const again = k.sent.filter((s) => !said.some((t) => t.includes(s.text.trim()))).map((s): Queued => ({ id: s.id, text: s.text, atts: s.atts, state: "queued" }));
  const ids = new Set(k.queued.map((q) => q.id));
  return [...again.filter((q) => !ids.has(q.id)), ...k.queued];
}
