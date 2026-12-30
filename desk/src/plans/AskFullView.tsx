// An ask full screen (Carl 2026-12-16: "Opening up the ask, it's
// controlled document and chat"; 2026-12-29: "the UI is pretty bad with
// the discuss on a sidebar"; docs/ux-desk.md "An ask in full"). One
// column, the same on a phone and a desktop: the ask's head and question,
// over the page's scroll; the document or proposal; the step's context,
// folded to one line, when it says more than the head; the node's own
// discussion once the person asks for it, grown from its content; the
// answer bar at the bottom, Reject on the left, the primary action on the
// right, Discuss a plain action in it. Words selected in the document
// show "Quote" over the bar: the discussion opens with them quoted in its
// composer.
//
// Discuss opens the node's own discussion (docs/asks.md "Closed asks";
// Discussion.tsx): a child the asking session spawns for this step alone,
// found again by its key. The asking session is loaded to make the request
// and is not shown; nothing goes to its chat. A review's discussion is the
// gateway's (the same ItemDiscussion). An ask step's owner is a child
// already: its chat is the discussion.
//
// A closed ask has no bar: its record is the first section under the
// question (docs/asks.md "Closed asks"): who answered, when, the words,
// and what happened after, from the host's listing (GET /plans "closed"),
// Discuss on its right. A problem, a mitigation or a change goes through
// the node's discussion to its parent. /plans is read as it opens and
// again when the host's model changes (plans.ts): an answer elsewhere
// closes it here.

import { useEffect, useMemo, useRef, useState } from "react";
import { ChatPane } from "../artifact/ChatPane";
import { DocumentPane } from "../artifact/DocumentPane";
import { baseName } from "../artifact/diff";
import { openFile } from "../editor/open";
import { sessionKey } from "../hosts";
import { Markdown } from "../markdown/Markdown";
import * as store from "../store";
import { useYours, type YourAsk } from "../yourasks/yourasks";
import { AskAnswerBar } from "./AskAnswerBar";
import { askHead, useShownCopy } from "./askcopy";
import { ProposalDoc } from "./ProposalDoc";
import { ItemDiscussion, useQuote } from "./Discussion";
import { askMissing, filePath, readMark, useAsk, isProposal, MARK_GLYPH, markOf, picksImages, refreshPlans, stateOf, stepOfAsk, usePlans, waitingOn, type Plan, type PlanAsk, type PlanStep } from "./plans";

export function AskFullView({ host, id }: { host: string; id: string }) {
  const hosts = store.useStore((s) => s.hosts);
  const { plans, finished, asks, elsewhere, closed } = usePlans({ hosts });
  const yours = useYours({ hosts });
  // Open: listed as waiting on the person, or on a session (owner first). Only a read that lists it in neither closes it.
  const listed = [...asks, ...elsewhere].find((a) => a.host === host && a.id === id);
  const recListed = closed.find((a) => a.host === host && a.id === id);
  // Read by itself (GET /plans/ask) when the lists lack it or its document: shown at once, never after a whole listing.
  const one = useAsk(host, id, !listed && (!recListed || !!recListed.trimmed));
  const live = listed ?? (!recListed && one && !one.status ? one : undefined);
  const rec = recListed?.trimmed && one?.status ? { ...recListed, docText: one.docText, trimmed: undefined } : recListed ?? (!listed && one?.status ? one : undefined);
  const last = useRef<PlanAsk | undefined>(live ?? rec);
  if (live) last.current = live;
  else if (rec) last.current = rec;
  const a = last.current;
  const [pick, setPick] = useState<number | undefined>();
  const [said, setSaid] = useState("");
  const [talk, setTalk] = useState(false);
  const [ctx, setCtx] = useState(false);
  const [sel, setSel] = useState(""); // the words selected in the document, for Quote
  const [quote, setQuote] = useState<{ text: string; n: number } | undefined>();
  const body = useRef<HTMLDivElement>(null);
  const docEl = useRef<HTMLDivElement>(null);
  const talkEl = useRef<HTMLElement>(null);
  // The read this view starts: a list read before it may predate the ask (Carl 2026-12-30: "No record" on a link, then the ask).
  const since = useMemo(() => readMark(host), [host]);
  useEffect(() => void refreshPlans(host, true), [host]);
  useSelectionIn(docEl, setSel);
  useFollow(body, talkEl, talk);
  const { copy, unread, read } = useShownCopy(a);

  if (!a) {
    const why = askMissing(host, !!hosts.find((h) => h.name === host)?.reachable, since);
    return <div className="pane plansWin muted">{why === "reading" ? `Reading ${host}'s asks…` : why === "unread" ? `${host} has not answered.` : why === "slow" ? `${host} is slow to answer; this ask is not in what it last said.` : "No record of this ask."}</div>;
  }
  const isClosed = !!said || !live;
  const { plan, step } = stepOfAsk([...plans, ...finished], a);
  const discuss = canDiscuss(a) ? () => setTalk(true) : undefined;
  const ctxParts = contextParts(a, plan, step);
  const toQuote = () => {
    setQuote({ text: sel, n: (quote?.n ?? 0) + 1 });
    setSel("");
    window.getSelection?.()?.removeAllRanges();
    setTalk(true);
  };
  const quoteLine = sel && discuss && (
    <p className="askQuoteLine">
      <button type="button" onPointerDown={(e) => e.preventDefault()} onClick={toQuote} title="Into the discussion's message, as a quote">
        Quote “{oneLine(sel)}”
      </button>
    </p>
  );
  return (
    <div className="pane plansWin askFull" aria-label={askHead(a)}>
      {/* The head and the question stay in view, over the page's scroll (the discussion grows under the document). */}
      <div className="askFullTop">
        <p className="plAskHead">{askHead(a)}</p>
        <h2 className="plBigQ">{a.question || a.use}</h2>
      </div>
      <div className="askFullBody" ref={body}>
        {isClosed && <ClosedRecord a={rec ?? a} said={said} onDiscuss={talk ? undefined : discuss} />}
        <div className="askFullDoc" ref={docEl} onClick={() => window.getSelection?.()?.isCollapsed !== false && setSel("")}>
          {isProposal(a) ? (
            <ProposalDoc a={a} />
          ) : (
            copy && <DocumentPane doc={copy} host={a.host} cwd={a.cwd} selected={pick} onSelect={picksImages(a) && !isClosed ? setPick : undefined} onRead={read} />
          )}
        </div>
        <MeetingItems a={a} yours={yours} />
        {ctxParts.length > 0 && (
          <div className="askFullCtx">
            <button type="button" className="artCtxLine" aria-expanded={ctx} onClick={() => setCtx(!ctx)} title={ctx ? "Fold the step's context" : "The step's context"}>
              {(ctx ? "⌄ " : "› ") + "Context: " + ctxParts.join(" · ")}
            </button>
            {ctx && <AskContext a={a} plan={plan} step={step} />}
          </div>
        )}
        {talk && (
          <section className="askFullTalk" aria-label="Discussion" ref={talkEl}>
            <AskDiscussion a={a} quote={quote} />
          </section>
        )}
      </div>
      {(quoteLine || !isClosed) && (
        <div className="plFullBar">
          {quoteLine}
          {isClosed ? null : a.to ? (
            <div className="plBar">
              <p className="plWaitOn">Waiting on {a.toName || a.to}{a.toWhy ? ": " + a.toWhy : ""}</p>
              {discuss && !talk && (
                <div className="plActs">
                  <span className="plGap" />
                  <button type="button" onClick={discuss}>
                    Discuss
                  </button>
                </div>
              )}
            </div>
          ) : (
            <AskAnswerBar a={a} pick={pick} onSent={(w) => (setSaid(w), store.itemAnswered())} onDiscuss={talk ? undefined : discuss} unread={unread} />
          )}
        </div>
      )}
    </div>
  );
}

/** A selection's first line, cut short, for the Quote button. */
const oneLine = (t: string) => {
  const l = t.trim().split("\n")[0];
  return l.length > 40 ? l.slice(0, 40) + "…" : l;
};

/** The text selected inside el, as the person selects it; a selection elsewhere leaves the last one (a tap on the Quote button clears a phone's selection before its click). */
function useSelectionIn(el: React.RefObject<HTMLElement | null>, set: (t: string) => void) {
  useEffect(() => {
    const on = () => {
      const s = window.getSelection?.();
      if (!s || s.isCollapsed || !el.current || !s.anchorNode || !s.focusNode) return;
      if (!el.current.contains(s.anchorNode) || !el.current.contains(s.focusNode)) return;
      const t = s.toString().trim();
      if (t) set(t);
    };
    document.addEventListener("selectionchange", on);
    return () => document.removeEventListener("selectionchange", on);
  }, []);
}

/** While the discussion is open: as it grows (a message sent, a reply streaming in), the page follows its end, unless the person scrolled up to read. */
function useFollow(body: React.RefObject<HTMLElement | null>, talk: React.RefObject<HTMLElement | null>, open: boolean) {
  const atEnd = useRef(true);
  useEffect(() => {
    const b = body.current;
    const t = talk.current;
    if (!open || !b || !t) return;
    const end = () => b.scrollTo?.({ top: b.scrollHeight });
    end();
    const onScroll = () => void (atEnd.current = b.scrollHeight - b.scrollTop - b.clientHeight < 48);
    b.addEventListener("scroll", onScroll);
    if (typeof ResizeObserver === "undefined") return () => b.removeEventListener("scroll", onScroll);
    const ro = new ResizeObserver(() => atEnd.current && end());
    ro.observe(t);
    return () => {
      ro.disconnect();
      b.removeEventListener("scroll", onScroll);
    };
  }, [open]);
}

/** What the step's context holds beyond the head (its goal and step are there), named on its fold: "why · done when · main.go"; none, no fold. */
function contextParts(a: PlanAsk, plan?: Plan, step?: PlanStep): string[] {
  const after = step ? waitingOn(plan?.steps ?? [], step.id).length : 0;
  const files = [...(step?.files ?? []), ...(step?.result ? [step.result] : [])].map(baseName);
  return [
    a.why && "why",
    step?.doneWhen && "done when",
    step?.body && "the step's notes",
    step?.needs?.length && `needs ${step.needs.length}`,
    after && `${after} waiting on it`,
    files.length > 0 && (files.length <= 2 ? files.join(", ") : `${files.length} files`),
  ].filter((x): x is string => !!x);
}

/**
 * The meeting an intake list's ask is for (docs/notes/intake.md; F19):
 * its items as Your asks has them, each with its kind and state, an
 * investigation's report beside it. None for any other ask.
 */
function MeetingItems({ a, yours }: { a: PlanAsk; yours: YourAsk[] }) {
  const m = yours.find((y) => y.host === a.host && y.kind === "meeting" && y.session === a.session && !!a.step && y.steps.includes(a.step));
  if (!m) return null;
  const items = m.items.map((addr) => ({ addr, it: yours.find((y) => y.host === a.host && "ask:" + y.id === addr) }));
  return (
    <div className="askFullMeeting" aria-label="The meeting's items">
      <p className="plCtxLabel">
        From the meeting{" "}
        <button type="button" className="plLink" onClick={() => store.openYourAsk(m.host, m.id, "new")}>
          "{m.words}"
        </button>
        {items.length > 0 ? `: ${items.length} items` : ": no items started yet"}
      </p>
      {items.map(({ addr, it }) => (
        <p key={addr} className="plRecLine">
          {it ? (
            <>
              <button type="button" className="plLink" onClick={() => store.openYourAsk(it.host, it.id, "new")}>
                "{it.words}"
              </button>{" "}
              · {it.kind} · {it.state}
              {it.report && (
                <>
                  {" "}
                  ·{" "}
                  <button type="button" className="plLink" onClick={() => openFile(it.host, it.report, { how: "tab" })} title={it.report}>
                    report ({baseName(it.report)})
                  </button>
                </>
              )}
            </>
          ) : (
            addr
          )}
        </p>
      ))}
    </div>
  );
}

/** Whether a's node has a discussion to open: a review's, an ask step owner's chat, or a step's own child; a live ask (its question holds its session's turn) and a stale one have none here. */
export function canDiscuss(a: PlanAsk): boolean {
  return !!a.review || (!!a.step && !a.live && !a.stale);
}

/** The node's own discussion, below the document (Discussion.tsx): never the root's chat. */
function AskDiscussion({ a, quote }: { a: PlanAsk; quote?: { text: string; n: number } }) {
  // The asking session, loaded (not shown): the discussion's request goes through it.
  const [parent] = useState(() => (a.review ? "" : attach(a)));
  const root = useRef<HTMLDivElement>(null);
  useQuote(a.owner && !a.review ? parent : undefined, quote, root);
  if (a.review) return <ItemDiscussion host={a.host} s={a} parent="" of={{ review: a.id }} subject="this review" quote={quote} />;
  if (a.owner)
    return (
      <div className="discRoot" ref={root}>
        <ChatPane skey={parent} waiting="Opening its owner's chat…" />
      </div>
    ); // an ask step's owner: a child already, its chat is the discussion
  return <ItemDiscussion host={a.host} s={a} parent={parent} of={{ step: a.step, ask: a.id }} about="this ask" title={a.status ? "Talk over what was decided" : "Your questions about it"} quote={quote} />;
}

function attach(a: PlanAsk): string {
  const key = sessionKey(a.host, a.agent, a.sessionId);
  if (!store.get().sessions[key]) store.attachSession(a.host, a.agent, a.sessionId, a.cwd);
  return key;
}

/** When, as a closed ask's record says it: "Tue 29 Dec, 14:02". */
export function whenText(at: string): string {
  const d = new Date(at);
  if (!at || Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat("en-GB", { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(d);
}

const STEP_WORDS: Record<string, string> = { todo: "waiting to start", doing: "being worked", done: "done", dropped: "dropped", blocked: "blocked" };

/** A closed ask's record, the page's first section under the question: how it closed, who and when, the words, then what happened after; Discuss, its one action, on the right. */
export function ClosedRecord({ a, said, onDiscuss }: { a: PlanAsk; /** Answered here, before the listing has its record. */ said?: string; onDiscuss?: () => void }) {
  const lines = recordLines(a, said);
  return (
    <section className="plRecord" role="status" aria-label="What was decided">
      {lines.map((l, i) => (
        <p key={i} className={i === 0 ? "plRecHead" : "plRecLine"}>
          {l}
        </p>
      ))}
      {onDiscuss && (
        <div className="plActs">
          <span className="plGap" />
          <button type="button" onClick={onDiscuss} title="Talk it over with a chat of its own: a problem, a mitigation or a change goes to its owner">
            Discuss
          </button>
        </div>
      )}
    </section>
  );
}

/** A closed ask's record as lines: the head (how it closed, who, when), the words, what happened after. */
export function recordLines(a: PlanAsk, said?: string): string[] {
  const out: string[] = [];
  const who = (by?: string) => (by ? by : "you");
  switch (a.status) {
    case "answered": {
      const x = a.answer;
      out.push([x?.rejected ? `Rejected by ${who(x?.by)}` : `Answered by ${who(x?.by)}`, x && whenText(x.at)].filter(Boolean).join(" · "));
      if (x) out.push(x.words);
      break;
    }
    case "withdrawn": {
      const e = [...(a.edits ?? [])].reverse().find((x) => x.kind === "withdrawn");
      const by = e?.by === "person" ? "you" : e?.by === "agent" ? "its agent" : e?.by || "its agent";
      out.push([`Withdrawn by ${by}`, e && whenText(e.at)].filter(Boolean).join(" · "));
      if (e?.reason) out.push(e.reason);
      break;
    }
    case "dropped":
      out.push("Closed with no answer: its step was dropped");
      break;
    case "decided":
      out.push("Decided for you by its agent");
      if (a.account) out.push(a.account);
      break;
    default:
      out.push(said ? "Sent" : "Closed");
      if (said) out.push(said);
      return out;
  }
  const o = a.outcome;
  // The account, unless it only repeats the answer (a question's step closes with its answer line).
  const said1 = (a.answer?.words ?? "").replace(/^step [^:]+: /, "");
  const acc = o?.account && !(said1 && o.account.includes(said1)) ? o.account : "";
  if (o) out.push(["Then: the step is " + (STEP_WORDS[o.status] ?? o.status), acc].filter(Boolean).join(": "));
  return out;
}

/** The step's context, folded under the document: the goal, the step, its check, its body, what it needs and what waits on it, the owner's why, its files and report. */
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
