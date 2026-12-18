// The overview's owned-items model (docs/dun-acp.md "Plans and asks in the
// desk"): the asks and outbox items across every plan and host, oldest
// first, as the overview's first list. Each item names its step and its
// task (the plan's goal), in one line. Nothing expands until opened.

import type { PlanAsk } from "../plans/plans";
import { isOutbox } from "../plans/plans";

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