// The side bar (docs/dun-acp.md "The side bar (as built)"; Carl's mockup,
// docs/mockups/sidebar.html "Proposed"): named sections that fold, as
// IntelliJ's do. At the top Overview and Usage & Cost, one click each
// (Usage & Cost opens the Usage & Cost window, usage/UsageWin.tsx); then
// the sessions grouped by responsibility (docs/product.md principle 12,
// "Grouped by responsibility, the folder as context"; grouped.ts): Needs
// you (the sessions and items waiting on the person, each with its act),
// Pinned, Working and Waiting on others (Active, tiers.ts: sorted by last
// seen or last activity, the person's pick), each a quiet tinted
// container, the folder on each row's second line (rowstate.ts), not a
// header, each whole; then Recent, a pane, the rest of the session area (180px at
// least), that scrolls on its own and searches the bar's rows ("Pinned,
// active, recent"); under a line that drags (split.ts), docked, Scheduled,
// Background (background/), Windows and Hosts; then the
// last line, today's spend, Theme and Debug (NavEnds.tsx NavFoot); Report
// a bug is the floating ReportFab, above any dialog. Each section's open
// or shut is remembered (fold.ts); nothing opens by itself. One component
// in two places: the desktop's side bar beside the tiles (hidden or shown,
// Ctrl/Cmd+B; NavResize.tsx drags it wider) and the phone's drawer
// (Drawer.tsx), where every action also closes the drawer. The ask
// layer's parts (askrows.ts, asktree.ts, askwait.ts) are each read through
// askSafe and drawn inside AskLayer: without them every session is still
// a row, Needs you its waiting ones. The Your asks and Tasks sections went
// (docs/notes/desk-asks.md phase h): the Your asks window opens from a
// chat's title bar and the switcher, a plan from its session's tree.

import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { openBrowser } from "../browser/open";
import { IconBrowser, IconPlug, IconTerminal } from "../EmptyDesk";
import { openMCP } from "../mcp/MCPPanel";
import { pickFolder } from "../FolderPicker";
import { openPrevious } from "../SessionList";
import { useHostLoops, useLogged } from "../recent";
import * as store from "../store";
import { openTerminal } from "../term/open";
import { useHostsRefresh } from "../tiles/HostWindow";
import { MoreMenu } from "../tiles/CBar";
import { openShareMap } from "../tiles/Shares";
import { NoAgents } from "../agents/Agents";
import { hasUpdate } from "../updates";
import { barMatch, navModel, newSessionTarget, paceText, whenText, type NavHost, type NavLoop, type NavSession, type NavWin } from "./model";
import { setActiveSort, tiers, touch, useActiveCount, useActiveSort, useInUse, useTouches } from "./tiers";
import { markSeen, seenAt, useSeen } from "./seen";
import { SessMenu, SessRow, StatusIcon, useUi, type RowShow } from "./SessRows";
import { loadFavorites, useFavorites } from "./favorites";
import { isOpen, toggle, useFolds, type SectionId } from "./fold";
import { clampSplit, setSplit, splitAt, SPLIT_STEP, useSplit } from "./split";
import { setNavMode, useNavMode } from "./modes";
import { NavFoot } from "./NavEnds";
import { AskLayer, askSafe } from "../asklayer";
import { dundIds, sessionTree, type TreeItem } from "./tree";
import { askTreeKey, openItem, SessTree, TreeToggle } from "./TreeRows";
import { askTree } from "./asktree";
import { ProjectsView } from "../projects/ProjectsView";
import { BackgroundSection } from "../background/Background";
import "./nav.css";
import { shortGoal, usePlans } from "../plans/plans";
import { ownedItems } from "../overview/overview";
import "../plans/plans.css";
import { focusedOf } from "../phone/model";
import { itemLabel, itemState, PIN_SECTION, queueOf, type QueueItem } from "../plans/waitqueue";
import { isPinned, loadPinned, togglePin, usePinned } from "../pinned";
import { PinIcon } from "../background/Background";
import "../projects/projects.css";
import { groupedNav, stepHeld } from "./grouped";
import { stepsOnYou, stepsWord, type StepWait } from "./waitsteps";
import { askOfRow, asksByChat, rowAsk, type RowAsk } from "./askrows";
import { rowCtxs, stateWords } from "./rowstate";
import { askWait } from "../plans/askwait";
import { useModels } from "../model/store";
import { useChanges } from "../model/changes";
import { askName } from "../artifact/res";
import { sessionKey } from "../hosts";
import * as hostless from "../relay/app";
import { SystemNav } from "../relay/ui";
import { PathBadge } from "../relay/path";
import { HostFixes, hostDownTip, HostStatusNote, useHostStatus } from "../relay/hoststatus";

type How = "new" | "tab" | "right" | "down";

export interface SideNavProps {
  /** rail: the desktop's, beside the tiles; drawer: the phone's. */
  variant: "rail" | "drawer";
  /** Called after any action (the drawer closes). */
  onDone?: () => void;
}

const mac = typeof navigator !== "undefined" && navigator.platform.startsWith("Mac");
export const navKey = mac ? "⌘B" : "Ctrl B";

/**
 * Opens a row's session: the desk's shows its window (or opens one); one
 * its host lists comes back with session/load (asking first if another
 * client has it open); a favorite no host lists any more is asked for all
 * the same, by its id and folder.
 */
export function openNav(n: NavSession, how: How) {
  touch(n.key); // used: back to Active, as the newest (tiers.ts)
  markSeen(n.key); // and looked at (seen.ts)
  if (n.held) store.reopenSession(n.key, how);
  else if (n.l) openPrevious(n.l, how);
  else store.resumeSession(n.s.host, n.s.agent, n.s.id, n.s.cwd, how);
}

/** The switcher on sessions alone: every session, searched by name, last message and folder. */
export function openAll() {
  store.set({ switcher: true, switcherOnly: "sessions" });
}

/** Starts a new session as the top row's + does (model.ts newSessionTarget). */
export function newSession(how: How) {
  const st = store.get();
  const t = newSessionTarget(st, store.lastCwd);
  if (t) pickFolder({ ...t, how });
  else store.set({ switcher: true }); // no agent answers: the switcher says why, and has the hosts window
}

/** Now, a second at a time while on: a running job's time. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

export function SideNav({ variant, onDone }: SideNavProps) {
  const st = store.useStore((s) => s);
  useHostsRefresh(); // the hosts are asked again every 15 s while it shows
  const logged = useLogged(st);
  const loops = useHostLoops();
  const favs = useFavorites();
  useEffect(() => void loadFavorites(), [logged]); // read again as the hosts' lists are (another device may have changed them)
  const view = useNavMode();
  const jobsOn = Object.values(st.sessions).some((s) => s.jobs?.some((j) => j.state === "running"));
  const now = useNow(jobsOn);
  const m = navModel(st, logged, favs, loops, now);
  // Pinned, active, recent (tiers.ts): Active's count and sort, the bar in
  // use or at rest (rows move only at rest), the focused session as used
  // (opened from anywhere: back to Active), and when each was last seen.
  const count = useActiveCount();
  const sort = useActiveSort();
  const use = useInUse();
  useTouches();
  useSeen();
  const focusW = st.wins[focusedOf(st.layout) ?? ""];
  const focusKey = focusW?.kind === "session" ? sessionKey(focusW.host, focusW.agent, focusW.sessionId) : "";
  useEffect(() => void (focusKey && touch(focusKey)), [focusKey]);
  const plans = usePlans(st); // every reachable host's open plans and asks (plans/plans.ts)
  // Needs you's own rows beyond the sessions' (Carl 2026-12-17: asks and
  // proposals are one list): each ask, proposal and ask step whose owner
  // stopped or ended, in the queue's order (plans/waitqueue.ts); a click
  // opens the queue there, one at a time.
  const asksPins = usePinned(PIN_SECTION);
  // The ask parts are the ask layer's (asklayer.tsx): a throw in them leaves the sessions' rows, Needs you's waiting sessions among them.
  const queue = askSafe("side bar: Needs you", () => queueOf(plans.asks, plans.askSteps, [], asksPins.map((p) => p.key), plans.answered), []);
  const hasQueue = queue.length > 0;
  useEffect(() => void (hasQueue && loadPinned()), [hasQueue]);
  const hand = inHand(st);
  const overviewN = askSafe("side bar: Overview", () => ownedItems(plans.asks).length, 0); // the overview's count: asks and outbox items across every plan and host
  const ui = useUi();
  const folds = useFolds();
  const how: How = variant === "drawer" ? "tab" : "new";
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  const openSession = (n: NavSession) => done(() => openNav(n, how));
  // Grouped by responsibility (grouped.ts; principle 12): the base's
  // grouping, with the ask layer's parts (askrows.ts, askwait.ts) each
  // through askSafe and its acts inside AskLayer.
  const models = useModels(st.hosts.filter((h) => h.reachable).map((h) => h.name));
  const changes = useChanges(); // the person's changes not confirmed yet: on their rows (askrows.ts pending)
  const byChat = useMemo(() => askSafe("side bar: the rows' asks", () => asksByChat(models, changes), new Map()), [models, changes]);
  const rowAsks = new Map<string, RowAsk | undefined>();
  const askOf = (n: NavSession): RowAsk | undefined => {
    if (!rowAsks.has(n.key)) rowAsks.set(n.key, askSafe("side bar: a row's ask", () => rowAsk(n, askOfRow(byChat, n), queue, now), undefined));
    return rowAsks.get(n.key);
  };
  // What a row waits on, by key: its ask's wait (the deepest node it
  // started) while its own run is idle, else dund's plan's (waitingOn).
  const waitWord = new Map<string, string>();
  for (const n of m.every) {
    if (waitWord.has(n.key) || n.activity === "working" || n.activity === "plan-working") continue;
    const w = askSafe("side bar: what a row waits on", () => {
      const a = askOfRow(byChat, n);
      const aw = a ? askWait(a, [], byChat) : undefined;
      return aw?.on === "node" ? aw.name : undefined;
    }, undefined) ?? plans.plans.find((p) => !p.finished && p.waitingOn && sessionKey(p.host, p.agent, p.sessionId) === n.key)?.waitingOn;
    if (w) waitWord.set(n.key, shortGoal(w));
  }
  // Each tracked step that waits on the person with no ask (waitsteps.ts, dund's /plans), by its plan's session's row key.
  const stepWaits = askSafe("side bar: the steps that wait on you", () => stepsOnYou(plans.plans, plans.asks, plans.askSteps), []);
  const stepsBy = new Map<string, StepWait[]>();
  for (const w of stepWaits) stepsBy.set(w.skey, [...(stepsBy.get(w.skey) ?? []), w]);
  const tierOpts = { count, tiers, inUse: use.inUse, sort, seen: seenAt, now: Date.now() };
  const gr = groupedNav(m, new Set([...m.every.filter((n) => askOf(n)?.needs).map((n) => n.key), ...stepsBy.keys()]), new Set(waitWord.keys()), { ...tierOpts, cleared: new Set(m.every.filter((n) => askOf(n)?.mark === "done").map((n) => n.key)) });
  const needKeys = new Set(gr.needs.map((n) => n.key));
  // The queue's item in hand (inHand): its session's row is marked too, as its own row is (Carl 2026-12-17).
  const handKey = askSafe("side bar: the item in hand", () => {
    const it = hand.item ? queue.find((x) => x.key === hand.item) : undefined;
    return it?.kind === "ask" ? sessionKey(it.a.host, it.a.agent, it.a.sessionId) : "";
  }, "");
  const ctxs = rowCtxs(m.every, (h) => store.hostInfo(h)?.home);
  // Its act, primary on the right of its line: the proposal's tab (or its question's), else the queue on it.
  const actOf = (n: NavSession, a: RowAsk | undefined) =>
    a?.act ? (
      <AskLayer where="side bar: a row's act">
        <button
          type="button"
          className="navLink navActBtn"
          title={`${a.act.label}: ${askName(a.act.ask)}`}
          onClick={done(() =>
            n.held
              ? store.openResource(n.key, { key: "ask:" + a.act!.ask.id, kind: a.act!.ask.kind === "approve" ? "proposal" : "question", name: askName(a.act!.ask), ask: a.act!.ask })
              : store.openQueue(a.act!.key, how, n.key),
          )}
        >
          {a.act.label}
        </button>
      </AskLayer>
    ) : undefined;
  // A row in Needs you for a step of its plan (no ask of its own needs the person): Open, the plan at that step.
  const openStep = (w: StepWait) => done(() => store.openPlans({ host: w.host, session: w.plan, step: w.step }, how));
  const stepAct = (ws: StepWait[]) => (
    <AskLayer where="side bar: a step's act">
      <button type="button" className="navLink navActBtn" title={`Open: ${ws[0].goal ? ws[0].goal + ", " : ""}step ${ws[0].step}, ${ws[0].title}`} onClick={openStep(ws[0])}>
        Open
      </button>
    </AskLayer>
  );
  // A change of the person's on the row, not confirmed yet: its line says so; refused, Retry is its act (the Asks view's row did this).
  const retryOf = (a: RowAsk | undefined) =>
    a?.pending?.failed && a.pending.retry ? (
      <AskLayer where="side bar: a row's retry">
        <button type="button" className="navLink navActBtn" title={a.pending.text} onClick={a.pending.retry}>
          Retry
        </button>
      </AskLayer>
    ) : undefined;
  // A row as the bar draws it: its ask's mark, line and name, its state in words, its folder, its act while it needs the person (Retry for a refused change, anywhere); dim in Recent.
  const showOf = (n: NavSession, dim = false): RowShow => {
    const a = askOf(n);
    const need = needKeys.has(n.key);
    const pending = a?.pending ? { text: a.pending.text, failed: a.pending.failed } : undefined;
    const ws = need && !a?.needs && n.activity !== "waiting" ? stepsBy.get(n.key) : undefined; // in Needs you for its steps alone
    if (ws) return { mark: "waiting", line: ws[0].title, name: a?.name, state: stepsWord(ws), ctx: ctxs.get(n.key), act: retryOf(a) ?? (a?.pending ? undefined : stepAct(ws)), on: false, dim, pending };
    return { mark: a?.mark, line: a?.line, name: a?.name, state: stateWords(n, a, need ? undefined : waitWord.get(n.key), need, now), ctx: ctxs.get(n.key), act: retryOf(a) ?? (need && !a?.pending ? actOf(n, a) : undefined), on: need && n.key === handKey, dim, pending };
  };
  const listed = [...gr.needs, ...gr.pinned, ...gr.working, ...gr.waiting, ...gr.recent];
  const menu = <SessMenu sessions={[...listed, ...m.sessions.filter((n) => !listed.includes(n))]} onOpen={(n) => openSession(n)()} />;
  // Each session's tracked work (tree.ts): its plans' tracked steps and its sub-agents, shut until its count is clicked.
  const treeOf = (n: NavSession): TreeItem[] => askSafe("side bar: a session's tree", () => sessionTree(n.s.host, dundIds(n, plans.plans), plans.plans, m.subsOf[n.key] ?? []), []);
  // An ask's row has the ask's tree from the
  // model in its place (asktree.ts; phase c), shown until the person folds
  // it; with nothing there, or a throw computing or drawing it, today's.
  const [brokenTrees, setBrokenTrees] = useState<ReadonlySet<string>>(() => new Set());
  const askTreeOf = (n: NavSession): TreeItem[] => askSafe("side bar: an ask's tree", () => {
    const a = askOfRow(byChat, n);
    return a ? askTree(a, byChat) : [];
  }, []);
  const openTree = (it: TreeItem) => done(() => openItem(it, how))();
  const baseTree = (n: NavSession, items: TreeItem[], tkey: string) => ({
    toggle: items.length ? (
      <AskLayer key="today" where="side bar: a session's tree">
        <TreeToggle tkey={tkey} items={items} name={n.short ? `${n.folder} ${n.short}` : n.folder} />
      </AskLayer>
    ) : undefined,
    list: (
      <AskLayer key="today" where="side bar: a session's tree">
        <SessTree tkey={tkey} items={items} onOpen={openTree} />
      </AskLayer>
    ),
  });
  // repeat: a pinned row in Needs you, also in Pinned; an ask's tree is drawn once, in Pinned.
  // A row whose ask's tree threw drawing has today's tree, its count and its rows both, for the page's life.
  const treeBroke = (key: string) => () => setBrokenTrees((b) => (b.has(key) ? b : new Set(b).add(key)));
  const treeParts = (n: NavSession, repeat: boolean) => {
    const today = () => baseTree(n, treeOf(n), "sess:" + n.key);
    const asked = brokenTrees.has(n.key) ? [] : askTreeOf(n);
    if (!asked.length) return today();
    if (repeat) return { toggle: undefined, list: null };
    const tkey = askTreeKey(n.key);
    const name = n.short ? `${n.folder} ${n.short}` : n.folder;
    return {
      toggle: (
        <AskLayer key="asked" where="side bar: an ask's tree" onError={treeBroke(n.key)}>
          <TreeToggle tkey={tkey} items={asked} name={name} />
        </AskLayer>
      ),
      list: (
        // its own key: today's in its place after a throw is a new boundary, not this one still failed
        <AskLayer key="asked" where="side bar: an ask's tree" onError={treeBroke(n.key)}>
          <SessTree tkey={tkey} items={asked} onOpen={openTree} />
        </AskLayer>
      ),
    };
  };
  const rows = (ns: NavSession[], show: (n: NavSession) => RowShow = (n) => showOf(n), repeat: (n: NavSession) => boolean = () => false) => (
    <ul className="navList">
      {ns.map((n) => {
        const t = treeParts(n, repeat(n));
        return (
          <Fragment key={n.key}>
            <SessRow n={n} onOpen={openSession(n)} ask={ui.ask} now={now} show={show(n)} tree={t.toggle} />
            {t.list}
          </Fragment>
        );
      })}
    </ul>
  );
  const sec = (id: SectionId, name: string, count: number, body: ReactNode, act?: ReactNode, cls = "", extra?: ReactNode, shut?: ReactNode) => (
    <Section id={id} name={name} count={count} open={isOpen(folds, id)} act={act} cls={cls} extra={extra} shut={shut}>
      {body}
    </Section>
  );
  const plus = (
    <button className="navIconBtn" aria-label="New session" title="New session" onClick={done(() => newSession(how))}>
      <IconPlus />
    </button>
  );

  // The session area (nav.css): what is above Recent whole, Recent the rest (180px at least); past that the area scrolls as one; each scroller fades at its foot while it has more below.
  const recentN = view === "projects" || m.all === 0 ? 0 : gr.recent.length;
  // The queue's items whose session has no row in Needs you: their own rows there.
  const rest = askSafe("side bar: Needs you", () => queue.filter((it) => it.kind !== "ask" || !needKeys.has(sessionKey(it.a.host, it.a.agent, it.a.sessionId))), []);
  // The steps whose session has no row in Needs you: their own rows there, held as the rows are.
  const restSteps = askSafe("side bar: the steps that wait on you", () => stepHeld.order(stepWaits.filter((w) => !needKeys.has(w.skey))), []);
  const needsN = gr.needs.length + rest.length + restSteps.length;
  const top = useRef<HTMLDivElement>(null);
  useMoreBelow(top);

  return (
    <div className="navBody" onPointerEnter={use.onPointerEnter} onPointerDown={use.onPointerDown} onPointerLeave={use.onPointerLeave}>
      <div className={"navTop" + (recentN > 0 ? " hasRecent" : "")} ref={top}>
        <div className="navUpper">
          {view === "projects" ? (
            <>
              <button className="navBack" onClick={() => setNavMode("main")} title="Back to the sessions">
                ‹ Sessions
              </button>
              <ProjectsView variant={variant} onDone={onDone} />
            </>
          ) : (
            <>
              {/* Overview: the responsibility-first view — what the person owns. */}
              <ul className="navList">
                <AskLayer where="side bar: Overview">
                  {() => (
                    <>
                      <li>
                        <button className="navB" onClick={done(() => store.openOverview(how))} title="What you own: asks and outbox items across every plan and host">
                          <span className="navT">Overview</span>
                          {overviewN > 0 && <span className="navM">{overviewN}</span>}
                        </button>
                      </li>
                    </>
                  )}
                </AskLayer>
                {/* Usage & Cost: one click opens the window for the desk's
                    host (store.openUsage); the drawer closes as it does for
                    every action (done). */}
                <li>
                  <button className="navB" onClick={done(() => store.openUsage(undefined, how))} title="Usage & Cost: what a session, a run or a period cost">
                    <span className="navT">Usage &amp; Cost</span>
                  </button>
                </li>
              </ul>
              {/* Needs you always shows (Carl 2026-12-17: hidden when empty,
                  nothing said it exists); empty, its name and no count. */}
              {sec(
                "needs",
                "Needs you",
                needsN,
                needsN > 0 ? (
                  <>
                    {gr.needs.length > 0 && rows(gr.needs, undefined, (n) => n.fav)}
                    {rest.length > 0 && (
                      <AskLayer where="side bar: Needs you">
                        {() => (
                          <ul className="navList">
                            {rest.map((it) => (
                              <QueueRow key={it.key} it={it} on={hand.item === it.key} pinned={isPinned(PIN_SECTION, it.key, asksPins)} onOpen={done(() => store.openQueue(it.key, how))} />
                            ))}
                          </ul>
                        )}
                      </AskLayer>
                    )}
                    {restSteps.length > 0 && (
                      <AskLayer where="side bar: Needs you">
                        {() => (
                          <ul className="navList">
                            {restSteps.map((w) => (
                              <StepRow key={w.key} w={w} onOpen={openStep(w)} />
                            ))}
                          </ul>
                        )}
                      </AskLayer>
                    )}
                  </>
                ) : null,
                undefined,
                " navBox navBoxNeeds" + (needsN > 0 ? " wait" : ""),
              )}
              {gr.pinned.length > 0 && sec("pinned", "Pinned", gr.pinned.length, rows(gr.pinned), undefined, " navBox")}
              {sec("working", "Working", gr.working.length, m.all === 0 ? <p className="navNone">No sessions yet. Start one with +, or with an agent under Hosts.</p> : gr.working.length > 0 ? rows(gr.working) : null, plus, " navBox", <SortBtn sort={sort} />)}
              {gr.waiting.length > 0 && sec("waiting", "Waiting on others", gr.waiting.length, rows(gr.waiting), undefined, " navBox")}
            </>
          )}
        </div>
        {view !== "projects" && m.all > 0 && (
          <RecentPane
            recent={gr.recent}
            bar={[...gr.needs, ...gr.pinned, ...gr.working, ...gr.waiting]}
            rows={rows}
            showOf={(n, recent) => showOf(n, recent)}
            lineOf={(n) => [askOf(n)?.line, askOf(n)?.name, waitWord.get(n.key), ctxs.get(n.key)?.host].filter(Boolean).join("\n")}
            all={m.all}
            done={done}
          />
        )}
      </div>
      <Docked m={m} how={how} done={done} now={now} sec={sec} />
      <NavFoot spent={m.spent} onDone={onDone} />
      {menu}
    </div>
  );
}

/** Active's sort, in Working's heading (it orders Waiting on others too): a quiet word, last seen or last activity; a click picks the other (tiers.ts, kept in this browser). */
function SortBtn({ sort }: { sort: "seen" | "activity" }) {
  const seen = sort === "seen";
  return (
    <button
      type="button"
      className="navSort"
      onClick={() => setActiveSort(seen ? "activity" : "seen")}
      title={seen ? "Sorted by when you last looked at each. Click: by when each last did something." : "Sorted by when each last did something. Click: by when you last looked at each."}
      aria-label={seen ? "Working sorted by last seen; sort by last activity" : "Working sorted by last activity; sort by last seen"}
    >
      {seen ? "last seen" : "last activity"}
    </button>
  );
}

/**
 * Recent (docs/product.md principle 12, "Pinned, active, recent": "No
 * fold, pane and search"): not a fold but a pane, the lower part of the
 * session area (what is above it whole, Recent 180px at least, the area
 * scrolling as one past that), its heading and search staying while its rows
 * scroll, a tinted container as the sections above are. Its search is a
 * search over the bar's rows: while a query is typed the pane lists every
 * row on the bar it finds (Needs you, Pinned, Working and Waiting on
 * others first, as they show there, then Recent's, dimmed), by title,
 * line or folder (name or path), case aside; Escape clears it. It ends
 * with All sessions · N.
 */
function RecentPane({ recent, bar, rows, showOf, lineOf, all, done }: {
  recent: NavSession[];
  bar: NavSession[]; // every row above Recent's, in the bar's order: the search's first
  rows: (ns: NavSession[], showOf?: (n: NavSession) => RowShow) => ReactNode;
  showOf: (n: NavSession, recent: boolean) => RowShow;
  lineOf: (n: NavSession) => string; // the words a row shows beyond its own (the ask layer's, what it waits on, its host), for the search
  all: number;
  done: (f: () => void) => () => void;
}) {
  const [q, setQ] = useState("");
  const body = useRef<HTMLDivElement>(null);
  useMoreBelow(body);
  const mine = recent;
  const total = mine.length;
  const recentKeys = new Set(mine.map((n) => n.key));
  const found = q.trim() ? uniq([...bar.filter((n) => !recentKeys.has(n.key)), ...mine]).filter((n) => barMatch(n, q, lineOf(n))) : [];
  const shown = q.trim() ? found.length : total;
  const clear = () => setQ("");
  return (
    <section className="navRecent navBox" aria-labelledby="navSec-recent" data-sec="recent">
      {/* Its heading and search: one block, stuck at the top of the phone drawer's one column while its rows scroll by (nav.css); no box elsewhere. */}
      <div className="navPaneTop">
        <div className="navSecHead navPaneHead">
          <span className="navPaneName" id="navSec-recent">
            Recent
          </span>
          {shown > 0 && (
            <span className="navSecCount" aria-label={`${shown}`}>
              {shown}
            </span>
          )}
        </div>
        {(total > 0 || bar.length > 0 || q) && (
          <div className="navSearchLine">
            <input
              type="search"
              className="navSearch"
              placeholder="Search"
              aria-label="Search the side bar: title, line or folder"
              value={q}
              onChange={(e) => setQ(e.currentTarget.value)}
              onKeyDown={(e) => {
                if (e.key !== "Escape" || !q) return;
                e.preventDefault();
                e.stopPropagation(); // the drawer stays open: Escape cleared the search
                clear();
              }}
            />
            {q && (
              <button type="button" className="navSearchClear" aria-label="Clear the search" title="Clear (Esc)" onClick={clear}>
                ×
              </button>
            )}
          </div>
        )}
      </div>
      <div className="navRecentBody" ref={body}>
        {q.trim() ? (
          <>
            {found.length > 0 && rows(found, (n) => showOf(n, recentKeys.has(n.key)))}
            {found.length === 0 && <p className="navNone">None match.</p>}
          </>
        ) : (
          total > 0 && rows(mine, (n) => showOf(n, true))
        )}
        <button className="navMore" onClick={done(openAll)} title="Every session, the desk's and its hosts': the switcher, on sessions">
          All sessions · {all}
        </button>
      </div>
    </section>
  );
}

/** ns with each row once, the first kept. */
function uniq(ns: NavSession[]): NavSession[] {
  const seen = new Set<string>();
  return ns.filter((n) => !seen.has(n.key) && !!seen.add(n.key));
}

/**
 * Marks el (data-more) while it has more below its fold, so its foot fades
 * (nav.css) and no row ends cut by a hard edge; again on each draw, on
 * scroll and on a resize.
 */
function useMoreBelow(ref: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const more = el.scrollHeight - el.scrollTop - el.clientHeight > 2;
    if (more !== (el.dataset.more === "1")) {
      if (more) el.dataset.more = "1";
      else delete el.dataset.more;
    }
  });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const f = () => {
      if (el.scrollHeight - el.scrollTop - el.clientHeight > 2) el.dataset.more = "1";
      else delete el.dataset.more;
    };
    el.addEventListener("scroll", f, { passive: true });
    addEventListener("resize", f);
    return () => {
      el.removeEventListener("scroll", f);
      removeEventListener("resize", f);
    };
  }, [ref]);
}

type Sec = (id: SectionId, name: string, count: number, body: ReactNode, act?: ReactNode, cls?: string, extra?: ReactNode, shut?: ReactNode) => ReactNode;

/**
 * A section: its heading folds it (the chevron turns), its actions show on
 * hover, its count at the right (none at 0). A quiet control (extra, Active's
 * sort) sits after its name, "Active · last seen", apart from the count and
 * the actions. Shut, a section may say its one line after its name, in
 * place of its count (shut: Hosts' "laptop ●"), part of the heading's button.
 */
function Section({ id, name, count, open, act, cls, extra, shut, children }: { id: SectionId; name: string; count: number; open: boolean; act?: ReactNode; cls: string; extra?: ReactNode; shut?: ReactNode; children: ReactNode }) {
  const line = !open && shut ? shut : null;
  return (
    <section className={"navSec" + (open ? " open" : "") + cls} aria-labelledby={"navSec-" + id} data-sec={id}>
      <div className={"navSecHead" + (extra ? " hasExtra" : "")}>
        <button className="navSecBtn" aria-expanded={open} aria-controls={"navSecBody-" + id} onClick={() => toggle(id)}>
          <IconChevron />
          <span id={"navSec-" + id}>{name}</span>
          {line && <span className="navSecLine">{line}</span>}
        </button>
        {extra && (
          <>
            <span className="navSecDot" aria-hidden>
              ·
            </span>
            {extra}
            <span className="navSecFill" />
          </>
        )}
        {act && <span className="navSecAct">{act}</span>}
        {/* Only a count of something: a 0 is noise beside an empty section (Carl 2026-12-20, "What opens"). */}
        {count > 0 && !line && (
          <span className="navSecCount" aria-label={`${count}`}>
            {count}
          </span>
        )}
      </div>
      {open && children != null && (
        <div className="navSecBody" id={"navSecBody-" + id}>
          {children}
        </div>
      )}
    </section>
  );
}

/** The bottom, under the line that drags: Scheduled, Background (background/Background.tsx), Windows (each when it has any) and Hosts. */
function Docked({ m, how, done, now, sec }: { m: ReturnType<typeof navModel>; how: How; done: (f: () => void) => () => void; now: number; sec: Sec }) {
  const split = useSplit();
  const box = useRef<HTMLDivElement>(null);
  const topEl = () => box.current?.parentElement?.querySelector<HTMLElement>(":scope > .navTop") ?? null;
  // The room both share: the top's and the bottom's heights, the line's own left out.
  const total = () => (topEl()?.offsetHeight ?? 0) + (box.current?.offsetHeight ?? 0);
  const drag = useRef<{ id: number; top: number; total: number } | null>(null);
  const openSession = (n: NavSession) => done(() => openNav(n, how));
  return (
    <>
      <div
        className="navSplit"
        role="separator"
        aria-orientation="horizontal"
        aria-label="Between the sessions and the rest: drag, or ↑ ↓, for more room above or below"
        aria-valuenow={split ?? undefined}
        tabIndex={0}
        title="Drag: more room for the top or the bottom (a double-click fits the bottom to what it holds)"
        onPointerDown={(e) => {
          if (e.button !== 0) return;
          e.preventDefault();
          try {
            e.currentTarget.setPointerCapture(e.pointerId);
          } catch {
            /* a pointer the browser does not know */
          }
          const top = topEl()?.getBoundingClientRect().top ?? 0;
          drag.current = { id: e.pointerId, top, total: total() };
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          if (!d || d.id !== e.pointerId) return;
          setSplit(splitAt(d.total, e.clientY - d.top));
        }}
        onPointerUp={() => (drag.current = null)}
        onPointerCancel={() => (drag.current = null)}
        onDoubleClick={() => setSplit(null)}
        onKeyDown={(e) => {
          if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
          e.preventDefault();
          const cur = split ?? box.current?.offsetHeight ?? 0;
          setSplit(clampSplit(total(), cur + (e.key === "ArrowUp" ? SPLIT_STEP : -SPLIT_STEP)));
        }}
      />
      <div ref={box} className={"navBottom" + (split === null ? "" : " sized")} style={split === null ? undefined : { flexBasis: split + "px" }}>
        {m.scheduled.length > 0 && sec("scheduled", "Scheduled", m.scheduled.length, <ul className="navList">{m.scheduled.map((r) => <LoopRow key={r.key} r={r} now={now} onOpen={r.n ? openSession(r.n) : undefined} />)}</ul>)}
        <BackgroundSection sec={sec} how={how} done={done} sessions={m.every} />
        {m.windows.length > 0 && sec("windows", "Windows", m.windows.length, <ul className="navList">{m.windows.map((w) => <WinRow key={w.id} w={w} onOpen={done(() => store.focusWin(w.id))} />)}</ul>)}
        {sec(
          "hosts",
          "Hosts",
          m.hosts.length,
          <>
            {m.hosts.map((h) => (
              <HostBlock key={h.name} h={h} how={how} done={done} />
            ))}
            {hostless.active() && m.hosts.length === 0 && <p className="navNone">No hosts yet. Add one: the app shows the line to run on it.</p>}
            {hostless.active() && <SystemNav done={done} />}
          </>,
          <>
            <MoreMenu rows={[{ kind: "action", label: "Map: who uses what", hint: "the providers and MCP servers hosts share, by path", onSelect: done(openShareMap) }]} icon={<IconMore />} label="Hosts: more" title="More: the Map of what hosts share" name="Hosts" right />
            <button className="navIconBtn" aria-label="This host's window" title="This host's window: what runs, its duns, MCP servers, sessions (each host's name opens its own)" onClick={done(() => store.openHosts(how))}>
              <IconGear />
            </button>
          </>,
          undefined,
          undefined,
          // Shut by default (docs/notes/desk-asks.md phase h: on a short screen its rows took the sessions' room), it is one line: each host's name and dot.
          m.hosts.length > 0 ? m.hosts.map((h) => <HostMark key={h.name} h={h} />) : undefined,
        )}
      </div>
    </>
  );
}

/** A row of the bottom's: an icon, what it is, and a quiet word at the right. */
function Row({ icon, text, meta, tip, onClick, cls = "", label }: { icon: ReactNode; text: ReactNode; meta?: ReactNode; tip?: string; onClick?: () => void; cls?: string; label?: string }) {
  const inner = (
    <>
      {icon}
      <span className="navT">{text}</span>
      {meta && <span className="navM">{meta}</span>}
    </>
  );
  return (
    <li>
      {onClick ? (
        <button className={"navB" + cls} onClick={onClick} title={tip} aria-label={label}>
          {inner}
        </button>
      ) : (
        <div className={"navB" + cls} title={tip} aria-label={label}>
          {inner}
        </div>
      )}
    </li>
  );
}

/**
 * What the person is in, for the side bar to mark (Carl 2026-12-17: the
 * item in hand is highlighted): the focused window's queue item or ask in
 * full (its queue key). A session's row is marked by its
 * window (nav/model.ts current).
 */
export function inHand(st: Pick<store.State, "layout" | "wins">): { item?: string } {
  const id = focusedOf(st.layout);
  const w = id ? st.wins[id] : undefined;
  if (w?.kind !== "plans" || typeof w.view !== "object") return {};
  const v = w.view;
  if ("queue" in v) return v.queue ? { item: v.queue } : {};
  if ("ask" in v) return { item: v.host + "\n" + v.ask };
  return {};
}

function LoopRow({ r, now, onOpen }: { r: NavLoop; now: number; onOpen?: () => void }) {
  const w = whenText(r.loop, now);
  const tip = [r.loop.prompt, paceText(r.loop.every), r.loop.gate && `if \`${r.loop.gate}\` passes`, r.host].filter(Boolean).join(" · ");
  return <Row icon={<StatusIcon activity="scheduled" />} text={r.name} meta={w} tip={tip} onClick={onOpen} label={`${r.name}: ${w}`} />;
}

/** A window: its kind's icon, its title (its path in the tooltip), its host. */
function WinRow({ w, onOpen }: { w: NavWin; onOpen: () => void }) {
  const host = "host" in w.win ? w.win.host : "";
  return (
    <li>
      <button className={"navB" + (w.current ? " on" : "")} onClick={onOpen} aria-current={w.current ? "true" : undefined} title={w.detail ? `${w.title} · ${w.detail}` : w.title}>
        <WinIcon kind={w.kind} />
        <span className="navT">{w.title}</span>
        {host && <span className="navM">{host}</span>}
      </button>
    </li>
  );
}

/** A host in Hosts' shut line: its name and its dot (green up, amber with an update, grey offline), as its block's head says it. */
function HostMark({ h }: { h: NavHost }) {
  const st = useHostStatus(h.name);
  const up = h.reachable && !st?.down;
  const upd = up && hasUpdate(h.info.updates);
  const word = !up ? "offline" : upd ? "update ready" : "reachable";
  return (
    <span className="navHostMark" title={`${h.name}: ${word}`}>
      {h.name}
      <span className={"navDot " + (!up ? "off" : upd ? "upd" : "up")} role="img" aria-label={word} />
    </span>
  );
}

function HostBlock({ h, how, done }: { h: NavHost; how: How; done: (f: () => void) => () => void }) {
  // The tunnel's state is newer than the last /hosts probe.
  const st = useHostStatus(h.name);
  const up = h.reachable && !st?.down;
  const upd = up && hasUpdate(h.info.updates);
  // A down host is its grey dot and "offline"; why is its tooltip, and its
  // fixes take the word's place on hover or focus. An up one: a green dot
  // (amber with an update), its version; its Terminal, Browser and MCP
  // buttons take the version's place on hover or focus.
  const tip = up ? (h.self ? `${h.name}: this gateway` : h.name) : hostDownTip(h.name, st, h.error);
  const meta = !up ? "offline" : upd ? "update ready" : h.info.version ? `v${h.info.version.replace(/^v/, "")}` : "";
  return (
    <div className={"navHost" + (up ? "" : " down")} aria-label={"Host " + h.name} role="group">
      <div className="navB navHostHead" title={tip}>
        <span className={"navDot " + (!up ? "off" : upd ? "upd" : "up")} role="img" aria-label={up ? (upd ? "update ready" : "reachable") : tip} />
        <button className="navT navHostName navHostBtn" onClick={done(() => store.openHostWin(h.name, how))} title={`${h.name}'s window: what runs there, its duns, MCP servers, sessions`}>
          {h.name}
        </button>
        {hostless.active() && h.reachable && <PathBadge label={h.name} onOpen={done} />}
        {upd ? (
          <button className="navM navLink" onClick={done(() => store.openHostWin(h.name, how))} title={`Updates on ${h.name}: open its window`}>
            {meta}
          </button>
        ) : (
          meta && <span className="navM">{meta}</span>
        )}
        <span className="navHover">
          {up ? (
            <>
              <button className="navIconBtn" disabled={!h.home} aria-label={`Terminal on ${h.name}`} title={`Terminal on ${h.name}, in ${h.home || "its home"}`} onClick={done(() => openTerminal(h.name, h.home, how))}>
                <IconTerminal />
              </button>
              <button className="navIconBtn" aria-label={`Browser on ${h.name}`} title={`Browser on ${h.name}: its localhost is ${h.name}'s`} onClick={done(() => void openBrowser(h.name, how))}>
                <IconBrowser />
              </button>
              <button className="navIconBtn" aria-label={`MCP servers and rules on ${h.name}`} title={`MCP servers & rules on ${h.name}: for every agent's sessions`} onClick={done(() => openMCP({ host: h.name }))}>
                <IconPlug />
              </button>
            </>
          ) : (
            <span className="navFixes">
              <HostFixes name={h.name} onOpen={done} />
            </span>
          )}
        </span>
      </div>
      {up && !h.self && <HostStatusNote name={h.name} onOpen={done} />}
      {h.reachable && h.agents.length === 0 && <NoAgents h={h.info} compact />}
      {h.reachable && h.agents.length > 0 && (
        <ul className="navList">
          {h.agents.map((a) => (
            <li key={a.name}>
              <button
                className="navB sub navAgent"
                onClick={done(() => pickFolder({ host: h.name, agent: a.name, cwd: store.lastCwd(h.name, a.name) || h.home, how }))}
                aria-label={`New session with ${a.what}${a.where ? ` (${a.where})` : ""} @ ${h.name}`}
                title={`New session with ${a.what}${a.where ? ` · ${a.where}` : ""} @ ${h.name} (${a.state}${a.default ? ", the default" : ""})`}
              >
                <span className="navT navLabel">{a.what}</span>
                <span className="navM navNew">new session</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// ---- icons

const svg = { width: 18, height: 18, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 1.8, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };
const small = { ...svg, className: "navBi", width: 12, height: 12, strokeWidth: 1.6 };

export function IconPlus() {
  return (
    <svg {...svg}>
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

function IconGear() {
  return (
    <svg {...svg}>
      <circle cx="12" cy="12" r="3" />
      <path d="M12 3v2.5M12 18.5V21M3 12h2.5M18.5 12H21M5.6 5.6l1.8 1.8M16.6 16.6l1.8 1.8M5.6 18.4l1.8-1.8M16.6 7.4l1.8-1.8" />
    </svg>
  );
}

function IconChevron() {
  return (
    <svg className="navChev" width={12} height={12} viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M6 4l4 4-4 4" />
    </svg>
  );
}

/** A window's kind, as the bottom's 12px icon: a terminal, a globe (a browser or a page), a file. */
function WinIcon({ kind }: { kind: NavWin["kind"] }) {
  if (kind === "terminal")
    return (
      <svg {...small}>
        <rect x="3.5" y="5" width="17" height="14" rx="2" />
        <path d="M7.5 10l2.5 2-2.5 2M12 14.5h4" />
      </svg>
    );
  if (kind === "browser" || kind === "preview")
    return (
      <svg {...small}>
        <circle cx="12" cy="12" r="8" />
        <path d="M4 12h16M12 4c2.5 2.5 2.5 13.5 0 16M12 4c-2.5 2.5-2.5 13.5 0 16" />
      </svg>
    );
  return (
    <svg {...small}>
      <path d="M6.5 3.5h7l4 4v13h-11z" />
      <path d="M13.5 3.5v4h4" />
    </svg>
  );
}

/** The side bar's icon (the side bar's own toggle, NavEnds.tsx). */
export function IconSidebar() {
  return (
    <svg {...svg}>
      <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" />
      <path d="M9.5 4.5v15" />
    </svg>
  );
}

/** ⋯ */
function IconMore() {
  return (
    <svg width={15} height={15} viewBox="0 0 16 16" fill="currentColor" aria-hidden>
      <circle cx="3.5" cy="8" r="1.3" />
      <circle cx="8" cy="8" r="1.3" />
      <circle cx="12.5" cy="8" r="1.3" />
    </svg>
  );
}

export function IconMenu() {
  return (
    <svg {...svg} width={22} height={22} strokeWidth={2}>
      <path d="M4 7h16M4 12h16M4 17h16" />
    </svg>
  );
}

/** A row of Waiting on you: the item, its state when its owner is gone, and its pin. */
function QueueRow({ it, on, pinned, onOpen }: { it: QueueItem; on?: boolean; pinned: boolean; onOpen: () => void }) {
  const what = itemLabel(it);
  const state = itemState(it);
  // Its plan and step, in the tip: the item is one ask, named where it sits.
  const tip = (it.kind === "ask" ? [what, it.a.goal, it.a.step && "step " + it.a.step] : [what, it.s.step && "step " + it.s.step]).filter(Boolean).join(" · ");
  return (
    <li className={"navQItem" + (pinned ? " pinned" : "")}>
      <button className={"navB navQ" + (on ? " on" : "")} onClick={onOpen} title={tip} aria-current={on ? "true" : undefined}>
        <span className="navT">{what}</span>
        {state && <span className="navM">{state}</span>}
      </button>
      <span className="navActs">
        <button className={"navAct navPin" + (pinned ? " on" : "")} aria-label={pinned ? `Unpin ${what}` : `Pin ${what}`} aria-pressed={pinned} title={pinned ? "Unpin" : "Pin: keep it at the top"} onClick={() => void togglePin({ section: PIN_SECTION, key: it.key, host: it.kind === "ask" ? it.a.host : it.s.host, title: what })}>
          <PinIcon on={pinned} />
        </button>
      </span>
    </li>
  );
}

/** A step that waits on the person whose session has no row: "<folder>: <step title>", "step 3 waits on you"; a click opens its plan at it. */
function StepRow({ w, onOpen }: { w: StepWait; onOpen: () => void }) {
  const what = w.folder ? `${w.folder}: ${w.title}` : w.title;
  const tip = [what, w.goal, "step " + w.step].filter(Boolean).join(" · ");
  return (
    <li className="navQItem navStepItem">
      <button className="navB navQ" onClick={onOpen} title={tip}>
        <span className="navT">{what}</span>
        <span className="navM">{stepsWord([w])}</span>
      </button>
    </li>
  );
}
