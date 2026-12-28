import { folderName, sessionKey, sessionName } from "../hosts";
import { shortTitle } from "../nav/model";
import * as history from "./history";
import { composerKeys } from "./composerkeys";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactElement } from "react";
import { attach, type Attachment } from "../attach";
import { useBrowserRow } from "../browser/BrowserChip";
import { CBar, type Placed } from "./CBar";
import { stepsFor, type Row } from "./cbar";
import { CheckMenu, checkMoreRows, Jobs, jobsRow, ModeMenu, modeMoreRow, PcMenu, pcRows, planRow, PlanPop, UsageStack, WeightPop } from "./Composer";
import { doneWhen, endKind, modeOf, planIcon, running, usageNums, weightOf } from "./composer";
import { layoutConfig } from "../forms/settings";
import { Markdown } from "../markdown/Markdown";
import { ImageStrip } from "../images/ImageStrip";
import { ImageScope, ImageSet, SessionImages } from "../images/ctx";
import { itemImages, markdownImages, sessionImages } from "../images/set";
import { RefStrip } from "../refs/RefStrip";
import { ResOpenContext } from "../refs/adder";
import { baseName } from "../artifact/res";
import { FormHostContext, ItemAt, saidAfter, type FormHost } from "../markdown/formhost";
import { caretOnClick } from "./clickfocus";
import { askTitle, cfgReloadStatus, newSession, phasesStatus, queuedItem, startWords, STARTUP_STALE_MS, startupLive, status, type Phases, type Item, type ToolCall } from "../session";
import { ToolCard } from "../tools/ToolCard";
import { ToolRun, type Entry } from "../tools/ToolRun";
import { Think } from "../tools/Think";
import { demoteStepHeads } from "../tools/think";
import { turnStart } from "../tools/hold";
import { Prof, useMutations } from "../debug/prof";
import { rec } from "../debug/recorder";
import { blockAt, groupLog, type Grouping } from "../tools/groups";
import * as fold from "../tools/fold";
import { foldKey, toolRows, ToolsMenu } from "../tools/ToolsMenu";
import * as store from "../store";
import * as drafts from "../drafts";
import { commandIn, matchCommands, slashQuery } from "../slash";
import { grown, nextFrom, type Win } from "../logwin";
import { blocksOf, preview, undelivered, type Queued } from "../queue";
import { FormCard } from "../forms/FormCard";
import { Answered, ChoiceList } from "../forms/ChoiceList";
import { configRow, usageRow } from "../forms/Settings";
import { IconPlug } from "../EmptyDesk";
import { openMCP } from "../mcp/MCPPanel";
import type { Session } from "../session";
import "../agents/agents.css";
import { StopAsk, useStopPress } from "./StopAsk";
import { MakerLink } from "../tools/maker";
import { subParent } from "../nav/tree";
import { useChain } from "../model/chain";
import { UpLink } from "./UpLink";
import { AskCard, PermissionCard } from "../plans/AskCard";
import { AskLayer, askSafe } from "../asklayer";
import { liveAskOf, refreshPlans } from "../plans/plans";
import { AskLine as AskLineOf, answerNotice as answerNoticeOf, autoTrace, callOutcomes as callOutcomesOf, callToPerson as callToPersonOf, changesPlans as changesPlansOf, resolvedAsks as resolvedAsksOf, openLiveQuestion, openWaiting, useChatAsks, type ChatAskLine } from "../plans/ChatAsks";
import { isPersonAsk } from "../forms/form";

const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
/** The Send now keys' name: ⌘↵ on a Mac, Ctrl+↵ elsewhere. */
const nowKeys = mac ? "⌘↵" : "Ctrl+↵";

/** One item of the log. Memoized: an item is a new object only when it
 *  changes (session.ts), so a streamed chunk renders the last row only. */
// The chat's ask parts are the ask layer's (asklayer.tsx): a throw in one
// leaves the chat as it is with no ask data, its rows, tools and composer.
const AskLine = (p: Parameters<typeof AskLineOf>[0]) => (
  <AskLayer where="chat: an ask's line">
    <AskLineOf {...p} />
  </AskLayer>
);
const answerNotice = (text: string) => askSafe("chat: an answer's notice", () => answerNoticeOf(text), false);
const callToPerson = (t: Parameters<typeof callToPersonOf>[0]) => askSafe("chat: a call to the person", () => callToPersonOf(t), undefined);
const changesPlans = (t: Parameters<typeof changesPlansOf>[0]) => askSafe("chat: a plan call", () => changesPlansOf(t), false);
const callOutcomes = (items: Item[], tools: Record<string, ToolCall>) => askSafe("chat: the calls' outcomes", () => callOutcomesOf(items, tools), new Map<string, string>());
const resolvedAsks = (items: Item[]) => askSafe("chat: the answered asks", () => resolvedAsksOf(items), new Map<string, string>());

type RowProps = { it: Item; t?: ToolCall; cwd: string; host: string; at: number; skey: string; live?: boolean; active?: boolean; q?: QRow; /** The person's question this form line is, open now: its "open" (Waiting on you at it). */ asking?: () => void; /** A `dunctl ask` or `dunctl propose` call: its line, drawn in place of the call (callToPerson). */ askLine?: CallAsk; /** A sub-agent's first message, its brief from its parent (named): folded, it is not the person's. */ briefFrom?: string };
/** A `dunctl ask` call's line: what it asked, and "open" or how it ended. */
type CallAsk = { text: string; outcome?: string; onOpen?: () => void };
/** A queued message's row (queue.ts): its state and what can be done to it. */
type QRow = { state: Queued["state"]; now?: () => void; remove?: () => void; /** Back into the composer, out of the queue. */ edit?: () => void; /** The session is not ready (starting, reconnecting): it waits on this device. */ waiting?: boolean };
const Row = memo(function Row(p: RowProps) {
  const { it, t, cwd, host, at } = p;
  // The images a viewer opened here pages through (images/set.ts).
  const imgs = it.kind === "user" || it.kind === "agent" || it.kind === "tool" ? itemImages(it, t, cwd, host, at) : null;
  const row = RowBody(p);
  return imgs && imgs.length > 0 ? <ImageSet.Provider value={imgs}>{row}</ImageSet.Provider> : row;
});

/** One log row as a session draws it, for another log of a session's items (agents/ChildTile.tsx). */
export const LogRow = Row;

function RowBody({ it, t, cwd, host, at, skey, live, active, q, asking, askLine, briefFrom }: RowProps) {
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

          {q && (
            <span className="steerMark qMark" title={(q.waiting && q.state === "queued" ? waitLabel : queuedLabel[q.state])[1]}>
              <span className="qState">{(q.waiting && q.state === "queued" ? waitLabel : queuedLabel[q.state])[0]}</span>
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
      if (isPersonAsk(it.schema)) return <AskLine text={"Asked you: " + firstLine(it.message)} outcome={it.outcome && answeredText(it.outcome, it.schema)} onOpen={asking} />;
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
      if (askLine) return <AskLine text={askLine.text} outcome={askLine.outcome} onOpen={askLine.onOpen} />;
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

const queuedLabel: Record<Queued["state"], [string, string]> = {
  queued: ["next turn", "Held by the desk: sent as the next prompt when this turn ends"],
  sending: ["sending…", "On its way to the agent"],
  steered: ["queued", "The agent has it: the model reads it with its next tool result, or as the next turn's input"],
};

/**
 * What a session's tile had when it went (its tab dragged to another
 * tile, or another tab shown in its place), so the next one for the same
 * session starts where it was: the draft, its attachments, the scroll.
 * In memory, per page.
 */
interface Kept {
  text: string;
  atts: Attachment[];
  stick: boolean;
  top: number; // scrollTop, when not stuck to the bottom: the same rows render (win)
  win: Win;
  preClear: number | undefined;
}
const kept = new Map<string, Kept>();

// skey is the session's key (hosts.ts sessionKey): its host, agent and id.
/**
 * A session's conversation and composer. discussion: drawn inside another
 * view as its discussion (plans/AskFullView.tsx: the asking session's
 * chat beside its ask): no plan line, no asks as cards (the view has the
 * ask), no composer's bar but Send. bare: no composer at all (the view's
 * own sends).
 */
export function SessionTile({ skey, discussion, bare, about, pending, head }: { skey: string; discussion?: boolean; bare?: boolean; /** A discussion's subject drawn as the top of its conversation, in the log's own scroll (an ask's page, yourasks/AskItemView.tsx): it scrolls away as the chat is read up. */ head?: React.ReactNode; /** A discussion's subject, named in its composer (a resource tab's: "Ask about <name>…"). */ about?: string; /** A chat that does not exist yet (a resource tab's item chat before its first message, artifact/ResourceWin.tsx): the same composer over an empty log, its send handed to onSend, which starts the chat with the words. */ pending?: { host: string; agent: string; cwd: string; onSend: (text: string) => void } }) {
  const held = store.useStore((st) => st.sessions[skey]);
  const pendingHost = pending?.host ?? "", pendingAgent = pending?.agent ?? "", pendingCwd = pending?.cwd ?? "";
  const stand = useMemo(() => (pending ? { ...newSession("", pendingAgent, pendingCwd, pendingHost), key: skey } : undefined), [!!pending, skey, pendingHost, pendingAgent, pendingCwd]); // eslint-disable-line react-hooks/exhaustive-deps
  const s = held ?? stand;
  const handOff = !held && pending ? pending.onSend : undefined;
  // Its kept asks and proposals, and its sub-agents' items: a line each
  // where it was made; the cards are in Waiting on you (plans/ChatAsks.tsx).
  const askLines = useChatAsks(skey, s?.items.length ?? 0);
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
  const [text, setText] = useState(() => was?.text ?? drafts.draftText(skey)); // a reload keeps the draft (drafts.ts)
  const walk = useRef<history.Walk | null>(null); // Up/Down through sent messages (history.ts), until a keystroke
  const [atts, setAtts] = useState<Attachment[]>(was?.atts ?? []);
  const [dropping, setDropping] = useState(false);
  const log = useRef<HTMLDivElement>(null);
  useMutations(log, !!s); // the debug panel's DOM mutations a second (debug/)
  useStartupStale(s?.startup, s?.hadTurn);
  const stick = useRef(was?.stick ?? true);
  // An older gateway page on its way (showEarlier): the view's distance
  // from the log's bottom when it was asked for, restored when the page
  // lands (s.pageLanded, store.ts loadOlder).
  const olderAnchor = useRef<number | null>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const hold = useRef<{ timer?: ReturnType<typeof setTimeout>; fired: boolean }>({ fired: false });
  const [holding, setHolding] = useState(false);
  // The slash menu: the caret (it decides what is being typed), the row
  // picked, and the text Esc closed it for.
  const [caret, setCaret] = useState(0);
  const [pick, setPick] = useState(0);
  const [shut, setShut] = useState<string | null>(null);

  // The field grows with what is typed, up to half the window, and
  // scrolls only past that: a scroll bar on a field that fits was a
  // rounding (a fractional line height measured a pixel short).
  useEffect(() => {
    const el = input.current;
    if (!el) return;
    const fit = () => {
      el.style.height = "auto";
      const cap = Math.round(innerHeight * 0.5);
      const h = el.scrollHeight;
      el.style.height = Math.min(h, cap) + "px";
      el.style.overflowY = h > cap ? "auto" : "hidden";
    };
    fit();
    let w = el.clientWidth;
    let frame = 0;
    // In the next frame: a height set in the observer's own callback is a
    // "ResizeObserver loop" error in the browser's log.
    const ro = new ResizeObserver(() => {
      if (el.clientWidth !== w) {
        w = el.clientWidth; // a narrower tile wraps the text again
        cancelAnimationFrame(frame);
        frame = requestAnimationFrame(fit);
      }
    });
    ro.observe(el);
    addEventListener("resize", fit);
    return () => {
      cancelAnimationFrame(frame);
      ro.disconnect();
      removeEventListener("resize", fit);
    };
  }, [text]);

  // The log renders its tail (logwin.ts); "earlier" renders more above,
  // keeping what is on screen where it is.
  const win = useRef<Win>(was?.win ?? { len: 0, from: null });
  const anchor = useRef<number | null>(null); // distance from the bottom before "earlier"
  const lastTop = useRef(was?.top ?? 0);
  const top = useRef<HTMLDivElement>(null);
  const [, redraw] = useState(0);
  const len = s?.items.length ?? 0;
  // Scrolled up: the item count when the person left the bottom (the ↓
  // button says how many came since); null at the bottom.
  const [away, setAway] = useState<number | null>(was && !was.stick ? (was.win?.len ?? null) : null);
  const winFrom = nextFrom(win.current, len, stick.current);
  win.current = { ...win.current, len, from: winFrom };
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
    redraw((n) => n + 1);
  };
  useLayoutEffect(() => {
    const el = log.current;
    if (el && anchor.current !== null) {
      rec.scroll("earlier", -anchor.current, el.scrollTop);
      el.scrollTop = -anchor.current;
      anchor.current = null;
    }
  });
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
    el.scrollTop = -olderAnchor.current;
    olderAnchor.current = null;
    restoredTop.current = el.scrollTop; // the IO must not page on this restore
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
    el.scrollTop = lastTop.current;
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
  }, [from, s?.hasOlder, s?.pageLanded?.at]);

  // Kept as it changes (Kept, above), for the next tile of this session:
  // that one renders before this one goes, so it cannot wait for the unmount.
  useLayoutEffect(() => {
    const el = log.current;
    if (el && was && !was.stick) {
      rec.scroll("kept", was.top, el.scrollTop);
      el.scrollTop = was.top;
    }
  }, []);
  useLayoutEffect(() => {
    kept.set(skey, { text, atts, preClear, stick: stick.current, top: lastTop.current, win: win.current });
  });
  // The draft, for a reload and for closing the session's last window: a
  // draft keeps the session (drafts.ts, emptyclose.ts).
  useLayoutEffect(() => drafts.setDraft(skey, text, atts.length), [skey, text, atts.length]);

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
  const st = status(s);
  const q = slashQuery(text, caret);
  const menu = q === null || shut === text ? [] : matchCommands(s.commands, q, 8);
  const cur = Math.min(pick, Math.max(menu.length - 1, 0));
  const typed = commandIn(text, s.commands);
  const complete = (name: string) => {
    const rest = text.replace(/^\/\S*\s?/, "");
    const v = "/" + name + " " + rest;
    setText(v);
    setPick(0);
    const at = name.length + 2;
    setCaret(at);
    requestAnimationFrame(() => input.current?.setSelectionRange(at, at));
    input.current?.focus();
  };
  // While the agent works, Stop stands where Send is (composer.ts endKind);
  // once something is typed Send is back and queues (into the turn, or for
  // its end), and Send now (⌘↵) stops the turn and sends.
  const canSend = (!!text.trim() || atts.length > 0) && !s.ended;
  const clear = () => {
    atts.forEach((a) => a.preview && URL.revokeObjectURL(a.preview));
    setText("");
    setAtts([]);
  };
  // Back to the newest: the ↓ button, and sending (aw4
  // i_1ma5cn4z63c0g8zeccvr6x: "when scrolled up the message log,
  // submiting from the composer should jump the user to the bottom").
  const toLatest = (behavior: ScrollBehavior) => {
    stick.current = true;
    setAway(null);
    const k = kept.get(skey);
    if (k) Object.assign(k, { stick: true, top: 0 });
    log.current?.scrollTo({ top: 0, behavior });
  };
  const send = () => {
    if (!canSend) return;
    history.remember(text);
    walk.current = null;
    if (handOff) handOff(text);
    else store.send(skey, text, atts.map((a) => a.block));
    clear();
    toLatest("auto");
  };
  const sendNow = () => {
    if (s.ended) return;
    history.remember(text);
    walk.current = null;
    if (handOff) handOff(text);
    else store.sendNow(skey, text, atts.map((a) => a.block));
    clear();
    toLatest("auto");
  };
  const working = st === "working" || (st === "waiting" && s.working);
  // Stop's two layers (StopAsk.tsx): with something running under the
  // session, Stop asks Stop agent or Stop all; with nothing, it stops.
  const stop = useStopPress(s.host, s.agent, s.id, () => store.cancel(skey));
  const [stopErr, setStopErr] = useState("");
  const [stoppingAll, setStoppingAll] = useState(false);
  const closeStop = stop.close;
  useEffect(() => {
    if (!working) closeStop();
  }, [working]); // eslint-disable-line react-hooks/exhaustive-deps
  const ctx = s.usage ? usageNums(s.usage) : null; // the phone's ring round Send
  const add = async (files: Iterable<File>) => {
    const { ok, refused } = await attach(files, store.promptCaps(s.host, s.agent));
    if (ok.length) setAtts((v) => [...v, ...ok]);
    if (refused.length) store.toast("Not attached: " + refused.join("; "));
    input.current?.focus();
  };
  const drop = (id: string) =>
    setAtts((v) => {
      v.find((a) => a.id === id)?.preview && URL.revokeObjectURL(v.find((a) => a.id === id)!.preview!);
      return v.filter((a) => a.id !== id);
    });
  // Send: a tap sends; a long press picks files to attach.
  const LONG_PRESS = 450;
  const sendPress = {
    onPointerDown: (e: React.PointerEvent) => {
      if (e.button !== 0) return;
      hold.current.fired = false;
      clearTimeout(hold.current.timer);
      setHolding(true);
      hold.current.timer = setTimeout(() => {
        hold.current.fired = true;
        setHolding(false);
        navigator.vibrate?.(15);
        picker.current?.click();
      }, LONG_PRESS);
    },
    onPointerUp: () => {
      clearTimeout(hold.current.timer);
      setHolding(false);
    },
    onPointerLeave: () => {
      clearTimeout(hold.current.timer);
      setHolding(false);
    },
    onPointerCancel: () => {
      clearTimeout(hold.current.timer);
      setHolding(false);
    },
    onContextMenu: (e: React.MouseEvent) => e.preventDefault(),
    onClick: (e: React.MouseEvent) => {
      e.preventDefault();
      if (hold.current.fired) {
        hold.current.fired = false;
        return;
      }
      send();
    },
  };
  // Its chain up, from the host's model (model/chain.ts): a hosted
  // sub-agent, a plan owner, a stream another chat started in another
  // folder. A model that does not know it: a sub-agent's own session
  // ("<parent>.<n>") links back to its parent's by the id's shape, as before.
  const up = useChain(s.host, s.agent, s.id);
  const subOf = up.length ? undefined : subParent(s.id);
  // The person's question open now (ask_user, dunctl ask): in Waiting on
  // you, its line the log's form row for it (the last open one), if any.
  const personQ = s.ask?.method === "elicitation/create" && isPersonAsk(s.ask.params?.requestedSchema);
  let liveFormAt = -1;
  if (personQ) for (let i = s.items.length - 1, x; i >= 0 && liveFormAt < 0; i--) if ((x = s.items[i]).kind === "form" && !x.outcome && isPersonAsk(x.schema)) liveFormAt = i;
  const openQuestion = () => openLiveQuestion(skey);
  const hasFiles = (e: React.DragEvent) => Array.from(e.dataTransfer.types).includes("Files");

  return (
    <div
      className={"pane session" + (dropping ? " dropping" : "")}
      onKeyDown={(e) => foldKey(e, skey)}
      onClick={(e) => {
        // Desktop: a click on nothing focusable puts the caret in the prompt (clickfocus.ts).
        if (phone || s.ended || e.button !== 0 || !input.current) return;
        if (caretOnClick(e.target, e.currentTarget, window.getSelection())) input.current.focus({ preventScroll: true });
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
        if (!s.ended) void add(Array.from(e.dataTransfer.files));
      }}
    >
      {dropping && <div className="dropHint">Drop to attach</div>}
      {up.length > 0 && !discussion && <UpLink host={s.host} up={up} phone={phone} />}
      {subOf && !discussion && (
        <p className="subOf">
          sub-agent of <MakerLink win={{ host: s.host, agent: s.agent, sessionId: subOf, cwd: s.cwd }} />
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
          onScroll={(e) => {
            const el = e.currentTarget;
            // column-reverse: scrollTop 0 is the bottom (newest); scrolled up
            // toward older goes negative. At the bottom means near 0.
            stick.current = el.scrollTop > -40;
            lastTop.current = el.scrollTop;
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
          {/* column-reverse: the log's children run newest (visual bottom)
              first, so this is the visual order reversed — the status notes
              and plan sit at the bottom, the "earlier" line at the top. */}
          {!s.ended && s.starting && (
            <div className="msg note reconnecting" role="status">
              {s.starting.error ? (
                <>
                  The agent did not start: {s.starting.error}{" "}
                  <button type="button" className="linkish" onClick={() => store.retryStart(s.key)}>
                    Retry
                  </button>
                </>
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
              liveFormAt < 0 && <AskLine text={"Asked you: " + firstLine(askTitle(s.ask))} onOpen={discussion ? undefined : () => openLiveQuestion(skey)} />
            ) : s.ask.method === "elicitation/create" ? (
              <FormCard key={s.ask.rid} ask={s.ask} agent={s.agent} where={`${sessionName(s)} (${s.agent} @ ${s.host})`} />
            ) : (
              // A tool's permission is a base control: when the ask card fails, the plain one answers it.
              <AskLayer key={s.ask.rid} where="chat: the live request" fallback={<PermissionCard ask={s.ask} cwd={s.cwd} host={s.host} skey={skey} />}>
                {() => <AskCard a={liveAskOf(s, s.ask!)} ask={s.ask!} chat />}
              </AskLayer>
            ))}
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
            const asked = new Set<string>();
            const callAsk = (t: ToolCall | undefined): CallAsk | undefined => {
              const c = callToPerson(t);
              if (!c || !t) return undefined;
              const q = c.question;
              asked.add(q);
              // The item's line: the open one first (a proposal sent back and made again has the same question).
              const l = askLines.find((x) => x.question === q && !x.outcome) ?? askLines.find((x) => x.question === q);
              const outcome = resolved.get(t.id) ?? l?.outcome;
              return { text: (c.kind === "ask" ? "Asked you: " : "Proposed: ") + firstLine(q), outcome, onOpen: discussion || outcome ? undefined : () => openWaiting(skey, l ? l.key : "") };
            };
            for (const it of s.items) if (it.kind === "tool") callAsk(s.tools[it.id]);
            // A sub-agent's session: its first message is its parent's brief, unless the brief is in its system prompt (a discussion's, shown by its own folded line).
            const sysBrief = s.items.some((x) => x.kind === "user" && x.instr?.kind === "brief");
            const briefAt = subOf && !sysBrief ? s.items.findIndex((x) => x.kind === "user" && !x.auto && !x.instr) : -1;
            const briefFrom = subOf ? (store.get().sessions[sessionKey(s.host, s.agent, subOf)] ? sessionName(store.get().sessions[sessionKey(s.host, s.agent, subOf)]!) : folderName(s.cwd) || "its parent") : undefined;
            const row = (at: number) => {
              const it = s.items[at];
              const t = it.kind === "tool" ? s.tools[it.id] : undefined;
              return <Row key={(it.kind === "user" && it.qid) || at} at={at} it={it} t={t} cwd={s.cwd} host={s.workspace} skey={skey} live={live && at === last} active={at >= turn} asking={at === liveFormAt && !discussion ? openQuestion : undefined} askLine={callAsk(t)} briefFrom={at === briefAt ? briefFrom : undefined} />;
            };
            // Each kept ask's and sub-agent's line before the log row it
            // came before (rows: [its first item, the row], in order).
            const withLines = (rows: [number, ReactElement][]) => {
              const out: ReactElement[] = [];
              const ls = askLines.filter((l) => !l.question || !asked.has(l.question)).sort((x, y) => x.anchor - y.anchor);
              let k = 0;
              // A line of the plan's own (an ask its import or a write made): how it ended, as its notice says it, else the queue's word.
              const byQ = resolvedAsks(s.items);
              const line = (l: ChatAskLine) => <AskLine key={"ask " + l.key} text={l.text} outcome={l.outcome && l.question ? byQ.get(l.question) ?? l.outcome : l.outcome} onOpen={discussion ? undefined : () => openWaiting(skey, l.key)} />;
              for (const [at, el] of rows) {
                for (; k < ls.length && ls[k].anchor <= at; k++) out.push(line(ls[k]));
                out.push(el);
              }
              for (; k < ls.length; k++) out.push(line(ls[k]));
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
                        setText(text.trim() ? q.text + "\n" + text : q.text);
                        input.current?.focus();
                      }
                    : undefined,
                waiting: !s.connected,
              };
              return <Row key={q.id} at={s.items.length + i} it={it} cwd={s.cwd} host={s.workspace} skey={skey} q={qr} />;
            });
            qrows.reverse();
            if (view === "expanded" || !grouping.current.g) return [...qrows, ...withLines(s.items.slice(from).map((_, i): [number, ReactElement] => [from + i, row(from + i)])).reverse()];
            // A run that begins above the window is drawn whole.
            const bs = grouping.current.g.blocks;
            const askId = s.ask?.method === "session/request_permission" ? s.ask.params?.toolCall?.toolCallId : undefined;
            const out: [number, ReactElement][] = [];
            for (let k = blockAt(bs, from); k < bs.length; k++) {
              const b = bs[k];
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
            return [...qrows, ...withLines(out).reverse()];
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
          {/* column-reverse: last is the top; its auto margin keeps it there over a short log. */}
          {head && <div className="logHead">{head}</div>}
        </div>
        </Prof>
        </SessionImages.Provider>
        </ImageScope.Provider>
      </FormHostContext.Provider>
      </ResOpenContext.Provider>
      {!bare && (
      <form
        className="composer"
        onMouseDown={(e) => {
          // A press on the box's background (around the text, between the
          // buttons) puts the caret in the text, as on a text field.
          const t = e.target as HTMLElement;
          if (t.closest("button, a, input, textarea, select, label, [role=button], [role=listbox], [role=menu], [role=dialog], [contenteditable]")) return;
          e.preventDefault();
          input.current?.focus();
        }}
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <div className="cField">
          {atts.length > 0 && (
            <div className="cAtts">
              {atts.map((a) => (
                <span key={a.id} className="cAtt" title={a.name}>
                  {a.preview ? <img src={a.preview} alt="" /> : <span className="cDoc">📄</span>}
                  <span className="cName">{a.name}</span>
                  <button type="button" className="cX" aria-label={"Remove " + a.name} onClick={() => drop(a.id)}>
                    ×
                  </button>
                </span>
              ))}
            </div>
          )}
          {menu.length > 0 && (
            <ul className="cSlash" role="listbox" aria-label="Commands">
              {menu.map((c, i) => (
                <li
                  key={c.name}
                  role="option"
                  aria-selected={i === cur}
                  className={i === cur ? "on" : undefined}
                  onMouseDown={(e) => {
                    e.preventDefault(); // keep the field focused
                    complete(c.name);
                  }}
                >
                  <span className="cSlashName">/{c.name}</span>
                  {c.hint && <span className="cSlashHint">{c.hint}</span>}
                  {c.description && <span className="cSlashDesc">{c.description}</span>}
                </li>
              ))}
            </ul>
          )}
          <label className="sr" htmlFor={"p-" + skey}>
            {discussion ? (about ? `Ask about ${about}` : "Ask about this item") : `Message ${composerName(s)}`}
          </label>
          <textarea
            id={"p-" + skey}
            ref={input}
            rows={1}
            value={text}
            disabled={!!s.ended}
            placeholder={
              working
                ? discussion && about
                  ? `Ask about ${about}… (queued while it replies)`
                  : phone
                  ? "Queue a message…"
                  : `Queue a message · ${nowKeys} send now`
                : discussion
                  ? about
                    ? `Ask about ${about}…`
                    : "Ask about this item…"
                  : s.commands.length
                  ? `Message ${composerName(s)}… (/ for commands)`
                  : `Message ${composerName(s)}…`
            }
            aria-autocomplete="list"
            aria-expanded={menu.length > 0}
            title={typed?.hint ? `/${typed.name} ${typed.hint}` : undefined}
            onChange={(e) => {
              walk.current = null;
              setText(e.target.value);
              setCaret(e.target.selectionStart ?? e.target.value.length);
              setPick(0);
            }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? 0)}
            onPaste={(e) => {
              const files = Array.from(e.clipboardData.files);
              if (files.length) {
                e.preventDefault();
                void add(files);
              }
            }}
            onKeyDown={(e) =>
              // The composer's keys (composerkeys.ts), the slash menu's between.
              composerKeys(
                e,
                {
                  text,
                  set: (v, c) => {
                    setText(v);
                    setCaret(c);
                  },
                  phone,
                  send,
                  sendNow,
                  walk,
                },
                (e) => {
                  if (menu.length === 0) return false;
                  const k = e.key;
                  if (k === "ArrowDown" || k === "ArrowUp") {
                    e.preventDefault();
                    setPick((cur + (k === "ArrowDown" ? 1 : menu.length - 1)) % menu.length);
                    return true;
                  }
                  if (k === "Tab" || (k === "Enter" && !e.shiftKey && menu[cur].name !== q)) {
                    e.preventDefault();
                    complete(menu[cur].name);
                    return true;
                  }
                  if (k === "Escape") {
                    e.preventDefault();
                    e.stopPropagation();
                    setShut(text);
                    return true;
                  }
                  return false;
                },
              )
            }
          />
          {stop.ask && (
            <StopAsk
              d={stop.ask}
              what="this session"
              busy={stoppingAll}
              err={stopErr}
              onClose={() => {
                setStopErr("");
                stop.close();
              }}
              onAgent={() => {
                setStopErr("");
                stop.close();
                store.cancel(skey);
              }}
              onAll={async () => {
                setStoppingAll(true);
                const e = await store.stopAll(s.host, s.agent, s.id);
                setStoppingAll(false);
                if (e) setStopErr(e);
                else {
                  setStopErr("");
                  stop.close();
                }
              }}
            />
          )}
          <ComposerBar
            s={s}
            phone={phone}
            bare={discussion}
            end={
              endKind(working, canSend) === "stop" ? (
                <button
                  type="button"
                  className="cSend stop"
                  aria-label="Stop"
                  title={s.stopping ? "Stopping…" : `Stop: asks first when sub-agents or commands run under it (${nowKeys} stops the turn alone)`}
                  disabled={s.stopping || stop.asking}
                  onClick={() => void stop.press()}
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <rect x="7" y="7" width="10" height="10" rx="2" />
                  </svg>
                </button>
              ) : (
                <button
                  type="submit"
                  className={"cSend" + (canSend ? " ready" : "") + (holding ? " holding" : "")}
                  aria-disabled={!canSend}
                  aria-label={(working ? "Queue (hold to attach files)" : "Send (hold to attach files)") + (phone && ctx ? " · " + ctx.title : "")}
                  title={
                    working
                      ? phone
                        ? "Queue for the agent · hold to attach files"
                        : `Queue for the agent (Enter) · ${nowKeys} stops the turn and sends now`
                      : phone
                        ? "Send · hold to attach files"
                        : "Send (Enter) · hold to attach files, or drop them here"
                  }
                  {...sendPress}
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M12 19V6M6 11.5 12 5.5l6 6" />
                  </svg>
                </button>
              )
            }
          />
        </div>
        <input
          ref={picker}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            const files = Array.from(e.target.files ?? []);
            e.target.value = "";
            if (files.length) void add(files);
          }}
        />
      </form>
      )}
    </div>
  );
}

/** The composer's bar (CBar.tsx, Composer.tsx; docs/dun-acp.md, "The
 *  composer's bar"): the computer (files, terminal, browser), then on
 *  the desktop the tool calls and MCP; the background jobs in the middle;
 *  done when, the model's weight, the plan, the context and cost on the
 *  right. An icon with nothing behind it is not drawn. What does not fit
 *  folds in the order cbar.ts gives. */
function ComposerBar({ s, phone, end, bare }: { s: Session; phone: boolean; end: React.ReactNode; bare?: boolean }) {
  fold.useFolds(); // the tool calls' rows read the view
  const browser = useBrowserRow(s);
  // bare is fixed for a tile: the hooks below never change order. A
  // discussion's chat (an artifact's, a review's) has its spend too.
  if (bare)
    return (
      <div className="cBarBare">
        <UsageStack s={s} />
        {end}
      </div>
    );
  const skey = s.key;
  const l = layoutConfig(s.config);
  const mcp = () => openMCP({ host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd });
  const mcpRow: Row = { kind: "action", label: "MCP servers & rules", onSelect: mcp };
  const pc = pcRows(s, browser);
  if (phone) pc.push(toolRows(skey), mcpRow);
  const items: Placed[] = [{ key: "pc", rows: pc, bar: (extra: Row[]) => <PcMenu s={s} rows={[...pc, ...extra]} browser={!!browser} /> }];
  if (!phone) {
    items.push({ key: "tools", bar: <ToolsMenu skey={skey} />, rows: [toolRows(skey)] });
    items.push({
      key: "mcp",
      rows: [mcpRow],
      bar: (
        <button type="button" className="cIcon" aria-label="Servers and rules for this session" title="MCP servers & rules: this session's, its project's and the host's" onClick={mcp}>
          <IconPlug />
        </button>
      ),
    });
  }
  if (running(s.jobs).length) items.push({ key: "jobs", mid: true, bar: <Jobs s={s} compact={phone} />, compact: <Jobs s={s} compact />, rows: [jobsRow(s)] });
  const m = modeOf(s.modes, s.mode);
  if (m) items.push({ key: "mode", right: true, bar: <ModeMenu s={s} m={m} />, rows: [modeMoreRow(s, m.name)] });
  const d = doneWhen(l);
  if (d) items.push({ key: "check", right: true, bar: <CheckMenu s={s} d={d} />, rows: checkMoreRows(s, d) });
  const w = weightOf(l);
  if (w) items.push({ key: "weight", right: true, bar: <WeightPop s={s} w={w} />, rows: [...l.pickers, ...l.rest].map((o) => configRow(o, skey, s.configBusy?.includes(o.id) ?? false)) });
  const p = planIcon(s.plan, !!s.ask);
  if (p) items.push({ key: "plan", right: true, bar: <PlanPop s={s} count={p.count} label={p.label} />, rows: [planRow(s, p.count)] });
  const usage = usageRow(s);
  if (usage) items.push({ key: "usage", right: true, bar: <UsageStack s={s} />, compact: <UsageStack s={s} compact />, rows: [usage] });
  const keys = items.map((i) => i.key);
  const steps = useMemo(() => stepsFor(keys), [keys.join()]);
  return <CBar items={items} steps={steps} end={end} />;
}

/**
 * The session's agent install is gone or changed (the gateway's pin): it
 * is not started on anything else until the person says so: Continue
 * first, Not now last and muted (a choice list).
 */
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
