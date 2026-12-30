// A chat's asks and proposals, off the chat (Carl 2026-12-18: "asks and
// proposals CLOUD the originating session, they should render in the asks
// and proposals view and the chat view should have a link to the waiting
// on you proposals that filter for that chat (or their subagents)";
// docs/asks.md "Where an ask renders"):
// - the session window's title bar has one link, "N waiting on you": the
//   items of this session and of its sub-agents (waitqueue.ts inScope),
//   hidden at 0; it opens Waiting on you filtered to them;
// - the chat has one quiet line where each was made ("Asked you: … ·
//   open", "Sub-agent 2 proposed: … · open"), "open" the queue at it; once
//   it is no longer waiting, the line stays with how it ended.
// The person's live question (ask_user, dunctl ask) is a line of the log
// itself (its _dunacp/form, SessionTile.tsx); the lines here are the rest:
// the session's kept asks and proposals, and every item of its
// sub-agents'. A tool's permission and a form the turn needs typed into
// stay cards in the chat (SessionTile.tsx).

import { useEffect, useMemo, useRef, useState } from "react";
import { AskLayer, askSafe } from "../asklayer";
import { asksByChat } from "../nav/askrows";
import { useModels } from "../model/store";
import { askWait, itemWhat, type AskWait } from "./askwait";
import type { Node as AskNode } from "../asks/model";
import * as store from "../store";
import type * as wm from "../wm";
import "./plans.css";
import { sessionKey } from "../hosts";
import { plansNow, usePlans, type PlanAsk } from "./plans";
import { askKey, chatLine, inScope, queueOf, scopeOf, whoIn, type QueueItem } from "./waitqueue";
import type { Item, ToolCall } from "../session";
import { callToPerson, outcomeOf, resolutionOf } from "./askcall";
export { answerNotice, askOfCall, autoTrace, callToPerson, changesPlans, proposeOfCall, resolutionOf } from "./askcall";
import { openCount, useYours } from "../yourasks/yourasks";
import { openStepAsk, waitGo, type WaitGo } from "./stepask";
import { subCards, subOpen, subsCount } from "./subcards";
import { stepNeedOf } from "../nav/askrows";

/** A line of the chat for one of its items: where it goes (before log item anchor), what it says, and how it ended once it is no longer waiting. */
export interface ChatAskLine {
  key: string;
  anchor: number;
  text: string;
  outcome?: string;
  /** The item's question: a `dunctl ask` in the log for it is its line instead (askOfCall). */
  question?: string;
  /** A sub-agent's light card (subcards.ts): its state's words and its chat; anchored, drawn at the call that started it. */
  sub?: { word: string; waiting: boolean; node: AskNode; open: boolean; anchored: boolean; n: number };
}

// Where each line goes, by session and item: the log's length when this
// page first saw the item (the gateway's log has no times on a replay), so
// a line stays where it was made as the log grows. With what it said, so
// a line stays once its item is answered. For this page's life.
const seen = new Map<string, Map<string, { anchor: number; text: string; answered?: boolean; question?: string }>>();
export const resetChatAsksForTest = () => {
  seen.clear();
  wanted.clear();
};

/** The items of session skey and its sub-agents, waiting on the person now (the queue's, unordered by Later or pins). */
function itemsOf(skey: string, st: ReturnType<typeof plansNow>): { it: QueueItem; who: string }[] {
  const sc = scopeOf(skey, st.plans);
  return inScope(queueOf(st.asks, st.askSteps, [], [], st.answered), sc).map((it) => ({ it, who: whoIn(it, sc)! }));
}

/**
 * What waits on the person in session skey and its sub-agents: the same
 * items as Waiting on you's (queueOf, inScope), not copies, each with its
 * words and its act (Review a proposal, Answer the rest). The chat's
 * details list them first (artifact/ChatDetails.tsx).
 */
export function useChatNeeds(skey: string): { key: string; what: string; who: string; act: "Review" | "Answer"; ask?: PlanAsk }[] {
  const hosts = store.useStore((s) => s.hosts);
  const st = usePlans({ hosts });
  return askSafe("details: what needs you", () => itemsOf(skey, st).map(({ it, who }) => ({ key: it.key, what: itemWhat(it) || chatLine(it, who), who, act: it.kind === "ask" && it.a.kind === "approve" ? ("Review" as const) : ("Answer" as const), ...(it.kind === "ask" ? { ask: it.a } : {}) })), []);
}

/** How many items of session skey's and its sub-agents' wait on the person. */
export function useWaitingCount(skey: string): number {
  const hosts = store.useStore((s) => s.hosts);
  const st = usePlans({ hosts });
  return itemsOf(skey, st).length;
}

/**
 * The lines session skey's chat shows (len: its log's length now): its
 * kept asks and proposals, and its sub-agents' items, each where it was
 * first seen; those no longer waiting with how they ended. Not its own
 * live requests: its question is a log line, a permission its card.
 */
export function useChatAsks(skey: string, len: number, spawnAt?: ReadonlyMap<string, number>): ChatAskLine[] {
  const hosts = store.useStore((s) => s.hosts);
  const st = usePlans({ hosts });
  const host = skey.slice(0, skey.indexOf("/"));
  const models = useModels(hosts.some((h) => h.name === host && h.reachable) ? [host] : []);
  const byChat = useMemo(() => askSafe("chat: the asks", () => asksByChat(models), undefined), [models]);
  // Its hooks above, its reading below: a throw in the reading is the ask layer's, and the chat draws with no lines (asklayer.tsx).
  return askSafe("chat: its ask lines", () => {
    let mine = seen.get(skey);
    // Its sub-agents' cards (increment d); an item of a sub-agent with a card is in its chat, not copied up here.
    const subs = byChat ? subCards(byChat, host, skey.slice(skey.lastIndexOf("/") + 1)) : [];
    const carded = new Set(subs.map((c) => c.who));
    const now = itemsOf(skey, st).filter(({ it, who }) => !(who === "" && it.kind === "ask" && it.a.live) && !carded.has(who));
    if (!mine) seen.set(skey, (mine = new Map()));
    // At the call that started it, once the log has it (askcall.ts spawnOfCall), else where the chat first saw it.
    for (const c of subs) {
      const at = spawnAt?.get(c.node.id) ?? spawnAt?.get(c.node.open.sessionId);
      // Only at its call: one the drawn log does not have (outside its window) is in the count line at the end (SubsLine), never piled there one by one.
      mine.set(c.key, { anchor: at !== undefined ? at + 1 : -1, text: c.text });
    }
    const subOfKey = new Map(subs.map((c) => [c.key, c]));
    const open = new Set<string>();
    for (const { it, who } of now) {
      open.add(it.key);
      const was = mine.get(it.key);
      // An empty log may be one not loaded yet: placed at its end once it is.
      const anchor = was && was.anchor >= 0 ? was.anchor : len > 0 ? len : -1;
      mine.set(it.key, { anchor, text: chatLine(it, who), question: who === "" ? questionOf(it) : undefined });
    }
    for (const a of st.answered) {
      const v = mine.get(askKey(a));
      if (v) v.answered = true; // answered here: said so once it has gone
    }
    const at = (n: number) => (n < 0 ? Infinity : n);
    return [...mine].flatMap(([key, v]): ChatAskLine[] => {
      if (key.startsWith("sub:")) {
        const c = subOfKey.get(key);
        // A card whose sub-agent the model no longer lists (not read yet, or another epoch): not drawn until it does.
        return c ? [{ key, text: c.text, anchor: at(v.anchor), sub: { word: c.word, waiting: c.state === "waiting", node: c.node, open: subOpen(c), anchored: v.anchor >= 0, n: c.n } }] : [];
      }
      return [{ key, text: v.text, anchor: at(v.anchor), ...(v.question ? { question: v.question } : {}), ...(open.has(key) ? {} : { outcome: v.answered ? "answered" : "closed" }) }];
    });
  }, []);
}

/** Opens Waiting on you filtered to session skey, at item key ("" the first). */
export function openWaiting(skey: string, key = "") {
  store.openQueue(key, store.besideHow(), skey);
}

/**
 * The session window's slot for what waits: a chat that is an ask has its
 * ask line (AskWaitLine); a chat that is no ask, or a throw there, today's
 * count (CountLink).
 */
export function WaitingLink({ skey }: { skey: string }) {
  return (
    <AskLayer where="title bar: what the ask waits on" fallback={<CountLink skey={skey} />}>
      <AskWaitLine skey={skey} />
    </AskLayer>
  );
}

/** What chat skey's ask waits on, read from its host's model: undefined when it is no ask (or a throw), and the slot is today's. */
function useAskWait(skey: string): (AskWait & { go?: WaitGo }) | undefined {
  const hosts = store.useStore((s) => s.hosts);
  const sess = store.useStore((s) => s.sessions[skey]);
  const st = usePlans({ hosts });
  const host = skey.slice(0, skey.indexOf("/"));
  const id = skey.slice(skey.lastIndexOf("/") + 1);
  const models = useModels(hosts.some((h) => h.name === host && h.reachable) ? [host] : []);
  const byChat = useMemo(() => askSafe("title bar: the asks", () => asksByChat(models), undefined), [models]);
  return askSafe(
    "title bar: what the ask waits on",
    () => {
      const a = byChat?.get(host + "\n" + id);
      if (!a) return undefined;
      const items = itemsOf(skey, st).map((x) => x.it);
      const w = askWait(a, items, byChat);
      return w.on === "you" ? { ...w, go: waitGo(skey, items, sess, stepNeedOf(a)) } : w; // a node's wait as read: its parts are read as it draws
    },
    undefined,
  );
}

/**
 * The ask's line in the slot (docs/notes/desk-asks.md phase d): "Waiting
 * on you · <the first item>" (+N) with Review or Answer, the queue at it;
 * "Waiting on fix-login · idle" with Open, the deepest node's chat; hidden
 * when nothing waits. The act at the right.
 */
export function AskWaitLine({ skey }: { skey: string }) {
  const w = useAskWait(skey);
  if (!w) return <CountLink skey={skey} />;
  if (w.on === "none") return null;
  if (w.on === "you") {
    const act = w.act;
    const go = w.go ?? { n: 0, tip: "Open Waiting on you: this chat's asks and proposals, and its sub-agents'", open: () => openWaiting(skey) }; // its model says it needs you, nothing listed: the chat's own list
    return (
      <span className="waitLine you">
        <span className="waitDot" aria-hidden="true" />
        {/* Every "waiting on you" opens what waits (stepask.ts waitGo; Carl 2026-12-30: it was unclickable). */}
        <button type="button" className="waitWhat" title={go.tip} onClick={() => toCard(skey) || go.open()}>
          <span className="waitName">{(go.words && !w.what ? go.words.replace(/^w/, "W") : "Waiting on you") + (w.what ? " · " + w.what : "")}</span>
          {w.more > 0 && <span className="waitQuiet">{" +" + w.more}</span>}
        </button>
        {act && (
          <button type="button" className="waitAct" onClick={() => toCard(skey, act.key) || openLineItem(skey, act.key)} aria-label={`${act.label} ${w.what}`.trim()} title={go.tip}>
            {act.label}
          </button>
        )}
      </span>
    );
  }
  const n = w.node;
  return (
    <span className="waitLine">
      <span className="waitWhat" title={"Waiting on " + w.path}>
        <span className="waitName">{"Waiting on " + w.name}</span>
        <span className="waitQuiet">{" · " + w.state}</span>
      </span>
      <button type="button" className="waitAct" onClick={() => openNode(n)} aria-label={"Open " + w.name}>
        Open
      </button>
    </span>
  );
}

/** Opens a node's chat as the model says to open it (its agent, session id and folder), else by its id. */
function openNode(n: AskNode) {
  if (n.open.agent && n.open.sessionId) store.resumeSession(n.host, n.open.agent, n.open.sessionId, n.open.cwd || n.cwd, store.besideHow());
  else store.openAgent(n.host, n.id);
}

/**
 * Today's slot: a dot and "N waiting on you", hidden when nothing waits;
 * it opens what waits (stepask.ts waitGo): one item, that ask; several,
 * Waiting on you filtered to this chat and its sub-agents. The chat's own
 * open request counts, so the count and the chat's "waiting" agree.
 */
function CountLink({ skey }: { skey: string }) {
  const hosts = store.useStore((s) => s.hosts);
  const sess = store.useStore((s) => s.sessions[skey]);
  const st = usePlans({ hosts });
  const go = askSafe("title bar: what waits", () => waitGo(skey, itemsOf(skey, st).map((x) => x.it), sess), undefined);
  if (!go) return null;
  return (
    <button type="button" className="waitLink" onClick={() => toCard(skey) || go.open()} title={go.tip}>
      <span className="waitDot" aria-hidden="true" />
      {go.words ?? `${go.n} waiting on you`}
    </button>
  );
}

/**
 * The title bar's jump (docs/asks.md increment c): scrolls chat skey's log
 * to its latest open card and marks it; each click after steps to the
 * next older open card, and after the oldest back to the latest. The
 * cursor is the marked card itself (askLineMark), so a card answered or
 * added in between needs no index kept. False when the log draws no open
 * card (the chat not on screen, or the card older than the log draws):
 * the caller opens what waits instead.
 */
export function toCard(skey: string, key?: string, open = true): boolean {
  const log = [...document.querySelectorAll<HTMLElement>(".log[data-chat]")].find((el) => el.dataset.chat === skey);
  if (!log) return false;
  const cards = [...log.querySelectorAll<HTMLElement>(".askLine.waiting")]; // column-reverse: the newest first
  if (cards.length === 0) return false;
  if (key !== undefined) {
    // The line's act: that item's card, opened (the live question's form in place, any other's Full Ask View).
    const live = key.slice(key.indexOf("\n") + 1).startsWith("live:");
    const card = cards.find((c) => c.dataset.ask === (live ? "live" : key));
    if (!card) return false;
    for (const c of log.querySelectorAll(".askLineMark")) c.classList.remove("askLineMark");
    card.classList.add("askLineMark");
    card.scrollIntoView?.({ block: "center", behavior: "smooth" });
    if (open) card.querySelector<HTMLButtonElement>(".askLineAct")?.click();
    return true;
  }
  const at = cards.findIndex((c) => c.classList.contains("askLineMark"));
  const next = cards[(at + 1) % cards.length];
  for (const c of log.querySelectorAll(".askLineMark")) c.classList.remove("askLineMark");
  next.classList.add("askLineMark");
  next.scrollIntoView?.({ block: "center", behavior: "smooth" });
  return true;
}

/**
 * The condensed card in the chat (docs/asks.md "Where an ask renders",
 * increment a; Carl 2026-12-30: "an in-conversation card that shows the
 * ask"). Open: what it wants, and its act at the right (Review a
 * proposal, Answer the rest); a click on its text expands it too. Closed:
 * one quiet line, how it ended (outcome), no act; its text expands it to
 * its record when onOpen is given. Approve is not on the condensed card:
 * an approval sends the hash of the text it was shown (askcopy.ts), so it
 * is given where the text is, expanded.
 */
export function AskLine({ text, outcome, onOpen, expanded, askKey: key }: { text: string; outcome?: string; onOpen?: () => void; /** Its item, for the title bar's act (toCard): its queue key, "live" for the chat's live question. */ askKey?: string; /** The live question's form, answered here: drawn under the line, which scrolls to it and marks it. */ expanded?: React.ReactNode }) {
  const review = /^(Proposed:|.+ proposed:)/.test(text);
  const open = !outcome && !!onOpen;
  const card = useRef<HTMLDivElement>(null);
  const shown = !!expanded;
  useEffect(() => {
    const el = card.current;
    if (!shown || !el) return;
    for (const c of el.closest(".log")?.querySelectorAll(".askLineMark") ?? []) c.classList.remove("askLineMark");
    el.classList.add("askLineMark");
    el.scrollIntoView?.({ block: "nearest", behavior: "smooth" });
  }, [shown]);
  if (expanded)
    return (
      <div className="msg askLine askCardOpen waiting" ref={card} data-ask={key}>
        <span className="askLineText">{text}</span>
        {expanded}
      </div>
    );
  return (
    <div className={"msg askLine" + (open ? " waiting" : "")} data-ask={key}>
      <span className="askLineText">
        {onOpen ? (
          <button type="button" className="askLineGo" onClick={onOpen} title={open ? (review ? "Open it to approve or reject" : "Open it to answer") : "Open its record"}>
            {text}
          </button>
        ) : (
          text
        )}
        {outcome && ` · ${outcome}`}
      </span>
      {open && (
        <button type="button" className="askLineAct" onClick={onOpen}>
          {review ? "Review" : "Answer"}
        </button>
      )}
    </div>
  );
}

// The card the index asked for, by chat (openCard): its key, and whether
// to open it there (the live question's form, a step's) or only mark it
// (its Full Ask View is open already). Taken once the chat draws it.
const wanted = new Map<string, { key: string; open: boolean }>();

/** Marks (and opens) the card chat skey was opened for, once its log draws it (ChatLog's effect, after each draw). */
export function takeWantedCard(skey: string) {
  const w = wanted.get(skey);
  if (w && toCard(skey, w.key, w.open)) wanted.delete(skey);
}

/**
 * The index opens the card (docs/asks.md increment e): Waiting on you's
 * rows, the chat's details' Needs you, a review's Discuss, the empty
 * desk. Item key's chat (the asking chat: a sub-agent's ask, its own) is
 * opened, scrolled to the card and the card marked; an ask's Full Ask View
 * beside it (openAskFull), the live question's form in place. A step
 * item (no ask) is its chat's line, opened. An item not listed: the
 * queue at it, the one place that knows it.
 */
export function openCard(key: string, how: wm.How = "new", known?: PlanAsk) {
  const st = plansNow();
  const a = known ?? [...st.asks, ...st.elsewhere, ...st.closed].find((x) => askKey(x) === key); // known: the ask as the caller read it (the host's model's, before /plans lists it)
  const step = a ? undefined : st.askSteps.find((x) => x.host + "\n" + x.id === key);
  const s = a ?? (step && (step.ownerSession ?? step.parent));
  const host = a?.host ?? step?.host;
  if (!s || !host) return store.openQueue(key, how);
  const chat = sessionKey(host, s.agent, s.sessionId);
  store.resumeSession(host, s.agent, s.sessionId, s.cwd, how);
  const full = !!a && !a.live;
  if (full) store.openAskFull(a.host, a.id, a);
  wanted.set(chat, { key, open: !full });
  // The phone: the Full Ask View is the screen, and the chat's log, drawn
  // until React draws it, goes; a mark made in it now is lost. Its next
  // draw (Back) takes the card instead.
  if (!(full && store.get().phone)) takeWantedCard(chat);
}

/**
 * Opens ask id on host from anywhere but its own card: open, its card in
 * its chat (openCard); closed, or not listed, its Full Ask View alone
 * (openAskFull), its record: the chat marks only a card that waits.
 */
export function openAsk(host: string, id: string, how: wm.How = "new", known?: PlanAsk) {
  const st = plansNow();
  const a = known ?? [...st.asks, ...st.elsewhere].find((x) => x.host === host && x.id === id);
  if (a && !a.status) return openCard(askKey(a), how, a);
  store.openAskFull(host, id, known);
}

/**
 * A sub-agent's light card (docs/asks.md increment d): its name and title,
 * its state in the side bar's words, and Open at the right, its chat (the
 * Full Ask View of a sub-agent's ask is its own chat). Marked waiting, for
 * the title bar's jump, while it waits on the person.
 */
export function SubLine({ text, word, waiting, node }: { text: string; word: string; waiting: boolean; node: AskNode }) {
  const open = () => openNode(node);
  return (
    <div className={"msg askLine subCard" + (waiting ? " waiting" : "")} data-ask={"sub:" + node.id}>
      <button type="button" className="askLineGo subTitle" onClick={open} title={text}>
        {text}
      </button>
      <span className="subState">{word}</span>
      <button type="button" className="askLineAct" onClick={open}>
        Open
      </button>
    </div>
  );
}

/**
 * The chat's sub-agents in one line at its end (Carl's beta, 2026-12-30:
 * 28 rows one after another): "28 sub-agents: 1 waiting on you, 25 done,
 * 2 working", Open at the right unfolding them all, one row each in their
 * order; then each open one (working, waiting on you) the log does not
 * draw at its call, a row of its own.
 */
export function SubsLine({ subs }: { subs: ChatAskLine[] }) {
  const [shown, setShown] = useState(false);
  const all = subs.filter((l) => l.sub).sort((x, y) => x.sub!.n - y.sub!.n);
  const loose = all.filter((l) => l.sub!.open && !l.sub!.anchored);
  const row = (l: ChatAskLine) => <SubLine key={l.key} text={l.text} word={l.sub!.word} waiting={l.sub!.waiting} node={l.sub!.node} />;
  return (
    <div className="msg subsLine">
      <div className="msg askLine">
        <span className="askLineText">{subsCount(all.map((l) => ({ word: l.sub!.word })))}</span>
        <button type="button" className="askLineAct" aria-expanded={shown} onClick={() => setShown((v) => !v)}>
          {shown ? "Fold" : "Open"}
        </button>
      </div>
      {shown ? all.map(row) : loose.map(row)}
    </div>
  );
}

/**
 * Opens a chat line's item in full (the condensed card's expand): its ask
 * by its queue key (askKey: host and id) with openAskFull, else (a step
 * item) Waiting on you at it, filtered to the chat.
 */
export function openLineItem(skey: string, key: string) {
  const st = plansNow();
  const a = [...st.asks, ...st.elsewhere, ...st.closed].find((x) => askKey(x) === key);
  if (a && !a.live) return store.openAskFull(a.host, a.id);
  const step = st.askSteps.find((x) => x.host + "\n" + x.id === key);
  if (step) return openStepAsk(step.host, step.plan, step.step); // a step waiting on the person: its ask, else its place in its plan
  openWaiting(skey, key);
}

/**
 * How a question the chat asked and the agent withdrew ended (Carl
 * 2026-12-30: "no longer asked (answered elsewhere, or the turn ended)"
 * said neither): its closed ask of that question in session skey, by
 * whom and with what, else that the turn ended.
 */
export function withdrawnWords(skey: string, question: string): string {
  const st = plansNow();
  const q = question.trim();
  const a = [...st.answered, ...st.closed].findLast((x) => sessionKey(x.host, x.agent, x.sessionId) === skey && (x.question ?? "").trim() === q);
  if (!a) return "the turn ended";
  const words = a.answer?.words?.trim();
  const by = a.answer?.by ? "answered by " + a.answer.by : "you answered"; // the person's answer has no by
  return a.status && a.status !== "answered" ? a.status : words ? `${by}: ${words.split("\n")[0]}` : by;
}

/** How many of your asks in chat skey and its sub-agents are open: Your asks N's number. */
export function useYourAsksCount(skey: string): number {
  const hosts = store.useStore((s) => s.hosts);
  return openCount(useYours({ hosts }), skey);
}

/** The session window's count of your asks: "Your asks N", this chat's open ones and its sub-agents', hidden at 0; it opens Your asks filtered to them. */
export function YourAsksLink({ skey }: { skey: string }) {
  const n = useYourAsksCount(skey);
  if (n === 0) return null;
  return (
    <button type="button" className="waitLink" onClick={() => store.openYourAsks("open", store.besideHow(), skey)} title="Open Your asks: what you asked in this chat and its sub-agents">
      Your asks {n}
    </button>
  );
}

/** An item's question as `dunctl ask` gave it, for matching its call in the log. */
function questionOf(it: QueueItem): string {
  return (it.kind === "step" ? it.s.question || it.s.title : it.a.question || it.a.stepTitle || "").trim();
}

/**
 * How each call that put something to the person ended, by its tool
 * call's id: each notice of an answer goes to the oldest call with its
 * question that has none yet (a proposal sent back and proposed again has
 * the same question, and two outcomes). Read in the log's order.
 */
export function callOutcomes(items: Item[], tools: Record<string, ToolCall>): Map<string, string> {
  const out = new Map<string, string>();
  const waiting = new Map<string, string[]>();
  for (const it of items) {
    if (it.kind === "tool") {
      const c = callToPerson(tools[it.id]);
      if (c) waiting.set(c.question, [...(waiting.get(c.question) ?? []), it.id]);
    } else if (it.kind === "user" && it.auto) {
      const r = resolutionOf(it.text);
      const ids = r && waiting.get(r.question.trim());
      if (r && ids && ids.length) out.set(ids.shift()!, outcomeOf(r));
    }
  }
  return out;
}

/** How each `dunctl ask` question in items ended, by question: what the person decided ("you chose \"Keep it\""), as its notice said it, else how it ended. */
export function resolvedAsks(items: Item[]): Map<string, string> {
  const out = new Map<string, string>();
  for (const it of items) {
    if (it.kind !== "user" || !it.auto) continue;
    const r = resolutionOf(it.text);
    if (r) out.set(r.question.trim(), outcomeOf(r));
  }
  return out;
}

