// An ask full screen (Carl 2026-12-16: "Opening up the ask, it's
// controlled document and chat"): its document large beside the chat of
// the session that asked (docs/decisions.md "One ask": discussing an ask
// is talking to its session, no fork); the step's context quiet under the
// document; the answer along the bottom. The session's chat is loaded
// only when the person asks to discuss (Discuss, the phone's Chat tab or
// its first message). /plans is read as it opens and again when the host's
// model changes (plans.ts): an answer elsewhere closes it here, and a
// proposal lists its artifacts.
//
// On a phone (Carl 2026-12-17): the Artifact and Chat tabs
// (ArtifactView); a tap on a passage quotes it into the one composer; Send
// goes to the asking session with the quote, its anchor (file, revision,
// lines) in the message's _meta "dun/anchor", and turns to Chat. The
// quoted passages keep a quiet marker, outdated once a revision changes them.

import { useCallback, useEffect, useRef, useState } from "react";
import { ArtifactView, type ArtifactTab } from "../artifact/ArtifactView";
import { ChatPane } from "../artifact/ChatPane";
import { DocumentPane, linesOf, type Passage } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { openFile } from "../editor/open";
import { MessageBox } from "../forms/MessageBox";
import { Markdown } from "../markdown/Markdown";
import * as store from "../store";
import { AskAnswerBar } from "./AskAnswerBar";
import { askCopy, askHead } from "./askcopy";
import { ProposalDoc } from "./ProposalDoc";
import { ItemDiscussion } from "./Discussion";
import { askMissing, filePath, isProposal, MARK_GLYPH, markOf, picksImages, refreshPlans, stateOf, stepOfAsk, usePlans, waitingOn, type Plan, type PlanAsk, type PlanStep } from "./plans";

/** A passage quoted into the asking session's chat: where it was, and its words then. */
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
  const { plans, asks, elsewhere } = usePlans({ hosts });
  // Open: listed as waiting on the person, or on a session (owner first). Only a read that lists it in neither closes it.
  const live = [...asks, ...elsewhere].find((a) => a.host === host && a.id === id);
  const last = useRef<PlanAsk | undefined>(live);
  if (live) last.current = live;
  const a = last.current;
  const [pick, setPick] = useState<number | undefined>();
  const [said, setSaid] = useState("");
  const [skey, setSkey] = useState<string | undefined>();
  const [tab, setTab] = useState<ArtifactTab>("artifact");
  const [draft, setDraft] = useState("");
  const [quote, setQuote] = useState<Passage | undefined>();
  const [pending, setPending] = useState<any | null>(null);
  const [, redraw] = useState(0);
  const held = store.useStore((s) => (skey ? !!s.sessions[skey] : false));
  const forked = useRef(false);
  const [asked, setAsked] = useState(false);

  useEffect(() => void refreshPlans(host, true), [host]);

  // The discussion: the asking session's chat, loaded only when asked for.
  const discuss = useCallback(() => {
    const x = last.current;
    if (forked.current || !x) return;
    forked.current = true;
    setAsked(true);
    if (x.review) return; // a review's discussion is its own pane (Discussion.tsx)
    setSkey(store.attachSession(host, x.agent, x.sessionId, x.cwd));
  }, [host]);
  // A message written before the session was loaded goes once it is.
  useEffect(() => {
    if (pending && skey && held) {
      store.send(skey, "", [pending]);
      setPending(null);
    }
  }, [pending, skey, held]);

  if (!a) {
    const why = askMissing(host, !!hosts.find((h) => h.name === host)?.reachable);
    return <div className="pane plansWin muted">{why === "reading" ? `Reading ${host}'s asks…` : why === "unread" ? `${host} has not answered.` : "This ask is answered or cancelled."}</div>;
  }
  const closed = !!said || !live;
  const copy = askCopy(a);
  const { plan, step } = stepOfAsk(plans, a);
  const akey = a.host + "\n" + a.id;
  const file = a.doc ?? (isProposal(a) ? "proposal:" + a.id : "");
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
    if (!draft.trim()) return;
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
  const doc = isProposal(a) ? (
    <>
      <p className="plBigQ">{a.question}</p>
      <ProposalDoc a={a} />
    </>
  ) : copy ? (
    <>
      {phone && <p className="plBigQ">{a.question}</p>}
      <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={picksImages(a) && !closed ? setPick : undefined} onQuote={onQuote} marks={marks} />
    </>
  ) : (
    <p className="plBigQ">{a.question}</p>
  );
  const bar = (
    <div className="plFullBar">
      {!phone && <p className="plAskHead">{askHead(a)}</p>}
      {!phone && copy && !isProposal(a) && <p className="plQ">{a.question}</p>}
      {closed ? (
        <p className="plSaid" role="status">
          This ask is closed{said ? ": " + said : ""}. Its session's chat stays open.
        </p>
      ) : (
        <AskAnswerBar a={a} pick={pick} onSent={setSaid} onDiscuss={phone ? () => openTab("chat") : a.review ? undefined : discuss} />
      )}
    </div>
  );
  const composer = phone && !a.review ? (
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
          {quote ? "Reply about this passage" : "Message the session that asked"}
        </label>
        <MessageBox
          id={"aq-" + a.id}
          rows={1}
          value={draft}
          placeholder={quote ? "Reply about this passage…" : "Talk it over…"}
          onChange={setDraft}
          onSend={submit}
        />
        <button type="submit" className="artSend" aria-label="Send to the session that asked" disabled={!draft.trim()}>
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
        a.review ? (
          <ItemDiscussion host={a.host} s={a} parent="" of={{ review: a.id }} subject="this review" />
        ) : (
          <ChatPane skey={skey} bare={phone} waiting="Opening the session that asked…" onStart={!phone && !asked ? discuss : undefined} />
        )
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
