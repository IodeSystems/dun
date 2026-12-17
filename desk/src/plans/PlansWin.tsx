// The Plans window (plans.ts; docs/dun-acp.md "Plans and asks in the
// desk"; Carl's mockup "Desk: plans and asks"): the Asks inbox, everything
// waiting on the person across the plans, each answered in place; the
// Outbox, what would go out as the person, by destination; or one plan:
// its steps with their marks (a step being worked opens whoever works it),
// its owner and originator, its open asks. Signals only: no boxes, nothing
// opens by itself; the primary action on the right. On a phone the inbox
// and the Outbox are compact rows, each opening its ask full screen in
// place of the list (Back returns).

import { Fragment, useRef, useState } from "react";
import { folderName, sessionKey } from "../hosts";
import * as store from "../store";
import { DocumentPane } from "../artifact/DocumentPane";
import { askCopy, askHead, kindWords } from "./askcopy";
import { OutboxDoc } from "./OutboxDoc";
import { AllDun } from "./AllDun";
import { AskAnswerBar } from "./AskAnswerBar";
import { AskFullView } from "./AskFullView";
import { useLiving, watchOf } from "./living";
import { PlanArtifacts, StepWatch } from "./Living";
import { asksOf, isOutbox, MARK_GLYPH, markOf, outboxGroups, planName, runText, spendText, stateOf, usePlans, xLabel, xWaiting, type Plan, type PlanAsk, type PlanSession } from "./plans";
import "./plans.css";

/** Opens a plan's session: the desk's window when it holds it, else a session/load of it on its host. */
export function openPlanSession(host: string, s: PlanSession, how: "new" | "tab" = "new") {
  const key = sessionKey(host, s.agent, s.sessionId);
  if (store.get().sessions[key]) store.reopenSession(key, how);
  else store.resumeSession(host, s.agent, s.sessionId, s.cwd, how);
}

export function PlansWin({ view }: { view: store.PlansView }) {
  const st = store.useStore((s) => s);
  const { plans, asks } = usePlans(st);
  if (view === "asks") return <AsksInbox asks={asks.filter((a) => !isOutbox(a))} plans={plans} phone={st.phone} />;
  if (view === "outbox") return <OutboxList asks={asks} phone={st.phone} />;
  if ("ask" in view) return <AskFullView host={view.host} id={view.ask} />;
  const p = plans.find((x) => x.host === view.host && x.session === view.session);
  if (!p) return <div className="pane plansWin muted">This plan is done, or its host has not said yet.</div>;
  return <PlanView p={p} asks={asksOf(asks, p)} />;
}

function AsksInbox({ asks, plans, phone }: { asks: PlanAsk[]; plans: Plan[]; phone: boolean }) {
  return (
    <div className="pane plansWin" aria-label="Asks">
      {asks.length > 0 && <h2 className="plHead">Waiting on you</h2>}
      {asks.length === 0 ? (
        <AllDun line={plans.length ? "Nothing needs you right now: the plans carry on." : "Nothing needs you right now."} />
      ) : phone ? (
        <ul className="plRows">
          {asks.map((a) => (
            <AskRow key={a.host + "\n" + a.id} a={a} />
          ))}
        </ul>
      ) : (
        asks.map((a) => <AskCard key={a.host + "\n" + a.id} a={a} />)
      )}
    </div>
  );
}

/** One ask as a phone's row: its question, its kind and its plan; a tap opens it full screen. */
export function AskRow({ a }: { a: PlanAsk }) {
  return (
    <li>
      <button type="button" className="plRow" onClick={() => store.openAskFull(a.host, a.id)}>
        <span className="plRowQ">{a.question || a.stepTitle}</span>
        <span className="plRowM">
          {kindWords(a)} · {a.goal || folderName(a.cwd)}
        </span>
      </button>
    </li>
  );
}

/** The Outbox: the items newest first, grouped by where they would go. */
function OutboxList({ asks, phone }: { asks: PlanAsk[]; phone: boolean }) {
  const groups = outboxGroups(asks);
  return (
    <div className="pane plansWin" aria-label="Outbox">
      {groups.length > 0 && <h2 className="plHead">Outbox</h2>}
      {groups.length === 0 ? (
        <AllDun line="Nothing waits to go out as you." />
      ) : (
        groups.map((g) => (
          <section key={g.to} className="obGroup" aria-label={"To " + g.to}>
            <h3 className="plSub">To {g.to}</h3>
            {phone ? (
              <ul className="plRows">
                {g.items.map((a) => (
                  <AskRow key={a.host + "\n" + a.id} a={a} />
                ))}
              </ul>
            ) : (
              g.items.map((a) => <OutboxCard key={a.host + "\n" + a.id} a={a} />)
            )}
          </section>
        ))
      )}
    </div>
  );
}

/** One outbox item, reviewed in place: what it answers, the draft's link or the editable text, why; Reject and Discuss on the left, Approve and send on the right. */
export function OutboxCard({ a }: { a: PlanAsk }) {
  const [said, setSaid] = useState("");
  const saveRef = useRef<(() => Promise<void>) | undefined>(undefined);
  const head = askHead(a);
  return (
    <section className={"plAsk" + (said ? " done" : "")} aria-label={head}>
      <button type="button" className="plAskHead" onClick={() => store.openAskFull(a.host, a.id)} title="Open it full screen">
        {head}
      </button>
      {!said && <OutboxDoc a={a} saveRef={saveRef} />}
      <AskAnswerBar a={a} onSent={setSaid} onDiscuss={a.noFork ? undefined : () => store.openAskFull(a.host, a.id)} beforeApprove={() => saveRef.current?.() ?? Promise.resolve()} />
    </section>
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

function PlanView({ p, asks }: { p: Plan; asks: PlanAsk[] }) {
  const n = planName(p);
  const run = runText(p);
  const live = useLiving(p.host, p.session);
  const items = live.items ?? [];
  return (
    <div className="pane plansWin" aria-label={"Plan " + p.goal}>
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
              className={"plStep " + m + (go ? " go" : "")}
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
 * Whom a step's row opens: a step being worked, its worker's session (the
 * owner's; a sub-agent of the owner's engine, "child N", is in the owner's
 * session, which the desk shows whole: it has no view of one sub-agent).
 * Nothing for the rest (a need on another plan's step is its own link).
 */
export function stepOpens(p: Plan, s: { status: string; owner?: string }): { open: () => void; tip: string } | undefined {
  if (s.status !== "doing") return undefined;
  const child = s.owner?.startsWith("child ") ? s.owner.slice(6) : "";
  return {
    open: () => openPlanSession(p.host, p, store.get().phone ? "tab" : "new"),
    tip: child ? `sub-agent ${child} works it, in the owner's session: open it` : "the owner works it: open its session",
  };
}

/** One ask, answered in place; its header opens it full screen, with the discussion beside it. */
export function AskCard({ a }: { a: PlanAsk }) {
  const [pick, setPick] = useState<number | undefined>();
  const [said, setSaid] = useState("");
  const head = askHead(a);
  const copy = askCopy(a);
  return (
    <section className={"plAsk" + (said ? " done" : "")} aria-label={head}>
      <button type="button" className="plAskHead" onClick={() => store.openAskFull(a.host, a.id)} title={a.noFork ? "Open it full screen. " + a.noFork : "Open it full screen, with a discussion beside it"}>
        {head}
      </button>
      {!said && (
        <>
          <p className="plQ">{a.question}</p>
          {copy && <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={a.kind === "choose" ? setPick : undefined} />}
        </>
      )}
      <AskAnswerBar a={a} pick={pick} onSent={setSaid} />
    </section>
  );
}


/** Above an originator's composer: one quiet line when plans it spawned wait on the person; one ask opens full screen, more the Asks. */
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
      <button type="button" className="plOriginBtn" onClick={() => (count === 1 ? store.openAskFull(asks[0].host, asks[0].id) : store.openAsks())} title={count === 1 ? "Open it full screen" : "Open the Asks: what your plans wait on you for"}>
        <span className="plOriginN">{count}</span> {count === 1 ? "ask" : "asks"} from your plans
      </button>
    </div>
  );
}
