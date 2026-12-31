// What waits on the person, opened (Carl 2026-12-30: "even in the title
// bar, I see 'Waiting on you' and it's unclickable, so I'm unsure of what
// 'waiting on me' wants and how I can oblige"). Every "waiting on you" the
// desk draws opens the thing that waits: an item, its card; none listed, the
// step's place in its plan, which says why, or the sub-agent's chat; no ask
// at all, "Your turn" and the chat's composer. Never an empty queue. One lookup (plans.ts stepAskOf) for the plan view,
// the side bar and the title bar.

import * as store from "../store";
import { openAsk } from "./ChatAsks";
import { askTitle, type Session } from "../session";
import { sessionKey } from "../hosts";
import { askMissing, plansNow, refreshPlans, stepAskOf, type PlanAsk } from "./plans";
import { itemWhat } from "./askwait";
import type { QueueItem } from "./waitqueue";
import type { Ask, Node } from "../asks/model";
import { stepNeedOf } from "../nav/askrows";
import { focusComposer, toLatest } from "../tiles/chat";

/**
 * Opens what a step that needs the person needs: its ask (plans.ts
 * stepAskOf), at once: its card in its chat (ChatAsks.tsx openAsk); none listed, its place in the plan, which says why, and
 * the host's asks are read again.
 */
export function openStepAsk(host: string, plan: string, step: string, how: "new" | "tab" | "right" | "down" = "new") {
  const a = stepAskOf({ host, session: plan }, { id: step });
  if (a) return openAsk(host, a.id, how, a);
  void refreshPlans(host, true);
  store.openPlans({ host, session: plan, step }, how);
}

/** What an ask wants, in plain words: "Approve or reject: <title>", "Answer: <question>". */
export function wantsOf(a: Pick<PlanAsk, "kind"> & Partial<PlanAsk>, what: string): string {
  return (a.kind === "approve" ? "Approve or reject: " : "Answer: ") + what;
}

/** What a chat's open request wants: a permission is approved or rejected, a question answered. */
const wantsOfRequest = (q: NonNullable<Session["ask"]>) => (q.method === "elicitation/create" ? "Answer: " : "Approve or reject: ") + askTitle(q).split("\n")[0];

/**
 * What the title bar says waits on the person, and what its click opens:
 * one lookup, so the word and its target cannot disagree (Carl's beta,
 * 2026-12-30: "Waiting on you" opened an empty queue, "All dun!").
 * you: an ask waits; turn: the chat waits for the person's reply, no ask
 * behind it; reading: a wait whose ask is not listed yet.
 */
export interface WaitGo {
  kind: "you" | "turn" | "reading";
  /** The head: "Waiting on you", "Your turn", "Waiting on you · Reading…", "Waiting on you · <a sub-agent's question>". */
  words: string;
  tip: string;
  open: () => void;
  /** How many wait: the count the words say. */
  n: number;
}

/** Opens a node's chat as the model says to open it (its agent, session id and folder), else by its id. */
export function openNode(n: Node) {
  if (n.open.agent && n.open.sessionId) store.resumeSession(n.host, n.open.agent, n.open.sessionId, n.open.cwd || n.cwd, store.besideHow());
  else store.openAgent(n.host, n.id);
}

/** Chat skey on screen at its last message, the caret in its composer: where the person replies. */
function toReply(skey: string) {
  toLatest(skey, "smooth");
  focusComposer(skey);
}

const YOU = "Waiting on you";
const READING = YOU + " · Reading…";

/**
 * What waits on the person in chat skey, and what opens it. items: the
 * queue's in its scope (ChatAsks.tsx itemsOf); s, the chat's session (its
 * own open request); a, its ask from the host's model (its state, needs and
 * tree), byChat every ask by host and chat id. In order: an item, its ask
 * (openAsk: its card in its chat) or its step's; the chat's own request,
 * its ask, else the chat's end where its card is; an ask the model needs
 * that the queue does not list, that ask; a step, its ask by stepAskOf,
 * else its place in its plan; a sub-agent waiting on the person, its chat,
 * "Reading…" until its ask is listed; the model's state needs with none of
 * these and the turn ended, "Your turn": the chat's last message and its
 * composer. undefined: nothing waits. Never the queue: it opens from the
 * switcher only (docs/asks.md "Where an ask renders").
 */
export function waitGo(skey: string, items: QueueItem[], s: Pick<Session, "ask" | "host"> | undefined, a?: Ask, byChat: ReadonlyMap<string, Ask> = new Map()): WaitGo | undefined {
  const it = items[0];
  if (it?.kind === "ask") return { kind: "you", words: YOU, n: items.length, tip: wantsOf(it.a, itemWhat(it)), open: () => openAsk(it.a.host, it.a.id, "new", it.a) };
  if (it) return { kind: "you", words: YOU, n: items.length, tip: "Answer: " + itemWhat(it), open: () => openStepAsk(it.s.host, it.s.plan, it.s.step) };
  if (s?.ask) {
    const q = s.ask;
    const live = plansNow().asks.find((x) => x.live && sessionKey(x.host, x.agent, x.sessionId) === skey);
    return { kind: "you", words: YOU, n: 1, tip: wantsOfRequest(q), open: live ? () => openAsk(live.host, live.id, "new", live) : () => toReply(skey) };
  }
  if (!a || a.state !== "needs") return undefined;
  const need = a.needs.find((x) => x.kind === "ask");
  if (need?.kind === "ask") {
    const q = need.ask;
    return { kind: "you", words: YOU, n: 1, tip: wantsOf(q, q.question || q.stepTitle || ""), open: () => openAsk(q.host, q.id, "new", q) };
  }
  const step = stepNeedOf(a);
  if (step) {
    const sa = stepAskOf({ host: step.host, session: step.plan }, { id: step.step });
    if (sa) return { kind: "you", words: YOU, n: 1, tip: wantsOf(sa, sa.question || sa.stepTitle || "step " + step.step), open: () => openAsk(step.host, sa.id, "new", sa) };
    const reachable = !!store.get().hosts.find((h) => h.name === step.host)?.reachable;
    const reading = askMissing(step.host, reachable) === "reading";
    return { kind: reading ? "reading" : "you", words: reading ? READING : YOU, n: 1, tip: `Open step ${step.step} in its plan: its ask is not listed${reading ? " yet" : ""}`, open: () => openStepAsk(step.host, step.plan, step.step) };
  }
  // A sub-agent at any depth whose turn waits on the person (a permission, a question): its chat, where it is drawn.
  const sub = a.tree.slice(1).find((n) => n.light?.run === "asking" || byChat.get(n.host + "\n" + n.id)?.state === "needs");
  if (sub) {
    // Listed already, outside the scope /plans knows (a chat the model says it started): its card.
    const listed = plansNow().asks.find((x) => !x.status && x.host === sub.host && (x.session === sub.id || x.sessionId === sub.open.sessionId));
    if (listed) return { kind: "you", words: YOU + " · " + (listed.question || listed.stepTitle || ""), n: 1, tip: wantsOf(listed, listed.question || listed.stepTitle || ""), open: () => openAsk(listed.host, listed.id, "new", listed) };
    const name = sub.row?.title?.trim() || "a sub-agent";
    return {
      kind: "reading",
      words: READING,
      n: 1,
      tip: `Open ${name}: it waits on you; its ask is not listed yet`,
      open: () => {
        void refreshPlans(sub.host, true);
        openNode(sub);
      },
    };
  }
  if (a.root.light?.run === "working") return { kind: "reading", words: READING, n: 1, tip: "Its ask is not listed yet", open: () => toReply(skey) };
  // The host says it needs the person and nothing is asked: its turn ended (a request of theirs answered, done, to check).
  return { kind: "turn", words: "Your turn", n: 1, tip: "Reply: its turn ended", open: () => toReply(skey) };
}
