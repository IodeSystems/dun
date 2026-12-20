// The phone view's gutter rail (docs/mockups/plan-rail.html): one pip per
// live thing, the grip at the bottom. Pure, so the desk state decides the
// stack without React: Phone (or the rail component) passes the store's
// sessions and the plans snapshot (plans/plans.ts usePlansNow / plansNow)
// and paints what pipsOf returns, then the grip.
//
// A pip stands for exactly one live thing:
//   ask    — an ask in flight: a session's open ask (Session.ask, a
//            permission or an elicitation held open now), or a plan ask
//            awaiting the person (plans' asks). A live plan ask is the
//            same request as its session's open ask, so it is not counted
//            twice.
//   job    — a running background job (Session.jobs, state "running");
//            done, failed and stopped jobs are finished, not live.
//   verdict — a finished verdict: a plan ask the person has answered
//            (plans' answered, kept while its owner closes the step).
//   log    — a session whose conversation log holds items, parked behind
//            the one window the phone shows.
// The grip is not a pip: it is the bottom icon of the stack, always there
// (railStack appends it), so an empty pipsOf is a grip alone.

import { sessionKey } from "../hosts";
import type { PlanAsk } from "../plans/plans";
import { askTitle, type Session } from "../session";

export type RailAsk = Pick<PlanAsk, "host" | "id" | "agent" | "sessionId" | "cwd" | "question" | "live">;

export interface RailState {
  /** The store's sessions, by their key (store.State.sessions). */
  sessions: Record<string, Pick<Session, "key" | "host" | "cwd" | "title" | "items" | "jobs" | "ask" | "ended">>;
  /** Plan asks awaiting the person (plansNow().asks). */
  asks?: readonly RailAsk[];
  /** Plan asks the person has answered (plansNow().answered). */
  answered?: readonly RailAsk[];
}

export type Pip =
  | { kind: "ask"; key: string; host: string; sessionKey?: string; askId?: string; title: string }
  | { kind: "job"; key: string; host: string; sessionKey: string; jobId: number; title: string }
  | { kind: "verdict"; key: string; host: string; askId: string; title: string }
  | { kind: "log"; key: string; host: string; sessionKey: string; title: string }
  | { kind: "grip"; key: "grip" };

/** The content pips for a desk state, in rail order: asks, running jobs,
 *  finished verdicts, logs. The grip is not among them (see railStack). */
export function pipsOf(st: RailState): Pip[] {
  const sessions = Object.values(st.sessions);
  const openAskSessions = new Set(sessions.filter((s) => s.ask).map((s) => s.key));
  const pips: Pip[] = [];

  for (const s of sessions) {
    if (s.ask) pips.push({ kind: "ask", key: `ask:${s.key}`, host: s.host, sessionKey: s.key, title: askTitle(s.ask) });
  }
  // Answered wins over asks: plansNow() keeps an answered ask in both
  // lists (markAnswered takes it out of the queue at once, but the
  // host's ask list still holds it until the next read), and it is
  // one live thing — a finished verdict, not an ask in flight.
  const answeredKeys = new Set((st.answered ?? []).map((a) => `${a.host}/${a.id}`));
  const seenAsks = new Set<string>();
  for (const a of st.asks ?? []) {
    // A live plan ask is its session's open ask, already counted above.
    if (answeredKeys.has(`${a.host}/${a.id}`)) continue;
    if (a.live && openAskSessions.has(sessionKey(a.host, a.agent, a.sessionId))) continue;
    const k = `${a.host}/${a.id}`;
    if (seenAsks.has(k)) continue;
    seenAsks.add(k);
    pips.push({ kind: "ask", key: `ask:${k}`, host: a.host, askId: a.id, title: a.question || "The agent asks" });
  }

  for (const s of sessions) {
    for (const j of s.jobs ?? []) {
      if (j.state === "running") pips.push({ kind: "job", key: `job:${s.key}:${j.id}`, host: s.host, sessionKey: s.key, jobId: j.id, title: j.cmd });
    }
  }

  const seenVerdicts = new Set<string>();
  for (const a of st.answered ?? []) {
    const k = `${a.host}/${a.id}`;
    if (seenVerdicts.has(k)) continue;
    seenVerdicts.add(k);
    pips.push({ kind: "verdict", key: `verdict:${k}`, host: a.host, askId: a.id, title: a.question || "Answered" });
  }

  for (const s of sessions) {
    if (!s.ended && s.items.length > 0) pips.push({ kind: "log", key: `log:${s.key}`, host: s.host, sessionKey: s.key, title: s.title ?? s.cwd ?? s.key });
  }
  return pips;
}

/** The whole stack: the content pips, with the grip last. Empty of live
 *  things, this is the grip alone. */
export function railStack(st: RailState): Pip[] {
  return [...pipsOf(st), { kind: "grip", key: "grip" }];
}
