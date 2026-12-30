import { folderName, sessionKey, sessionName } from "../hosts";
import { shortTitle } from "../nav/model";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactElement } from "react";
import { Markdown } from "../markdown/Markdown";
import { ImageStrip } from "../images/ImageStrip";
import { ImageScope, ImageSet, SessionImages } from "../images/ctx";
import { itemImages, markdownImages, sessionImages } from "../images/set";
import { RefStrip } from "../refs/RefStrip";
import { ResOpenContext } from "../refs/adder";
import { baseName } from "../artifact/res";
import { FormHostContext, ItemAt, saidAfter, type FormHost } from "../markdown/formhost";
import { caretOnClick } from "./clickfocus";
import { askTitle, cfgReloadStatus, phasesStatus, queuedItem, startFailedAt, startFailedLine, startWords, STARTUP_STALE_MS, startupLive, type Phases, type Item, type ToolCall } from "../session";
import { ToolCard } from "../tools/ToolCard";
import { ToolRun, type Entry } from "../tools/ToolRun";
import { Think } from "../tools/Think";
import { demoteStepHeads } from "../tools/think";
import { turnStart } from "../tools/hold";
import { Prof, useMutations } from "../debug/prof";
import { rec } from "../debug/recorder";
import { blockAt, groupLog, startOf as startOfBlock, type Grouping } from "../tools/groups";
import * as fold from "../tools/fold";
import { foldKey } from "../tools/ToolsMenu";
import * as store from "../store";
import * as drafts from "../drafts";
import { ChatComposer, attachTo, nowKeys } from "./ChatComposer";
import { focusComposer, onLatest, useChatSession, type Pending } from "./chat";
import { endOf, grown, later, MOST, nextWin, PAGE, shifted, trimmed, type Win } from "../logwin";
import { blocksOf, preview, undelivered, type Queued } from "../queue";
import { FormCard } from "../forms/FormCard";
import { Answered, ChoiceList } from "../forms/ChoiceList";
import type { Session } from "../session";
import "../agents/agents.css";
import { MakerLink } from "../tools/maker";
import { useChain, useKids } from "../model/chain";
import { UpLink } from "./UpLink";
import { AskCard, PermissionCard } from "../plans/AskCard";
import { AskLayer, askSafe } from "../asklayer";
import { liveAskOf, refreshPlans } from "../plans/plans";
import { AskLine as AskLineOf, answerNotice as answerNoticeOf, autoTrace, callOutcomes as callOutcomesOf, callToPerson as callToPersonOf, changesPlans as changesPlansOf, resolvedAsks as resolvedAsksOf, openLineItem, SubLine as SubLineOf, SubsLine as SubsLineOf, takeWantedCard, useChatAsks, withdrawnWords, type ChatAskLine } from "../plans/ChatAsks";
import { spawnOfCall } from "../plans/askcall";
import { isPersonAsk } from "../forms/form";
import { FailedOnFolder } from "../MissingFolder";
import { noFolder } from "../folders";
import { subOf } from "../address";


/** One item of the log. Memoized: an item is a new object only when it
 *  changes (session.ts), so a streamed chunk renders the last row only. */
// The chat's ask parts are the ask layer's (asklayer.tsx): a throw in one
// leaves the chat as it is with no ask data, its rows, tools and composer.
const AskLine = (p: Parameters<typeof AskLineOf>[0]) => (
  <AskLayer where="chat: an ask's line">
    <AskLineOf {...p} />
  </AskLayer>
);
const SubLine = (p: Parameters<typeof SubLineOf>[0]) => (
  <AskLayer where="chat: a sub-agent's card">
    <SubLineOf {...p} />
  </AskLayer>
);
const SubsLine = (p: Parameters<typeof SubsLineOf>[0]) => (
  <AskLayer where="chat: its sub-agents' line">
    <SubsLineOf {...p} />
  </AskLayer>
);
const answerNotice = (text: string) => askSafe("chat: an answer's notice", () => answerNoticeOf(text), false);
const callToPerson = (t: Parameters<typeof callToPersonOf>[0]) => askSafe("chat: a call to the person", () => callToPersonOf(t), undefined);
const changesPlans = (t: Parameters<typeof changesPlansOf>[0]) => askSafe("chat: a plan call", () => changesPlansOf(t), false);
const callOutcomes = (items: Item[], tools: Record<string, ToolCall>) => askSafe("chat: the calls' outcomes", () => callOutcomesOf(items, tools), new Map<string, string>());
const resolvedAsks = (items: Item[]) => askSafe("chat: the answered asks", () => resolvedAsksOf(items), new Map<string, string>());

type RowProps = { it: Item; t?: ToolCall; cwd: string; host: string; at: number; skey: string; live?: boolean; active?: boolean; q?: QRow; /** The person's question this form line is, open now: its "open" (Waiting on you at it). */ asking?: () => void; /** Its form, answered in place, once opened (liveForm). */ expanded?: React.ReactNode; /** A withdrawn question's: the chat asks it again now (its open request, or a later form of it). */ reasked?: boolean; /** A `dunctl ask` or `dunctl propose` call: its line, drawn in place of the call (callToPerson). */ askLine?: CallAsk; /** A sub-agent's first message, its brief from its parent (named): folded, it is not the person's. */ briefFrom?: string; /** The engine did not start, why: said under this message, the person's that waits (session.ts startFailedAt). */ startFailed?: string };
/** A `dunctl ask` call's line: what it asked, and "open" or how it ended. */
type CallAsk = { text: string; outcome?: string; onOpen?: () => void; /** Its item's queue key, once listed (AskLine askKey). */ key?: string; /** Not listed yet: "Reading…", no act (never the queue from a chat). */ reading?: boolean };
/** A queued message's row (queue.ts): its state and what can be done to it. */
type QRow = { state: Queued["state"]; now?: () => void; remove?: () => void; /** Back into the composer, out of the queue. */ edit?: () => void; /** The session is not ready (starting, reconnecting): it waits on this device. */ waiting?: boolean; /** The chat is not made yet (a discussion's first message, store.queuePending). */ starting?: boolean };
const Row = memo(function Row(p: RowProps) {
  const { it, t, cwd, host, at } = p;
  // The images a viewer opened here pages through (images/set.ts).
  const imgs = it.kind === "user" || it.kind === "agent" || it.kind === "tool" ? itemImages(it, t, cwd, host, at) : null;
  const row = RowBody(p);
  return imgs && imgs.length > 0 ? <ImageSet.Provider value={imgs}>{row}</ImageSet.Provider> : row;
});

function RowBody({ it, t, cwd, host, at, skey, live, active, q, asking, expanded, reasked, askLine, briefFrom, startFailed }: RowProps) {
  if ("nudge" in it && it.nudge) return null; // the rename nudge's turn (session.ts)
  switch (it.kind) {
    case "user":
      // A discussion's brief, in its system prompt (harness discuss.go): one folded line at the top of its chat.
      if (it.instr?.kind === "brief")
        return (
          <details className="msg instr brief">
            <summary>{briefLine(it.text)}</summary>
            <Markdown text={it.text} cwd={cwd} host={host} />
          </details>
        );
      if (it.instr)
        return (
          <details className="msg instr">
            <summary>
              {it.instr.kind === "teardown" ? "Teardown" : "Startup"} instructions from {it.instr.from}
            </summary>
            <Markdown text={it.text} cwd={cwd} host={host} />
            {it.instr.file && <span className="instrFile mono">{it.instr.file}</span>}
          </details>
        );
      // A sub-agent's brief: its parent's words to it, folded to one line
      // (the first desk round: a discussion showed its whole brief, "Discuss
      // one item with the person: …", as if the person had written it).
      if (briefFrom)
        return (
          <details className="msg instr brief">
            <summary>What {briefFrom} asked it to do</summary>
            <Markdown text={it.text} cwd={cwd} host={host} />
          </details>
        );
      // dun's or dund's own message to the model: one quiet line of what happened (ChatAsks.tsx autoTrace).
      // The person's answer to a question: its question's line says it (ChatAsks.tsx resolvedAsks).
      if (it.auto && answerNotice(it.text)) return null;
      if (it.auto)
        return (
          <div className="msg note auto trace" title={it.text.trim()}>
            {autoTrace(it.text)}
          </div>
        );
      // A queued message is this same bubble with its state below (queue.ts):
      // the row stays when it is sent, and only the mark goes. A message dun
      // queued while a turn ran (session.ts's _dun/queue) draws the same way:
      // its row rendered in the conversation and stays there — queued while
      // it waits, said as a steered message is once the model has it. The
      // strip above the composer carries the desk's own held and steering
      // messages, which dun never says here.
      const waiting = it.queue?.state === "queued";
      const sent = it.steered || it.queue?.state === "delivered";
      return (
        <div className={"msg user" + (sent ? " steered" : "") + (it.from ? " fromSession" : "") + (q ? " queued" : "")}>
          {it.from && <span className="fromMark">from {it.from}</span>}
          {it.text.trim()}
          {it.images && <ImageStrip imgs={it.images} host={host} />}
          {waiting && (
            <span className="steerMark" title="The model reads it with its next tool result, or as the next turn's input">
              queued
            </span>
          )}
          {startFailed && <span className="steerMark startFailed">{startFailedLine(startFailed)}</span>}

          {q && (
            <span className="steerMark qMark" title={(q.starting ? startLabel : q.waiting && q.state === "queued" ? waitLabel : queuedLabel[q.state])[1]}>
              <span className="qState">{(q.starting ? startLabel : q.waiting && q.state === "queued" ? waitLabel : queuedLabel[q.state])[0]}</span>
              {q.edit && (
                <button type="button" className="qNow" title="Back into the message box, to change it" onClick={q.edit}>
                  edit
                </button>
              )}
              {q.now && (
                <button type="button" className="qNow" title={`Stop the turn and send this now (${nowKeys})`} onClick={q.now}>
                  now
                </button>
              )}
              {q.remove && (
                <button type="button" className="qX" aria-label="Remove this message" title="Remove" onClick={q.remove}>
                  ×
                </button>
              )}
            </span>
          )}
        </div>
      );
    case "agent":
      return (
        <div className="msg agent">
          <ItemAt.Provider value={at}>
            <Markdown text={demoteStepHeads(it.text)} cwd={cwd} host={host} />
          </ItemAt.Provider>
          {it.images && <ImageStrip imgs={it.images} host={host} />}
          <RefStrip text={it.text} host={host} cwd={cwd} shown={shownPaths(it.text, cwd)} />
        </div>
      );
    case "thought": // one line, its text below while its turn runs (tools/Think.tsx)
      return <Think skey={skey} at={at} text={it.text} started={it.started} ended={it.ended} live={!!live} active={!!active} cwd={cwd} host={host} />;
    case "note":
      return <div className="msg note">{it.text}</div>;
    case "form": // asked, and how it was answered (never a secret's value): one line
      // The person's question (ask_user, dunctl ask) is in Waiting on you,
      // not here: one line where it was asked, "open" while it waits, then
      // what they answered (docs/asks.md "Where an ask renders").
      if (isPersonAsk(it.schema)) {
        if (it.outcome?.startsWith("no longer") && reasked) return null; // asked again, open below: one card for it
        const out = it.outcome?.startsWith("no longer") ? withdrawnWords(skey, it.message) : it.outcome && answeredText(it.outcome, it.schema);
        return <AskLine text={"Asked you: " + firstLine(it.message)} outcome={out} onOpen={out ? undefined : asking} expanded={out ? undefined : expanded} askKey={asking ? "live" : undefined} />;
      }
      if (!it.outcome) return null; // open: the question itself is below
      return (
        <div className="msg formLog">
          <Answered question={firstLine(it.message)} answer={it.outcome === "declined" || it.outcome === "cancelled" ? "skipped" : it.outcome} no={/^(declined|cancelled|no longer|not answered)/.test(it.outcome)}>
            {it.message}
          </Answered>
        </div>
      );
    case "answered":
      return (
        <div className="msg formLog">
          <Answered question={it.question} answer={it.answer} no={it.no}>
            {it.detail}
          </Answered>
        </div>
      );
    case "tool":
      if (askLine) return <AskLine text={askLine.text} outcome={askLine.reading ? "Reading…" : askLine.outcome} onOpen={askLine.onOpen} askKey={askLine.key} />;
      return t ? <ToolCard t={t} cwd={cwd} host={host} /> : null;
  }
}

/** Who the composer writes to: the session as the side bar names it, its
 *  folder, then its title's first three words ("greet · Friday release"),
 *  not the agent's id (Carl's first desk round, 2026-12-19: "Message
 *  dun.managed…"). */
export function composerName(s: { title?: string; cwd: string; agent: string }): string {
  const folder = folderName(s.cwd);
  return [folder, shortTitle(s.title, folder)].filter(Boolean).join(" · ") || "the agent";
}

/** A question's first line, for its folded line. */
/** A system-prompt brief's folded line: "Brief · 12 lines". */
export function briefLine(text: string): string {
  if (!text.trim()) return "Brief · starting the discussion…"; // its sub-agent not made yet (chat.ts BRIEF_TO_COME)
  const n = text.trim() ? text.trim().split("\n").length : 0;
  return `Brief · ${n} ${n === 1 ? "line" : "lines"}`;
}

function firstLine(t: string): string {
  const l = t.trim().split("\n")[0];
  return l.length > 120 ? l.slice(0, 120) + "…" : l;
}

/** How a person's question ended, for its line: "you picked A", "you answered: …", "skipped". */
function answeredText(outcome: string, schema: any): string {
  if (outcome === "declined" || outcome === "cancelled") return "skipped";
  if (/^(no longer|not answered|answered$)/.test(outcome)) return outcome;
  const ans = schema?.properties?.answer;
  const opts: unknown[] = Array.isArray(ans?.enum) ? ans.enum : Array.isArray(ans?.items?.enum) ? ans.items.enum : [];
  const picked = outcome.split(", ").every((x) => opts.includes(x));
  return picked ? "you picked " + outcome : "you answered: " + outcome;
}

/** The host files a message's ![](…) already shows, so its previews do not repeat them. */
function shownPaths(text: string, cwd: string): string[] {
  return markdownImages(text, cwd).flatMap((r) => (r.kind === "path" ? [r.path] : []));
}

/** A queued message's mark while the session is not ready: kept on this device (keptqueue.ts) and sent once it is. */
const waitLabel: [string, string] = ["waits for the agent", "Kept on this device until the agent is ready, then sent"];
/** A queued message's mark while its chat is being made (a discussion's sub-agent starting). */
const startLabel: [string, string] = ["queued: starting the discussion…", "Kept on this device; it goes to the discussion once its sub-agent starts"];

const queuedLabel: Record<Queued["state"], [string, string]> = {
  queued: ["next turn", "Held by the desk: sent as the next prompt when this turn ends"],
  sending: ["sending…", "On its way to the agent"],
  steered: ["queued", "The agent has it: the model reads it with its next tool result, or as the next turn's input"],
};

/**
 * What a session's log had when it went (its tab dragged to another
 * tile, or another tab shown in its place), so the next one for the same
 * session starts where it was: the scroll and what is folded. In memory,
 * per page. The draft is drafts.ts's.
 */
interface Kept {
  stick: boolean;
  top: number; // scrollTop, when not stuck to the bottom: the same rows render (win)
  win: Win;
  preClear: number | undefined;
}
const kept = new Map<string, Kept>();

// skey is the session's key (hosts.ts sessionKey): its host, agent and id.
/**
 * A session's conversation and composer: ChatLog over ChatComposer
 * (ChatComposer.tsx), and a drop of files anywhere on it attaches them.
 * discussion: drawn inside another view as its discussion (an ask's
 * full view, plans/AskFullView.tsx: the asking session's chat beside its
 * ask): no plan line, no asks as cards (the view has the ask), no
 * composer's bar but Send. bare: no composer at all (the view's own
 * sends). A phone screen through the shell (phone/Shell.tsx) places the
 * two apart: the log in its content, the composer in its foot.
 */
/** Marks a column-reverse log that has more above (.moreAbove), for its top fade. */
export function moreAbove(el: HTMLElement) {
  el.classList.toggle("moreAbove", el.scrollHeight - el.clientHeight + el.scrollTop > 1);
}

export function SessionTile({ skey, discussion, bare, about, pending, head }: { skey: string; discussion?: boolean; bare?: boolean; /** A discussion's subject drawn as the top of its conversation, in the log's own scroll (an ask's page, yourasks/AskItemView.tsx): it scrolls away as the chat is read up. */ head?: React.ReactNode; /** A discussion's subject, named in its composer (a resource tab's: "Ask about <name>…"). */ about?: string; /** A chat that does not exist yet (a resource tab's item chat before its first message, artifact/ResourceWin.tsx): the same composer over an empty log, its send handed to onSend, which starts the chat with the words. */ pending?: Pending }) {
  const s = useChatSession(skey, pending);
  const phone = store.useStore((st) => st.phone);
  const [dropping, setDropping] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  // Drawn inside another window: opening the session comes here (store.openWinOf).
  const drawn = !!s;
  useEffect(() => {
    const win = discussion && drawn ? root.current?.closest("[data-win]")?.getAttribute("data-win") : null;
    return win ? store.showsSession(win, skey) : undefined;
  }, [discussion, drawn, skey]);
  if (!s) return <div className="pane muted">Reattaching…</div>;
  const hasFiles = (e: React.DragEvent) => Array.from(e.dataTransfer.types).includes("Files");
  return (
    <div
      ref={root}
      className={"pane session" + (dropping ? " dropping" : "")}
      onKeyDown={(e) => foldKey(e, skey)}
      onClick={(e) => {
        // Desktop: a click on nothing focusable puts the caret in the prompt (clickfocus.ts).
        const input = e.currentTarget.querySelector<HTMLTextAreaElement>("form.composer textarea");
        if (phone || s.ended || e.button !== 0 || !input) return;
        if (caretOnClick(e.target, e.currentTarget, window.getSelection())) input.focus({ preventScroll: true });
      }}
      onDragEnter={(e) => {
        if (!hasFiles(e) || s.ended) return;
        e.preventDefault();
        setDropping(true);
      }}
      onDragOver={(e) => {
        if (!hasFiles(e) || s.ended) return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "copy";
        if (!dropping) setDropping(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false);
      }}
      onDrop={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        setDropping(false);
        if (!s.ended) void attachTo(skey, Array.from(e.dataTransfer.files));
      }}
    >
      {dropping && <div className="dropHint">Drop to attach</div>}
      <ChatLog skey={skey} discussion={discussion} head={head} pending={pending} />
      {!bare && <ChatComposer skey={skey} discussion={discussion} about={about} pending={pending} />}
    </div>
  );
}

/**
 * A chat's conversation (its log): its rows, its one scroll, paging older
 * rows in, its head (a discussion's subject, a resource's version line)
 * scrolling away with it. discussion: no plan line, no asks as cards.
 */
export function ChatLog({ skey, discussion, head, pending }: { skey: string; discussion?: boolean; /** The top of the conversation, in the log's own scroll. */ head?: React.ReactNode; pending?: Pending }) {
  const s = useChatSession(skey, pending);
  const handOff = !!pending && !store.get().sessions[skey];
  // Its kept asks and proposals, and its sub-agents' items: a line each
  // where it was made; the cards are in Waiting on you (plans/ChatAsks.tsx).
  // Where each sub-agent was started: the index of its `dunctl agent run` call, by its session id (its card goes under it).
  const spawnAt = useMemo(() => {
    const m = new Map<string, number>();
    s?.items.forEach((it, i) => {
      const id = it.kind === "tool" ? askSafe("chat: a spawn call", () => spawnOfCall(s.tools[it.id]), undefined) : undefined;
      if (id) m.set(id, i);
    });
    return m;
  }, [s?.items, s?.tools]);
  const askLines = useChatAsks(skey, s?.items.length ?? 0, spawnAt);
  // The card the index opened this chat for (ChatAsks.tsx openCard): marked once drawn.
  useEffect(() => {
    if (!discussion) takeWantedCard(skey);
  });
  // The person's live question answered in place (docs/asks.md increment c, Carl: nothing in a chat sends him to the index): the request (rid) whose card shows its form.
  const [qOpen, setQOpen] = useState<string | undefined>();
  // A `dunctl ask` that just ran made a step on its host: read the plans
  // now, not at the next poll, so Waiting on you counts it when the chat
  // says it asked (the first desk round: the side bar said 0 meanwhile).
  const planCalls = s ? Object.values(s.tools).filter((t) => changesPlans(t)).length : 0; // each one ended reads the plans again (askcall.ts changesPlans)
  const wsHost = s?.host;
  useEffect(() => {
    if (planCalls > 0 && wsHost) void refreshPlans(wsHost, true);
  }, [planCalls, wsHost]);
  const phone = store.useStore((st) => st.phone); // Enter is a new line there; Send sends
  // A file a message names opens as a tab of this chat, with its own chat (artifact/ResourceWin.tsx).
  const openNamed = useCallback((path: string) => store.openResource(skey, { key: "file:" + path, kind: "file", name: baseName(path), path, made: "refers to" }), [skey]);
  const [was] = useState(() => kept.get(skey));
  const log = useRef<HTMLDivElement>(null);
  // .moreAbove: there is more to scroll up to (column-reverse: the top is
  // scrollTop = -(scrollHeight - clientHeight)), for the top fade (plans.css);
  // at the very top no line is faded.
  useLayoutEffect(() => { if (log.current) moreAbove(log.current); });
  useMutations(log, !!s); // the debug panel's DOM mutations a second (debug/)
  useStartupStale(s?.startup, s?.hadTurn);
  const stick = useRef(was?.stick ?? true);
  // An older gateway page on its way (showEarlier): the view's distance
  // from the log's bottom when it was asked for, restored when the page
  // lands (s.pageLanded, store.ts loadOlder).
  const olderAnchor = useRef<number | null>(null);
  // The log renders its tail (logwin.ts); "earlier" renders more above,
  // keeping what is on screen where it is.
  const win = useRef<Win>(was?.win ?? { len: 0, from: null });
  const anchor = useRef<number | null>(null); // distance from the bottom before "earlier"
  const topAnchor = useRef<number | null>(null); // distance from the top before rows below change ("later", a trim)
  // After a step, the far end to let go of past MOST rows (logwin.ts trimmed):
  // a render of its own, anchored at the other end.
  const trim = useRef<"up" | "down" | null>(null);
  const bottom = useRef<HTMLDivElement>(null); // the "later" line, when the newest are let go
  // Which way the person last scrolled. A line pages in only from the way
  // they are going (or, at the newest, the top as the tail fills): rows let
  // go at one end cannot bring the line at the other into view and turn the
  // two into a loop (the flashing of Carl 2026-12-11). Our own scrollTop
  // writes (put) are not the person's.
  const [dir, setDir] = useState<"up" | "down" | null>(null);
  const ours = useRef<number | null>(null);
  const put = (el: HTMLElement, top: number) => {
    el.scrollTop = top;
    ours.current = el.scrollTop;
  };
  const lastTop = useRef(was?.top ?? 0);
  const top = useRef<HTMLDivElement>(null);
  const [, redraw] = useState(0);
  const len = s?.items.length ?? 0;
  // Scrolled up: the item count when the person left the bottom (the ↓
  // button says how many came since); null at the bottom.
  const [away, setAway] = useState<number | null>(was && !was.stick ? (was.win?.len ?? null) : null);
  // An older page landed above: the rows below are the same rows, further down.
  const shiftedAt = useRef(s?.pageLanded?.at);
  if (s?.pageLanded && s.pageLanded.at !== shiftedAt.current) {
    shiftedAt.current = s.pageLanded.at;
    win.current = shifted(win.current, s.pageLanded.n);
  }
  win.current = nextWin(win.current, len, stick.current);
  const winFrom = win.current.from ?? 0;
  const end = endOf(win.current);
  const cut = end < len; // scrolled far up: the newest rows are let go
  // What came before dun's last /clear stays folded until asked for.
  const [preClear, setPreClear] = useState<number | undefined>(was?.preClear);
  const foldAt = s?.clearedAt;
  const cleared = foldAt !== undefined && preClear !== foldAt ? foldAt : 0;
  const from = Math.max(winFrom, Math.min(cleared, len));
  const foldedByClear = cleared > 0 && from === cleared;
  // Runs of tool calls (tools/groups.ts), worked out from the last step's:
  // only the log's last run is walked again as it grows.
  const view = (fold.useFolds(), fold.getView());
  const grouping = useRef<{ items: Item[] | null; g: Grouping | null }>({ items: null, g: null });
  if (s && grouping.current.items !== s.items) grouping.current = { items: s.items, g: groupLog(grouping.current.g, s.items, s.clearedAt ?? 0) };
  const showEarlier = () => {
    const el = log.current;
    if (!el) return;
    // The client window has reached its top: page an older window in from
    // the gateway (store.ts loadOlder). The anchor is taken now and put
    // back when the page's items land, however many renders take.
    if (s && s.hasOlder && win.current.from === 0) {
      olderAnchor.current = -el.scrollTop; // distance from the bottom (column-reverse: 0 is the bottom)
      void store.loadOlder(s);
      return;
    }
    if (win.current.from === null || win.current.from === 0) return;
    anchor.current = -el.scrollTop;
    win.current = grown(win.current, stick.current);
    trim.current = "up";
    redraw((n) => n + 1);
  };
  // The "later" line came near: the rows below it render again.
  const showLater = () => {
    const el = log.current;
    if (!el || win.current.to === undefined) return;
    topAnchor.current = el.scrollHeight - el.clientHeight + el.scrollTop;
    win.current = later(win.current);
    trim.current = "down";
    redraw((n) => n + 1);
  };
  useLayoutEffect(() => {
    const el = log.current;
    if (!el) return;
    if (anchor.current !== null) {
      rec.scroll("earlier", -anchor.current, el.scrollTop);
      put(el, -anchor.current);
      anchor.current = null;
    }
    if (topAnchor.current !== null) {
      // column-reverse: the top is at -(scrollHeight - clientHeight).
      const to = topAnchor.current - (el.scrollHeight - el.clientHeight);
      rec.scroll("later", to, el.scrollTop);
      put(el, to);
      topAnchor.current = null;
    }
    const up = trim.current;
    trim.current = null;
    if (up) trimFar(el, up);
  });
  // Past MOST rows the far end goes, anchored at the end that stays.
  const trimFar = (el: HTMLElement, up: "up" | "down") => {
    // Rows, not items: a run of calls folded to its line is one (logwin.ts trimmed).
    const g = view === "expanded" ? null : grouping.current.g;
    const t = trimmed(win.current, up === "up", stick.current, MOST, g?.blocks.map(startOfBlock));
    if (t === win.current) return;
    if (up === "up") topAnchor.current = el.scrollHeight - el.clientHeight + el.scrollTop;
    else anchor.current = -el.scrollTop;
    win.current = t;
    redraw((n) => n + 1);
  };
  // Back at the newest, the older pages held far above are let go
  // (store.ts letGoOlder); "earlier" asks the gateway for them again.
  const pagesHeld = s?.pages?.length ?? 0;
  useEffect(() => {
    if (stick.current && !cut && pagesHeld > 0 && win.current.from !== null) store.letGoOlder(skey, win.current.from - PAGE);
  }, [skey, len, winFrom, pagesHeld, cut]);
  // The newest let go: the "later" line, observed 400px ahead below.
  useEffect(() => {
    const el = bottom.current;
    if (!el || !log.current || !cut) return;
    if (dir !== "down") return;
    const io = new IntersectionObserver((es) => es.some((x) => x.isIntersecting) && showLater(), { root: log.current, rootMargin: "0px 0px 400px 0px" });
    io.observe(el);
    return () => io.disconnect();
  }, [cut, end, dir]);
  // An older page's items: the view goes back where it was when the page
  // lands (the anchor is taken at the click). The signal is the page
  // landing (s.pageLanded, set by store.loadOlder), not the item count: a
  // streamed chunk arriving while the page is a round trip away changes the
  // count too, and would consume the anchor early, leaving the view at a
  // stale distance and the real landing un-restored (the disruptive jump).
  const lastPage = useRef<number | undefined>(undefined);
  useLayoutEffect(() => {
    const el = log.current;
    const landed = s?.pageLanded;
    if (!el || olderAnchor.current === null || !landed || landed.at === lastPage.current) return;
    lastPage.current = landed.at;
    rec.scroll("older-page", -olderAnchor.current, el.scrollTop);
    put(el, -olderAnchor.current);
    olderAnchor.current = null;
    restoredTop.current = el.scrollTop; // the IO must not page on this restore
    trimFar(el, "up");
  });
  // A reattach replaced the log wholesale (a reconnect's windowed replay):
  // keep the person's view — the distance from the bottom they were at —
  // instead of resetting them. At the bottom, column-reverse follows
  // natively; scrolled up, restore the distance (best effort: the window
  // may hold less than they had seen, and the view clamps to what there is).
  const lastReplaced = useRef<number | undefined>(undefined);
  useLayoutEffect(() => {
    const el = log.current;
    const at = s?.replacedAt;
    if (!el || at === undefined || at === lastReplaced.current) return;
    lastReplaced.current = at;
    if (stick.current) return; // at the bottom: native anchoring keeps it
    rec.scroll("reattach", lastTop.current, el.scrollTop);
    put(el, lastTop.current);
  }, [s?.replacedAt]);
  // More renders as the top comes near (or while the tail does not fill
  // the log); observed again whenever it moves. An older page landing
  // restores the view to where it was (olderAnchor above), which moves the
  // sentinel back into the margin — that is our own restore, not the person
  // scrolling, and paging on it would walk the whole log without them
  // asking (the mutate cycle on a long session). Only page when the view
  // has actually moved since the restore.
  const restoredTop = useRef<number | null>(null);
  useEffect(() => {
    const el = top.current;
    if (!el || !log.current || (from === 0 && !s?.hasOlder)) return;
    if (dir === "down" && !stick.current) return; // going down: the top waits
    const io = new IntersectionObserver(
      (es) => {
        const e = es.find((x) => x.isIntersecting);
        const lg = log.current;
        if (!e || !lg) return;
        // In the margin only, just after our own restore: not the person.
        // On screen: they are at the top, and see the "earlier" line.
        const onScreen = e.boundingClientRect.bottom > lg.getBoundingClientRect().top;
        if (!onScreen && restoredTop.current !== null && Math.abs(lg.scrollTop - restoredTop.current) < 40) return;
        showEarlier();
      },
      { root: log.current, rootMargin: "400px 0px 0px 0px" },
    );
    io.observe(el);
    return () => io.disconnect();
    // Again when a page lands: an observer fires only on a change, and a
    // line that was in view before the page and is after would wait for a
    // scroll the top of the log cannot make (Carl 2026-12-15: "Scrolling to
    // the top doesn't load previous messages").
  }, [from, s?.hasOlder, s?.pageLanded?.at, dir]);

  // Kept as it changes (Kept, above), for the next tile of this session:
  // that one renders before this one goes, so it cannot wait for the unmount.
  useLayoutEffect(() => {
    const el = log.current;
    if (el && was && !was.stick) {
      rec.scroll("kept", was.top, el.scrollTop);
      put(el, was.top);
    }
  }, []);
  useLayoutEffect(() => {
    kept.set(skey, { preClear, stick: stick.current, top: lastTop.current, win: win.current });
  });
  // Back to the newest: the ↓ button, and sending, from wherever the
  // composer is (chat.ts toLatest; aw4 i_1ma5cn4z63c0g8zeccvr6x: "when
  // scrolled up the message log, submiting from the composer should jump
  // the user to the bottom").
  const latest = useRef<(behavior: ScrollBehavior) => void>(() => {});
  latest.current = (behavior: ScrollBehavior) => {
    stick.current = true;
    if (win.current.to !== undefined) {
      // The newest were let go: the tail again, rendered before the scroll.
      win.current = { ...win.current, to: undefined, from: null };
      redraw((n) => n + 1);
    }
    setAway(null);
    const k = kept.get(skey);
    if (k) Object.assign(k, { stick: true, top: 0 });
    log.current?.scrollTo({ top: 0, behavior });
  };
  useEffect(() => onLatest(skey, (b) => latest.current(b)), [skey]);

  // A form in a message (markdown/MdForm.tsx) sends its answer as the next
  // message, and reads what was said after it to show it answered.
  const items = s?.items;
  const queued = s?.queued;
  const ended = !!s?.ended;
  const agent = s?.agent ?? "";
  // Every image in the session, gathered when a viewer asks (images/set.ts): rendered rows or not.
  const allImages = useMemo(
    () => () => {
      const x = store.get().sessions[skey];
      return x ? sessionImages(x) : [];
    },
    [skey],
  );
  const formHost = useMemo<FormHost>(
    () => ({
      skey,
      agent,
      send: ended ? undefined : (t) => store.send(skey, t),
      after: (at, until) => saidAfter(items ?? [], queued ?? [], at, until),
    }),
    [skey, agent, items, queued, ended],
  );

  // Each queued message as the item its prompt will make (session.ts queuedItem).
  const qAll = useMemo(() => (queued ?? []).map((q) => ({ q, it: queuedItem(q.id, blocksOf(q.text, q.atts)) ?? ({ kind: "user", text: preview(q) } as Item) })), [queued]);
  // One the log has is drawn there only (queue.ts undelivered): one row per key.
  const qItems = useMemo(() => {
    const left = undelivered(queued ?? [], items ?? []);
    return left === queued ? qAll : qAll.filter(({ q }) => left.includes(q));
  }, [qAll, queued, items]);

  if (!s) return <div className="pane muted">Reattaching…</div>;
  const caps = store.steerCapsOf(skey);
  const toLatest = (behavior: ScrollBehavior) => latest.current(behavior);
  // Its chain up, from the host's model (model/chain.ts): a hosted
  // sub-agent, a plan owner, a stream another chat started in another
  // folder. A model that does not know it: a sub-agent's own session
  // ("<parent>.<n>") links back to its parent's through the one shape
  // read (address.ts subOf).
  const up = useChain(s.host, s.agent, s.id);
  const kids = useKids(s.host, s.agent, s.id);
  const hostedBy = up.length ? undefined : subOf(s.id)?.parent;
  // The person's question open now (ask_user, dunctl ask): in Waiting on
  // you, its line the log's form row for it (the last open one), if any.
  const personQ = s.ask?.method === "elicitation/create" && isPersonAsk(s.ask.params?.requestedSchema);
  let liveFormAt = -1;
  if (personQ) for (let i = s.items.length - 1, x; i >= 0 && liveFormAt < 0; i--) if ((x = s.items[i]).kind === "form" && !x.outcome && isPersonAsk(x.schema)) liveFormAt = i;
  const rid = s.ask?.rid;
  const openQuestion = () => setQOpen(rid);
  // Its form, under its card, once opened: the same FormCard a form the turn needs has.
  const liveForm = personQ && s.ask && qOpen === rid ? <FormCard key={s.ask.rid} ask={s.ask} agent={s.agent} where={`${sessionName(s)} (${s.agent} @ ${s.host})`} /> : undefined;

  return (
    <>
      {(up.length > 0 || kids > 0) && !discussion && <UpLink host={s.host} up={up} kids={kids} phone={phone} />}
      {hostedBy && !discussion && (
        <p className="subOf">
          sub-agent of <MakerLink win={{ host: s.host, agent: s.agent, sessionId: hostedBy, cwd: s.cwd }} />
        </p>
      )}
      <ResOpenContext.Provider value={discussion ? null : openNamed}>
      <FormHostContext.Provider value={formHost}>
        <ImageScope.Provider value={skey}>
        <SessionImages.Provider value={allImages}>
        <Prof id="transcript">
        <div
          className="log"
          ref={log}
          data-chat={discussion ? undefined : skey}
          onScroll={(e) => {
            const el = e.currentTarget;
            // column-reverse: scrollTop 0 is the bottom (newest); scrolled up
            // toward older goes negative. At the bottom means near 0.
            stick.current = !cut && el.scrollTop > -40; // the newest let go: not at the newest
            if (ours.current !== null && Math.abs(el.scrollTop - ours.current) < 2) ours.current = null;
            else if (el.scrollTop !== lastTop.current) {
              const d = el.scrollTop < lastTop.current ? "up" : "down"; // column-reverse: up is negative
              if (d !== dir) setDir(d);
            }
            lastTop.current = el.scrollTop;
            moreAbove(el);
            if (stick.current !== !away) setAway(stick.current ? null : len);
            const k = kept.get(skey);
            if (k) Object.assign(k, { stick: stick.current, top: el.scrollTop });
          }}
        >
          {away !== null && (
            <div className="toLatest">
              <button
                type="button"
                aria-label="Jump to the latest"
                title="Jump to the latest"
                onClick={() => toLatest("smooth")}
              >
                {len > away ? <span className="toLatestN">{len - away} new</span> : null}↓
              </button>
            </div>
          )}
          {/* A discussion's short log reads top down: the item, then the
              messages; the free space under the last one (column-reverse:
              the first child is the bottom, its auto margin takes it). */}
          {head && <div className="logEnd" aria-hidden="true" />}
          {/* column-reverse: the log's children run newest (visual bottom)
              first, so this is the visual order reversed — the status notes
              and plan sit at the bottom, the "earlier" line at the top. */}
          {cut && (
            <div ref={bottom} className="earlier">
              <button type="button" className="linkish" onClick={showLater}>
                {len - end} later
              </button>
            </div>
          )}
          {!cut && <>
          {!s.ended && s.starting && (
            <div className="msg note reconnecting" role="status">
              {s.starting.error ? (
                <FailedOnFolderIf s={s}>
                  The agent did not start: {s.starting.error}{" "}
                  <button type="button" className="linkish" onClick={() => store.retryStart(s.key)}>
                    Retry
                  </button>
                </FailedOnFolderIf>
              ) : (
                (startWords(s) ?? "").replace(/^./, (c) => c.toUpperCase()) + " What you send now waits and goes once it is ready."
              )}
            </div>
          )}
          {!s.ended && !s.starting && !s.connected && !s.pin && (s.stopped || s.retry) && (
            <div className="msg note reconnecting" role="status">
              {s.retry ? `Reconnecting to ${s.agent} (${s.retry})…` : `${s.agent} stopped; starting it again…`} Messages you send meanwhile wait and go when it is back.{" "}
              <button type="button" className="linkish" onClick={() => store.retryNow(s.key)}>
                Retry now
              </button>
            </div>
          )}
          {!s.ended && phasesStatus(s) && (
            <div className="msg note phases" role="status" title={s.startup?.summary ? `startup: ${s.startup.summary}` : undefined}>
              {phasesStatus(s)}
            </div>
          )}
          {!s.ended && cfgReloadStatus(s) && (
            <div className="msg note phases" role="status">
              {cfgReloadStatus(s)}
            </div>
          )}
          {s.pin && <PinBanner s={s} />}
          {s.ended && (
            <div className="msg note reconnecting">
              This session ended: {s.ended}.{" "}
              <button type="button" className="linkish" onClick={() => store.resume(s.key)}>
                Resume
              </button>
            </div>
          )}
          {/* The open request: a tool's permission and a form the turn
              needs typed into stay here; the person's question is a line
              of the log (its form row), or this one when the log has none. */}
          {s.ask &&
            (personQ ? (
              liveFormAt < 0 && <AskLine text={"Asked you: " + firstLine(askTitle(s.ask))} onOpen={discussion ? undefined : openQuestion} expanded={liveForm} askKey="live" />
            ) : s.ask.method === "elicitation/create" ? (
              <FormCard key={s.ask.rid} ask={s.ask} agent={s.agent} where={`${sessionName(s)} (${s.agent} @ ${s.host})`} />
            ) : (
              // A tool's permission is a base control: when the ask card fails, the plain one answers it.
              <AskLayer key={s.ask.rid} where="chat: the live request" fallback={<PermissionCard ask={s.ask} cwd={s.cwd} host={s.host} skey={skey} />}>
                {() => <AskCard a={liveAskOf(s, s.ask!)} ask={s.ask!} chat />}
              </AskLayer>
            ))}
          </>}
          {(() => {
            // The turn running now: its blocks are held (tools/hold.ts), no bounce.
            // Rendered newest first: the log is column-reverse.
            const live = s.working && !s.ended;
            const turn = live ? turnStart(s.items) : s.items.length;
            const last = s.items.length - 1;
            // Each `dunctl ask` call is its question's line, where it was
            // asked: "open" while it waits, then how it ended (the notice of
            // the answer in the log, else the item's line); the item's own
            // line is not drawn again.
            const resolved = callOutcomes(s.items, s.tools);
            // The person's questions open now: the chat's request, and each form not answered yet.
            const openQs = new Set<string>([...(personQ && s.ask ? [askTitle(s.ask).trim()] : []), ...s.items.flatMap((x) => (x.kind === "form" && !x.outcome ? [x.message.trim()] : []))]);
            const asked = new Set<string>();
            const callAsk = (t: ToolCall | undefined): CallAsk | undefined => {
              const c = callToPerson(t);
              if (!c || !t) return undefined;
              const q = c.question;
              asked.add(q);
              // The item's line: the open one first (a proposal sent back and made again has the same question).
              const l = askLines.find((x) => x.question === q && !x.outcome) ?? askLines.find((x) => x.question === q);
              const outcome = resolved.get(t.id) ?? l?.outcome;
              return { text: (c.kind === "ask" ? "Asked you: " : "Proposed: ") + firstLine(q), outcome, onOpen: discussion || outcome || !l ? undefined : () => openLineItem(skey, l.key), key: l?.key, reading: !outcome && !l && !discussion };
            };
            for (const it of s.items) if (it.kind === "tool") callAsk(s.tools[it.id]);
            // A sub-agent's session: its first message is its parent's brief, unless the brief is in its system prompt (a discussion's, shown by its own folded line).
            const sysBrief = s.items.some((x) => x.kind === "user" && x.instr?.kind === "brief");
            const briefAt = hostedBy && !sysBrief ? s.items.findIndex((x) => x.kind === "user" && !x.auto && !x.instr) : -1;
            const briefFrom = hostedBy ? (store.get().sessions[sessionKey(s.host, s.agent, hostedBy)] ? sessionName(store.get().sessions[sessionKey(s.host, s.agent, hostedBy)]!) : folderName(s.cwd) || "its parent") : undefined;
            // A start that failed (session.ts startFailed): under the person's
            // message that waits, else one quiet line at the end of the chat.
            const failAt = startFailedAt(s);
            const failLine = failAt === -1 && s.startFailed ? [<div key="startFailed" className="msg note startFailed">{startFailedLine(s.startFailed.reason)}</div>] : [];
            const row = (at: number) => {
              const it = s.items[at];
              const t = it.kind === "tool" ? s.tools[it.id] : undefined;
              return <Row key={(it.kind === "user" && it.qid) || at} at={at} it={it} t={t} cwd={s.cwd} host={s.workspace} skey={skey} live={live && at === last} active={at >= turn} asking={at === liveFormAt && !discussion ? openQuestion : undefined} expanded={at === liveFormAt ? liveForm : undefined} reasked={it.kind === "form" && !!it.outcome && openQs.has(it.message.trim())} askLine={callAsk(t)} briefFrom={at === briefAt ? briefFrom : undefined} startFailed={at === failAt ? s.startFailed?.reason : undefined} />;
            };
            // Each kept ask's and sub-agent's line before the log row it
            // came before (rows: [its first item, the row], in order).
            const withLines = (rows: [number, ReactElement][]) => {
              const out: ReactElement[] = [];
              // A sub-agent's card at its call only while its work is open; every sub-agent is in the count line at the end (SubsLine).
              const ls = askLines.filter((l) => (l.sub ? l.sub.open && l.sub.anchored : !l.question || !asked.has(l.question))).sort((x, y) => x.anchor - y.anchor || (x.sub?.n ?? 0) - (y.sub?.n ?? 0));
              const subs = askLines.filter((l) => l.sub);
              let k = 0;
              // A line of the plan's own (an ask its import or a write made): how it ended, as its notice says it, else the queue's word.
              const byQ = resolvedAsks(s.items);
              const line = (l: ChatAskLine) => l.sub ? <SubLine key={"ask " + l.key} text={l.text} word={l.sub.word} waiting={l.sub.waiting} node={l.sub.node} /> : <AskLine key={"ask " + l.key} text={l.text} outcome={l.outcome && l.question ? byQ.get(l.question) ?? l.outcome : l.outcome} onOpen={discussion ? undefined : () => openLineItem(skey, l.key)} askKey={l.key} />;
              for (const [at, el] of rows) {
                for (; k < ls.length && ls[k].anchor <= at; k++) out.push(line(ls[k]));
                out.push(el);
              }
              for (; k < ls.length && (!cut || ls[k].anchor < end); k++) out.push(line(ls[k])); // one below the let-go end comes back with its rows
              if (subs.length > 0 && !cut && !discussion && subs.some((l) => !l.sub!.open || !l.sub!.anchored)) out.push(<SubsLine key="subs" subs={subs} />);
              return out;
            };
            // What is queued comes last, in queue order, as the person's
            // messages (queue.ts); in the same list as the items, so the
            // row a sent one becomes (keyed by its qid) is the same row.
            const qrows = qItems.map(({ q, it }, i) => {
              const removable = q.state === "queued" || (q.state === "steered" && caps.unsteer);
              const qr: QRow = {
                state: q.state,
                now: s.working && !s.stopping ? () => store.sendNow(skey) : undefined,
                remove: removable ? () => store.unqueue(skey, q.id) : undefined,
                edit:
                  q.state === "queued" && q.atts.length === 0
                    ? () => {
                        store.unqueue(skey, q.id);
                        const text = drafts.draftText(skey);
                        drafts.setDraft(skey, text.trim() ? q.text + "\n" + text : q.text);
                        focusComposer(skey);
                      }
                    : undefined,
                waiting: !s.connected,
                starting: handOff && q.state === "queued", // a said one the agent has (store.sayPending)
              };
              return <Row key={q.id} at={s.items.length + i} it={it} cwd={s.cwd} host={s.workspace} skey={skey} q={qr} />;
            });
            qrows.reverse();
            if (cut) qrows.length = 0; // the newest let go: what is queued comes back with them
            if (view === "expanded" || !grouping.current.g) return [...failLine, ...qrows, ...withLines(s.items.slice(from, end).map((_, i): [number, ReactElement] => [from + i, row(from + i)])).reverse()];
            // A run that begins above the window is drawn whole.
            const bs = grouping.current.g.blocks;
            const askId = s.ask?.method === "session/request_permission" ? s.ask.params?.toolCall?.toolCallId : undefined;
            const out: [number, ReactElement][] = [];
            for (let k = blockAt(bs, from); k < bs.length; k++) {
              const b = bs[k];
              if ((b.kind === "item" ? b.at : b.start) >= end) break; // let go below (a run across the end is drawn whole)
              if (b.kind === "item") {
                const x = s.items[b.at];
                if (x.kind === "user" && x.auto) continue; // dun's own message to the model: process, shown when the log is expanded
                out.push([b.at, row(b.at)]);
                continue;
              }
              // A `dunctl ask` call is its own line, so the run is cut there.
              let entries: Entry[] = [];
              let start = b.start;
              const flush = (end: number) => {
                if (entries.some((e) => "t" in e)) out.push([start, <Prof key={start} id="tool groups"><ToolRun skey={skey} entries={entries} cwd={s.cwd} host={s.workspace} live={live && k === bs.length - 1 && end === b.end} active={b.end > turn} askId={askId} /></Prof>]);
                entries = [];
              };
              for (let j = b.start; j < b.end; j++) {
                const it = s.items[j];
                if (it.kind === "tool") {
                  const t = s.tools[it.id];
                  if (it.nudge) continue; // the rename nudge's (session.ts)
                  if (t && callToPerson(t)) {
                    flush(j);
                    out.push([j, row(j)]);
                    start = j + 1;
                  } else if (t) entries.push({ at: j, t });
                } else if (it.kind === "thought" && !it.nudge) entries.push({ at: j, thought: it.text, started: it.started, ended: it.ended });
              }
              flush(b.end);
            }
            return [...failLine, ...qrows, ...withLines(out).reverse()];
          })()}
          {(from > 0 || s.hasOlder) && (
            <div ref={top} className="earlier">
              {foldedByClear && from > 0 ? (
                <button type="button" className="linkish" onClick={() => setPreClear(s.clearedAt)}>
                  {from} before /clear{s.conversation ? ` — showing ${s.conversation}` : ""} (the agent no longer sees them)
                </button>
              ) : from > 0 ? (
                <button type="button" className="linkish" onClick={showEarlier}>
                  {from} earlier
                </button>
              ) : (
                <button type="button" className="linkish" onClick={showEarlier}>
                  earlier
                </button>
              )}
            </div>
          )}
          {s.items.length === 0 && !handOff && <p className="muted">{!s.connected && !s.starting && !s.retry && !s.stopped && !s.ended ? "Opening the chat…" : `A new session in ${s.cwd}.`}</p>}
          {/* column-reverse: last is the top. */}
          {head && <div className="logHead">{head}</div>}
        </div>
        </Prof>
        </SessionImages.Provider>
        </ImageScope.Provider>
      </FormHostContext.Provider>
      </ResOpenContext.Provider>
    </>
  );
}

/**
 * The session's agent install is gone or changed (the gateway's pin): it
 * is not started on anything else until the person says so: Continue
 * first, Not now last and muted (a choice list).
 */
/** A start that failed on its folder ("cwd is not a directory") asks what is there and offers to make it (MissingFolder.tsx); any other failure is its line. */
function FailedOnFolderIf({ s, children }: { s: Session; children: React.ReactNode }) {
  if (!s.starting?.error || !noFolder(s.starting.error) || !s.cwd.startsWith("/")) return <>{children}</>;
  return (
    <FailedOnFolder host={s.host} cwd={s.cwd} onRetry={() => store.retryStart(s.key)}>
      {children}
    </FailedOnFolder>
  );
}

function PinBanner({ s }: { s: Session }) {
  const p = s.pin!;
  const pinned = p.pinned.label || [p.pinned.id, p.pinned.version].filter(Boolean).join(" ");
  const def = p.default;
  const defName = def ? def.label || [def.id, def.version].filter(Boolean).join(" ") : "";
  const [busy, setBusy] = useState(false);
  // An update of the install (dun update, the managed dun's update): the
  // same install, at a new version; continuing on it is the plain choice.
  const updated = p.reason === "version" && !!p.current?.version;
  const what = updated
    ? `This session started on ${pinned}, which was updated to ${p.current!.version}. Continue it on ${p.current!.version}?`
    : p.reason === "version"
      ? `This session started on ${pinned}; that install is now another version.`
      : `This session started on ${pinned}, which is no longer on ${s.host}.`;
  return (
    <div className="pinBanner" role="alert">
      <p>{what}</p>
      {p.failed && (
        <p className="hostErr small" role="alert">
          Could not continue it with {defName}: {p.failed}
        </p>
      )}
      <p className="muted small">
        {updated
          ? "It was not started on the new version without asking. Other sessions keep running as they are."
          : `It was not started on anything else. Continue it with ${def ? defName : "an agent on " + s.host}, or leave it as it is.`}
      </p>
      <ChoiceList
        question={updated ? `Continue on ${p.current!.version}?` : "Continue this session?"}
        busy={busy}
        autoFocus={false}
        choices={[
          ...(updated ? [{ id: "current", label: `Continue on ${p.current!.version}` }] : !updated && def ? [{ id: "default", label: `Continue with ${defName}` }] : []),
          { id: "leave", label: "Not now", muted: true },
        ]}
        onPick={(id) => {
          if (id === "leave") return store.leavePinned(s.key);
          setBusy(true);
          void store.continueOn(s.key, id === "current" ? s.agent : undefined).finally(() => setBusy(false));
        }}
      />
    </div>
  );
}

/** Renders again when a start shown goes stale (session.ts STARTUP_STALE_MS):
 *  nothing else may change then, and its line has to go. */
function useStartupStale(startup: Phases | undefined, hadTurn: boolean | undefined) {
  const [, tick] = useState(0);
  const at = startup?.at;
  const live = startupLive({ startup, hadTurn });
  useEffect(() => {
    if (!live || at === undefined) return;
    const t = setTimeout(() => tick((n) => n + 1), Math.max(0, at + STARTUP_STALE_MS - Date.now()) + 50);
    return () => clearTimeout(t);
  }, [live, at]);
}
