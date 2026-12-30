// What the ask layer puts on a session's row in the side bar
// (docs/product.md principle 12; docs/notes/desk-asks.md phase b): its
// mark, its line and its act, read from the host's AskView on the session's chat record (model/asks.ts asksFromModels)
// and from the queue's items (plans/waitqueue.ts), derived from nothing
// else. A session that is not an ask, or a host with no model, gives none,
// and the row is the base's. SideNav calls these through askSafe, and draws
// the act inside AskLayer.

import { asksFromModels } from "../model/asks";
import { overlayChanges } from "../asks/data";
import type { Change } from "../model/changes";
import type { HostModel } from "../model/store";
import type { Ask } from "../asks/model";
import type { PlanAsk } from "../plans/plans";
import type { QueueItem } from "../plans/waitqueue";
import type { Activity } from "../recent";
import { sessionKey } from "../hosts";
import { shortTitle, type NavSession } from "./model";

/** What a row carries from the ask layer; each part absent leaves the base's. */
export interface RowAsk {
  mark?: Activity; // its state as the row's icon: needs you, working, done
  line?: string; // the host's signal
  name?: string; // the ask's title, three words at most, for a row with no title of its own (what it was asked, as the ask layer has it)
  meta?: string; // "needs you", or how long it has worked ("12m"): the row's state words take it (rowstate.ts)
  at?: number; // its ask's last update (ms): when it was done, for "done 2h"
  needs: boolean; // in Needs you
  act?: { label: string; ask: PlanAsk; key: string }; // Review, Answer: what it needs, opened
  step?: { plan: string; step: string }; // with no act: the step that needs the person (its ask found at the click: plans.ts stepAskOf)
  pending?: { text: string; failed: boolean; retry?: () => void }; // a change of the person's its host has not confirmed: "Approve · sending…"; refused, "Not done: approve · why" and its Retry
}

/** The quiet line of a change not confirmed yet: what was asked, sending; refused, why (the Asks view's row said it so). */
export function pendingLine(p: NonNullable<Ask["pending"]>): string {
  return p.error ? `Not done: ${p.what} · ${p.error}` : `${p.what[0]?.toUpperCase() ?? ""}${p.what.slice(1)} · sending…`;
}

/** Every ask on the hosts' models, by host and chat id (its record's and the id the desk opens it by), the desk's own changes laid over them (model/changes.ts). */
export function asksByChat(models: Record<string, HostModel>, changes: Change[] = []): Map<string, Ask> {
  const out = new Map<string, Ask>();
  for (const a of overlayChanges(asksFromModels([], models), changes)) {
    out.set(a.host + "\n" + a.root.id, a);
    out.set(a.host + "\n" + a.root.open.sessionId, a);
  }
  return out;
}

/** The ask a row is, when it is one. */
export function askOfRow(asks: Map<string, Ask>, n: Pick<NavSession, "s" | "l">): Ask | undefined {
  return asks.get(n.s.host + "\n" + n.s.id) ?? (n.l?.agentSessionId ? asks.get(n.s.host + "\n" + n.l.agentSessionId) : undefined);
}

const markOf: Record<Ask["state"], Activity> = { needs: "waiting", working: "working", planning: "plan-working", done: "done" };

/** How long it has worked, in the row's few characters: "12m", "3h"; "" past a day or unknown. */
export function ageText(updated: number, now: number): string {
  if (!updated) return "";
  const m = Math.max(0, Math.round((now - updated) / 60000));
  if (m < 1) return ""; // just now: no "0m"
  return m < 60 ? `${m}m` : m < 1440 ? `${Math.round(m / 60)}h` : "";
}

/**
 * The step ask a says needs the person, when that is a step (its ask not
 * in the queue: waiting on a session, a child's, not listed yet): the ask
 * layer's step need, else the plan's first open step marked "you".
 */
export function stepNeedOf(a: Ask): { host: string; plan: string; step: string } | undefined {
  const sn = a.needs.find((x) => x.kind === "step");
  if (sn?.kind === "step" && sn.node.plan) return { host: a.host, plan: sn.node.plan.session, step: sn.step.id };
  const own = a.root.plan ? a.steps.find((x) => x.mark === "you" && x.step.status !== "done" && x.step.status !== "dropped") : undefined;
  return own && a.root.plan ? { host: a.host, plan: a.root.plan.session, step: own.step.id } : undefined;
}

const actLabel = (a: PlanAsk) => (a.kind === "approve" ? "Review" : "Answer");

/** Row n's ask parts: from its ask (the host's AskView), and the queue's items for it (Waiting on you's). */
export function rowAsk(n: Pick<NavSession, "key" | "titled" | "folder">, a: Ask | undefined, queue: QueueItem[], now: number): RowAsk {
  const mine = queue.filter((it) => it.kind === "ask" && sessionKey(it.a.host, it.a.agent, it.a.sessionId) === n.key) as Extract<QueueItem, { kind: "ask" }>[];
  const need = a?.needs.find((x) => x.kind === "ask");
  const first = need?.kind === "ask" ? need.ask : mine[0]?.a;
  const act = first ? { label: actLabel(first), ask: first, key: first.host + "\n" + first.id } : undefined;
  const needs = a?.state === "needs" || mine.length > 0;
  const out: RowAsk = { needs, ...(act ? { act } : {}) };
  if (a) {
    out.mark = markOf[a.state];
    if (a.updated) out.at = a.updated;
    if (a.signal) out.line = a.signal;
    const name = !n.titled && a.title !== a.root.cwd ? shortTitle(a.title, n.folder) : ""; // an ask with no title of its own is titled by its folder
    if (name) out.name = name;
    if (a.pending) out.pending = { text: pendingLine(a.pending), failed: !!a.pending.error, ...(a.pending.retry ? { retry: a.pending.retry } : {}) };
  } else if (needs) out.mark = "waiting";
  if (needs && !act && a) {
    const step = stepNeedOf(a);
    if (step) out.step = { plan: step.plan, step: step.step };
  }
  if (needs) out.meta = "needs you";
  else if (a && (a.state === "working" || a.state === "planning")) out.meta = ageText(a.updated, now);
  return out;
}
