// The side bar's three tiers (docs/product.md principle 12, "Pinned,
// active, recent"; Carl 2026-12-26): every row is Pinned, Active or
// Recent. Active is every row that needs the person plus the latest
// others not yet cleared, Active's count of them (10 by default, a
// setting); Recent is the rest, newest first, all of them. Pinned is the
// favorites (model.ts), so it is not here.
//
// A row holds its place in Active (the place it took on arriving, newest
// first then), and a state change changes its mark, not its place. A row
// the person uses (opens, sends in, answers) comes back to Active as the
// newest. While the side bar is in use (under the pointer, or touched in
// the last REST_MS) nothing leaves Active and nothing leaves Recent but a
// row that needs the person or that the person used: a cleared row does
// not jump under the person's finger. It moves once the bar is at rest
// (useInUse below) or out of view (the bar is drawn again from rest).

import { useEffect, useRef, useState, useSyncExternalStore } from "react";

export type Tier = "active" | "recent";

/** The sections with a Recent of their own (Pinned has none): Needs you, Working, Waiting on others. */
export type RecentSection = "needs" | "working" | "waiting";

export const RECENT_SECTIONS: readonly RecentSection[] = ["needs", "working", "waiting"];

/** A section's name, as its heading says it. */
export const sectionName: Record<RecentSection, string> = { needs: "Needs you", working: "Working", waiting: "Waiting on others" };

/** Active's sort: last seen (the default) or last activity. */
export type Sort = "seen" | "activity";

/** How place() sorts Active: by sort; seen is when the person last looked at a row (seen.ts seenAt), none: never here. */
export interface Order {
  sort?: Sort;
  seen?: (key: string) => number | undefined;
}

/** What placing a row needs to know of it. */
export interface TierRow {
  key: string;
  needs: boolean; // it needs the person: Active, whatever the count
  cleared: boolean; // done, answered or closed: Recent, unless used since
  time: number; // its last update (ms); Infinity for one just started
}

const desc = (a: number, b: number) => (a === b ? 0 : b > a ? 1 : -1);

/**
 * Where each row is, held for the page's life (a reload starts newest
 * first again). place() is called on each draw; touch() is the person's
 * use of a row.
 */
export class Tiers {
  private tier = new Map<string, Tier>();
  private rank = new Map<string, number>();
  private top = 0;
  private bottom = 0;
  private shown = new Map<string, number>(); // Recent's order: each row's time when the bar was last at rest
  private used = new Map<string, number>(); // the person's last use of each row (ms)
  private fresh = new Set<string>(); // used since the last place(): moves even while the bar is in use
  private clearedAt = new Map<string, number>(); // when each row was first seen cleared
  private since = new Map<string, number>(); // each row's time when the bar first had it: last seen's, for a row not seen here
  private sorted: Sort | undefined; // the sort Active was last put in
  private left = new Map<string, RecentSection>(); // the section each row was last seen in: its Recent (leftOf)

  /** The person used row key (opened it, sent in it, answered it): back to Active, as the newest. */
  touch(key: string, at = Date.now()) {
    this.used.set(key, Math.max(at, this.used.get(key) ?? -Infinity));
    this.fresh.add(key);
    emit();
  }

  /** Forgets every row's place (tests). */
  reset() {
    for (const m of [this.tier, this.rank, this.shown, this.used, this.clearedAt, this.since, this.left]) m.clear();
    this.fresh.clear();
    this.sorted = undefined;
    this.top = this.bottom = 0;
  }

  /** Row key shows in section s on the bar now (grouped.ts): the Recent it goes to when it leaves. */
  saw(key: string, s: RecentSection) {
    this.left.set(key, s);
  }

  /**
   * The Recent row key is in (docs/product.md principle 12, "Pinned,
   * active, recent"): the section it was last seen in on the bar (a
   * pinned row: its state's, grouped.ts). One first seen in Recent (a
   * reload, a row first seen cleared) takes its state then: waits on
   * another, Waiting on others; else Working. It stays there until the
   * row shows in another section.
   */
  leftOf(key: string, waits: boolean): RecentSection {
    let s = this.left.get(key);
    if (!s) this.left.set(key, (s = waits ? "waiting" : "working"));
    return s;
  }

  /**
   * rows placed: Active in its sort (o), held while the bar is in use;
   * Recent newest first. count is Active's count beyond what needs the
   * person; inUse holds every row where it is but those that need the
   * person and those just used.
   */
  place<T extends TierRow>(rows: T[], count: number, inUse: boolean, now = Date.now(), o: Order = {}): { active: T[]; recent: T[] } {
    const used = (r: T) => this.used.get(r.key) ?? -Infinity;
    const time = (r: T) => Math.max(r.time, used(r));
    // Newest first; of two as new (two just started), the one used last.
    const newer = (a: T, b: T) => desc(time(a), time(b)) || desc(used(a), used(b));
    for (const r of rows) {
      if (!this.since.has(r.key)) this.since.set(r.key, Math.min(now, r.time)); // one just started: now

      if (!r.cleared) this.clearedAt.delete(r.key);
      else if (!this.clearedAt.has(r.key)) this.clearedAt.set(r.key, now);
    }
    // Used after it was cleared (a closed one opened again): not cleared for the side bar.
    const cleared = (r: T) => r.cleared && !((this.used.get(r.key) ?? -Infinity) >= this.clearedAt.get(r.key)!);
    const want = new Map<string, Tier>();
    const open = rows.filter((r) => !r.needs && !cleared(r)).sort(newer);
    const latest = new Set(open.slice(0, Math.max(0, count)).map((r) => r.key));
    for (const r of rows) want.set(r.key, r.needs || latest.has(r.key) ? "active" : "recent");
    const came: T[] = []; // new to the bar, or used: Active's top
    const back: T[] = []; // from Recent by the count or by need: Active's end
    for (const r of rows) {
      const was = this.tier.get(r.key);
      const t = inUse && was && !r.needs && !this.fresh.has(r.key) ? was : want.get(r.key)!;
      if (t === "active" && was !== "active") (was === undefined || this.fresh.has(r.key) ? came : back).push(r);
      if (t === "recent") this.rank.delete(r.key);
      this.tier.set(r.key, t);
    }
    // Arrivals take the top, newest first among them, then hold their rank; one back from Recent the end.
    came.sort(newer);
    came.forEach((r, i) => this.rank.set(r.key, this.top - came.length + i));
    this.top -= came.length;
    back.sort(newer);
    back.forEach((r, i) => this.rank.set(r.key, this.bottom + 1 + i));
    this.bottom += back.length;
    // At rest, or a new sort picked: Active in its sort. Last seen: the
    // person's last look or use, else the row's time when it came (so it
    // does not move as it works); last activity: its last update or use.
    const sort = o.sort ?? "seen";
    if (!inUse || sort !== this.sorted) {
      const seenKey = (r: T) => Math.max(o.seen?.(r.key) ?? -Infinity, this.since.get(r.key)!, used(r));
      const key = sort === "activity" ? time : seenKey;
      const act = rows.filter((r) => this.tier.get(r.key) === "active").sort((a, b) => desc(key(a), key(b)) || newer(a, b));
      act.forEach((r, i) => this.rank.set(r.key, i));
      this.top = 0;
      this.bottom = act.length - 1;
      this.sorted = sort;
    }
    for (const r of rows) if (!inUse || !this.shown.has(r.key) || this.fresh.has(r.key)) this.shown.set(r.key, time(r));
    this.fresh.clear();
    const active = rows.filter((r) => this.tier.get(r.key) === "active").sort((a, b) => this.rank.get(a.key)! - this.rank.get(b.key)!);
    const recent = rows.filter((r) => this.tier.get(r.key) === "recent").sort((a, b) => desc(this.shown.get(a.key)!, this.shown.get(b.key)!));
    return { active, recent };
  }
}

/** The side bar's tiers, for the page's life. */
export const tiers = new Tiers();

const subs = new Set<() => void>();
let version = 0;
function emit() {
  version++;
  for (const f of subs) f();
}
const subscribe = (f: () => void) => {
  subs.add(f);
  return () => subs.delete(f);
};

/** Draws again when the person uses a row (tiers.touch). */
export function useTouches(): number {
  return useSyncExternalStore(subscribe, () => version, () => version);
}

/** The person used row key: tiers.touch. */
export const touch = (key: string, at?: number) => tiers.touch(key, at);

// ---- Active's count: a setting, kept in this browser (as snippet.ts).

export const ACTIVE_KEY = "dun-acp.navActive";
export const ACTIVE_DEFAULT = 10;
export const ACTIVE_MAX = 99;

/** Active's count: what this browser keeps, else 10. */
export function activeCount(): number {
  try {
    const v = typeof localStorage !== "undefined" ? localStorage.getItem(ACTIVE_KEY) : null;
    const n = v === null ? NaN : Number(v);
    return Number.isInteger(n) && n >= 0 && n <= ACTIVE_MAX ? n : ACTIVE_DEFAULT;
  } catch {
    return ACTIVE_DEFAULT; // a sandboxed frame
  }
}

export function setActiveCount(n: number) {
  try {
    if (!Number.isInteger(n) || n < 0 || n > ACTIVE_MAX || n === ACTIVE_DEFAULT) localStorage.removeItem(ACTIVE_KEY);
    else localStorage.setItem(ACTIVE_KEY, String(n));
  } catch {
    /* private mode: not kept */
  }
  emit();
}

export function useActiveCount(): number {
  return useSyncExternalStore(subscribe, activeCount, () => ACTIVE_DEFAULT);
}

// ---- Active's sort: a setting, kept in this browser; last seen by default.

export const SORT_KEY = "dun-acp.navSort";

/** Active's sort: what this browser keeps, else last seen. */
export function activeSort(): Sort {
  try {
    return typeof localStorage !== "undefined" && localStorage.getItem(SORT_KEY) === "activity" ? "activity" : "seen";
  } catch {
    return "seen"; // a sandboxed frame
  }
}

export function setActiveSort(s: Sort) {
  try {
    if (s === "activity") localStorage.setItem(SORT_KEY, s);
    else localStorage.removeItem(SORT_KEY);
  } catch {
    /* private mode: not kept */
  }
  emit();
}

export function useActiveSort(): Sort {
  return useSyncExternalStore(subscribe, activeSort, () => "seen" as Sort);
}

// ---- In use or at rest.

/** How long after the pointer leaves (or a touch ends) the side bar is at rest. */
export const REST_MS = 10_000;

export interface InUse {
  inUse: boolean;
  onPointerEnter: () => void;
  onPointerDown: () => void;
  onPointerLeave: () => void;
}

// The places one in use holds, shared: the side bar and a Recent window
// (RecentWin.tsx) read and place the same rows, so either one in use
// holds both.
const usedBy = new Set<object>();
const useSubs = new Set<() => void>();
const emitUse = () => {
  for (const f of useSubs) f();
};
const anyInUse = () => usedBy.size > 0;

/**
 * Whether the side bar is in use: it, or a Recent window, under the
 * pointer, or left (a touch ended) less than REST_MS ago. Drawn fresh (the
 * drawer opened, the rail shown) it is at rest; a hidden page is at rest
 * at once. The handlers go on the body of the part that uses it.
 */
export function useInUse(ms = REST_MS): InUse {
  const [mine, setInUse] = useState(false);
  const [token] = useState(() => ({}));
  const shared = useSyncExternalStore(
    (f) => {
      useSubs.add(f);
      return () => useSubs.delete(f);
    },
    anyInUse,
    () => false,
  );
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const stop = () => {
    if (timer.current !== undefined) clearTimeout(timer.current);
    timer.current = undefined;
  };
  useEffect(() => {
    if (mine) usedBy.add(token);
    else usedBy.delete(token);
    emitUse();
  }, [mine, token]);
  useEffect(() => {
    const hidden = () => {
      if (document.visibilityState === "hidden") {
        stop();
        setInUse(false);
      }
    };
    document.addEventListener("visibilitychange", hidden);
    return () => {
      document.removeEventListener("visibilitychange", hidden);
      stop();
      usedBy.delete(token);
      emitUse();
    };
  }, [token]);
  const enter = () => {
    stop();
    setInUse(true);
  };
  return {
    inUse: mine || shared,
    onPointerEnter: enter,
    onPointerDown: enter,
    onPointerLeave: () => {
      stop();
      timer.current = setTimeout(() => {
        timer.current = undefined;
        setInUse(false);
      }, ms);
    },
  };
}
