// The side bar's session rows and what they offer besides opening
// (docs/dun-acp.md "Removing sessions from the side bar"; Carl
// 2026-12-11: "How do I get rid of old sessions? They crowd my menu
// bar?"): Remove from the list (the ×, the menu, a swipe left on touch),
// which lets go of a session without ending it; Close…, which finishes it
// with a reason (close/CloseAsk.tsx); and Delete…, which asks first. One
// word for the first everywhere: Remove. The menu opens on a right-click,
// a long press, Shift+F10 or the Menu key.

import { renameSession } from "../recent";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { CloseSession } from "../close/CloseAsk";
import { ChoiceList } from "../forms/ChoiceList";
import type { Activity } from "../recent";
import { loopTip } from "../session";
import { useWork, type Work } from "../background/subwork";
import * as store from "../store";
import { costShort, sessionTip, whenText, type NavSession } from "./model";
import { showsSnippet, useSnippetMode } from "./snippet";
import { addFavorite, favKey, favorites, moveFavorite, removeFavorite, useFavorites } from "./favorites";
import { ACTION_W, claims, lockAxis, rowOffset, rowSettle, type Axis } from "./swipe";

// ---- the rows' state: one question, one swiped row, one menu at a time

export interface RowUi {
  ask: { key: string; kind: AskKind } | null;
  swiped: string | null; // the row slid open to show Remove
  menu: { key: string; x: number; y: number; back?: HTMLElement | null } | null;
  renaming?: string | null; // the row whose name is a field (Rename…)
}

export type AskKind = "remove" | "close" | "delete" | "restart";

let ui: RowUi = { ask: null, swiped: null, menu: null };
const subs = new Set<() => void>();
export function setUi(p: Partial<RowUi>) {
  ui = { ...ui, ...p };
  for (const f of subs) f();
}
export function getUi(): RowUi {
  return ui;
}
export function useUi(): RowUi {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => ui,
    () => ui,
  );
}

/** Whether removing a session asks first: a turn runs, or it waits on the person. */
export const removeAsks = (n: Pick<NavSession, "status">) => n.status === "working" || n.status === "waiting";

/**
 * Removes n from the list (store.releaseSessions), asking first while a
 * turn runs or a question waits; from the collapsed rail the question
 * opens the side bar, where it is asked in the row.
 */
export function removeFromList(n: NavSession) {
  setUi({ swiped: null, menu: null });
  if (removeAsks(n)) {
    setUi({ ask: { key: n.key, kind: "remove" } });
    if (!store.get().sidenav && !store.get().phone) store.set({ sidenav: true });
    return;
  }
  store.releaseSessions([n.key]);
}

/** Asks in n's row: Close… (a reason), Delete… or Restart engine… (a confirm). */
export function askIn(n: NavSession, kind: "close" | "delete" | "restart") {
  setUi({ swiped: null, menu: null, ask: { key: n.key, kind } });
  if (!store.get().sidenav && !store.get().phone) store.set({ sidenav: true });
}

/** Opens n's menu at x, y (a right-click, a long press), or under el (the keys). */
export function openMenu(key: string, x: number, y: number, back?: HTMLElement | null) {
  setUi({ menu: { key, x, y, back }, swiped: null });
}

const menuKey = (e: React.KeyboardEvent) => e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey);

/** The props that open a row's menu: right-click, Shift+F10, the Menu key. */
export function menuProps(key: string) {
  return {
    onContextMenu: (e: React.MouseEvent<HTMLElement>) => {
      e.preventDefault();
      const r = e.currentTarget.getBoundingClientRect();
      // A keyboard's contextmenu comes at 0,0 (or the element's corner): under the row then.
      const kb = e.clientX === 0 && e.clientY === 0;
      openMenu(key, kb ? r.left + 12 : e.clientX, kb ? r.bottom : e.clientY, e.currentTarget);
    },
    onKeyDown: (e: React.KeyboardEvent<HTMLElement>) => {
      if (!menuKey(e)) return;
      e.preventDefault();
      const r = e.currentTarget.getBoundingClientRect();
      openMenu(key, r.left + 12, r.bottom, e.currentTarget);
    },
  };
}

// ---- the swipe and the long press

const LONG_MS = 550;

/**
 * A row's touch handling: a swipe left slides it open to show Remove (a
 * swipe right closes it), a long press opens its menu. A vertical move
 * first is a scroll, left to the list; a rightward one on a closed row
 * is not the row's, so the drawer's own swipe still works there. Mouse
 * pointers are left alone (the × and right-click are theirs).
 */
function useRowTouch(key: string, swipe = true) {
  const g = useRef<{ x: number; y: number; id: number; axis: Axis; claimed: boolean; lx: number; lt: number; v: number; open: boolean } | null>(null);
  const swallow = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const [dx, setDx] = useState<number | null>(null);
  useEffect(() => () => clearTimeout(timer.current), []);
  const handlers = {
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      if (e.pointerType === "mouse") return;
      swallow.current = false;
      const open = ui.swiped === key;
      if (ui.swiped && !open) setUi({ swiped: null }); // one open row at a time
      g.current = { x: e.clientX, y: e.clientY, id: e.pointerId, axis: "none", claimed: false, lx: e.clientX, lt: e.timeStamp, v: 0, open };
      const at = { x: e.clientX, y: e.clientY, el: e.currentTarget.querySelector<HTMLElement>(".navSess") };
      clearTimeout(timer.current);
      timer.current = setTimeout(() => {
        if (!g.current || g.current.axis !== "none") return;
        g.current = null;
        swallow.current = true; // the click the press ends in
        openMenu(key, at.x, at.y, at.el);
      }, LONG_MS);
    },
    onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
      const d = g.current;
      if (!d || d.id !== e.pointerId) return;
      const mx = e.clientX - d.x;
      if (d.axis === "none") {
        d.axis = lockAxis(mx, e.clientY - d.y);
        if (d.axis === "none") return;
        clearTimeout(timer.current);
      }
      if (!d.claimed) {
        if (!swipe || !claims(d.axis, mx, d.open)) {
          g.current = null; // a scroll, or the drawer's
          return;
        }
        d.claimed = true;
        e.currentTarget.setPointerCapture?.(e.pointerId);
      }
      e.stopPropagation(); // not the drawer's
      d.v = (e.clientX - d.lx) / Math.max(1, e.timeStamp - d.lt);
      d.lx = e.clientX;
      d.lt = e.timeStamp;
      setDx(mx);
    },
    onPointerUp: (e: React.PointerEvent<HTMLElement>) => {
      clearTimeout(timer.current);
      const d = g.current;
      g.current = null;
      if (!d?.claimed) return;
      e.stopPropagation();
      swallow.current = true;
      setDx(null);
      setUi({ swiped: rowSettle(e.clientX - d.x, d.v, d.open) ? key : null });
    },
    onPointerCancel: () => {
      clearTimeout(timer.current);
      const d = g.current;
      g.current = null;
      if (d?.claimed) setDx(null);
    },
    onClickCapture: (e: React.MouseEvent) => {
      if (!swallow.current) return;
      swallow.current = false;
      e.preventDefault();
      e.stopPropagation();
    },
  };
  return { handlers, dx };
}

// ---- a row

const activityWords: Record<Activity, string> = {
  waiting: "Waiting on you",
  working: "Working",
  "plan-working": "Working on a plan",
  scheduled: "Scheduled",
  done: "Done",
  "your-turn": "Your turn",
  stopped: "Stopped",
};

/** What a row says under its name (snippet.ts says whether): what it asks
 *  while it waits; its next run while scheduled; else its last tool call's
 *  title_for_user, else its last message. */
export function rowLine(n: NavSession, now: number): string {
  if (n.activity === "waiting") return n.snippet || n.line;
  const base = n.line || n.snippet;
  if (n.activity === "scheduled" && n.next) {
    const w = whenText(n.next, now);
    return [w && (n.next.at ? "next run " + w : w), base].filter(Boolean).join(" · ");
  }
  return base;
}

/**
 * How a row shows with the side bar grouped by what was asked (grouping.ts,
 * SideNav.tsx); none: today's row. label: "short" under its folder's header
 * (its title alone; one whose title is only the folder's name, its line,
 * else a dimmed "session"), "dot" in Needs you ("web · Summarize the work"); brief:
 * no line (a row that needs the person, in its folder: its line is in Needs
 * you); mark, line, meta and act are the ask layer's (askrows.ts): its
 * state's icon, the host's signal, a word at the right in the cost's place,
 * and its act at the line's right (primary on the right). dim: a row in
 * Recent (docs/product.md principle 12, "Pinned, active, recent"), with
 * the layer on or off.
 */
export interface RowShow {
  label?: "short" | "dot";
  brief?: boolean;
  dim?: boolean;
  mark?: Activity;
  line?: string;
  name?: string;
  meta?: string;
  act?: ReactNode;
}

/**
 * A session's row (Carl's mockup, docs/mockups/sidebar.html "Proposed"):
 * its status icon in the section chevron's column, its name (its folder,
 * then its title in three words at most), its cost at the right; under it,
 * from the icon's left edge, what it last did (rowLine). On hover or focus
 * pin and ⋯ (its menu) take the cost's place, so the row never widens.
 * Nothing else is drawn (docs/decisions.md "The side bar shows only
 * signals"): its agent and host are in its tooltip and label, Remove is in
 * its menu and its swipe.
 */
export function SessRow({ n, onOpen, ask, now = Date.now(), tree, show }: { n: NavSession; onOpen: () => void; ask: RowUi["ask"]; now?: number; tree?: ReactNode; show?: RowShow }) {
  const u = useUi();
  const mode = useSnippetMode();
  useFavorites(); // the pin follows the list
  const activity = show?.mark ?? n.activity;
  // Under its folder's header (label short) a row whose title is only the
  // folder's name says nothing by it: its line is its name, on one line,
  // else a dimmed "session".
  const short = (!n.titled && show?.name) || n.short; // a title of its own, else the ask layer's, else what it was asked
  const bare = show?.label === "short" && !short;
  const own = bare ? (show?.line ?? rowLine(n, now)) : "";
  const line = show?.brief || own ? "" : showsSnippet(mode, activity === "waiting" ? "waiting" : n.status) ? (show?.line ?? rowLine(n, now)) : "";
  const { handlers, dx } = useRowTouch(n.key, n.held); // one the desk does not hold is not in its list to remove
  const open = u.swiped === n.key;
  const offset = dx !== null ? rowOffset(dx, open) : open ? -ACTION_W : 0;
  const word = n.status === "disconnected" ? "reconnecting" : activityWords[activity].toLowerCase();
  const sub = useWork(n.s.host, n.s.id);
  const subWord = sub.asking ? "a sub-agent waits on you" : sub.busy ? "sub-agents working" : "";
  const tip = sessionTip(n, word) + (subWord ? " · " + subWord : "") + (n.cost?.estimate ? " (estimated)" : "") + (n.s.loop ? " · " + loopTip(n.s.loop) : "");
  const asking = ask?.key === n.key ? ask : null;
  const quiet = activity === "done" || activity === "your-turn";
  const li = useRef<HTMLLIElement>(null);
  // A tap anywhere else closes an open row.
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !li.current?.contains(e.target as Node) && setUi({ swiped: null });
    addEventListener("pointerdown", away, true);
    return () => removeEventListener("pointerdown", away, true);
  }, [open]);
  const pinned = favorites().some((f) => favKey(f) === n.key);
  return (
    <li ref={li} className={"navSessItem" + (open ? " swiped" : "") + (dx !== null ? " dragging" : "") + (asking ? " asking" : "") + (tree ? " hasTree" : "") + (show?.act ? " hasAct" : "")} data-skey={n.key} {...handlers}>
      {(open || offset < 0) && (
        <button className="navSwipeAct" tabIndex={open ? 0 : -1} aria-label={`Remove ${n.title} from the list`} onClick={() => removeFromList(n)}>
          Remove
        </button>
      )}
      <div className="navSwipe" style={offset ? { transform: `translateX(${offset}px)` } : undefined}>
        {u.renaming === n.key ? (
          <RenameField n={n} />
        ) : (
        <button
          className={"navRow navSess " + n.status + (quiet ? " quiet" : "") + (n.current ? " on" : "") + (n.win ? "" : " closed") + (n.fav && !n.running ? " gone" : "") + (show?.dim ? " dim" : "")}
          onClick={() => (open ? setUi({ swiped: null }) : onOpen())}
          aria-current={n.current ? "true" : undefined}
          aria-label={tip}
          aria-haspopup="menu"
          title={tip}
          {...menuProps(n.key)}
        >
          <StatusIcon activity={activity} bad={n.status === "disconnected"} sub={sub} />
          <span className="navName">
            {show?.label === "short" ? (
              <span className="navLabel">{bare ? own || <span className="navFolder">session</span> : short}</span>
            ) : (
              <span className="navLabel">
                <span className="navFolder">{n.folder}</span>
                {short && (show?.label === "dot" ? " · " : " ") + short}
              </span>
            )}
            {n.subagents > 0 && (
              <span className="navSubs" role="img" aria-label={`${n.subagents} subagent${n.subagents === 1 ? "" : "s"} running`} title={`${n.subagents} subagent${n.subagents === 1 ? "" : "s"} running`}>
                ·{n.subagents}
              </span>
            )}
          </span>
          <span className={"navCost" + (show?.meta ? " navMeta " + activity : "")}>{show?.meta ?? (n.cost ? costShort(n.cost) : "")}</span>
          {line && <span className="navSnip">{line}</span>}
        </button>
        )}
        {show?.act && <span className="navRowAct">{show.act}</span>}
        {tree}
        <span className="navActs">
          <button
            className={"navAct navPin" + (pinned ? " on" : "")}
            aria-label={pinned ? `Unpin ${n.title}` : `Pin ${n.title}`}
            aria-pressed={pinned}
            title={pinned ? "Unpin: off the Pinned section" : "Pin: keep it in Pinned, in your order"}
            onClick={() => void (pinned ? removeFavorite(n.key) : addFavorite({ host: n.s.host, agent: n.s.agent, sessionId: n.s.id, cwd: n.s.cwd, title: n.s.title }))}
          >
            <svg width="13" height="13" viewBox="0 0 24 24" fill={pinned ? "currentColor" : "none"} stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" aria-hidden>
              <path d="M9 4h6l-1 6 3 3H7l3-3zM12 13v7" />
            </svg>
          </button>
          <button
            className="navAct"
            aria-label={`${n.title}: more`}
            aria-haspopup="menu"
            title={n.held ? "More: pin, open, remove, close, delete" : "More: pin, open, close, delete"}
            onClick={(e) => {
              const r = e.currentTarget.getBoundingClientRect();
              openMenu(n.key, r.left, r.bottom, e.currentTarget.closest(".navSwipe")?.querySelector<HTMLElement>(".navSess"));
            }}
          >
            <svg width="14" height="14" viewBox="0 0 14 14" aria-hidden>
              <circle cx="3" cy="7" r="1.3" fill="currentColor" />
              <circle cx="7" cy="7" r="1.3" fill="currentColor" />
              <circle cx="11" cy="7" r="1.3" fill="currentColor" />
            </svg>
          </button>
        </span>
      </div>
      {asking && <RowAsk n={n} kind={asking.kind} />}
    </li>
  );
}

/** The confirm text of Delete… (docs/dun-acp.md "Closing, archiving and deleting sessions"). */
export const DELETE_TEXT = "Deletes the gateway's log, name, loop and archive of it, for good. The agent's own files (Claude Code's transcripts, dun's session files) stay.";

/** The confirm text of Restart engine… (docs/dun-acp.md "Restarting a session's engine"). */
export const RESTART_TEXT = "Stops this session's engine and starts it again; the conversation is kept, an open question is asked again.";

/** Restart engine…'s confirm: Cancel on the left, Restart on the right; a refusal stays, in the host's words. */
function RestartAsk({ n, cancel }: { n: NavSession; cancel: () => void }) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const go = async () => {
    setBusy(true);
    setErr(null);
    const e = await store.restartEngine(n.key, n.held ? undefined : n.s);
    setBusy(false);
    if (e) setErr(e);
    else cancel();
  };
  return (
    <div className="navAsk" role="group" aria-label={`Restart the engine of ${n.title}?`}>
      <p className="navAskQ">{RESTART_TEXT}</p>
      {err && (
        <p className="navAskErr" role="alert">
          {err}
        </p>
      )}
      <div className="navAskBtns">
        <button type="button" disabled={busy} onClick={cancel}>
          Cancel
        </button>
        <button type="button" className="primary" disabled={busy} onClick={() => void go()} autoFocus>
          {busy ? "Restarting…" : "Restart"}
        </button>
      </div>
    </div>
  );
}

/** The question in a row: Close… (a reason), Delete… (a confirm), Restart engine…, or Remove while it works or waits. */
function RowAsk({ n, kind }: { n: NavSession; kind: AskKind }) {
  const [busy, setBusy] = useState(false);
  const cancel = () => setUi({ ask: null });
  if (kind === "restart") return <RestartAsk n={n} cancel={cancel} />;
  if (kind === "close") {
    return (
      <div className="navAsk" role="group" aria-label={`Close ${n.title}`}>
        <CloseSession skey={n.key} done={cancel} s={n.held ? undefined : n.s} />
      </div>
    );
  }
  const question =
    kind === "delete" ? `Delete “${n.title}”? ${DELETE_TEXT}` : `It is ${n.status === "working" ? "working" : "waiting on you"}. Remove it from the list? It keeps running on ${n.s.host}; All sessions… brings it back.`;
  return (
    <div className="navAsk" role="group" aria-label={kind === "delete" ? `Delete ${n.title}?` : `Remove ${n.title} from the list?`}>
      <ChoiceList
        question={question}
        busy={busy}
        onCancel={cancel}
        choices={[{ id: "go", label: kind === "delete" ? "Delete" : "Remove" }, { id: "cancel", label: "Cancel", muted: true }]}
        onPick={async (id) => {
          if (id === "cancel") return cancel();
          if (kind === "remove") {
            cancel();
            store.releaseSessions([n.key]);
            return;
          }
          setBusy(true);
          const ok = await store.deleteSession(n.key, n.held ? undefined : n.s);
          setBusy(false);
          if (ok) cancel();
        }}
      />
    </div>
  );
}

/** The sub-agents' dot's circle (SubDot; inside StatusIcon): amber while one works, blue while one waits on the person, pulsing while any works. */
function subCircle(w: Work) {
  return <circle className={"navSubDot" + (w.asking ? " ask" : "") + (w.busy ? " pulse" : "")} cx="8" cy="8" r="2.6" stroke="none" />;
}

/** The sub-agents' dot on its own (the plan sheet's steps); nothing when none works or waits. */
export function SubDot({ w }: { w: Work }) {
  if (!w.busy && !w.asking) return null;
  return (
    <svg className="navSubSolo" viewBox="0 0 16 16" aria-hidden>
      {subCircle(w)}
    </svg>
  );
}

/**
 * A session's status, as an icon in the chevron's column (Carl's legend,
 * docs/mockups/sidebar.html): amber ! waiting on you, an amber arc working
 * (turning), a part-drawn ring working on a plan, a clock scheduled, a green
 * check done, a plain ring your turn, a red × stopped; bad: a red ring while
 * it reconnects. Its word is in the row's label, so the icon is hidden from
 * screen readers.
 *
 * sub: its sub-agents' work, at any depth (background/subwork.ts; Carl
 * 2026-12-18: "inside that spinner, we could have a pulsing dot to show
 * that subagents are working -- when the subagents are stuck on a prompt,
 * dot turns blue (other working agents cause blue pulse)"). While one
 * works or waits a dot sits inside the icon, in the place of its own mark
 * (the clock's hands, the check, the ×): amber pulsing while they work,
 * blue while one waits on the person, pulsing blue when others still work.
 * The session's own question (!) keeps its mark: it is the person's first.
 */
export function StatusIcon({ activity, bad, sub }: { activity: Activity; bad?: boolean; sub?: Work }) {
  const p = { className: "navSt " + (bad ? "bad" : activity), viewBox: "0 0 16 16", fill: "none", stroke: "currentColor", strokeWidth: 2, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };
  const dot = sub && (sub.busy || sub.asking) && activity !== "waiting" ? subCircle(sub) : null;
  const ring = <circle cx="8" cy="8" r="6" />;
  if (bad) return <svg {...p}>{ring}{dot}</svg>;
  switch (activity) {
    case "waiting":
      return <svg {...p}>{ring}<path d="M8 4.8v3.6M8 10.9v.3" /></svg>;
    case "working":
      return <svg {...p}><path d="M8 2a6 6 0 1 1-6 6" />{dot}</svg>;
    case "plan-working":
      return <svg {...p}><circle cx="8" cy="8" r="6" opacity=".35" /><path d="M8 2a6 6 0 0 1 5.2 9" />{dot}</svg>;
    case "scheduled":
      return <svg {...p}>{ring}{dot ?? <path d="M8 4.8V8l2.2 1.4" />}</svg>;
    case "done":
      return <svg {...p}>{ring}{dot ?? <path d="M5.3 8.2l1.8 1.8 3.6-3.8" />}</svg>;
    case "stopped":
      return <svg {...p}>{ring}{dot ?? <path d="M6 6l4 4M10 6l-4 4" />}</svg>;
    default:
      return <svg {...p}>{ring}{dot}</svg>;
  }
}

// ---- the menu

/**
 * A row's name as a field (its menu's Rename…): Enter renames it on its
 * host (recent.ts renameSession), Esc or a click away leaves it; an empty
 * name changes nothing.
 */
function RenameField({ n }: { n: NavSession }) {
  const [v, setV] = useState(n.title);
  const [err, setErr] = useState("");
  const done = useRef(false);
  const leave = () => {
    done.current = true;
    setUi({ renaming: null });
  };
  const save = async () => {
    const t = v.trim();
    if (!t || t === n.title) return leave();
    done.current = true;
    try {
      await renameSession(n.s.host, n.s.agent, n.s.id, t);
      setUi({ renaming: null });
    } catch (e) {
      done.current = false;
      setErr(String((e as Error).message ?? e));
    }
  };
  return (
    <div className="navRow navRename">
      <input
        aria-label={`Rename ${n.title}`}
        autoFocus
        autoComplete="off"
        data-1p-ignore=""
        data-lpignore="true"
        maxLength={40}
        value={v}
        title={err || undefined}
        aria-invalid={err ? true : undefined}
        onFocus={(e) => e.currentTarget.select()}
        onChange={(e) => {
          setV(e.target.value);
          setErr("");
        }}
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.key === "Enter") {
            e.preventDefault();
            void save();
          } else if (e.key === "Escape") {
            e.preventDefault();
            leave();
          }
        }}
        onBlur={() => !done.current && leave()}
      />
    </div>
  );
}

/**
 * A session's menu: Open (Show), Remove from list, Stop loop, Rename…, Close…, Delete…. ↑ ↓ Home
 * End move, Enter picks, Esc or Tab closes and gives the row the focus
 * back; a click outside closes it.
 */
export function SessMenu({ sessions, onOpen }: { sessions: NavSession[]; onOpen: (n: NavSession) => void }) {
  const u = useUi();
  useFavorites(); // its items follow the list
  const box = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const m = u.menu;
  const n = m ? sessions.find((x) => x.key === m.key) : undefined;
  const close = (focusBack = true) => {
    const back = ui.menu?.back;
    setUi({ menu: null });
    if (focusBack && back?.isConnected) back.focus({ preventScroll: true });
  };
  useLayoutEffect(() => {
    if (!m || !box.current) return setPos(null);
    const r = box.current.getBoundingClientRect();
    setPos({ left: Math.max(4, Math.min(m.x, innerWidth - r.width - 4)), top: Math.max(4, Math.min(m.y, innerHeight - r.height - 4)) });
  }, [m]);
  // Placed (it is hidden until then, and a hidden item takes no focus): its first item has the focus.
  useLayoutEffect(() => {
    if (pos) box.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus({ preventScroll: true });
  }, [pos]);
  useEffect(() => {
    if (!m) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && close(false);
    addEventListener("pointerdown", away, true);
    return () => removeEventListener("pointerdown", away, true);
  }, [m]);
  if (!m || !n) return null;
  const pick = (f: () => void) => () => {
    close(false);
    f();
  };
  // Pinned (favorites.ts): pinned and unpinned here and by the row's pin,
  // put in order here.
  const favs = favorites();
  const fi = favs.findIndex((f) => favKey(f) === n.key);
  const items: { label: ReactNode; run: () => void; danger?: boolean }[] = [
    { label: n.win ? "Show" : "Open", run: pick(() => onOpen(n)) },
    fi < 0
      ? { label: "Pin", run: pick(() => void addFavorite({ host: n.s.host, agent: n.s.agent, sessionId: n.s.id, cwd: n.s.cwd, title: n.s.title })) }
      : { label: "Unpin", run: pick(() => void removeFavorite(n.key)) },
    ...(fi > 0 ? [{ label: "Move up", run: pick(() => void moveFavorite(n.key, -1)) }] : []),
    ...(fi >= 0 && fi < favs.length - 1 ? [{ label: "Move down", run: pick(() => void moveFavorite(n.key, 1)) }] : []),
    ...(n.held ? [{ label: "Remove from list", run: pick(() => removeFromList(n)) }] : []),
    ...(n.held && n.s.loop ? [{ label: "Stop loop", run: pick(() => void store.stopLoop(n.key)) }] : []),
    { label: "Rename…", run: pick(() => setUi({ renaming: n.key })) },
    ...(store.onDun(n.s) ? [{ label: "Restart engine…", run: pick(() => askIn(n, "restart")) }] : []),
    { label: "Close…", run: pick(() => askIn(n, "close")) },
    { label: "Delete…", run: pick(() => askIn(n, "delete")), danger: true },
  ];
  const onKey = (e: React.KeyboardEvent) => {
    const all = [...(box.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = (j: number) => all[(j + all.length) % all.length]?.focus();
    switch (e.key) {
      case "ArrowDown":
        go(i + 1);
        break;
      case "ArrowUp":
        go(i - 1);
        break;
      case "Home":
        go(0);
        break;
      case "End":
        go(all.length - 1);
        break;
      case "Escape":
      case "Tab":
        close();
        break;
      default:
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  };
  return (
    <div ref={box} className="navMenu" role="menu" aria-label={`${n.title}: session`} style={pos ? { left: pos.left, top: pos.top } : { left: m.x, top: m.y, visibility: "hidden" }} onKeyDown={onKey} onContextMenu={(e) => e.preventDefault()}>
      {items.map((it, i) => (
        <button key={i} role="menuitem" tabIndex={-1} className={"navMenuItem" + (it.danger ? " danger" : "")} onClick={it.run}>
          {it.label}
        </button>
      ))}
    </div>
  );
}
