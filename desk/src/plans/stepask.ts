// What waits on the person, opened (Carl 2026-12-30: "even in the title
// bar, I see 'Waiting on you' and it's unclickable, so I'm unsure of what
// 'waiting on me' wants and how I can oblige"). Every "waiting on you" the
// desk draws opens the thing that waits: one item, that ask in full; several,
// Waiting on you filtered to the chat; none listed, the step's place in its
// plan, which says why. One lookup (plans.ts stepAskOf) for the plan view,
// the side bar and the title bar.

import * as store from "../store";
import { openAsk } from "./ChatAsks";
import { askTitle, type Session } from "../session";
import { sessionKey } from "../hosts";
import { askMissing, plansNow, refreshPlans, stepAskOf, type PlanAsk } from "./plans";
import { itemWhat } from "./askwait";
import type { QueueItem } from "./waitqueue";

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

/** What a "waiting on you" opens: its words, its tip (what it wants), its click. */
export interface WaitGo {
  /** The words, when they say more than "N waiting on you": "waiting on you: hz is reading". */
  words?: string;
  tip: string;
  open: () => void;
  /** How many wait: the count the words say. */
  n: number;
}

/**
 * What waits on the person in chat skey, and what opens it: items, the
 * queue's in its scope (ChatAsks.tsx itemsOf); s, the chat's session (its
 * own open request); step, the step its ask (the host's model) says needs
 * the person. One item opens that ask (openAsk: its card in its chat); several, Waiting on
 * you filtered to the chat; the chat's own request, its ask; a step,
 * its ask by stepAskOf, else its place in its plan. undefined: nothing waits.
 */
export function waitGo(skey: string, items: QueueItem[], s: Pick<Session, "ask" | "host"> | undefined, step?: { host: string; plan: string; step: string }): WaitGo | undefined {
  // "new": the item pane on the desktop; the phone places every window as its screen (store.ts openItemPane).
  if (items.length > 1) return { n: items.length, tip: `Open Waiting on you: ${items.length} things in this chat`, open: () => store.openQueue("", "new", skey) };
  const it = items[0];
  if (it?.kind === "ask") return { n: 1, tip: wantsOf(it.a, itemWhat(it)), open: () => openAsk(it.a.host, it.a.id, "new", it.a) };
  if (it) return { n: 1, tip: "Answer: " + itemWhat(it), open: () => store.openQueue(it.key, "new", skey) };
  if (s?.ask) {
    const q = s.ask;
    const live = plansNow().asks.find((a) => a.live && sessionKey(a.host, a.agent, a.sessionId) === skey);
    return { n: 1, tip: wantsOfRequest(q), open: live ? () => openAsk(live.host, live.id, "new", live) : () => store.openQueue("", "new", skey) };
  }
  if (step) {
    const a = stepAskOf({ host: step.host, session: step.plan }, { id: step.step });
    if (a) return { n: 1, tip: wantsOf(a, a.question || a.stepTitle || "step " + step.step), open: () => openAsk(step.host, a.id, "new", a) };
    const reachable = !!store.get().hosts.find((h) => h.name === step.host)?.reachable;
    const reading = askMissing(step.host, reachable) === "reading";
    return {
      n: 1,
      ...(reading ? { words: `waiting on you: ${step.host} is reading` } : {}),
      tip: `Open step ${step.step} in its plan: its ask is not listed${reading ? " yet" : ""}`,
      open: () => openStepAsk(step.host, step.plan, step.step),
    };
  }
  return undefined;
}
