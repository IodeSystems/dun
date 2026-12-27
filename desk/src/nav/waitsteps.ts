// A tracked step that waits on the person with no ask on it, in Needs you
// (docs/product.md principle 12; docs/notes/desk-asks.md "Phase h, as
// built"; Carl 2026-12-27: anything waiting on the person belongs in Needs
// you). The source is dund's /plans (plans/plans.ts usePlans): each open
// plan's tracked steps whose move is the person's (plansvc.StepMove "you":
// blocked on the person, or blocked with no one named). A step with an ask
// open on it is left out: its ask is in Needs you already, as its
// session's row or a queue row. Nothing here reads the host's model, so it
// holds with no AskView anywhere. Pure, so it is tested; SideNav calls it
// through askSafe.

import { folderName, sessionKey } from "../hosts";
import type { AskStepItem, Plan, PlanAsk } from "../plans/plans";

/** One step waiting on the person: its plan (its owner's dund id) and step, its title, and the row it belongs to (its plan's session). */
export interface StepWait {
  key: string; // host, plan and step
  host: string;
  plan: string;
  step: string;
  title: string;
  goal: string;
  folder: string;
  skey: string; // its plan's session's row key (hosts.ts sessionKey)
}

/** Every open tracked step whose move is the person's and that has no ask, in the plans' order. */
export function stepsOnYou(plans: Plan[], asks: PlanAsk[] = [], askSteps: AskStepItem[] = []): StepWait[] {
  const asked = new Set<string>();
  const mark = (host: string, plan: string | undefined, step: string | undefined) => plan && step && asked.add(host + "\n" + plan + "#" + step);
  for (const a of asks) {
    mark(a.host, a.session, a.step);
    mark(a.host, a.plan, a.step);
    mark(a.host, a.owner?.plan, a.owner?.parentStep);
  }
  for (const s of askSteps) mark(s.host, s.plan, s.step);
  const out: StepWait[] = [];
  for (const p of plans) {
    if (p.finished) continue;
    for (const t of p.tracked) {
      if (t.move !== "you" || t.status === "done" || t.status === "dropped") continue;
      const key = p.host + "\n" + p.session + "#" + t.step;
      if (asked.has(key) || p.steps.find((s) => s.id === t.step)?.ask) continue;
      out.push({ key, host: p.host, plan: p.session, step: t.step, title: t.title, goal: p.goal, folder: folderName(p.cwd) || p.name || "", skey: sessionKey(p.host, p.agent, p.sessionId) });
    }
  }
  return out;
}

/** The words for a row's steps: "step 3 waits on you", "2 steps wait on you". */
export function stepsWord(ss: Pick<StepWait, "step">[]): string {
  return ss.length === 1 ? `step ${ss[0].step} waits on you` : `${ss.length} steps wait on you`;
}
