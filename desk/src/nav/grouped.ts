// The side bar grouped by responsibility (docs/product.md principle 12,
// "Grouped by responsibility, the folder as context" and "Pinned, active,
// recent"; Carl 2026-12-26: "We want to group by responsibility then by
// context, right? So I don't have super headers per context folder."):
// Needs you, Pinned, Working, Waiting on others, each of Needs you,
// Working and Waiting on others with its own Recent (Carl 2026-12-27:
// "recent isn't global"; tiers.ts Tiers.leftOf); the folder is on each row (rowstate.ts), not a header. Pure, from the side bar's
// own model (model.ts navModel, tiered), so it is tested. What needs the
// person beyond a session waiting on it, what is cleared beyond a done or
// closed session, and what waits on another are the ask layer's and
// dund's, given here as keys (askrows.ts, askwait.ts, plans' waitingOn,
// computed through askSafe; a tracked step that waits on the person with
// no ask, waitsteps.ts, from dund's /plans): with the layer absent or
// throwing every session is still a row, Needs you its waiting ones.
//
// Working and Waiting on others are Active (tiers.ts), split by whose move
// it is, one count for both. A row's place holds: it changes section only
// when its state does (it comes to need the person, starts or stops
// waiting on another, is cleared), never on a turn's activity, and while
// the bar is in use it keeps its side of Working and Waiting (SplitHold).
// A row is in one section, but a pinned one that needs the person is in
// Pinned and in Needs you.

import { tiered, type NavModel, type NavSession, type TierOpts } from "./model";
import { Tiers, type RecentSection } from "./tiers";

export { RECENT_SECTIONS, sectionName, type RecentSection } from "./tiers";

export interface Grouped {
  needs: NavSession[]; // each session that needs the person, in the order first seen; a pinned one also in Pinned
  pinned: NavSession[]; // the person's favorites, in their order, whatever their state
  working: NavSession[]; // Active's rows that are dun's move, in Active's order
  waiting: NavSession[]; // Active's rows that wait on another session, ask or step, in Active's order
  recent: NavSession[]; // the rest, newest first: every row of recentOf's, once
  recentOf: Record<RecentSection, NavSession[]>; // recent split by the section each row left (Tiers.leftOf), each newest first
}



type Held = { key: string; at?: number };
const newest = (a: Held, b: Held) => (b.at ?? Infinity) - (a.at ?? Infinity) || 0;

/**
 * Where each row sits, held: a row seen for the first time takes the top
 * (a batch seen together, newest first), and keeps its rank after, so a
 * state change or a turn's activity never moves it.
 */
export class HeldOrder {
  private rank = new Map<string, number>();
  private top = 0;
  order<T extends Held>(ns: T[]): T[] {
    const fresh = ns.filter((n) => !this.rank.has(n.key)).sort(newest);
    fresh.forEach((n, i) => this.rank.set(n.key, this.top - fresh.length + i));
    this.top -= fresh.length;
    const r = (n: Held) => this.rank.get(n.key) ?? 0;
    return [...ns].sort((a, b) => r(a) - r(b));
  }
}

/** The side bar's held order of Needs you, for the page's life (a reload starts it newest first again). */
export const heldOrder = new HeldOrder();

/** The held order of Needs you's rows for steps no session row holds (waitsteps.ts), for the page's life. */
export const stepHeld = new HeldOrder();

/**
 * Each Active row's side, Working or Waiting on others, held while the bar
 * is in use: a row keeps the side it had until the bar rests, as
 * tiers.ts holds Active.
 */
export class SplitHold {
  private side = new Map<string, boolean>();
  waits(key: string, now: boolean, inUse: boolean): boolean {
    const was = this.side.get(key);
    const w = inUse && was !== undefined ? was : now;
    this.side.set(key, w);
    return w;
  }
  reset() {
    this.side.clear();
  }
}

/** The side bar's split, for the page's life. */
export const splitHold = new SplitHold();

export interface GroupOpts extends Omit<TierOpts, "needs"> {
  held?: HeldOrder;
  split?: SplitHold;
}

/**
 * m grouped: needs are the keys of the rows the ask layer says need the
 * person (a session waiting on the person needs it whatever the layer
 * says); waits, the keys of those that wait on another (the ask layer's
 * wait, dund's plan); o the tiers' (model.ts tiered).
 */
export function groupedNav(m: NavModel, needs: ReadonlySet<string>, waits: ReadonlySet<string> = new Set(), o: GroupOpts = {}): Grouped {
  const { held = heldOrder, split = splitHold, ...to } = o;
  const place = to.tiers ?? new Tiers(); // where each row is, and which Recent (Tiers.saw)
  const seen = new Set<string>();
  const every = m.every.filter((n) => !seen.has(n.key) && !!seen.add(n.key));
  const { active, recent } = tiered(m, { ...to, tiers: place, needs });
  const need = (n: NavSession) => n.activity === "waiting" || needs.has(n.key);
  const working: NavSession[] = [];
  const waiting: NavSession[] = [];
  for (const n of active) {
    if (need(n)) continue; // in Needs you
    (split.waits(n.key, waits.has(n.key), !!to.inUse) ? waiting : working).push(n);
  }
  const needRows = held.order(every.filter(need));
  // Which Recent each row is in: the section it shows in now is the one it last left from.
  for (const n of m.favorites) place.saw(n.key, need(n) ? "needs" : waits.has(n.key) ? "waiting" : "working");
  for (const n of working) place.saw(n.key, "working");
  for (const n of waiting) place.saw(n.key, "waiting");
  for (const n of needRows) place.saw(n.key, "needs");
  const recentOf: Record<RecentSection, NavSession[]> = { needs: [], working: [], waiting: [] };
  for (const n of recent) recentOf[place.leftOf(n.key, waits.has(n.key))].push(n);
  return {
    needs: needRows,
    pinned: m.favorites,
    working,
    waiting,
    recent,
    recentOf,
  };
}
