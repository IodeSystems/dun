// The Plans window (plans.ts; docs/dun-acp.md "Plans and asks in the
// desk"; Carl's mockup "Desk: plans and asks"): the queue (what waits on
// the person, one at a time), one ask in full, Your asks and one of them,
// or one plan: its steps with their marks (a step being worked opens
// whoever works it), its owner and originator, its open asks. Every ask
// is the one card (AskCard.tsx). Its list of what waits on the person and
// the Tasks view went (docs/notes/desk-asks.md phase h): the side bar's
// Needs you rows are that list, the sessions' trees the tasks. Signals
// only: no boxes, nothing opens by itself; the primary action on the right.

import { Fragment, useEffect, useRef } from "react";
import { folderName } from "../hosts";
import * as store from "../store";
import { AskCard, openAsker } from "./AskCard";
import { QueueView } from "./QueueView";
import { AskFullView } from "./AskFullView";
import { useLiving, watchOf } from "./living";
import { PlanArtifacts, StepWatch } from "./Living";
import { useModels } from "../model/store";
import { planInModel } from "../model/asks";
import { askMissing, asksOf, plansNow, refreshPlans, MARK_GLYPH, markOf, planName, runText, spendText, stateOf, usePlans, stepWorker, xLabel, xWaiting, type Plan, type PlanAsk, type PlanSession, type PlanStep } from "./plans";
import "./plans.css";
import { YourAsksView } from "../yourasks/YourAsksView";
import { AskItemView } from "../yourasks/AskItemView";

/** Opens a plan's session: the desk's window when it holds it, else a session/load of it on its host. */
export const openPlanSession = openAsker;

export function PlansWin({ view }: { view: store.PlansView }) {
  const st = store.useStore((s) => s);
  const { plans, asks, elsewhere, finished } = usePlans(st);
  const models = useModels(st.hosts.filter((h) => h.reachable).map((h) => h.name));
  if ("queue" in view) return <QueueView at={view.queue || undefined} of={view.of} after={view.after} />;
  // Keyed by the ask: a view's state (what was said, the pick, the draft) is one ask's, never the next one's (Carl 2026-12-29).
  if ("ask" in view) return <AskFullView key={view.host + "\n" + view.ask} host={view.host} id={view.ask} />;
  if ("yours" in view) return <YourAsksView view={view.yours} of={view.of} kept={view.kept} />;
  if ("yourAsk" in view) return <AskItemView key={view.host + "\n" + view.yourAsk} host={view.host} id={view.yourAsk} back={view.back} />;
  const p = planAt(plans, finished, view.host, view.session) ?? planInModel(view.host, models[view.host], view.session);
  if (!p) return <div className="pane plansWin muted">{noPlan(view.host, !!st.hosts.find((h) => h.name === view.host)?.reachable)}</div>;
  return <PlanView p={p} asks={asksOf(asks, p)} elsewhere={asksOf(elsewhere, p)} pool={[...asks, ...elsewhere]} at={view.step} />;
}

/** Session's plan on host from GET /plans: an open one, else a finished one (served apart). */
const planAt = (open: Plan[], finished: Plan[], host: string, session: string) =>
  [...open, ...finished].find((x) => x.host === host && x.session === session);

/** Why a step marked "you" shows no ask: its host still reading, or none names it. */
function noStepAsk(host: string, reachable: boolean): string {
  switch (askMissing(host, reachable)) {
    case "reading":
      return `Its ask is not listed yet: ${host} is reading`;
    case "slow":
      return `Its ask is not listed: ${host} is slow to answer`;
    case "unread":
      return `Its ask is not listed: ${host} has not answered`;
    default:
      return "Its ask is not listed: no ask names this step";
  }
}

/** Why there is no plan to show: the host's word, never a guess between two (Carl 2026-12-28). */
function noPlan(host: string, reachable: boolean): string {
  switch (askMissing(host, reachable)) {
    case "gone":
      return `${host} no longer lists this plan.`;
    case "unread":
      return `${host} has not answered.`;
    case "reading":
      return `Reading ${host}'s plans…`;
    case "slow":
      return `${host} is slow to answer; this plan is not in what it last said.`;
  }
}

/** A session's name beside its folder: none when it is the host's own stamp ("greet:034445", a folder and a time), which says nothing a person reads (desk-artifacts' first round). */
export function ownName(s: Pick<PlanSession, "cwd" | "name">): string {
  const f = folderName(s.cwd);
  if (!s.name || s.name === f || /^[^:]*:\d{4,}$/.test(s.name) && s.name.startsWith(f + ":")) return "";
  return s.name;
}

function SessionLink({ host, s, label }: { host: string; s: PlanSession; label?: string }) {
  const name = label ?? [folderName(s.cwd), ownName(s)].filter(Boolean).join(" · ");
  return (
    <button type="button" className="plLink" onClick={() => openPlanSession(host, s)} title={`Open ${name || s.sessionId}`}>
      {name || s.sessionId}
    </button>
  );
}

/** One plan: at, a step to show (a tracked step nobody works, from the side bar): scrolled to and marked. */
/** A plan: its steps, artifacts, the asks waiting on you, then its asks waiting on a session (owner first: each card says on whom). */
function PlanView({ p, asks, elsewhere = [], pool = [...asks, ...elsewhere], at }: { p: Plan; asks: PlanAsk[]; elsewhere?: PlanAsk[]; /** Every open ask listed, the steps' asks looked up in (stepAskOf). */ pool?: PlanAsk[]; at?: string }) {
  const hosts = store.useStore((st) => st.hosts);
  const n = planName(p);
  const run = runText(p);
  const live = useLiving(p.host, p.session);
  const items = live.items ?? [];
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!at) return;
    const el = [...(box.current?.querySelectorAll<HTMLElement>(".plStep") ?? [])].find((e) => e.dataset.step === at);
    el?.scrollIntoView?.({ block: "nearest" });
  }, [at, p.session]);
  return (
    <div className="pane plansWin" aria-label={"Plan " + p.goal} ref={box}>
      <h2 className="plHead">{p.finished ? `This plan is done: ${p.goal || "(no goal line)"}` : p.goal || "(no goal line)"}</h2>
      <p className="plMeta">
        {n.folder} · {p.closed} of {p.total} steps · owner <SessionLink host={p.host} s={p} /> · from{" "}
        {p.spawnedBy === "you" ? "you" : p.origin ? <SessionLink host={p.host} s={p.origin} /> : p.spawnedBy ? "a session gone" : "its own session"}
        {run && <span title={spendText(p) || undefined}> · {run}</span>}
      </p>
      <ol className="plSteps" aria-label="Steps">
        {p.steps.map((s) => {
          const m = markOf(s);
          const x = m === "todo" || (m === "other" && s.blockedBy?.startsWith('"')) ? xWaiting(s) : undefined;
          const w = watchOf(items, s.id);
          const go = stepOpens(p, s, pool);
          const sa = m === "you" ? stepAskOf(p, s, pool) : undefined;
          const missing = m === "you" && !sa && at === s.id ? noStepAsk(p.host, !!hosts.find((h) => h.name === p.host)?.reachable) : undefined;
          const tip = [go?.tip, s.reason, s.readyWhen && "ready when " + s.readyWhen].filter(Boolean).join(" · ") || undefined;
          return (
            <Fragment key={s.id}>
            <li
              className={"plStep " + m + (go ? " go" : "") + (at === s.id ? " here" : "")}
              data-step={s.id}
              aria-current={at === s.id ? "step" : undefined}
              title={tip}
              role={go ? "link" : undefined}
              tabIndex={go ? 0 : undefined}
              onClick={go ? (e) => !(e.target as HTMLElement).closest("button") && go.open() : undefined}
              onKeyDown={go ? (e) => e.key === "Enter" && go.open() : undefined}
            >
              <span className="plMark" aria-label={m}>
                {MARK_GLYPH[m]}
              </span>
              <span className="plId">{s.id}</span>
              <span className="plTitle">{s.title}</span>
              <span className="plState">
                {x ? (
                  <>
                    {x.state === "lost" ? "lost " : "waiting on "}
                    <button type="button" className="plLink" onClick={() => store.openPlan(p.host, x.plan)} title={x.stepTitle ? `${xLabel(x)}: ${x.stepTitle}` : xLabel(x)}>
                      {xLabel(x)}
                    </button>
                  </>
                ) : sa?.to && !sa.status ? (
                  `waiting on ${sa.toName || sa.to}` // owner first: its ask waits on a session, not the person
                ) : (
                  stateOf(s, p.steps)
                )}
              </span>
            </li>
            {missing && <li className="plSaid">{missing}</li>}
            {w && <StepWatch p={p} it={w} again={live.again} />}
            </Fragment>
          );
        })}
      </ol>
      <PlanArtifacts p={p} items={items} again={live.again} />
      {asks.length > 0 && (
        <>
          <h3 className="plSub">Waiting on you</h3>
          {asks.map((a) => (
            <AskCard key={a.id} a={a} />
          ))}
        </>
      )}
      {elsewhere.length > 0 && (
        <>
          <h3 className="plSub">Waiting on others</h3>
          {elsewhere.map((a) => (
            <AskCard key={a.id} a={a} />
          ))}
        </>
      )}
    </div>
  );
}

/** Whether session id is plan p's or in its tree: a sub-agent ("<p>.<n>"), or a session it spawned. */
const inTree = (p: Pick<Plan, "session">, a: Pick<PlanAsk, "session" | "spawnedBy">) => a.session === p.session || a.session.startsWith(p.session + ".") || a.spawnedBy === p.session;

/**
 * The ask on plan p's step s (s.id): an open one first (waiting on the
 * person, or on a session: owner first), else a closed one; the plan's own
 * session first, then any session in its tree. open: the listed open asks
 * (asks and elsewhere), closed: the closed ones.
 */
export function stepAskOf(p: Pick<Plan, "host" | "session">, s: { id?: string }, open: PlanAsk[], closed: PlanAsk[] = plansNow().closed): PlanAsk | undefined {
  if (!s.id) return undefined;
  const on = (l: PlanAsk[], own: boolean) => l.findLast((a) => a.host === p.host && a.step === s.id && (own ? a.session === p.session : inTree(p, a)));
  const opened = open.filter((a) => !a.status);
  return on(opened, true) ?? on(opened, false) ?? on(closed, true) ?? on(closed, false);
}

/**
 * Whom a step's row opens: a step whose ask waits on the person, that ask
 * in full (its Approve, Reject and Withdraw; Carl 2026-12-28: "I am unable
 * to click on things and address them"); a step a sub-agent or another
 * session works or worked (plans.ts stepWorker: "child N", the tracked
 * worker, the sub-agent titled for it once "child N" is cleared), that
 * session's own tab (store.openAgent; Carl 2026-12-28: a sub-agent opens as
 * its own tab, not its parent's); a step being worked by the plan's own
 * session, that session. A step marked "you" always opens something
 * (Carl 2026-12-30: a "waiting on you" row did nothing): its ask, found by
 * step across the open and closed asks of the plan's tree (stepAskOf),
 * else the step's place in the plan, which says why no ask shows
 * (noStepAsk). Nothing for the rest (a need on another plan's step is its
 * own link). asks: the open asks listed (the person's and the ones waiting
 * on a session). subs: the session's sub-agents (store.subAgentsOf).
 */
export function stepOpens(
  p: Plan,
  s: Partial<PlanStep> & { status: PlanStep["status"] },
  asks: PlanAsk[] = [],
  subs = store.subAgentsOf(p.host, p.session),
): { open: () => void; tip: string } | undefined {
  const how = () => (store.get().phone ? "tab" : "new");
  const you = markOf(s as PlanStep) === "you"; // markOf reads status, ask, blockedBy and owner only
  const ask = s.id ? stepAskOf(p, s, asks, you ? undefined : []) : undefined;
  if (ask && !ask.status) return { open: () => store.openAskFull(p.host, ask.id), tip: ask.to ? `waits on ${ask.toName || ask.to}: open it` : "waits on you: open it to answer" };
  if (you) {
    if (ask) return { open: () => store.openAskFull(p.host, ask.id), tip: "you were asked: open it to see the answer" };
    return {
      open: () => {
        void refreshPlans(p.host, true);
        store.openPlans({ host: p.host, session: p.session, step: s.id }, how());
      },
      tip: "its ask is not listed: open the step",
    };
  }
  const w = stepWorker(p, s, subs);
  // A step whose ask closed, worked by no one else: that ask, its answer and what happened after (docs/asks.md "Closed asks").
  const was = s.id && s.status !== "doing" ? plansNow().closed.findLast((a) => a.host === p.host && a.session === p.session && a.step === s.id) : undefined;
  if (was && w === p.session) return { open: () => store.openAskFull(p.host, was.id), tip: "you were asked: open it to see the answer" };
  const ran = s.status === "doing" || s.status === "done" || s.status === "dropped";
  if (w !== p.session && ran) {
    const n = w.startsWith(p.session + ".") ? w.slice(p.session.length + 1) : "";
    const who = n ? `sub-agent ${n}` : "its owner";
    return { open: () => void store.openAgent(p.host, w, how()), tip: `${who} ${s.status === "doing" ? "works" : "worked"} it: open its session` };
  }
  if (s.status !== "doing") return undefined;
  return {
    open: () => openPlanSession(p.host, p, how()),
    tip: "the owner works it: open its session",
  };
}

