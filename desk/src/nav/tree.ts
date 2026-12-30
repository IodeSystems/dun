// The tracked work under each session in the side bar (Carl 2026-12-17,
// docs/modes-plan.md "Tracked work"; docs/notes/modes-plan-response.md):
// a session row's collapsible tree of its tracked steps (plans.ts
// TrackedStep) and its sub-agents, nested by each tracked step's parent
// ("<session>#<step>", plansvc.NestTracked: across plans too), a
// sub-agent's own tracked steps under it. (The Tasks heading's summary
// went with the section: docs/notes/desk-asks.md phase h.) Pure, so it is
// tested; TreeRows.tsx draws it.

import { sessionKey } from "../hosts";
import type { Activity } from "../recent";
import { shortTarget, stepAskOf, stepWorker, type Move, type Plan, type PlanAsk, type StepStatus, type TrackedStep } from "../plans/plans";
import type { NavSession } from "./model";

/** One item of a session's tree: a tracked step, or a sub-agent that works none; in an ask's tree (asktree.ts) also a stream, a chat it started in a folder of its own. */
export interface TreeItem {
  key: string;
  kind: "step" | "agent";
  host: string;
  /** Its name: a title of three words at most (the names rule); full is its whole title. */
  title: string;
  full: string;
  /** A step's. */
  status?: StepStatus;
  move?: Move;
  /** Who works it, as store.openAgent takes it: "<parent>.<n>" for a sub-agent, else the owner session's id; none: nobody (its click opens its place in the plan). */
  worker?: string;
  /** A step's plan (its owner's dund id) and its id there. */
  plan?: string;
  step?: string;
  /** A sub-agent's: where its session stands. */
  activity?: Activity;
  /** A sub-agent's state (agentWord says it at the row's right), on: the session it waits on, why: the tip's reason (a drop's, a stop's). */
  state?: AgentState;
  on?: string;
  why?: string;
  /** A step's: the title its plan still has when its owner renamed it. */
  was?: string;
  /** A step's: its watch's command before the latest retarget, short (shortTarget). */
  retargeted?: string;
  /** An ask's tree (asktree.ts): the folder it runs in, by name, when not its parent's (a stream; a step's owner there), drawn before its title. */
  folder?: string;
  /** An ask's tree: a running step's clock (box.ts), its time against its box at its right. */
  box?: { started?: string; boxAt?: string };
  /** An ask's tree: a step for review's critic verdict, a line under its title ("critic: pass (round 1)"). */
  critic?: string;
  /** An ask's tree: more words for its tip and label: how a closed step ended, why, what it wrote. */
  about?: string[];
  /** When it last changed (ms), as far as the desk knows: a chat's record's update, a step's runner's, else its start. Orders a fold's items (splitTree). */
  at?: number;
  children: TreeItem[];
}

/**
 * A sub-agent row's state, exactly one (Carl 2026-12-30): working; waiting
 * on you; waiting on another session ("on"); done (it reported and its
 * step closed done, or its light's outcome is done); dropped (its step was
 * dropped, or its parent finished before it did); stopped (it failed or
 * was stopped); idle (no turn runs, nothing queued, none of the above;
 * said "finished its turn"). A child whose turn ended with its step still
 * open waits on its parent, which owes the next move.
 * No sub-agent is "your turn".
 */
export type AgentState = "working" | "waiting" | "waiting-on" | "done" | "dropped" | "stopped" | "idle";

/** Each state's icon in the session icons' legend: a check for done, the plain ring for idle only. */
const stateIcons: Record<AgentState, Activity | "dropped"> = {
  working: "working",
  waiting: "waiting",
  "waiting-on": "plan-working",
  done: "done",
  dropped: "dropped",
  stopped: "stopped",
  idle: "your-turn",
};

/** A side bar session's activity as a sub-agent row's state: scheduled and your turn are idle. */
export function stateOfActivity(a: Activity | undefined): AgentState {
  if (a === "waiting") return "waiting";
  if (a === "working" || a === "plan-working") return "working";
  if (a === "done") return "done";
  if (a === "stopped") return "stopped";
  return "idle";
}

/** The quiet word at a sub-agent row's right, its state's. */
export function agentWord(it: Pick<TreeItem, "state" | "on">): string {
  if (!it.state) return "";
  if (it.state === "waiting") return "waiting on you";
  if (it.state === "waiting-on") return "waiting on " + (it.on || "a session");
  if (it.state === "idle") return "finished its turn"; // no turn runs, none of the rest: what is true, never a bare "idle"
  return it.state;
}

/** An item done: a step closed done, a sub-agent in state done. The fold line counts them. */
export const isDone = (it: Pick<TreeItem, "kind" | "status" | "state">) => (it.kind === "step" ? it.status === "done" : it.state === "done");

/** A title cut to its first three words. */
export function threeWords(t: string): string {
  return t.trim().split(/\s+/).slice(0, 3).join(" ");
}

/**
 * Siblings told apart (Carl 2026-12-30: two "Proposal: Push branch" rows,
 * two steps whose titles share their first three words): items whose
 * names match get their whole title; a step whose whole title matches
 * another's gets its id after it ("· step 4"). The rest keep three words.
 */
export function distinctTitles(items: TreeItem[]): TreeItem[] {
  const count = (f: (it: TreeItem) => string) => items.reduce((m, it) => m.set(f(it), (m.get(f(it)) ?? 0) + 1), new Map<string, number>());
  const short = count((it) => it.title);
  const full = count((it) => it.full);
  for (const it of items) {
    if ((short.get(it.title) ?? 0) < 2) continue;
    it.title = it.full;
    if ((full.get(it.full) ?? 0) > 1 && it.step) it.title += " · step " + it.step;
  }
  return items;
}

/** The ids dund knows session n by: its own, the agent's id behind a rebuilt log, and the owner id of the plan it holds. */
export function dundIds(n: Pick<NavSession, "key" | "s" | "l">, plans: Pick<Plan, "host" | "agent" | "sessionId" | "session">[]): Set<string> {
  const ids = new Set<string>([n.s.id]);
  if (n.l?.agentSessionId) ids.add(n.l.agentSessionId);
  for (const p of plans) if (p.host === n.s.host && sessionKey(p.host, p.agent, p.sessionId) === n.key) ids.add(p.session);
  return ids;
}

const ref = (plan: string, step: string) => plan + "#" + step;

/**
 * Session ids' tree on host: the tracked steps of the plans those ids own
 * (those not nested under another step of the same plan), each with the
 * tracked steps whose parent it is, whatever plan they are in; then the
 * sub-agents (subs: the session's, as the side bar rows them) that work no
 * tracked step in it, each with its own plan's top tracked steps.
 */
export function sessionTree(host: string, ids: Set<string>, plans: Plan[], subs: (Pick<NavSession, "s" | "short" | "title" | "activity" | "at"> & { l?: { title?: string } })[] = []): TreeItem[] {
  const here = plans.filter((p) => p.host === host);
  const subAt = new Map(subs.filter((x) => x.at).map((x) => [x.s.id, x.at!]));
  const subTitles = subs.map((x) => ({ id: x.s.id, title: x.l?.title }));
  const under = new Map<string, { p: Plan; t: TrackedStep }[]>();
  for (const p of here) for (const t of p.tracked) if (t.parent) under.set(t.parent, [...(under.get(t.parent) ?? []), { p, t }]);
  const seen = new Set<string>();
  const workers = new Set<string>();
  const stepItem = (p: Plan, t: TrackedStep): TreeItem | undefined => {
    const key = ref(p.session, t.step);
    if (seen.has(key)) return undefined; // a cycle, or reached twice: once
    seen.add(key);
    // Who works it (plans.ts stepWorker): a step whose sub-agent ended names it by its title, not the plan's session.
    const worker = t.worker ? stepWorker(p, p.steps?.find((x) => x.id === t.step) ?? { id: t.step, title: t.title }, subTitles) : undefined;
    if (worker) workers.add(worker);
    const it: TreeItem = { key, kind: "step", host, title: threeWords(t.title), full: t.title, status: t.status, plan: p.session, step: t.step, children: [] };
    if (t.move) it.move = t.move;
    if (worker) it.worker = worker;
    if (worker && subAt.has(worker)) it.at = subAt.get(worker);
    if (t.was) it.was = t.was;
    if (t.retargeted) it.retargeted = shortTarget(t.retargeted.from);
    it.children = distinctTitles((under.get(key) ?? []).map((c) => stepItem(c.p, c.t)).filter((x): x is TreeItem => !!x));
    return it;
  };
  const top = (p: Plan) => p.tracked.filter((t) => !t.parent || !t.parent.startsWith(p.session + "#"));
  const out: TreeItem[] = [];
  for (const p of here) if (ids.has(p.session)) for (const t of top(p)) {
    const it = stepItem(p, t);
    if (it) out.push(it);
  }
  for (const s of subs) {
    if (workers.has(s.s.id)) continue; // the step it works stands for it
    const name = s.short || s.title;
    const it: TreeItem = { key: "agent:" + s.s.id, kind: "agent", host, title: threeWords(name), full: name, worker: s.s.id, activity: s.activity, state: stateOfActivity(s.activity), children: [] };
    if (s.activity === "scheduled") it.why = "scheduled";
    if (s.at) it.at = s.at;
    const own = here.find((p) => p.session === s.s.id);
    if (own) it.children = distinctTitles(own.tracked.filter((t) => !t.parent).map((t) => stepItem(own, t)).filter((x): x is TreeItem => !!x));
    out.push(it);
  }
  return distinctTitles(out);
}

/** Every item in a tree, nested ones too: the session row's quiet count. */
export function treeCount(items: TreeItem[]): number {
  return items.reduce((n, it) => n + 1 + treeCount(it.children), 0);
}

/** A step's ask in the listing (plans.ts stepAskOf), by its plan's owner id and its id. */
const findStepAsk = (host: string, plan: string, step: string) => stepAskOf({ host, session: plan }, { id: step });

/**
 * Where an item's click goes: a step whose move is the person's, its ask
 * (plans.ts stepAskOf, the plan view's rule: by step, across the listed
 * open and closed asks of the plan's tree), else its place in its plan,
 * which says why no ask shows; another step, the chat of whoever works it,
 * else its place in its plan. find: the ask lookup (the listing's).
 */
export type TreeOpen = { ask: string } | { agent: string } | { plan: string; step: string };
export function treeOpens(it: TreeItem, find: (host: string, plan: string, step: string) => PlanAsk | undefined = findStepAsk): TreeOpen | undefined {
  if (it.move === "you" && it.plan && it.step && it.status !== "done" && it.status !== "dropped") {
    const a = find(it.host, it.plan, it.step);
    return a ? { ask: a.id } : { plan: it.plan, step: it.step };
  }
  if (it.worker) return { agent: it.worker };
  if (it.plan && it.step) return { plan: it.plan, step: it.step };
  return undefined;
}

/** An item's icon in the session icons' legend (SessRows.tsx StatusIcon): a sub-agent's by its state. */
export function stepActivity(it: Pick<TreeItem, "status" | "move" | "activity" | "kind" | "state">): Activity | "dropped" {
  if (it.kind !== "step") return it.state ? stateIcons[it.state] : (it.activity ?? "your-turn");
  if (it.status === "done") return "done";
  if (it.status === "dropped") return "your-turn";
  if (it.move === "you") return "waiting";
  if (it.move === "scheduled") return "scheduled";
  if (it.status === "doing") return "plan-working";
  return "your-turn";
}

const moveWords: Partial<Record<Move, string>> = { you: "you", someone: "someone", checking: "checking", scheduled: "scheduled" };

/**
 * The quiet word at a step's right: whose move it is, when it is not the
 * agent's and the step is open. A "you" step whose ask waits on a session
 * (owner first) names that session instead (Carl 2026-12-30): its ask by
 * the plan view's lookup (plans.ts stepAskOf); find: that lookup.
 */
export function moveWord(it: Pick<TreeItem, "status" | "move" | "host" | "plan" | "step">, find: (host: string, plan: string, step: string) => PlanAsk | undefined = findStepAsk): string {
  if (!it.move || it.status === "done" || it.status === "dropped") return "";
  if (it.move === "you" && it.plan && it.step) {
    const a = find(it.host, it.plan, it.step);
    if (a?.to && !a.status) return a.toName || a.to;
  }
  return moveWords[it.move] ?? "";
}

const LIVE: ReadonlySet<Activity | "dropped"> = new Set<Activity | "dropped">(["waiting", "working", "plan-working"]);

/** An item that shows in its tree: it needs the person or works (its icon says so), or an item under it does. */
export function isLive(it: TreeItem): boolean {
  return LIVE.has(stepActivity(it)) || it.children.some(isLive);
}

/**
 * A tree level split for the side bar (Carl 2026-12-28; docs/dun-acp.md
 * "A tree folds its finished items"): shown, its live items in order;
 * folded, the rest, last update first (an item with no time after those
 * with one, later in the tree first).
 */
export function splitTree(items: TreeItem[]): { shown: TreeItem[]; folded: TreeItem[] } {
  const shown: TreeItem[] = [];
  const rest: { it: TreeItem; i: number }[] = [];
  items.forEach((it, i) => (isLive(it) ? shown.push(it) : rest.push({ it, i })));
  rest.sort((a, b) => (b.it.at ?? -1) - (a.it.at ?? -1) || b.i - a.i);
  return { shown, folded: rest.map((r) => r.it) };
}
