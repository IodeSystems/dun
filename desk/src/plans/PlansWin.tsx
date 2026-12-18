// The Plans window (plans.ts; docs/dun-acp.md "Plans and asks in the
// desk"; Carl's mockup "Desk: plans and asks"): Waiting on you, everything
// a session cannot finish without the person, asks and proposals in one
// list (Carl 2026-12-17: both wait on you), oldest waiting first, each row
// "<session> asks: <question>" or "<session> proposes: <title>", a quiet
// filter to show only the one kind; or one plan: its steps with their
// marks (a step being worked opens whoever works it), its owner and
// originator, its open asks. Every ask is the one card (AskCard.tsx), the
// live ones (an agent's permission or form held open now) among them; a
// row opens its card below it on the desktop, and full screen on a phone in
// place of the list (Back returns; a live one opens its session). Signals
// only: no boxes, nothing opens by itself; the primary action on the right.

import { Fragment, useEffect, useRef, useState } from "react";
import { folderName } from "../hosts";
import * as store from "../store";
import { AllDun } from "./AllDun";
import { AskCard, openAsker } from "./AskCard";
import { QueueView } from "./QueueView";
import { AskFullView } from "./AskFullView";
import { useLiving, watchOf } from "./living";
import { PlanArtifacts, StepWatch } from "./Living";
import { asksOf, isProposal, MARK_GLYPH, markOf, planName, runText, spendText, stateOf, usePlans, xLabel, xWaiting, type Plan, type PlanAsk, type PlanSession } from "./plans";
import "./plans.css";
import { TasksView } from "./TasksView";

/** Opens a plan's session: the desk's window when it holds it, else a session/load of it on its host. */
export const openPlanSession = openAsker;

export function PlansWin({ view }: { view: store.PlansView }) {
  const st = store.useStore((s) => s);
  const { plans, asks } = usePlans(st);
  if (view === "asks" || view === "proposals") return <WaitingList asks={asks} phone={st.phone} only={view === "proposals" ? "proposals" : ""} />;
  if (view === "tasks") return <TasksView plans={plans} asks={asks} />;
  if ("queue" in view) return <QueueView at={view.queue || undefined} />;
  if ("ask" in view) return <AskFullView host={view.host} id={view.ask} />;
  const p = plans.find((x) => x.host === view.host && x.session === view.session);
  if (!p) return <div className="pane plansWin muted">This plan is done, or its host has not said yet.</div>;
  return <PlanView p={p} asks={asksOf(asks, p)} at={view.step} />;
}

/** Waiting on you shown whole, or only its asks or only its proposals. */
export type WaitFilter = "" | "asks" | "proposals";

/** A row's words: "<session> proposes: <title>", "<session> asks: <question>". */
export function waitLabel(a: PlanAsk): string {
  const who = folderName(a.cwd) || a.name || "A session";
  return isProposal(a) ? `${who} proposes: ${a.question || a.use || a.artifacts[0]?.label || ""}` : `${who} asks: ${a.question || a.stepTitle}`;
}

/** Waiting on you's order: the longest waiting first; one with no time last. */
export function oldestFirst(as: PlanAsk[]): PlanAsk[] {
  const t = (a: PlanAsk) => (a.at ? Date.parse(a.at) || Infinity : Infinity);
  return [...as].sort((a, b) => t(a) - t(b));
}

/** The kinds' filter: off by default, a pressed one shows only its kind, pressed again shows both. */
function WaitFilterBar({ f, set, asks, proposals }: { f: WaitFilter; set: (f: WaitFilter) => void; asks: number; proposals: number }) {
  const one = (k: Exclude<WaitFilter, "">, name: string, n: number) => (
    <button type="button" className="plFilterBtn" aria-pressed={f === k} onClick={() => set(f === k ? "" : k)} title={f === k ? "Show both" : `Show only the ${name.toLowerCase()}`}>
      {name} {n}
    </button>
  );
  return (
    <p className="plFilter" role="group" aria-label="Show only">
      {one("asks", "Asks", asks)}
      {one("proposals", "Proposals", proposals)}
    </p>
  );
}

function WaitingList({ asks, phone, only }: { asks: PlanAsk[]; phone: boolean; only: WaitFilter }) {
  const [f, setF] = useState<WaitFilter>(only);
  useEffect(() => setF(only), [only]); // store.openProposals turns an open one to the proposals
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const all = oldestFirst(asks);
  const proposals = all.filter(isProposal).length;
  const shown = f ? all.filter((a) => isProposal(a) === (f === "proposals")) : all;
  const key = (a: PlanAsk) => a.host + "\n" + a.id;
  const toggle = (k: string) => setOpen((o) => (o.has(k) ? new Set([...o].filter((x) => x !== k)) : new Set([...o, k])));
  return (
    <div className="pane plansWin" aria-label="Waiting on you">
      {all.length > 0 && <h2 className="plHead">Waiting on you</h2>}
      {all.length > 0 && <WaitFilterBar f={f} set={setF} asks={all.length - proposals} proposals={proposals} />}
      {all.length === 0 ? (
        <AllDun />
      ) : (
        <ul className="plRows plWait">
          {shown.map((a) =>
            phone ? (
              <AskRow key={key(a)} a={a} />
            ) : (
              <li key={key(a)}>
                <button type="button" className="plRow" aria-expanded={open.has(key(a))} onClick={() => toggle(key(a))}>
                  <span className="plRowQ">{waitLabel(a)}</span>
                  {(a.goal || a.step) && <span className="plRowM">{planStep(a)}</span>}
                </button>
                {open.has(key(a)) && <AskCard a={a} />}
              </li>
            ),
          )}
        </ul>
      )}
    </div>
  );
}

/** A row's plan and step: "Launch the beta site · step 5". */
export const planStep = (a: PlanAsk) => [a.goal, a.step && "step " + a.step].filter(Boolean).join(" · ");

/** One ask as a phone's row: who waits and on what, its plan; a tap opens it full screen (a live one, its session). */
export function AskRow({ a }: { a: PlanAsk }) {
  return (
    <li>
      <button type="button" className="plRow" onClick={() => (a.live ? openAsker(a.host, a, "tab") : store.openAskFull(a.host, a.id))}>
        <span className="plRowQ">{waitLabel(a)}</span>
        {(a.goal || a.step) && <span className="plRowM">{planStep(a)}</span>}
      </button>
    </li>
  );
}

function SessionLink({ host, s, label }: { host: string; s: PlanSession; label?: string }) {
  const name = label ?? [folderName(s.cwd), s.name && s.name !== folderName(s.cwd) ? s.name : ""].filter(Boolean).join(" · ");
  return (
    <button type="button" className="plLink" onClick={() => openPlanSession(host, s)} title={`Open ${name || s.sessionId}`}>
      {name || s.sessionId}
    </button>
  );
}

/** One plan: at, a step to show (a tracked step nobody works, from the side bar): scrolled to and marked. */
function PlanView({ p, asks, at }: { p: Plan; asks: PlanAsk[]; at?: string }) {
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
      <h2 className="plHead">{p.goal || "(no goal line)"}</h2>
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
          const go = stepOpens(p, s);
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
                ) : (
                  stateOf(s, p.steps)
                )}
              </span>
            </li>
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
    </div>
  );
}

/**
 * Whom a step's row opens: a step being worked, its worker's session: the
 * owner's, or a sub-agent's own, "child N" of the owner's engine, the
 * session "<owner>.<N>" (store.openAgent: the window every way to it
 * opens; docs/sessions.md "Sub-agents are sessions"). Nothing for the
 * rest (a need on another plan's step is its own link).
 */
export function stepOpens(p: Plan, s: { status: string; owner?: string }): { open: () => void; tip: string } | undefined {
  if (s.status !== "doing") return undefined;
  const child = s.owner?.startsWith("child ") ? s.owner.slice(6) : "";
  if (child)
    return {
      open: () => void store.openAgent(p.host, store.agentId(p.session, s.owner)),
      tip: `sub-agent ${child} works it: open its session`,
    };
  return {
    open: () => openPlanSession(p.host, p, store.get().phone ? "tab" : "new"),
    tip: "the owner works it: open its session",
  };
}

/** Above an originator's composer: one quiet line when plans it spawned wait on the person; one ask opens full screen, more Waiting on you. */
export function OriginAsks({ asks }: { asks: PlanAsk[] }) {
  const phone = store.useStore((s) => s.phone);
  const count = asks.length;
  if (count === 0) return null;
  // On a phone, a card each in the thread (Carl 2026-12-17: tasks and asks
  // are no tab there): a tap opens its artifact view.
  if (phone)
    return (
      <ul className="plOrigin plOriginCards" aria-label="Asks from your plans">
        {asks.map((a) => (
          <AskRow key={a.host + "\n" + a.id} a={a} />
        ))}
      </ul>
    );
  return (
    <div className="plOrigin">
      <button type="button" className="plOriginBtn" onClick={() => (count === 1 ? store.openAskFull(asks[0].host, asks[0].id) : store.openAsks())} title={count === 1 ? "Open it full screen" : "Open Waiting on you"}>
        <span className="plOriginN">{count}</span> {count === 1 ? "ask" : "asks"} from your plans
      </button>
    </div>
  );
}
