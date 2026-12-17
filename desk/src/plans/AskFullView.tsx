// An ask full screen (Carl 2026-12-16: "Opening up the ask, it's
// controlled document and chat with the forked session"): its working
// copy large beside the discussion with the ask's fork, a session the
// owner's plan forked to revise it; the step's context quiet under the
// document; the answer along the bottom. Opening it makes the fork, or
// reopens it (POST /plans/fork). The document follows the fork's
// revisions: /plans is read every LIVE_MS while it shows. An ask with no
// discussion (noFork: its owner is not dun) says why where the chat would be.

import { useEffect, useRef, useState } from "react";
import { ArtifactView } from "../artifact/ArtifactView";
import { ChatPane } from "../artifact/ChatPane";
import { DocumentPane } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { openFile } from "../editor/open";
import { Markdown } from "../markdown/Markdown";
import * as store from "../store";
import { AskAnswerBar } from "./AskAnswerBar";
import { askCopy, askHead } from "./askcopy";
import { filePath, forkAsk, MARK_GLYPH, markOf, refreshPlans, stateOf, stepOfAsk, usePlans, waitingOn, type Plan, type PlanAsk, type PlanStep } from "./plans";

/** How often the open view reads /plans again: the fork's revisions show at this pace. */
export const LIVE_MS = 3_000;

export function AskFullView({ host, id }: { host: string; id: string }) {
  const hosts = store.useStore((s) => s.hosts);
  const { plans, asks } = usePlans({ hosts });
  const live = asks.find((a) => a.host === host && a.id === id);
  const last = useRef<PlanAsk | undefined>(live);
  if (live) last.current = live;
  const a = last.current;
  const [pick, setPick] = useState<number | undefined>();
  const [said, setSaid] = useState("");
  const [skey, setSkey] = useState<string | undefined>();
  const [forkErr, setForkErr] = useState("");
  const forked = useRef(false);

  useEffect(() => {
    void refreshPlans(host, true);
    const t = setInterval(() => document.visibilityState === "visible" && void refreshPlans(host, true), LIVE_MS);
    return () => clearInterval(t);
  }, [host]);

  // The discussion: the ask's fork, made or reopened once per view.
  useEffect(() => {
    if (forked.current || !a || a.noFork) return;
    forked.current = true;
    const attach = (f: { agent: string; sessionId: string; cwd: string }) => setSkey(store.attachSession(host, f.agent, f.sessionId, f.cwd));
    if (a.fork) attach(a.fork);
    else
      forkAsk(host, id).then(attach, (e) => setForkErr(String(e.message || e)));
  }, [a, host, id]);

  if (!a) return <div className="pane plansWin muted">This ask is answered or cancelled.</div>;
  const closed = !!said || !live;
  const copy = askCopy(a);
  const { plan, step } = stepOfAsk(plans, a);
  const doc = copy ? (
    <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={a.kind === "choose" && !closed ? setPick : undefined} />
  ) : (
    <p className="plBigQ">{a.question}</p>
  );
  const bar = (
    <div className="plFullBar">
      <p className="plAskHead">{askHead(a)}</p>
      {copy && <p className="plQ">{a.question}</p>}
      {closed ? (
        <p className="plSaid" role="status">
          This ask is closed{said ? ": " + said : ""}. The discussion stays open.
        </p>
      ) : (
        <AskAnswerBar a={a} pick={pick} onSent={setSaid} />
      )}
    </div>
  );
  return (
    <ArtifactView
      label={askHead(a)}
      doc={doc}
      context={<AskContext a={a} plan={plan} step={step} />}
      chat={<ChatPane skey={skey} waiting={a.noFork || forkErr || "Opening the discussion…"} />}
      bar={bar}
    />
  );
}

/** The step's context, under the document: the goal, the step, its check, its body, what it needs and what waits on it, the owner's why, its files and report. */
function AskContext({ a, plan, step }: { a: PlanAsk; plan?: Plan; step?: PlanStep }) {
  const steps = plan?.steps ?? [];
  const needs = (step?.needs ?? []).map((n) => steps.find((s) => s.id === n) ?? ({ id: n, title: "", status: "todo", needs: [], files: [] } as PlanStep));
  const after = step ? waitingOn(steps, step.id) : [];
  const files = (step?.files ?? []).map((f) => ({ f, path: filePath(plan?.cwd ?? a.cwd, f) }));
  const line = (s: PlanStep) => (
    <li key={s.id}>
      <span className={"plMark " + markOf(s)}>{MARK_GLYPH[markOf(s)]}</span> {s.id} {s.title} <span className="plState">{stateOf(s, steps)}</span>
    </li>
  );
  return (
    <div className="plCtx">
      <p className="plCtxGoal">{a.goal || plan?.goal}</p>
      <p className="plCtxStep">
        Step {a.step}: {step?.title || a.stepTitle}
      </p>
      {step?.doneWhen && <p>Done when: {step.doneWhen}</p>}
      {a.why && (
        <div className="plCtxWhy">
          <p className="plCtxLabel">The owner's why</p>
          <Markdown text={a.why} cwd={a.cwd} host={a.host} />
        </div>
      )}
      {step?.body && (
        <div className="plCtxBody">
          <Markdown text={step.body} cwd={plan?.cwd ?? a.cwd} host={a.host} />
        </div>
      )}
      {needs.length > 0 && (
        <>
          <p className="plCtxLabel">Needs</p>
          <ul className="plCtxList">{needs.map(line)}</ul>
        </>
      )}
      {after.length > 0 && (
        <>
          <p className="plCtxLabel">Waiting on it</p>
          <ul className="plCtxList">{after.map(line)}</ul>
        </>
      )}
      {(files.length > 0 || step?.result) && (
        <p className="plCtxFiles">
          {files.map(({ f, path }) =>
            path ? (
              <button key={f} type="button" className="plLink" onClick={() => openFile(a.host, path)} title={path}>
                {f}
              </button>
            ) : (
              <span key={f}>{f}</span>
            ),
          )}
          {step?.result && (
            <button type="button" className="plLink" onClick={() => openFile(a.host, step.result!)} title={step.result}>
              report ({baseName(step.result)})
            </button>
          )}
        </p>
      )}
    </div>
  );
}
