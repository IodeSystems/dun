// The overview's models (docs/dun-acp.md "Plans and asks in the desk"):
// owned items (asks and outbox items, oldest first), waiting-on-someone
// (steps blocked by a person or team, grouped by who, each naming what
// frees it), and what is being checked (each plan's watches, and each open
// step's need on another plan's step that is not met yet). Nothing expands
// until opened.

import { stateWords, type LiveItem } from "../plans/living";
import type { Plan } from "../plans/plans";
import { isOutbox, onPerson, spendText, xLabel, xWaiting, type PlanAsk } from "../plans/plans";

/** One owned item: an ask or an outbox item, with its step and task named. */
export interface OwnedItem {
  /** The ask's host and id (the key). */
  host: string;
  id: string;
  /** The ask itself. */
  ask: PlanAsk;
  /** Whether this is an outbox item (has inReplyTo). */
  outbox: boolean;
  /** The step it names (its step title, or "" when the ask has no step). */
  step: string;
  /** The task it names (the plan's goal, or the ask's goal). */
  task: string;
  /** When it was asked (ms), for sorting; Infinity when unknown. */
  at: number;
}

/** One step blocked by someone, with what frees it. */
export interface WaitingItem {
  /** Who it waits on (the blockedBy name). */
  who: string;
  /** The step's title. */
  step: string;
  /** The plan's goal (the task). */
  task: string;
  /** What frees it (readyWhen), or "" when none named. */
  frees: string;
}

/** A group of waiting items under one person or team. */
export interface WaitingGroup {
  /** Who they wait on. */
  who: string;
  /** The items waiting on this person/team. */
  items: WaitingItem[];
}

/**
 * The owned items: asks and outbox items across every plan and host,
 * oldest first. Each item names its step and its task in one line.
 */
export function ownedItems(asks: PlanAsk[]): OwnedItem[] {
  return asks
    .map((a): OwnedItem => ({
      host: a.host,
      id: a.id,
      ask: a,
      outbox: isOutbox(a),
      step: a.stepTitle || "",
      task: a.goal || "",
      at: a.at ? Date.parse(a.at) || Infinity : Infinity,
    }))
    .sort((a, b) => a.at - b.at);
}

/**
 * Whether a blockedBy value identifies a person or team (the documented
 * `someone` kind: one word, not all capitals — docs/plan-format.md:170).
 * Mirrors plansvc.personName (internal/plansvc/mermaid.go:70-80): no internal
 * whitespace, case-insensitive step/child prefix, letters -._@ only, at least
 * one lowercase. Excludes step/child refs (plan work), on-person names
 * ("you", "me"), empty values, and all-caps strings (system names like "CI").
 */
function isSomeoneBlocked(by: string | undefined): boolean {
  if (!by) return false;
  const trimmed = by.trim();
  if (!trimmed) return false;
  // Mirror personName: no internal whitespace
  if (/\s/.test(trimmed)) return false;
  // Case-insensitive step/child prefix (not just /^step \d/)
  const lower = trimmed.toLowerCase();
  if (lower.startsWith("step") || lower.startsWith("child")) return false;
  if (onPerson(trimmed)) return false;
  // Only Unicode letters plus -._@ allowed (rejects digits, punctuation, etc.)
  if (!/^[\p{L}\-._@]+$/u.test(trimmed)) return false;
  // At least one lowercase letter (all caps = system name, not a person)
  if (!/[a-z]/.test(trimmed)) return false;
  return true;
}

/**
 * Steps blocked by a person or team, grouped by who they wait on.
 * A step qualifies when it is blocked on someone (docs/plan-format.md:170:
 * one word, not all capitals), not on a step ref, child ref, or system.
 * Each item names the step, the task (plan goal), and what frees it
 * (readyWhen, else reason — reason is required for [!] steps).
 */
export function waitingOnSomeone(plans: Plan[]): WaitingGroup[] {
  const groups = new Map<string, WaitingItem[]>();
  for (const p of plans) {
    for (const s of p.steps) {
      if (s.status !== "blocked") continue;
      if (s.ask) continue; // has an ask — belongs to "you"
      if (!isSomeoneBlocked(s.blockedBy)) continue;
      const who = s.blockedBy!.trim();
      const item: WaitingItem = {
        who,
        step: s.title,
        task: p.goal,
        frees: s.readyWhen || s.reason || "",
      };
      const list = groups.get(who) ?? [];
      list.push(item);
      groups.set(who, list);
    }
  }
  return [...groups.entries()].map(([who, items]) => ({ who, items }));
}

// ---- what is being checked

/** One thing being checked: a plan's watch, or a step's need on another plan's step. */
export interface CheckingItem {
  /** What is checked, in the line's words: the watched step, or the other task's step. */
  step: string;
  /** The task it is in: the plan's goal. */
  task: string;
  /** That step's state in words: "checked 3 min ago", "waiting", "lost". */
  state: string;
  /** A watch (dun's detector on a step), rather than a cross-plan need. */
  watch: boolean;
  /** The plan to open: the watched one for a watch, the other task's for a need. */
  host: string;
  session: string;
  /** The watch's key, to Check now with; "" for a need. */
  key: string;
  /** The detector's command, for the line's title; "" when it names none. */
  command: string;
}

/** The key a plan's living items are kept under: its host and its session. */
export const livingKey = (host: string, session: string) => host + "\n" + session;

/**
 * What is being checked, across every open plan: each plan's watches — a
 * step's (step-N) and the plan's own (watch-N) — and each open step's need
 * on another plan's step that is not met yet (xWaiting: a done or dropped
 * step needs nothing, and the first not-met need is the one being waited
 * on). One line each, naming the step it checks — the watched one, or the
 * other task's — and that step's state.
 */
export function checkingItems(plans: Plan[], living: Record<string, LiveItem[]>, now = Date.now()): CheckingItem[] {
  const out: CheckingItem[] = [];
  for (const p of plans) {
    for (const it of living[livingKey(p.host, p.session)] ?? []) {
      if (it.kind !== "watch") continue;
      const s = it.step ? p.steps.find((x) => x.id === it.step) : undefined;
      out.push({
        step: s?.title || (it.step ? "step " + it.step : "watch: " + (it.command || it.key)),
        task: p.goal,
        state: stateWords(it, now) || "not checked yet",
        watch: true,
        host: p.host,
        session: p.session,
        key: it.key,
        command: it.command ?? "",
      });
    }
    for (const st of p.steps) {
      const x = xWaiting(st);
      if (!x) continue;
      out.push({
        step: xLabel(x),
        task: p.goal,
        state: x.state,
        watch: false,
        host: p.host,
        session: x.plan,
        key: "",
        command: "",
      });
    }
  }
  return out;
}

// ---- agent work

/** One agent work line: a plan running, queued or paused at budget, with its spend against its cap. */
export interface AgentWorkItem {
  /** The plan's goal (the task it names). */
  task: string;
  /** The run state in words: "running", "queued", "paused at budget". */
  state: string;
  /** Spend against the cap: "$0.42 of $2", "" when none reported. */
  spend: string;
  /** Calls were made and none reported a cost: the budget cannot trip. */
  spendUnknown: boolean;
  /** The plan's host and session (to open the plan). */
  host: string;
  session: string;
}

/**
 * Agent work across every open plan: those running (an agent is working),
 * queued (waiting for a slot), or paused at budget. Each line names the
 * task, its spend against its cap. The person's own asks are not agent
 * work; the list is empty when no agent is in those states.
 */
export function agentWorkItems(plans: Plan[]): AgentWorkItem[] {
  const out: AgentWorkItem[] = [];
  for (const p of plans) {
    // Skip fully done plans (no agent work left)
    if (p.closed >= p.total) continue;
    // Skip stopped plans (the person stopped, not agent work)
    if (p.paused === "stopped") continue;

    const state = p.paused ? "paused at budget" : p.queued ? "queued" : "running";
    out.push({
      task: p.goal,
      state,
      spend: spendText(p),
      spendUnknown: !!p.spendUnknown && p.spend === undefined,
      host: p.host,
      session: p.session,
    });
  }
  return out;
}