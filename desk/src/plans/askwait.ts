// What a chat's ask waits on, for its title bar (docs/product.md principle
// 12; docs/notes/desk-asks.md phase d): with the side bar grouped by what
// was asked, the slot that read "N waiting on you" says it, from the
// host's model (model/asks.ts asksFromModels: the AskView's waits, the
// path down to the deepest open node, and its state) and the queue's items
// in the chat's scope (the ones today's count counts). Pure, so it is
// tested; ChatAsks.tsx AskWaitLine calls it through askSafe and draws it
// inside AskLayer, today's slot the fallback for both.

import { folderName } from "../hosts";
import type { Ask, Node } from "../asks/model";
import { activityWords, nodeActivity } from "../nav/asktree";
import { isProposal } from "./plans";
import type { QueueItem } from "./waitqueue";

export type AskWait =
  /** Waiting on the person: the first item's words, how many more, its act (Review, Answer), the item; none: the chat itself is where it waits. */
  | { on: "you"; what: string; more: number; act?: { label: string; key: string } }
  /** Waiting on work it started: the deepest node, its name and state word, the whole path for its tip. */
  | { on: "node"; name: string; state: string; path: string; node: Node }
  /** Nothing waits: the slot is hidden. */
  | { on: "none" };

/** An item's words, its first line: a proposal's, a question's, a step's. */
export function itemWhat(it: QueueItem): string {
  const what = it.kind === "step" ? it.s.title || it.s.question : isProposal(it.a) ? it.a.question || it.a.use || it.a.artifacts?.[0]?.label || "" : it.a.question || it.a.stepTitle;
  return (what ?? "").split("\n")[0];
}

/** A node's name on a wait's path: its folder where it works in another than its parent's, else its title. */
const nameOf = (n: Node, parentCwd: string) => (n.cwd && n.cwd !== parentCwd ? folderName(n.cwd) : n.row?.title?.trim() || "a sub-agent");

/**
 * What ask a waits on: the person when items (the queue's, in the chat's
 * scope) hold any or its state is needs; else the deepest node of its
 * waits; else none. asks: every ask by host and chat id (askrows.ts
 * asksByChat), for a node that is an ask of its own.
 */
export function askWait(a: Ask, items: QueueItem[], asks: ReadonlyMap<string, Ask> = new Map()): AskWait {
  if (items.length > 0) {
    const it = items[0];
    const label = it.kind === "ask" && it.a.kind === "approve" ? "Review" : "Answer"; // the row's words (askrows.ts)
    return { on: "you", what: itemWhat(it), more: items.length - 1, act: { label, key: it.key } };
  }
  if (a.state === "needs") return { on: "you", what: "", more: 0 };
  const path = a.waits ?? [];
  const last = path[path.length - 1];
  if (!last) return { on: "none" };
  let cwd = a.root.cwd;
  const names = path.map((n) => {
    const name = nameOf(n, cwd);
    cwd = n.cwd;
    return name;
  });
  const own = asks.get(a.host + "\n" + last.id);
  return { on: "node", name: names[names.length - 1], state: activityWords[nodeActivity(last, own)], path: names.join(" › "), node: last };
}
