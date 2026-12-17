// An ask full screen (Carl 2026-12-16: "Opening up the ask, it's
// controlled document and chat with the forked session"): its working
// copy large beside the discussion with the ask's fork, a session the
// owner's plan forked to revise it; the step's context quiet under the
// document; the answer along the bottom. The fork is made only when the
// person asks to discuss (Discuss, the phone's Chat tab or its first
// message; POST /plans/fork): opening an ask makes no session. One it
// already has is shown at once. The document follows the fork's
// revisions: /plans is read every LIVE_MS while it shows. An ask with no
// discussion (noFork: its owner is not dun) says why where the chat would be.
//
// On a phone (Carl 2026-12-17): the Artifact and Chat tabs
// (ArtifactView); a tap on a passage quotes it into the one composer; Send
// goes to the discussion with the quote, its anchor (file, revision,
// lines) in the message's _meta "dun/anchor", and turns to Chat. The
// quoted passages keep a quiet marker, outdated once a revision changes them.

import { useCallback, useEffect, useRef, useState } from "react";
import { ArtifactView, type ArtifactTab } from "../artifact/ArtifactView";
import { ChatPane } from "../artifact/ChatPane";
import { DocumentPane, linesOf, type Passage } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { openFile } from "../editor/open";
import { Markdown } from "../markdown/Markdown";
import * as store from "../store";
import { AskAnswerBar } from "./AskAnswerBar";
import { askCopy, askHead } from "./askcopy";
import { OutboxDoc } from "./OutboxDoc";
import { filePath, forkAsk, isOutbox, MARK_GLYPH, markOf, refreshPlans, stateOf, stepOfAsk, usePlans, waitingOn, type Plan, type PlanAsk, type PlanStep } from "./plans";

/** How often the open view reads /plans again: the fork's revisions show at this pace. */
export const LIVE_MS = 3_000;

/** A passage quoted into an ask's discussion: where it was, and its words then. */
export interface Anchor {
  file: string;
  rev: number;
  from: number;
  to: number;
  quote: string;
}

// The passages quoted, by host and ask, for this page's life.
const anchors = new Map<string, Anchor[]>();
export const resetAnchorsForTest = () => anchors.clear();

/** The message a quote sends: the passage as a quote, then the words; the anchor in the block's _meta. */
export function quoteBlock(text: string, a?: Anchor): any {
  const quoted = a ? a.quote.split("\n").map((l) => "> " + l).join("\n") + "\n\n" : "";
  const b: any = { type: "text", text: quoted + text.trim() };
  if (a) b._meta = { "dun/anchor": { file: a.file, rev: a.rev, lines: [a.from, a.to] } };
  return b;
}

export function AskFullView({ host, id }: { host: string; id: string }) {
  const hosts = store.useStore((s) => s.hosts);
  const phone = store.useStore((s) => s.phone);
  const { plans, asks } = usePlans({ hosts });
  const live = asks.find((a) => a.host === host && a.id === id);
  const last = useRef<PlanAsk | undefined>(live);
  if (live) last.current = live;
  const a = last.current;
  const [pick, setPick] = useState<number | undefined>();
  const [said, setSaid] = useState("");
  const [skey, setSkey] = useState<string | undefined>();
  const [forkErr, setForkErr] = useState("");
  const [tab, setTab] = useState<ArtifactTab>("artifact");
  const [draft, setDraft] = useState("");
  const [quote, setQuote] = useState<Passage | undefined>();
  const [pending, setPending] = useState<any | null>(null);
  const [, redraw] = useState(0);
  const held = store.useStore((s) => (skey ? !!s.sessions[skey] : false));
  const forked = useRef(false);
  const [asked, setAsked] = useState(false);
  const saveRef = useRef<(() => Promise<void>) | undefined>(undefined);

  useEffect(() => {
    void refreshPlans(host, true);
    const t = setInterval(() => document.visibilityState === "visible" && void refreshPlans(host, true), LIVE_MS);
    return () => clearInterval(t);
  }, [host]);

  // The discussion: the ask's fork, made (or reopened) only when asked for.
  const discuss = useCallback(() => {
    const x = last.current;
    if (forked.current || !x || x.noFork) return;
    forked.current = true;
    setAsked(true);
    const attach = (f: { agent: string; sessionId: string; cwd: string }) => setSkey(store.attachSession(host, f.agent, f.sessionId, f.cwd));
    if (x.fork) attach(x.fork);
    else forkAsk(host, id).then(attach, (e) => setForkErr(String(e.message || e)));
  }, [host, id]);
  // One the ask has already is shown beside it at once: no session is made.
  useEffect(() => {
    if (!phone && a?.fork) discuss();
  }, [phone, a?.fork, discuss]);
  // A message written before the fork was there goes once it is.
  useEffect(() => {
    if (pending && skey && held) {
      store.send(skey, "", [pending]);
      setPending(null);
    }
  }, [pending, skey, held]);

  if (!a) return <div className="pane plansWin muted">This ask is answered or cancelled.</div>;
  const closed = !!said || !live;
  const copy = askCopy(a);
  const { plan, step } = stepOfAsk(plans, a);
  const akey = a.host + "\n" + a.id;
  const file = a.doc ?? (isOutbox(a) ? "outbox:" + a.id : "");
  const marks =
    copy && copy.kind !== "images"
      ? (anchors.get(akey) ?? []).map((k) => ({ from: k.from, to: k.to, outdated: k.rev !== copy.rev && linesOf(copy.text, k.from, k.to) !== k.quote }))
      : undefined;
  const onQuote = phone && copy && copy.kind !== "images" ? (p: Passage) => setQuote(p) : undefined;
  const openTab = (t: ArtifactTab) => {
    setTab(t);
    if (t === "chat") discuss();
  };
  const submit = () => {
    if (!draft.trim() || a.noFork) return;
    const anchor = quote && copy && copy.kind !== "images" ? { file, rev: copy.rev, from: quote.from, to: quote.to, quote: quote.text } : undefined;
    if (anchor) anchors.set(akey, [...(anchors.get(akey) ?? []), anchor]);
    const block = quoteBlock(draft, anchor);
    if (skey && held) store.send(skey, "", [block]);
    else setPending(block);
    discuss();
    setDraft("");
    setQuote(undefined);
    setTab("chat");
    (document.activeElement as HTMLElement | null)?.blur?.(); // the keyboard goes
    redraw((n) => n + 1);
  };
  const doc = isOutbox(a) ? (
    <>
      <p className="plBigQ">{a.question}</p>
      <OutboxDoc a={a} saveRef={saveRef} onQuote={onQuote} marks={marks} />
    </>
  ) : copy ? (
    <>
      {phone && <p className="plBigQ">{a.question}</p>}
      <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={a.kind === "choose" && !closed ? setPick : undefined} onQuote={onQuote} marks={marks} />
    </>
  ) : (
    <p className="plBigQ">{a.question}</p>
  );
  const bar = (
    <div className="plFullBar">
      {!phone && <p className="plAskHead">{askHead(a)}</p>}
      {!phone && copy && !isOutbox(a) && <p className="plQ">{a.question}</p>}
      {closed ? (
        <p className="plSaid" role="status">
          This ask is closed{said ? ": " + said : ""}. The discussion stays open.
        </p>
      ) : (
        <AskAnswerBar a={a} pick={pick} onSent={setSaid} onDiscuss={a.noFork ? undefined : () => (phone ? openTab("chat") : discuss())} beforeApprove={() => saveRef.current?.() ?? Promise.resolve()} />
      )}
    </div>
  );
  const composer = phone ? (
    <form
      className="artCompose"
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      {quote && (
        <p className="artQuote">
          <span className="artQuoteText">› “{quote.text.split("\n")[0]}”</span>
          <button type="button" className="artQuoteX" aria-label="Drop the quote" onClick={() => setQuote(undefined)}>
            ×
          </button>
        </p>
      )}
      <div className="artComposeRow">
        <label className="sr" htmlFor={"aq-" + a.id}>
          {quote ? "Reply about this passage" : "Message the discussion"}
        </label>
        <textarea
          id={"aq-" + a.id}
          rows={1}
          value={draft}
          disabled={!!a.noFork}
          placeholder={a.noFork ? "No discussion here" : quote ? "Reply about this passage…" : "Talk it over…"}
          onChange={(e) => setDraft(e.target.value)}
        />
        <button type="submit" className="artSend" aria-label="Send to the discussion" disabled={!draft.trim() || !!a.noFork}>
          ↑
        </button>
      </div>
    </form>
  ) : undefined;
  return (
    <ArtifactView
      label={askHead(a)}
      doc={doc}
      context={<AskContext a={a} plan={plan} step={step} />}
      chat={
        <ChatPane
          skey={skey}
          bare={phone}
          waiting={a.noFork || forkErr || "Opening the discussion…"}
          onStart={!phone && !a.noFork && !asked && !forkErr ? discuss : undefined}
        />
      }
      bar={bar}
      composer={composer}
      tab={tab}
      onTab={openTab}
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
