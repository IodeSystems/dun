// The tracked work under each session in the side bar (Carl 2026-12-17,
// docs/modes-plan.md "Tracked work"; docs/notes/modes-plan-response.md):
// a session row's collapsible tree of its tracked steps (plans.ts
// TrackedStep) and its sub-agents, nested by each tracked step's parent
// ("<session>#<step>", plansvc.NestTracked: across plans too), a
// sub-agent's own tracked steps under it. And the Tasks heading's one
// summary: "N tasks running · M waiting on you". Pure, so it is tested;
// TreeRows.tsx draws it.

import { sessionKey } from "../hosts";
import type { Activity } from "../recent";
import { shortTarget, type Move, type Plan, type PlanAsk, type StepStatus, type TrackedStep } from "../plans/plans";
import type { NavModel, NavSession } from "./model";

/** One item of a session's tree: a tracked step, or a sub-agent that works none; in an ask's tree (asktree.ts) also a stream, a chat it started in a folder of its own. */
export interface TreeItem {
  key: string;
  kind: "step" | "agent" | "stream";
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
  /** A step's: the title its plan still has when its owner renamed it. */
  was?: string;
  /** A step's: its watch's command before the latest retarget, short (shortTarget). */
  retargeted?: string;
  /** An ask's tree (asktree.ts): the folder it runs in, by name, when not its parent's (a stream; a step's owner there), drawn before its title. */
  folder?: string;
  /** An ask's tree: a running step's clock (box.ts), its time against its box at its right. */
  box?: { started?: string; boxAt?: string };
  /** An ask's tree: more words for its tip and label: how a closed step ended, why, what it wrote. */
  about?: string[];
  children: TreeItem[];
}

/** A sub-agent session's id "<parent>.<n>": its parent's id; undefined for any other. */
export function subParent(id: string): string | undefined {
  return /^([^.#@]+)\.([1-9]\d*)$/.exec(id)?.[1];
}

/** A title cut to its first three words. */
export function threeWords(t: string): string {
  return t.trim().split(/\s+/).slice(0, 3).join(" ");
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
export function sessionTree(host: string, ids: Set<string>, plans: Plan[], subs: Pick<NavSession, "s" | "short" | "title" | "activity">[] = []): TreeItem[] {
  const here = plans.filter((p) => p.host === host);
  const under = new Map<string, { p: Plan; t: TrackedStep }[]>();
  for (const p of here) for (const t of p.tracked) if (t.parent) under.set(t.parent, [...(under.get(t.parent) ?? []), { p, t }]);
  const seen = new Set<string>();
  const workers = new Set<string>();
  const stepItem = (p: Plan, t: TrackedStep): TreeItem | undefined => {
    const key = ref(p.session, t.step);
    if (seen.has(key)) return undefined; // a cycle, or reached twice: once
    seen.add(key);
    if (t.worker) workers.add(t.worker);
    const it: TreeItem = { key, kind: "step", host, title: threeWords(t.title), full: t.title, status: t.status, plan: p.session, step: t.step, children: [] };
    if (t.move) it.move = t.move;
    if (t.worker) it.worker = t.worker;
    if (t.was) it.was = t.was;
    if (t.retargeted) it.retargeted = shortTarget(t.retargeted.from);
    it.children = (under.get(key) ?? []).map((c) => stepItem(c.p, c.t)).filter((x): x is TreeItem => !!x);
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
    const it: TreeItem = { key: "agent:" + s.s.id, kind: "agent", host, title: threeWords(name), full: name, worker: s.s.id, activity: s.activity, children: [] };
    const own = here.find((p) => p.session === s.s.id);
    if (own) it.children = own.tracked.filter((t) => !t.parent).map((t) => stepItem(own, t)).filter((x): x is TreeItem => !!x);
    out.push(it);
  }
  return out;
}

/** Every item in a tree, nested ones too: the session row's quiet count. */
export function treeCount(items: TreeItem[]): number {
  return items.reduce((n, it) => n + 1 + treeCount(it.children), 0);
}

/** Where a step item's click goes: the chat of whoever works it, else its place in its plan. */
export type TreeOpen = { agent: string } | { plan: string; step: string };
export function treeOpens(it: TreeItem): TreeOpen | undefined {
  if (it.worker) return { agent: it.worker };
  if (it.plan && it.step) return { plan: it.plan, step: it.step };
  return undefined;
}

/** A step's icon in the session icons' legend (SessRows.tsx StatusIcon). */
export function stepActivity(it: Pick<TreeItem, "status" | "move" | "activity" | "kind">): Activity {
  if (it.kind !== "step") return it.activity ?? "your-turn";
  if (it.status === "done") return "done";
  if (it.status === "dropped") return "your-turn";
  if (it.move === "you") return "waiting";
  if (it.move === "scheduled") return "scheduled";
  if (it.status === "doing") return "plan-working";
  return "your-turn";
}

const moveWords: Partial<Record<Move, string>> = { you: "you", someone: "someone", checking: "checking", scheduled: "scheduled" };

/** The quiet word at a step's right: whose move it is, when it is not the agent's and the step is open. */
export function moveWord(it: Pick<TreeItem, "status" | "move">): string {
  if (!it.move || it.status === "done" || it.status === "dropped") return "";
  return moveWords[it.move] ?? "";
}

// ---- the Tasks heading's summary

/** Whether a session is in a turn, has sub-agents or shells running. */
export function sessionBusy(n: Pick<NavSession, "activity" | "subagents" | "s">): boolean {
  return n.activity === "working" || n.activity === "plan-working" || n.subagents > 0 || !!n.s.jobs?.some((j) => j.state === "running");
}

/**
 * The summary's counts. Running: the plans whose owner is in a turn, has
 * sub-agents or shells running, or is queued (owner: the owner session as
 * the side bar rows it, by key; subs: its sub-agents). Waiting on you: the
 * open asks, and the tracked steps whose move is the person's that no ask
 * already counts.
 */
export function taskCounts(plans: Plan[], asks: PlanAsk[], owner: (p: Plan) => Pick<NavSession, "activity" | "subagents" | "s"> | undefined, subs: (p: Plan) => Pick<NavSession, "activity" | "subagents" | "s">[] = () => []): { running: number; waiting: number } {
  let running = 0;
  for (const p of plans) {
    const o = owner(p);
    if (p.queued || (o && sessionBusy(o)) || subs(p).some(sessionBusy)) running++;
  }
  const asked = new Set(asks.filter((a) => a.step).map((a) => a.host + "\n" + a.session + "#" + a.step));
  let waiting = asks.length;
  for (const p of plans) for (const t of p.tracked) if (t.move === "you" && !asked.has(p.host + "\n" + ref(p.session, t.step))) waiting++;
  return { running, waiting };
}

/**
 * The Tasks heading's line: how many tasks there are, then how many run
 * and wait on the person: "5 tasks · 2 running · 1 waiting on you", "5
 * tasks" when none runs. It never says "Nothing running" over a list of
 * tasks (Carl 2026-12-18: the side bar said it, then listed them).
 */
export function summaryText(c: { running: number; waiting: number; total?: number }): string {
  const total = Math.max(c.total ?? 0, c.running);
  const parts: string[] = [];
  if (total) parts.push(`${total} task${total === 1 ? "" : "s"}`);
  if (c.running) parts.push(`${c.running} running`);
  if (c.waiting) parts.push(`${c.waiting} waiting on you`);
  return parts.join(" · ") || "No tasks";
}

/** The summary's counts from the side bar's model: each plan's owner by its key, its sub-agents nested under it. */
export function tasksOf(m: Pick<NavModel, "every" | "subsOf">, plans: Plan[], asks: PlanAsk[]): { running: number; waiting: number; total: number } {
  const byKey = new Map(m.every.map((n) => [n.key, n]));
  const owner = (p: Plan) => byKey.get(sessionKey(p.host, p.agent, p.sessionId));
  const c = taskCounts(plans, asks, owner, (p) => {
    const o = owner(p);
    return o ? (m.subsOf[o.key] ?? []) : [];
  });
  return { ...c, total: plans.length };
}

/** A plan's tree, as its owner's row in the side bar has it (the Tasks view's). */
export function planTree(p: Plan, plans: Plan[], m: Pick<NavModel, "every" | "subsOf">): TreeItem[] {
  const o = m.every.find((n) => n.key === sessionKey(p.host, p.agent, p.sessionId));
  return sessionTree(p.host, o ? dundIds(o, plans) : new Set([p.session]), plans, o ? (m.subsOf[o.key] ?? []) : []);
}
