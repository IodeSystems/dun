// Waiting on you as a queue (docs/asks.md; docs/dun-acp.md "The queue"):
// one item at a time, in waitqueue.ts's order. The item is its owner's
// chat, prepared: the briefing on top (the decision in two lines, each
// option's pros, cons and risks, the recommendation marked, the links and
// files, a file opening in the desk's editor), the answer (a proposal keeps
// its Approve, primary on the right), and the owner's conversation with its
// composer, to discuss it. Later moves on without closing it; Next moves
// on; when the item resolves, the next opens in its place. Answered here
// (the card, or words in the owner's chat while its question is open), it
// goes at once, and the bar says the owner is closing it until its step
// closes (docs/asks.md "Answering from the chat"); the owner's chat moving
// reads the host again (useOwnerEvents), as does its model changing (plans.ts).
//
// Stale items (docs/asks.md "Stale asks"): opening an item whose owner
// stopped loads its chat, which starts its engine again (an open question
// comes back with the same id); one whose owner ended is handed to the
// step's parent with the briefing; a stale ask is reopened with the
// session whose plan asked it. On a phone it is the same, full screen.
//
// Filtered to a chat (of: its session's key; Carl 2026-12-18, a chat's
// "N waiting on you" and its "open" lines): only that session's items and
// its sub-agents' (waitqueue.ts inScope), Next and Later walk those, the
// header names it with "Show all N" and "Back to the chat".

import { useEffect, useRef, useState } from "react";
import { ChatPane } from "../artifact/ChatPane";
import { ItemDiscussion, toItem, useAway } from "./Discussion";
import { openFile } from "../editor/open";
import { folderName, sessionKey, sessionName } from "../hosts";
import type { Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { AllDun } from "./AllDun";
import { AskCard, openAsker } from "./AskCard";
import { askHead } from "./askcopy";
import { filePath, markAnswered, refreshPlans, usePlans, type Brief, type PlanAsk, type PlanSession } from "./plans";
import { usePinned } from "../pinned";
import { askKey, closingText, handOverText, inScope, itemLabel, itemState, nextOf, PIN_SECTION, queueOf, scopeOf, type QueueItem, type Scope } from "./waitqueue";

// The items moved to the end with Later, for this page's life.
let later: string[] = [];
// The ask answered last here: All dun! leads back to its chat (the walks
// ended on All dun! with no way back to the work they had answered).
let lastAnswered: PlanAsk | undefined;
export const resetLaterForTest = () => {
  later = [];
  lastAnswered = undefined;
};

export function QueueView({ at, of, after }: { at?: string; /** A session's key: only its items and its sub-agents'. */ of?: string; /** Opened by an answer: close once nothing is left. */ after?: boolean }) {
  const hosts = store.useStore((s) => s.hosts);
  const { plans, asks, askSteps, answered, slow } = usePlans({ hosts });
  const pins = usePinned(PIN_SECTION).map((p) => p.key);
  const [, redraw] = useState(0);
  const [cur, setCur] = useState(at);
  useEffect(() => setCur(at), [at]);
  const place = useRef(0);
  const scope = of ? scopeOf(of, plans) : undefined;
  const queue = (l: readonly string[]) => {
    const all = queueOf(asks, askSteps, l, pins, answered);
    return scope ? inScope(all, scope) : all;
  };
  const all = queueOf(asks, askSteps, later, pins, answered).length;
  const q = queue(later);
  let i = q.findIndex((it) => it.key === cur);
  if (i < 0) i = Math.min(place.current, q.length - 1); // resolved (or answered here): the next takes its place
  place.current = Math.max(0, i);
  const it = i >= 0 ? q[i] : undefined;
  const had = useRef(false); // an item shown here: the pane closes once none is left
  if (it) had.current = true;
  // The latest answered here, while its owner closes the step: said in
  // the bar, or shown itself when nothing else waits.
  const closing = answered[0];
  if (closing) lastAnswered = closing;
  const shown = it?.key;
  useEffect(() => void (shown && store.queueShows(shown)), [shown]); // the side bar marks it
  const owner = it ? chatOf(it) : undefined;
  useOwnerEvents([
    ...(owner ? [{ host: owner.host, skey: sessionKey(owner.host, owner.s.agent, owner.s.sessionId), live: it?.kind === "ask" && it.a.live ? it.a.id : undefined }] : []),
    ...(closing ? [{ host: closing.host, skey: sessionKey(closing.host, closing.agent, closing.sessionId) }] : []),
  ]);
  const slowLine = slow.map((h) => (
    <p key={h} className="plSaid" role="status">
      {h} is slow to answer; showing what it last said.
    </p>
  ));
  // The item pane with nothing left after an item it showed, or opened by an answer: it closes (docs/dun-acp.md "The queue"). The phone shows that nothing waits.
  const empty = !it && !closing && (!!after || had.current);
  useEffect(() => void (empty && store.itemPaneEmpty()), [empty]);
  const head = (
    <>
      {slowLine}
      {scope && <ScopeHead scope={scope} all={all} at={it?.key} />}
    </>
  );
  if (!it && closing)
    return (
      <div className="pane plansWin plQueue" aria-label="Waiting on you">
        {head}
        <Closing key={askKey(closing)} a={closing} />
      </div>
    );
  if (!it && scope && all > 0)
    return (
      <div className="pane plansWin plQueue" aria-label="Waiting on you">
        {head}
        <p className="plSaid">Nothing of this chat's waits on you.</p>
      </div>
    );
  const back = lastAnswered && !lastAnswered.stale && !lastAnswered.review ? lastAnswered : undefined;
  if (!it)
    return (
      <div className="pane plansWin" aria-label="Waiting on you">
        {slowLine}
        <AllDun back={back && { name: chatName(back), open: () => openChat(back.host, back) }} />
      </div>
    );
  const go = (to: QueueItem | undefined) => setCur(to?.key);
  const onLater = () => {
    later = [...later.filter((k) => k !== it.key), it.key];
    go(nextOf(queue(later), it.key));
    redraw((n) => n + 1);
  };
  const ownerKey = owner && sessionKey(owner.host, owner.s.agent, owner.s.sessionId);
  return (
    <div className="pane plansWin plQueue" aria-label="Waiting on you">
      {head}
      <p className="plQBar">
        {/* One item: no Later, no Next, no "1 of 1" (nothing to move to). */}
        {q.length > 1 && (
          <button type="button" className="linkish plQLater" onClick={onLater} title="Keep it waiting and go on">
            Later
          </button>
        )}
        <span className="plQPos">
          {q.length > 1 && `${i + 1} of ${q.length}`}
          {closing && (
            <span className="plQSaid" role="status">
              {q.length > 1 && " · "}
              {closingText(closing)}
            </span>
          )}
        </span>
        {owner && ownerKey !== of && (
          <button type="button" className="linkish plQChat" onClick={() => openChat(owner.host, owner.s)} title="Open the chat that asked">
            open the chat
          </button>
        )}
        {q.length > 1 && (
          <button type="button" className="linkish plQNext" onClick={() => go(nextOf(q, it.key))}>
            Next
          </button>
        )}
      </p>
      <Item key={it.key} it={it} />
    </div>
  );
}

/** Opens an item's chat over the queue: the queue is no longer full screen. */
/** The name of ask a's chat, as the side bar shows it. */
function chatName(a: PlanAsk): string {
  const s = store.get().sessions[sessionKey(a.host, a.agent, a.sessionId)];
  return s ? sessionName(s) : folderName(a.cwd);
}

function openChat(host: string, s: PlanSession) {
  store.layout((l) => (wm.zoomed(l, store.PLANS_WIN) ? wm.unzoom(l) : l));
  openAsker(host, s, store.get().phone ? "tab" : "new");
}

/** The filter's header: "<chat>, and its sub-agents", Show all, and Back to the chat on the right. */
function ScopeHead({ scope, all, at }: { scope: Scope; all: number; at?: string }) {
  const s = store.useStore((st) => st.sessions[scope.key]);
  const name = s ? sessionName(s) : scope.ids[0] || "This chat";
  return (
    <p className="plQOf">
      <span className="plQOfName">{name}, and its sub-agents</span>
      <button type="button" className="linkish plQAll" onClick={() => store.openPlans({ queue: at ?? "" })}>
        Show all {all}
      </button>
      {s && (
        <button type="button" className="linkish plQBack" onClick={() => store.backToChat(scope.key)}>
          Back to the chat
        </button>
      )}
    </p>
  );
}

/** What a session's chat says of its turn, for useOwnerEvents. */
interface Sig {
  working: boolean;
  ask: boolean;
  ended: number; // its tool calls that ended
  sent: number; // the person's messages, sent or queued
}

function sigOf(s: Session | undefined): Sig | undefined {
  if (!s) return undefined;
  let ended = 0;
  for (const t of Object.values(s.tools)) if (t.status === "completed" || t.status === "failed") ended++;
  let sent = s.queued.length;
  for (const x of s.items) if (x.kind === "user") sent++;
  return { working: s.working, ask: !!s.ask, ended, sent };
}

/**
 * Reads the item's host's plans again when its owner's chat moves: a turn
 * that started or ended, a tool call that ended, its question raised or
 * closed, a message the person sent (Carl 2026-12-18: the queue waited on
 * its poll to see an answer). A live ask (live: its id) that closes after
 * the person wrote in the chat while it was open was answered by those
 * words (the engine takes a message sent while its turn waits on the
 * person's question as the answer: cmd/dun replyAsk): marked answered at
 * once, so the queue goes on.
 */
function useOwnerEvents(watch: { host: string; skey: string; live?: string }[]) {
  const dep = watch.map((w) => [w.host, w.skey, w.live ?? ""].join("\t")).join("\n");
  useEffect(() => {
    const ws = dep
      .split("\n")
      .filter(Boolean)
      .map((l) => {
        const [host, skey, live] = l.split("\t");
        return { host, skey, live, prev: sigOf(store.get().sessions[skey]), replied: false };
      });
    if (ws.length === 0) return;
    return store.subscribe(() => {
      for (const w of ws) {
        const now = sigOf(store.get().sessions[w.skey]);
        const p = w.prev;
        w.prev = now;
        if (!now || !p) continue;
        if (now.sent > p.sent && (p.ask || now.ask)) w.replied = true;
        if (w.live && p.ask && !now.ask && w.replied) markAnswered(w.host, w.live);
        if (now.working !== p.working || now.ask !== p.ask || now.ended > p.ended || now.sent > p.sent) void refreshPlans(w.host, true);
      }
    });
  }, [dep]);
}

/** An ask answered here whose owner is closing its step: its head, that, and its owner's chat. */
function Closing({ a }: { a: PlanAsk }) {
  const [chat] = useState(() => attach(a.host, a));
  return (
    <>
      <h2 className="plHead">{itemLabel({ kind: "ask", key: askKey(a), a })}</h2>
      <p className="plQState" role="status">
        {closingText(a)}
      </p>
      <ChatPane skey={chat} waiting="Opening the owner's chat…" />
    </>
  );
}

/** The item: its head, its briefing, its answer or what to do, and its owner's chat. */
function Item({ it }: { it: QueueItem }) {
  const state = itemState(it);
  const owner = chatOf(it);
  const [chat, setChat] = useState<string | undefined>(() => (owner ? attach(owner.host, owner.s) : undefined));
  const [sent, setSent] = useState("");
  // The item is the first entry of its chat, in the chat's one scroll
  // (Carl 2026-12-28: "all that vertical space is consumed by the question
  // as opposed to being an item in the chat, scrollable"). Read up past
  // it, one line names it and scrolls back (the ask page's pattern,
  // Discussion.tsx useAway).
  const [headEl, setHeadEl] = useState<HTMLElement | null>(null);
  const away = useAway(headEl);
  const back = away && headEl && (
    <button type="button" className="linkish plQReturn" onClick={() => toItem(headEl, "smooth")} title="Back to the question">
      Waiting on you: {itemLabel(it)} · Answer
    </button>
  );
  const handTo = (to: { host: string; s: PlanSession }) => {
    const key = attach(to.host, to.s);
    const text = handOverText(it);
    let done = false;
    const go = () => {
      if (done || !store.get().sessions[key]) return done;
      done = true;
      store.send(key, text); // not connected yet: it waits in the session's queue
      return true;
    };
    if (!go()) {
      const unsub = store.subscribe(() => go() && unsub());
    }
    setChat(key);
    setSent(`Sent to ${who(to.s)}.`);
  };
  if (it.kind === "step") {
    const s = it.s;
    const b = s.brief;
    const head = (
      <div className="plQItem" ref={setHeadEl}>
        <h2 className="plHead">{itemLabel(it)}</h2>
        <p className="plQState">{state}</p>
        <p className="plBigQ">{b?.question || s.question}</p>
        {b?.brief && <BriefPanel b={b.brief} host={s.host} cwd={s.parent.cwd} />}
        {s.state === "stopped" ? (
          <p className="plSaid">Opening it starts it again; its question comes back here.</p>
        ) : (
          <p className="plActs">
            {sent ? (
              <span className="plSaid" role="status">
                {sent}
              </span>
            ) : (
              <button type="button" className="primary" onClick={() => handTo({ host: s.host, s: s.parent })}>
                Hand to {who(s.parent)}
              </button>
            )}
          </p>
        )}
      </div>
    );
    return (
      <>
        {back}
        <ChatPane skey={chat} waiting="Opening its chat…" head={head} />
      </>
    );
  }
  const a = it.a;
  const parent = a.stale && a.owner?.parent ? parentOf(a.host, a.owner.parent, a) : undefined;
  const head = (
    <div className="plQItem" ref={setHeadEl}>
      <h2 className="plHead">{itemLabel(it)}</h2>
      {/* The question once (Carl's first desk round, 2026-12-19: the head,
          the tl;dr and the card each said it): the head is the question, the
          line under it the task it is for, the briefing its tl;dr, and the
          card below only the answer. A live one's form keeps its own. */}
      {a.live ? (
        <p className="plQState">{[askHead(a), state].filter(Boolean).join(" · ")}</p>
      ) : (
        (a.goal || state) && <p className="plQState">{[a.goal, state].filter(Boolean).join(" · ")}</p>
      )}
      {/* A choice's options are its answer's rows, each with its pros, cons and risks (AskAnswerBar). */}
      {a.brief && <BriefPanel b={a.brief} host={a.host} cwd={a.cwd} noOptions={!a.live && !(a.stale && parent) && a.kind === "choose" && a.options.length > 0} />}
      {a.stale && parent ? (
        <p className="plActs">
          {sent ? (
            <span className="plSaid" role="status">
              {sent}
            </span>
          ) : (
            <button type="button" className="primary" onClick={() => handTo(parent)}>
              Reopen with {who(parent.s)}
            </button>
          )}
        </p>
      ) : (
        <AskCard a={a} chat bare={!a.live} />
      )}
    </div>
  );
  return (
    <>
      {back}
      {a.review ? <ItemDiscussion host={a.host} s={a} parent="" of={{ review: a.id }} subject="this review" head={head} /> : chat && discussable(a) && store.discussOf(a.host, a.agent) ? <Discussion a={a} parent={chat} head={head} /> : <ChatPane skey={chat} waiting="Opening the owner's chat…" head={head} />}
    </>
  );
}

/**
 * A proposal or kept ask the asking session owns itself (no ask step's
 * owner): discussed by a sub-agent of that session for this item alone
 * (Carl 2026-12-18: "a STACK of proposals from a main agent ... micro
 * discussions with each proposal individually"; docs/asks.md "One
 * discussion per item"). A live ask's question holds its session's turn:
 * its chat is the discussion, as before; so it is for an agent with no
 * discussions (not dun's).
 */
export function discussable(a: PlanAsk): boolean { // a review's discussion is its own pane, through its host (Item)
  return !a.review && !!a.step && !a.live && !a.owner && !a.stale;
}

/**
 * The item's discussion (Discussion.tsx): its sub-agent's chat, found
 * again when the item is opened again; with none yet, Discuss or a first
 * message starts it.
 */
function Discussion({ a, parent, head }: { a: PlanAsk; parent: string; head: React.ReactNode }) {
  return <ItemDiscussion host={a.host} s={a} parent={parent} of={{ step: a.step, ask: a.id }} head={head} />;
}

/** The briefing: the tl;dr, each option with its pros, cons and risks (the recommended one marked), why, the risks, the links and files. */
export function BriefPanel({ b, host, cwd, noOptions }: { b: Brief; host: string; cwd: string; /** The answer's rows below show the options: not listed here too. */ noOptions?: boolean }) {
  const part = (k: string, v?: string) =>
    v ? (
      <span className="plBriefP">
        <span className="plBriefK">{k}</span> {v}
      </span>
    ) : null;
  return (
    <div className="plBrief" aria-label="Briefing">
      {b.tldr && <p className="plBriefT">{b.tldr}</p>}
      {b.options.length > 0 && !noOptions && (
        <ul className="plBriefOpts">
          {b.options.map((o) => (
            <li key={o.label} className={o.label === b.recommend ? "rec" : undefined}>
              <span className="plBriefL">
                {o.label}
                {o.label === b.recommend && <span className="plBriefRec"> · recommended</span>}
              </span>
              {part("pros", o.pros)}
              {part("cons", o.cons)}
              {part("risks", o.risks)}
            </li>
          ))}
        </ul>
      )}
      {b.why && <p className="plBriefWhy">{b.recommend ? `${b.recommend}: ` : ""}{b.why}</p>}
      {b.risks && <p className="plBriefWhy">{part("risks", b.risks)}</p>}
      {b.links.length + b.files.length > 0 && (
        <p className="plBriefSee">
          {b.links.map((l) => (
            <a key={l} className="plLink" href={l} target="_blank" rel="noreferrer">
              {shortLink(l)}
            </a>
          ))}
          {b.files.map((f) => {
            const p = filePath(cwd, f);
            return p ? (
              <button key={f} type="button" className="plLink" onClick={() => openFile(host, p)} title={p}>
                {f}
              </button>
            ) : (
              <span key={f}>{f}</span>
            );
          })}
        </p>
      )}
    </div>
  );
}

/** A link as a row shows it: no scheme, cut to 48. */
export function shortLink(l: string): string {
  const s = l.replace(/^https?:\/\//, "").replace(/\/$/, "");
  return s.length > 48 ? s.slice(0, 47) + "…" : s;
}

const who = (s: PlanSession) => folderName(s.cwd) || s.name || "the main session";

/** The session whose chat an item opens: the asking owner's, a stopped owner's (loading it starts it); none for an ended or stale one. */
function chatOf(it: QueueItem): { host: string; s: PlanSession } | undefined {
  if (it.kind === "step") return it.s.state === "stopped" && it.s.ownerSession ? { host: it.s.host, s: it.s.ownerSession } : undefined;
  if (it.a.stale) return undefined;
  if (it.a.review) return undefined; // a review's session is closed: its discussion is the gateway's (Discussion.tsx)
  return { host: it.a.host, s: it.a };
}

/** The parent of a stale ask, as the desk opens it: dund's session id, on the ask's agent and folder. */
function parentOf(host: string, id: string, a: PlanSession): { host: string; s: PlanSession } {
  return { host, s: { agent: a.agent, sessionId: id, cwd: a.cwd } };
}

/** Loads a session's chat (a session/load of one the desk does not hold: a stopped engine starts again); its key. */
function attach(host: string, s: PlanSession): string {
  const key = sessionKey(host, s.agent, s.sessionId);
  if (!store.get().sessions[key]) store.attachSession(host, s.agent, s.sessionId, s.cwd);
  return key;
}
