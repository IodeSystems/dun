// The overview's models (docs/dun-acp.md "Plans and asks in the desk"):
// owned items (asks and outbox items, oldest first) and waiting-on-someone
// (steps blocked by a person or team, grouped by who, each naming what
// frees it). Nothing expands until opened.

import type { Plan } from "../plans/plans";
import { isOutbox, onPerson, type PlanAsk } from "../plans/plans";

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