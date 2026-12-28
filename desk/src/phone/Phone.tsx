// The phone view (docs/dun-acp.md "Phone"): one window at a time, full
// screen; an overview of the open windows as cards, as Android's recents;
// the top bar is one 44px row: the menu (the side navigation as a drawer,
// nav/), the title, search (the switcher), + (a new session like this one),
// About (the window's folder, agent, state and asks, behind one icon) and,
// on a chat, its details at the far right (a drawer from the right,
// artifact/ChatDetails.tsx);
// the overview is the menu's Windows · N. A swipe along the bar flicks to
// the previous or next window. No bottom bar: the phone's own Back closes a layer. The windows are the desk's
// own; the tiles' tree is kept for the desktop. A framed window
// (frame/kinds.ts) draws its whole screen through the shell (Shell.tsx,
// docs/dun-acp.md "The phone shell"): this keeps the bar's fixed parts
// (the menu, search, the panel's button, the swipe) and gives them to it.

import { Toast } from "../Toast";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { BrowserTile } from "../browser/BrowserTile";
import { PreviewTile } from "../preview/PreviewTile";
import { Finder } from "../editor/Finder";
import * as editor from "../editor/state";
import { agentLabel, agentTitle, connKey, defaultAgentOf, filesHostOf, sessionName, winSessionKey, winTitle } from "../hosts";
import { resDot } from "../artifact/ResourceWin";
import { FrameProvider } from "../frame/frame";
import { isFramed } from "../frame/kinds";
import { IconAbout, Shell, ShellPartsProvider, type ShellParts } from "./Shell";
import { EmptyDesk } from "../EmptyDesk";
import { FolderPicker, pickFolder } from "../FolderPicker";
import { MCPPanel } from "../mcp/MCPPanel";
import { ShareDialogs } from "../tiles/Shares";
import { identStyle, useWinIdent, WinIdentIcon } from "../Ident";
import { askTitle, status, type Session, type Status } from "../session";
import { Drawer } from "../nav/Drawer";
import { DetailsButton } from "../artifact/ChatDetails";
import { DetailsDrawer } from "../artifact/DetailsDrawer";
import { NewSubprojectDialog } from "../projects/NewSubproject";
import { IconMenu } from "../nav/SideNav";
import { ForkAsk, SessionList, SessionSheet } from "../SessionList";
import { closedRows, statusWord } from "../sessions";
import { setFallback, useBackLayer, useDeskLayers } from "../back";
import * as store from "../store";
import { Switcher } from "../Switcher";
import { KeysHelp } from "../keymap/KeysUI";
import * as kui from "../keymap/ui";
import { FilesTile } from "../tiles/FilesTile";
import { HostWindow } from "../tiles/HostWindow";
import { NewHost } from "../tiles/NewHost";
import { HostSecurity } from "../tiles/HostSecurity";
import { Devices } from "../tiles/Devices";
import { OverviewWin } from "../overview/OverviewWin";
import { RecentWin } from "../nav/RecentWin";
import { UsageWin } from "../usage/UsageWin";
import { SessionTile } from "../tiles/SessionTile";
import { SettingsSheet } from "../forms/Settings";
import { newTab } from "../term/open";
import { closeOnPhone, go, goBack, hasHistory, visited } from "./actions";
import { cards, focusedOf, step } from "./model";
import "./phone.css";
import { DebugTile } from "../debug/DebugTile";
import { ArtifactWin } from "../artifact/ArtifactWin";
import { PlansWin } from "../plans/PlansWin";
import { plansNow, usePlansNow } from "../plans/plans";
import { queueOf } from "../plans/waitqueue";
import { AskLayer, askSafe } from "../asklayer";
import { MoreMenu } from "../tiles/CBar";
import type { Row } from "../tiles/cbar";
import { useWaitingCount, useYourAsksCount, WaitingLink, YourAsksLink } from "../plans/ChatAsks";
import { Boundary } from "../debug/Boundary";
import { ChildTile } from "../agents/ChildTile";
import { ToolWin } from "../tools/ToolWin";

const EditorTile = lazy(() => import("../editor/EditorTile"));
const TerminalTile = lazy(() => import("../term/TerminalTile"));

const QUICK_SWITCH_MS = 1000; // a pause this long ends a run of swipes along the bar
const SWIPE_START = 16; // px along the bar before it is a swipe, not a tap
const SWIPE_SWITCH = 48; // px along the bar that switch windows
const reduced = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

interface Look {
  title: string;
  sub: string;
  dot: Status | "none" | "dirty" | "conflict" | "clean" | "loading" | "error";
}

/** Waiting on you's subtitle: how many wait now, so the bar agrees with the view (Carl's first desk round: "One at a time" over All dun!). */
export function queueSub(n: number): string {
  return n === 0 ? "Nothing waiting" : n === 1 ? "1 waiting" : `${n} waiting, one at a time`;
}

function look(st: store.State, id: string, waiting = 0): Look {
  const w = st.wins[id];
  if (!w) return { title: "…", sub: "", dot: "none" };
  const title = winTitle(w, st.host, st.sessions);
  if (w.kind === "host") return { title, sub: st.hosts.find((h) => h.name === w.host)?.reachable === false ? "offline" : "host", dot: "none" };
  if (w.kind === "newhost") return { title, sub: "Set up a host", dot: "none" };
  if (w.kind === "hostsec") return { title, sub: "Its user, folders and privileged changes", dot: "none" };
  if (w.kind === "devices") return { title, sub: "The system's devices and hosts", dot: "none" };
  if (w.kind === "debug") return { title, sub: "Network, rendering, timings, errors", dot: "none" };
  if (w.kind === "plans") return { title, sub: "queue" in w.view ? queueSub(waiting) : "yours" in w.view ? "What you asked" : "yourAsk" in w.view ? "One of your asks" : "ask" in w.view ? "An ask" : "A plan's steps", dot: "none" };
  if (w.kind === "editor") return { title, sub: w.path, dot: editor.hooks.status?.(w.host, w.path) ?? "none" };
  if (w.kind === "files") return { title, sub: w.path, dot: "none" };
  if (w.kind === "terminal") return { title, sub: w.cwd, dot: "none" };
  if (w.kind === "browser") return { title, sub: w.host, dot: "none" };
  if (w.kind === "agent") return { title, sub: "In its owner's session · " + w.cwd, dot: "none" };
  if (w.kind === "tool") return { title, sub: (w.job ? "A background job · " : "A tool call · ") + w.cwd, dot: "none" };
  if (w.kind === "preview") return { title, sub: w.port ? `localhost:${w.port}${w.urlPath ?? "/"} · ${w.host}` : (w.path ?? ""), dot: "none" };
  if (w.kind === "overview") return { title, sub: "", dot: "none" };
  if (w.kind === "recent") return { title, sub: "Searchable; Pull back puts one in Active", dot: "none" };
  if (w.kind === "usage") return { title, sub: "Tokens and cost, by session, run or period", dot: "none" };
  if (w.kind === "artifact" && w.of) {
    const s = st.sessions[w.of];
    return { title, sub: s ? "in " + sessionName(s) : "In a chat", dot: resDot(w, st, plansNow().asks) as Look["dot"] };
  }
  if (w.kind === "artifact") return { title, sub: "An ask's artifact", dot: "none" };
  const s = st.sessions[winSessionKey(w)];
  return { title, sub: w.cwd, dot: s ? status(s) : "disconnected" };
}

function waitingOf(st: store.State): string[] {
  return st.mru.filter((id) => {
    const w = st.wins[id];
    const s = w?.kind === "session" ? st.sessions[winSessionKey(w)] : undefined;
    return !!s && status(s) === "waiting";
  });
}

/** A look as one string, so a selector's answer compares equal while nothing it shows changed. */
const lookKey = (l: Look) => [l.title, l.sub, l.dot].join("\u0000");
const lookOf = (k: string): Look => {
  const [title, sub, dot] = k.split("\u0000");
  return { title, sub, dot: dot as Look["dot"] };
};

export function Phone() {
  // Each a part of the store this draws, not the whole store: a streamed
  // chunk in another chat does not draw the phone again.
  const switcher = store.useStore((s) => s.switcher);
  const layout = store.useStore((s) => s.layout);
  const mru = store.useStore((s) => s.mru);
  editor.useTick(); // editors' unsaved marks
  const finder = editor.useFinder();
  const [overview, setOverview] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const [details, setDetails] = useState(""); // the chat whose details are open, from the right
  const [settings, setSettings] = useState(false); // the session's settings sheet (forms/Settings.tsx)
  const [streak, setStreak] = useState<{ order: string[]; at: number } | null>(null);
  const [anim, setAnim] = useState<"older" | "newer" | "fade" | "">("");
  const [pull, setPull] = useState(0);
  const root = useRef<HTMLDivElement>(null);
  const kb = useVisualViewport(root);

  const cur = streak ? streak.order[streak.at] : (focusedOf(layout) ?? mru[0]);
  const win = store.useStore((s) => (cur ? s.wins[cur] : undefined));
  const ident = identStyle(useWinIdent(win)); // the session's colour (Ident.tsx)
  const waiting = store.useStore((s) => waitingOf(s).length);

  // The back stack follows the window shown; a run of swipes counts once,
  // when it settles.
  const shown = useRef(cur);
  useEffect(() => {
    if (streak || shown.current === cur) return;
    visited(shown.current, cur);
    shown.current = cur;
  }, [cur, streak]);
  const dialog = switcher || finder;

  // A run of swipes along the bar holds the order it started with; it ends
  // after a pause, or at any other touch, and the window shown becomes the
  // most recent.
  const streakRef = useRef(streak);
  streakRef.current = streak;
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const settle = () => {
    clearTimeout(timer.current);
    const s = streakRef.current;
    if (!s) return;
    streakRef.current = null;
    setStreak(null);
    if (s.at > 0 && store.get().wins[s.order[s.at]]) go(s.order[s.at]);
  };
  useEffect(() => () => clearTimeout(timer.current), []);

  const closeDialogs = () => {
    if (store.get().switcher) store.set({ switcher: false });
    if (finder) editor.setFinder(false);
  };
  const showOverview = (on: boolean) => {
    settle();
    closeDialogs();
    setOverview(on);
  };
  const pick = (id: string) => {
    settle();
    if (id !== cur) setAnim("fade");
    setOverview(false);
    go(id);
  };
  const search = () => {
    settle();
    setOverview(false);
    if (finder) editor.setFinder(false);
    store.set({ switcher: !store.get().switcher, mode: null });
  };
  // + starts a session like the one shown (its agent, its directory), or
  // with the host's default agent; with no agent at all it is the switcher.
  const plus = () => {
    settle();
    closeDialogs();
    setOverview(false);
    const st = store.get();
    const w = cur ? st.wins[cur] : undefined;
    // A terminal's + is another terminal beside it (term/open.ts).
    if (w?.kind === "terminal") return newTab(w.id);
    // A session's agent host; a file's or a files window's host; else this one.
    const host = w?.kind === "session" ? w.host : (filesHostOf(w) ?? st.host);
    const agent = w?.kind === "session" ? w.agent : defaultAgentOf(store.hostInfo(host, st))?.name;
    if (!agent) return search();
    const cwd = w?.kind === "session" ? w.cwd : w?.kind === "files" ? w.root : store.lastCwd(host, agent) || store.homeOf(host, st);
    pickFolder({ host, agent, cwd, how: "tab" });
  };
  const quick = (dir: 1 | -1) => {
    closeDialogs();
    setOverview(false);
    const s = streakRef.current ?? { order: store.get().mru, at: 0 };
    const at = step(s.at, s.order.length, dir);
    if (at === s.at) return;
    setAnim(dir > 0 ? "older" : "newer");
    const next = { order: s.order, at };
    streakRef.current = next;
    setStreak(next);
    clearTimeout(timer.current);
    timer.current = setTimeout(settle, QUICK_SWITCH_MS);
  };

  // The drawer (nav/Drawer.tsx): the side navigation, from the menu button
  // or a swipe in from the left edge.
  const openDrawer = () => {
    settle();
    closeDialogs();
    setOverview(false);
    setDrawer(true);
  };
  const closeDrawer = useCallback(() => setDrawer(false), []);
  // The chat's details (artifact/ChatDetails.tsx): the title bar's far right, a drawer from the right.
  const openDetails = (skey: string) => {
    settle();
    closeDialogs();
    setOverview(false);
    setDetails(skey);
  };
  const closeDetails = useCallback(() => setDetails(""), []);

  // The system's Back (Android's gesture or button) closes the overview,
  // the drawer or a dialog, then goes to the window shown before, and only
  // then leaves the desk (back.ts).
  useDeskLayers(false);
  useBackLayer(overview, () => setOverview(false));
  useBackLayer(drawer, closeDrawer);
  useBackLayer(!!details, closeDetails);
  useBackLayer(settings, () => setSettings(false));
  useBackLayer(kui.useUI((u) => u.help), () => kui.openHelp(false)); // the Keyboard shortcuts table, the side bar's settings in it (the switcher's Keyboard shortcuts, as on the desktop)
  useEffect(() => {
    setFallback(() => {
      if (!hasHistory()) return false;
      goBack();
      return true;
    });
    return () => setFallback(null);
  }, []);

  // Swipes along the top bar; a tap still reaches its buttons.
  const drag = useRef<{ x: number; y: number; id: number; on: boolean } | null>(null);
  const swallow = useRef(false);
  const bar = {
    onPointerDown: (e: React.PointerEvent) => {
      drag.current = { x: e.clientX, y: e.clientY, id: e.pointerId, on: false };
      swallow.current = false;
    },
    onPointerMove: (e: React.PointerEvent) => {
      const d = drag.current;
      if (!d || d.id !== e.pointerId) return;
      const dx = e.clientX - d.x;
      if (!d.on && Math.abs(dx) > SWIPE_START && Math.abs(dx) > Math.abs(e.clientY - d.y)) {
        d.on = true;
        e.currentTarget.setPointerCapture(e.pointerId); // only now, so a tap's click stays on its button
      }
      if (d.on) setPull(dx);
    },
    onPointerUp: (e: React.PointerEvent) => {
      const d = drag.current;
      drag.current = null;
      if (!d?.on) return;
      swallow.current = true;
      setPull(0);
      const dx = e.clientX - d.x;
      if (Math.abs(dx) >= SWIPE_SWITCH) quick(dx > 0 ? 1 : -1);
    },
    onPointerCancel: () => {
      drag.current = null;
      setPull(0);
    },
    onClickCapture: (e: React.MouseEvent) => {
      if (!swallow.current) return;
      swallow.current = false;
      e.preventDefault();
      e.stopPropagation();
    },
  };

  const plans = usePlansNow();
  const queued = askSafe("phone: Waiting on you's count", () => queueOf(plans.asks, plans.askSteps, [], [], plans.answered).length, 0);
  const cl = lookOf(store.useStore((s) => lookKey(look(s, cur ?? "", queued))));
  const menu = (
    <button className={"pIcon pMenu" + (drawer ? " on" : "")} aria-label="Menu: sessions, windows, hosts" aria-expanded={drawer} aria-haspopup="dialog" onClick={openDrawer}>
      <IconMenu />
    </button>
  );
  const searchBtn = (
    <button className={"pIcon" + (switcher ? " on" : "")} aria-label="Search windows and sessions" aria-pressed={switcher} onClick={search}>
      <IconSearch />
    </button>
  );
  const framed = isFramed(win);
  const slide = { className: pull ? "" : anim, style: pull ? { transform: `translateX(${pull / 4}px)` } : undefined, onAnimationEnd: () => setAnim("") };
  // The shell's parts (Shell.tsx): the bar's fixed ones and the slide, for a framed window.
  const parts: ShellParts = {
    menu,
    search: searchBtn,
    panel: (skey) => <DetailsButton skey={skey} open={details === skey} onClick={() => openDetails(details === skey ? "" : skey)} className="pIcon pDetailsBtn" />,
    bar: { className: ident.className.trim(), style: ident.style, ...bar },
    slide,
  };
  // The window itself, by its kind (as App.tsx's Tile on the desk).
  const drawWin = (win: store.Win) => (
    <>
            {win.kind === "host" ? (
              <HostWindow host={win.host} />
            ) : win.kind === "newhost" ? (
              <NewHost />
            ) : win.kind === "hostsec" ? (
              <HostSecurity host={win.host} />
            ) : win.kind === "devices" ? (
              <Devices />
            ) : win.kind === "debug" ? (
              <DebugTile />
            ) : win.kind === "editor" ? (
              <Suspense fallback={<div className="pane muted">Loading the editor…</div>}>
                <EditorTile key={win.id} win={win} focused={!overview && !dialog && !drawer} />
              </Suspense>
            ) : win.kind === "files" ? (
              <FilesTile win={win} />
            ) : win.kind === "terminal" ? (
              <Suspense fallback={<div className="pane muted">Loading the terminal…</div>}>
                <TerminalTile key={win.id} win={win} focused={!overview && !dialog && !drawer} />
              </Suspense>
            ) : win.kind === "browser" ? (
              <BrowserTile key={win.id} win={win} focused={!overview && !dialog && !drawer} />
            ) : win.kind === "preview" ? (
              <PreviewTile key={win.id} win={win} />
            ) : win.kind === "artifact" ? (
              <ArtifactWin key={win.id} win={win} />
            ) : win.kind === "plans" ? (
              <PlansWin view={win.view} />
            ) : win.kind === "agent" ? (
              <ChildTile key={win.id} win={win} />
            ) : win.kind === "tool" ? (
              <ToolWin key={win.id} win={win} />
            ) : win.kind === "overview" ? (
              <OverviewWin />
            ) : win.kind === "recent" ? (
              <RecentWin key={win.id} section={win.section} />
            ) : win.kind === "usage" ? (
              <UsageWin key={win.id} host={win.host} />
            ) : (
              <SessionTile skey={winSessionKey(win)} />
            )}
    </>
  );
  return (
    <div ref={root} className={"phone" + (kb ? " kb" : "")}>
      {!(win && framed) && (
      <header className={"pHead" + ident.className} style={ident.style} {...bar}>
        {menu}
        {win?.kind === "session" ? (
          // The session's settings and usage: its sheet (forms/Settings.tsx).
          <button className="pTitle pTitleBtn" aria-label={`${cl.title}: settings and usage`} aria-haspopup="dialog" onClick={() => setSettings(true)}>
            <strong>{cl.title}</strong>
          </button>
        ) : (
          <strong className="pTitle">{win ? cl.title : "dun-acp"}</strong>
        )}
        {searchBtn}
        <button className="pIcon" aria-label={win?.kind === "terminal" ? "New terminal" : "New session"} onClick={plus}>
          <IconPlus />
        </button>
        {/* What the bar's second line and the rows under it said, behind one icon left of the details. */}
        {win && <About win={win} l={cl} />}
        {/* The chat's details (artifact/ChatDetails.tsx), at the far right: a drawer from the right. The windows are the menu's (Windows · N). */}
        {win?.kind === "session" && parts.panel(winSessionKey(win))}
      </header>
      )}
      <main className="pBody" onPointerDownCapture={() => streak && settle()}>
        {!win ? (
          <EmptyDesk />
        ) : framed ? (
          // A framed window draws its whole screen through the shell; a failure draws in a shell with its title, so the menu stays.
          <div key={cur} className="pWin pFramed">
            <ShellPartsProvider parts={parts}>
              <FrameProvider frame={Shell}>
                <Boundary key={cur} where={win.kind} wrap={(n) => <Shell title={cl.title}>{n}</Shell>}>
                  {drawWin(win)}
                </Boundary>
              </FrameProvider>
            </ShellPartsProvider>
          </div>
        ) : (
          <div key={cur} className={"pWin " + slide.className} style={slide.style} onAnimationEnd={slide.onAnimationEnd}>
            {/* One window's failure is its own, as a tile's on the desk (App.tsx): the head, the drawer and the rest stay. */}
            <Boundary key={cur} where={win.kind}>
            {drawWin(win)}
            </Boundary>
          </div>
        )}
      </main>
      {overview && <Overview cur={cur} onPick={pick} onClose={closeOnPhone} onDone={() => setOverview(false)} />}
      {switcher && <Switcher />}
      <Finder />
      <FolderPicker />
      <NewSubprojectDialog />
      <ForkAsk />
      <MCPPanel />
      <ShareDialogs />
      <KeysHelp />
      <Drawer open={drawer} onOpen={openDrawer} onClose={closeDrawer} windows={{ n: mru.length, waiting, onOpen: () => showOverview(true) }} />
      {details && <DetailsDrawer skey={details} onClose={closeDetails} />}
      <SessionSheet />
      {settings && win?.kind === "session" && <SettingsSheet skey={winSessionKey(win)} onClose={() => setSettings(false)} />}
      {dialog && (
        <button className="pIcon pDialogClose" aria-label="Close" onClick={closeDialogs}>
          ×
        </button>
      )}
      <Toast />
    </div>
  );
}

// ---- the bar's About

// A state that needs the person: its dot is the About icon's mark (an idle
// or working chat, a clean file, a loading window have none).
const MARKED = new Set<Look["dot"]>(["waiting", "disconnected", "ended", "dirty", "conflict", "error"]);

function Mark({ dot }: { dot: Look["dot"] }) {
  return MARKED.has(dot) ? <span className={"pMark dot " + dot} aria-hidden="true" /> : null;
}

/**
 * The bar's About (docs/dun-acp.md "Phone"; Carl 2026-12-27: "why not use
 * an icon next to the right sidebar icon instead of using two lines of
 * crazy high padding items?"): one icon, left of the chat's details, whose
 * menu says what the bar's second line and the rows under it said. On a
 * chat: its agent @ host and state, its folder, what waits on you and Your
 * asks N (plans/ChatAsks.tsx, the tab head's links); on another window,
 * its one line. The icon's marks: the state's dot when it needs the
 * person (not the wait dot the details button already carries), the open
 * asks' count.
 */
function About({ win, l }: { win: store.Win; l: Look }) {
  if (win.kind !== "session") {
    if (!l.sub) return null;
    return <MoreMenu rows={[{ kind: "info", label: "", node: <span className="pAboutLine">{l.sub}</span> }]} icon={<IconAbout />} label={`About ${l.title}: ${l.sub}`} title={l.sub} name="About" badge={<Mark dot={l.dot} />} right />;
  }
  const skey = winSessionKey(win);
  const word = l.dot in statusWord ? statusWord[l.dot as Status] : "";
  // One line: the agent's short name @ host · state; its full label (version, where it is installed) is the line's title.
  const info = store.useStore((st) => st.hosts.find((h) => h.name === win.host)?.agents?.find((a) => a.name === win.agent));
  const agent = agentTitle(info, win.agent);
  const full = agentLabel(info, win.agent);
  const rows: Row[] = [
    {
      kind: "info",
      label: "",
      node: (
        <span className="pAboutWho" title={full}>
          <WinIdentIcon win={win} size={18} />
          <span>
            {agent} @ {win.host} · {word}
          </span>
        </span>
      ),
    },
    { kind: "info", label: "", node: <span className="pAboutLine mono">{win.cwd}</span> },
    {
      kind: "info",
      label: "",
      node: (
        <AskLayer where="phone bar: About's asks">
          <WaitingLink skey={skey} />
          <YourAsksLink skey={skey} />
        </AskLayer>
      ),
    },
  ];
  return (
    <MoreMenu
      rows={rows}
      icon={<IconAbout />}
      label={`About this chat: ${agent} @ ${win.host}, ${word}, in ${win.cwd}`}
      title="About this chat: its agent, folder, what waits on you and your asks"
      name="About this chat"
      badge={
        <AskLayer where="phone bar: About's marks" fallback={<Mark dot={l.dot} />}>
          <ChatMarks skey={skey} dot={l.dot} />
        </AskLayer>
      }
      right
    />
  );
}

/**
 * A chat's marks on About: the count of its open asks, and its state's dot.
 * No wait dot while an item of its waits in Waiting on you: the details
 * button beside it carries that one (its Needs you lists the same items).
 * The chat's own question, not in Waiting on you, keeps the wait dot here.
 */
function ChatMarks({ skey, dot }: { skey: string; dot: Look["dot"] }) {
  const waits = useWaitingCount(skey);
  const asks = useYourAsksCount(skey);
  return (
    <>
      {asks > 0 && <span className="pAboutN">{asks}</span>}
      <Mark dot={waits > 0 && dot === "waiting" ? "none" : dot} />
    </>
  );
}

// ---- the overview

function Overview({ cur, onPick, onClose, onDone }: { cur?: string; onPick: (id: string) => void; onClose: (id: string) => void; onDone: () => void }) {
  const st = store.useStore((s) => s); // open only while the person looks at the cards
  const strip = useRef<HTMLDivElement>(null);
  const ids = cards(st.mru);
  const closed = closedRows(st);
  useLayoutEffect(() => {
    const el = strip.current?.querySelector<HTMLElement>(`[data-win="${cur}"]`);
    el?.scrollIntoView({ inline: "center", block: "nearest", behavior: "instant" as ScrollBehavior });
    // Only on opening: closing a card keeps the strip where it is.
  }, []);
  return (
    <div className="pOverview" role="dialog" aria-label="Open windows">
      <div className="pOvHead">
        <strong>Windows</strong>
        <span className="muted">{ids.length}</span>
        <span className="grow" />
        <button onClick={onDone}>Done</button>
      </div>
      {ids.length === 0 ? (
        <div className="pEmpty">
          <p className="muted">No window open.</p>
          <button
            onClick={() => {
              onDone();
              store.openHosts("tab");
            }}
          >
            Hosts
          </button>
        </div>
      ) : (
        <div className="pStrip" ref={strip}>
          {ids.map((id) => (
            <Card key={id} st={st} id={id} current={id === cur} onPick={() => onPick(id)} onClose={() => onClose(id)} />
          ))}
        </div>
      )}
      {ids.length > 0 && <p className="pHint muted small">Swipe a card up to close it; its session keeps running.</p>}
      {closed.length > 0 && (
        <section className="pClosed" aria-label="Closed sessions, still running">
          <h2>
            Closed, still running <span className="edCount">{closed.length}</span>
          </h2>
          <SessionList rows={closed} how="tab" onOpen={onDone} />
        </section>
      )}
    </div>
  );
}

function Card({ st, id, current, onPick, onClose }: { st: store.State; id: string; current: boolean; onPick: () => void; onClose: () => void }) {
  const l = look(st, id);
  const w = st.wins[id];
  const s = w?.kind === "session" ? st.sessions[winSessionKey(w)] : undefined;
  const [dy, setDy] = useState(0);
  const [gone, setGone] = useState(false);
  const drag = useRef<{ y: number; x: number; t: number; on: boolean } | null>(null);
  const moved = useRef(false);
  const close = () => {
    setGone(true);
    setTimeout(onClose, reduced() ? 0 : 160);
  };
  return (
    <div
      className={"pCard" + (current ? " cur" : "") + (gone ? " gone" : "") + (dy ? " dragging" : "")}
      data-win={id}
      style={dy && !gone ? { transform: `translateY(${dy}px)`, opacity: Math.max(0.3, 1 + dy / 400) } : undefined}
      onPointerDown={(e) => {
        drag.current = { y: e.clientY, x: e.clientX, t: e.timeStamp, on: false };
        moved.current = false;
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d) return;
        const ddy = e.clientY - d.y;
        if (!d.on && Math.abs(ddy) > 10 && Math.abs(ddy) > Math.abs(e.clientX - d.x)) {
          d.on = true;
          moved.current = true;
          e.currentTarget.setPointerCapture(e.pointerId);
        }
        if (d.on) setDy(Math.min(0, ddy));
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        drag.current = null;
        if (!d?.on) return;
        const ddy = e.clientY - d.y;
        const fast = ddy / Math.max(1, e.timeStamp - d.t) < -0.6; // a flick, px per ms
        if (ddy < -120 || (fast && ddy < -40)) close();
        else setDy(0);
      }}
      onPointerCancel={() => {
        drag.current = null;
        setDy(0);
      }}
    >
      <div className="pCardHead">
        <span className={"dot " + l.dot} />
        <span className="pCardTitle">{l.title}</span>
        <button className="pIcon pClose" aria-label={`Close ${l.title}`} onClick={close}>
          ×
        </button>
      </div>
      <button
        className="pCardBody"
        aria-label={`Show ${l.title}`}
        onClick={(e) => {
          if (moved.current) {
            e.preventDefault();
            return;
          }
          onPick();
        }}
      >
        <span className="mono muted small pCardSub">{l.sub}</span>
        {l.dot === "waiting" && <span className="pWait">Waiting on you</span>}
        {w?.kind === "session" && <SessionPreview s={s} />}
        {w?.kind === "host" && (
          <span className="pPrev">
            {(st.hosts.find((h) => h.name === w.host)?.agents ?? []).map((a) => (
              <span key={a.name} className="pLine">
                {agentLabel(a)} <span className="muted">· {st.conns[connKey(w.host, a.name)] ?? (a.running ? "running" : "not started")}</span>
              </span>
            ))}
          </span>
        )}
        {w?.kind === "editor" && (
          <span className="pPrev">
            <span className="pLine">{l.dot === "dirty" ? "Unsaved changes" : l.dot === "clean" ? "Saved" : ""}</span>
          </span>
        )}
      </button>
    </div>
  );
}

function SessionPreview({ s }: { s?: Session }) {
  if (!s) return <span className="pPrev muted">Reattaching…</span>;
  const lines = s.items.slice(-8).map((it, i) => {
    if (it.kind === "tool") {
      const t = s.tools[it.id];
      return t ? (
        <span key={i} className="pLine mono tool">
          {t.title}
        </span>
      ) : null;
    }
    return (
      <span key={i} className={"pLine " + it.kind}>
        {it.kind === "form" ? it.message : it.kind === "answered" ? `${it.question} · ${it.answer}` : it.text}
      </span>
    );
  });
  return (
    <span className="pPrev">
      {lines.length === 0 && <span className="muted">A new session.</span>}
      {lines}
      {s.ask && <span className="pLine ask">{askTitle(s.ask)}</span>}
    </span>
  );
}

// ---- the keyboard

/**
 * Fits the phone view to the visual viewport, so the on-screen keyboard
 * does not cover the prompt (Safari does not resize the page for it), and
 * says whether the keyboard is up: the view is much shorter than it was at
 * this width.
 */
function useVisualViewport(root: React.RefObject<HTMLDivElement | null>): boolean {
  const [kb, setKb] = useState(false);
  useEffect(() => {
    const vv = window.visualViewport;
    const el = root.current;
    if (!vv || !el) return;
    let width = vv.width;
    let full = vv.height;
    const f = () => {
      if (Math.abs(vv.width - width) > 1) {
        width = vv.width; // turned: start again
        full = vv.height;
      }
      full = Math.max(full, vv.height);
      el.style.setProperty("--vvh", `${vv.height}px`);
      el.style.setProperty("--vvtop", `${vv.offsetTop}px`);
      setKb(full - vv.height > 120);
    };
    f();
    vv.addEventListener("resize", f);
    vv.addEventListener("scroll", f);
    return () => {
      vv.removeEventListener("resize", f);
      vv.removeEventListener("scroll", f);
    };
  }, [root]);
  return kb;
}

// ---- icons

const svg = { width: 22, height: 22, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 2, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

function IconSearch() {
  return (
    <svg {...svg}>
      <circle cx="10.5" cy="10.5" r="6" />
      <path d="m15 15 5 5" />
    </svg>
  );
}

function IconPlus() {
  return (
    <svg {...svg}>
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}
