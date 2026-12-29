// The side bar's rows, grouped (grouped.ts), as one hook: the side bar
// (SideNav.tsx) and a section's Recent window (RecentWin.tsx) both draw
// from it, so the window's rows are the ones its "Recent (N)" counts. It
// places the rows (tiers.ts) on each draw; the bar and the window share
// one in-use (useInUse), so neither moves a row the other holds. The ask
// layer's parts (askrows.ts, askwait.ts, waitsteps.ts) are each read
// through askSafe: without them every session is still a row.

import { useEffect, useMemo, useState } from "react";
import { useHostLoops, useLogged } from "../recent";
import * as store from "../store";
import { navModel, type NavSession } from "./model";
import { tiers, useActiveCount, useActiveSort, useTouches } from "./tiers";
import { seenAt, useSeen } from "./seen";
import { useFavorites } from "./favorites";
import { askSafe } from "../asklayer";
import { shortGoal, usePlans } from "../plans/plans";
import { PIN_SECTION, queueOf } from "../plans/waitqueue";
import { usePinned } from "../pinned";
import { groupedNav } from "./grouped";
import { stepsOnYou, type StepWait } from "./waitsteps";
import { askOfRow, asksByChat, rowAsk, type RowAsk } from "./askrows";
import { rowCtxs, stateWords } from "./rowstate";
import { askWait } from "../plans/askwait";
import { useModels } from "../model/store";
import { useChanges } from "../model/changes";
import { sessionKey } from "../hosts";
import type { RowShow } from "./SessRows";

/** Now, a second at a time while on: a running job's time. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

/** The bar's rows, grouped, and what each row shows; inUse is the shared in-use (tiers.ts useInUse). */
export function useBar(inUse: boolean) {
  const st = store.useStore((s) => s);
  const logged = useLogged(st);
  const loops = useHostLoops();
  const favs = useFavorites();
  const jobsOn = Object.values(st.sessions).some((s) => s.jobs?.some((j) => j.state === "running"));
  const now = useNow(jobsOn);
  const m = navModel(st, logged, favs, loops, now);
  // Pinned, active, recent (tiers.ts): Active's count and sort, the bar in
  // use or at rest (rows move only at rest), and when each was last seen.
  const count = useActiveCount();
  const sort = useActiveSort();
  useTouches();
  useSeen();
  const plans = usePlans(st); // every reachable host's open plans and asks (plans/plans.ts)
  // Needs you's own rows beyond the sessions' (Carl 2026-12-17: asks and
  // proposals are one list): each ask, proposal and ask step whose owner
  // stopped or ended, in the queue's order (plans/waitqueue.ts).
  const asksPins = usePinned(PIN_SECTION);
  // The ask parts are the ask layer's (asklayer.tsx): a throw in them leaves the sessions' rows, Needs you's waiting sessions among them.
  const queue = askSafe("side bar: Needs you", () => queueOf(plans.asks, plans.askSteps, [], asksPins.map((p) => p.key), plans.answered), []);
  const models = useModels(st.hosts.filter((h) => h.reachable).map((h) => h.name));
  const changes = useChanges(); // the person's changes not confirmed yet: on their rows (askrows.ts pending)
  const byChat = useMemo(() => askSafe("side bar: the rows' asks", () => asksByChat(models, changes), new Map()), [models, changes]);
  const rowAsks = new Map<string, RowAsk | undefined>();
  const askOf = (n: NavSession): RowAsk | undefined => {
    if (!rowAsks.has(n.key)) rowAsks.set(n.key, askSafe("side bar: a row's ask", () => rowAsk(n, askOfRow(byChat, n), queue, now), undefined));
    return rowAsks.get(n.key);
  };
  // What a row waits on, by key: its ask's wait (the deepest node it
  // started) while its own run is idle, else dund's plan's (waitingOn).
  const waitWord = new Map<string, string>();
  for (const n of m.every) {
    if (waitWord.has(n.key) || n.activity === "working" || n.activity === "plan-working") continue;
    const w =
      askSafe("side bar: what a row waits on", () => {
        const a = askOfRow(byChat, n);
        const aw = a ? askWait(a, [], byChat) : undefined;
        return aw?.on === "node" ? aw.name : undefined;
      }, undefined) ?? plans.plans.find((p) => !p.finished && p.waitingOn && sessionKey(p.host, p.agent, p.sessionId) === n.key)?.waitingOn;
    if (w) waitWord.set(n.key, shortGoal(w));
  }
  // Each tracked step that waits on the person with no ask (waitsteps.ts, dund's /plans), by its plan's session's row key.
  const stepWaits = askSafe("side bar: the steps that wait on you", () => stepsOnYou(plans.plans, [...plans.asks, ...plans.elsewhere], plans.askSteps), []);
  const stepsBy = new Map<string, StepWait[]>();
  for (const w of stepWaits) stepsBy.set(w.skey, [...(stepsBy.get(w.skey) ?? []), w]);
  const tierOpts = { count, tiers, inUse, sort, seen: seenAt, now: Date.now() };
  const gr = groupedNav(m, new Set([...m.every.filter((n) => askOf(n)?.needs).map((n) => n.key), ...stepsBy.keys()]), new Set(waitWord.keys()), { ...tierOpts, cleared: new Set(m.every.filter((n) => askOf(n)?.mark === "done").map((n) => n.key)) });
  const ctxs = rowCtxs(m.every, (h) => store.hostInfo(h)?.home);
  /** A row in Recent as it shows: its ask's mark, line and name, its state in words, its folder; no act (it needs no one). */
  const recentShow = (n: NavSession): RowShow => {
    const a = askOf(n);
    const pending = a?.pending ? { text: a.pending.text, failed: a.pending.failed } : undefined;
    return { mark: a?.mark, line: a?.line, name: a?.name, state: stateWords(n, a, waitWord.get(n.key), false, now), ctx: ctxs.get(n.key), on: false, pending };
  };
  /** The words a row shows beyond its own (the ask layer's, what it waits on, its host), for a search. */
  const lineOf = (n: NavSession) => [askOf(n)?.line, askOf(n)?.name, waitWord.get(n.key), ctxs.get(n.key)?.host].filter(Boolean).join("\n");
  return { st, logged, now, m, sort, plans, queue, asksPins, byChat, askOf, waitWord, stepWaits, stepsBy, gr, ctxs, recentShow, lineOf };
}
