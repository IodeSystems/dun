// The side bar (docs/dun-acp.md "The side bar (as built)"; Carl's mockup,
// docs/mockups/sidebar.html "Proposed"): named sections that fold, as
// IntelliJ's do. At the top Waiting on you (each ask, proposal and stale
// ask step a row, in the queue's order, then the sessions waiting on the
// person); above it, Overview and Usage & Cost, one click
// each (Usage & Cost opens the Usage & Cost window, usage/UsageWin.tsx);
// then the
// sessions: Pinned, Active (sorted by last seen or last activity, the
// person's pick), then Recent, a pane, the rest of the session area (40%
// at least), that scrolls on its own and searches the bar's rows (tiers.ts; docs/product.md
// principle 12, "Pinned, active, recent"); under a line that drags
// (split.ts), docked, Your asks, Tasks, Scheduled,
// Background (background/), Windows and Hosts; then the last line, today's spend,
// Theme and Debug (NavEnds.tsx NavFoot); Report a bug is the floating
// ReportFab, above any dialog. Each section's open
// or shut is remembered (fold.ts); nothing opens by itself. One component
// in two places: the desktop's side bar beside the tiles (hidden or shown,
// Ctrl/Cmd+B; NavResize.tsx drags it wider) and the phone's drawer
// (Drawer.tsx), where every action also closes the drawer. With the
// setting Group by what was asked on (grouping.ts; docs/notes/desk-asks.md
// phase b) the sessions are Needs you, Pinned and Active
// holding a group per folder with its active rows, instead
// (GroupedSessions); Recent's pane then has each folder's recent rows
// under the folder's name.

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
import { barMatch, navModel, newSessionTarget, paceText, tiered, whenText, type NavHost, type NavLoop, type NavSession, type NavWin } from "./model";
import { setActiveSort, tiers, touch, useActiveCount, useActiveSort, useInUse, useTouches } from "./tiers";
import { markSeen, seenAt, useSeen } from "./seen";
import { SessMenu, SessRow, StatusIcon, useUi, type RowShow } from "./SessRows";
import { loadFavorites, useFavorites } from "./favorites";
import { isOpen, toggle, useFolds, type SectionId } from "./fold";
import { clampSplit, setSplit, splitAt, SPLIT_STEP, useSplit } from "./split";
import { setNavMode, useNavMode } from "./modes";
import { NavFoot } from "./NavEnds";
import { AskLayer, askSafe } from "../asklayer";
import { dundIds, sessionTree, summaryText, tasksOf, type TreeItem } from "./tree";
import { askTreeKey, openItem, SessTree, TreeToggle } from "./TreeRows";
import { askTree } from "./asktree";
import { ProjectsView } from "../projects/ProjectsView";
import { BackgroundSection } from "../background/Background";
import "./nav.css";
import { asksOfSession, asksText, planName, progressText, runText, shortGoal, spendText, usePlans, type Plan } from "../plans/plans";
import { ownedItems } from "../overview/overview";
import { bySession, groupSkey, useYours } from "../yourasks/yourasks";
import "../plans/plans.css";
import { focusedOf } from "../phone/model";
import { itemLabel, itemState, PIN_SECTION, queueOf, type QueueItem } from "../plans/waitqueue";
import { isPinned, loadPinned, togglePin, usePinned, type Pin } from "../pinned";
import { PinIcon } from "../background/Background";
import "../projects/projects.css";
import { useGrouping } from "./grouping";
import { FOLDER_PINS, folderPinKey, groupedNav, type FolderGroup, type Grouped } from "./grouped";
import { askOfRow, asksByChat, rowAsk, type RowAsk } from "./askrows";
import { useModels } from "../model/store";
import { askName } from "../artifact/res";
import { defaultAgentOf, sessionKey } from "../hosts";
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
  const yoursOpen = useYours(st).filter((it) => !it.archived); // what the person asked (yourasks/yourasks.ts)
  // Waiting on you's count (Carl 2026-12-17: asks and proposals are one
  // list): the open asks, proposals among them, plus the sessions waiting
  // on the person none of those asks is the reason for (as the badge
  // counts, notify.ts badgeCount).
  // Each ask, proposal and ask step whose owner stopped or ended is a row,
  // in the queue's order (plans/waitqueue.ts); a click opens the queue
  // there, one at a time.
  const asksPins = usePinned(PIN_SECTION);
  // The ask parts are the ask layer's (asklayer.tsx): a throw in them leaves the sessions' rows, Waiting on you's waiting sessions among them.
  const queue = askSafe("side bar: Waiting on you", () => queueOf(plans.asks, plans.askSteps, [], asksPins.map((p) => p.key), plans.answered), []);
  const hasQueue = queue.length > 0;
  useEffect(() => void (hasQueue && loadPinned()), [hasQueue]);
  const asksN = queue.length;
  const hand = inHand(st);
  const waitN = asksN + askSafe("side bar: Waiting on you", () => m.waiting.filter((n) => asksOfSession(plans.asks, n.key).length === 0).length, m.waiting.length);
  const overviewN = askSafe("side bar: Overview", () => ownedItems(plans.asks).length, 0); // the overview's count: asks and outbox items across every plan and host
  const ui = useUi();
  const folds = useFolds();
  const how: How = variant === "drawer" ? "tab" : "new";
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  const openSession = (n: NavSession) => done(() => openNav(n, how));
  // Grouped by what was asked (grouping.ts, grouped.ts; principle 12): the
  // base's grouping, with the ask layer's parts (askrows.ts) each through
  // askSafe and its acts inside AskLayer; off, nothing of it is read.
  const grouping = useGrouping();
  const models = useModels(grouping ? st.hosts.filter((h) => h.reachable).map((h) => h.name) : []);
  const folderPins = usePinned(FOLDER_PINS);
  useEffect(() => void (grouping && loadPinned()), [grouping]);
  const byChat = useMemo(() => (grouping ? askSafe("side bar: the rows' asks", () => asksByChat(models), new Map()) : undefined), [grouping, models]);
  const rowAsks = new Map<string, RowAsk | undefined>();
  const askOf = (n: NavSession): RowAsk | undefined => {
    if (!byChat) return undefined;
    if (!rowAsks.has(n.key)) rowAsks.set(n.key, askSafe("side bar: a row's ask", () => rowAsk(n, askOfRow(byChat, n), queue, now), undefined));
    return rowAsks.get(n.key);
  };
  const tierOpts = { count, tiers, inUse: use.inUse, sort, seen: seenAt, now: Date.now() };
  const gr = grouping
    ? groupedNav(m, new Set(m.every.filter((n) => askOf(n)?.needs).map((n) => n.key)), folderPins.map((p) => p.key), undefined, { ...tierOpts, cleared: new Set(m.every.filter((n) => askOf(n)?.mark === "done").map((n) => n.key)) })
    : undefined;
  const tr = gr ? undefined : tiered(m, tierOpts);
  const active = tr ? tr.active.filter((n) => n.activity !== "waiting") : []; // one waiting on the person is in Waiting on you
  const listed = gr ? [...gr.needs, ...gr.pinned, ...gr.folders.flatMap((f) => [...f.rows, ...f.recent])] : [...m.waiting, ...m.pinned, ...active, ...tr!.recent];
  const menu = <SessMenu sessions={[...listed, ...m.sessions.filter((n) => !listed.includes(n))]} onOpen={(n) => openSession(n)()} />;
  // Each session's tracked work (tree.ts): its plans' tracked steps and its sub-agents, shut until its count is clicked.
  const treeOf = (n: NavSession): TreeItem[] => askSafe("side bar: a session's tree", () => sessionTree(n.s.host, dundIds(n, plans.plans), plans.plans, m.subsOf[n.key] ?? []), []);
  // Grouped by what was asked, an ask's row has the ask's tree from the
  // model in its place (asktree.ts; phase c), shown until the person folds
  // it; with nothing there, or a throw computing or drawing it, today's.
  const [brokenTrees, setBrokenTrees] = useState<ReadonlySet<string>>(() => new Set());
  const askTreeOf = (n: NavSession): TreeItem[] => (byChat ? askSafe("side bar: an ask's tree", () => {
    const a = askOfRow(byChat, n);
    return a ? askTree(a, byChat) : [];
  }, []) : []);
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
  // repeat: a row Needs you repeats from its folder; an ask's tree is drawn once, in the folder.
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
  const rows = (ns: NavSession[], showOf?: (n: NavSession) => RowShow, repeat = false) => (
    <ul className="navList">
      {ns.map((n) => {
        const t = treeParts(n, repeat);
        return (
          <Fragment key={n.key}>
            <SessRow n={n} onOpen={openSession(n)} ask={ui.ask} now={now} show={showOf?.(n)} tree={t.toggle} />
            {t.list}
          </Fragment>
        );
      })}
    </ul>
  );
  const sec = (id: SectionId, name: string, count: number, body: ReactNode, act?: ReactNode, cls = "", extra?: ReactNode) => (
    <Section id={id} name={name} count={count} open={isOpen(folds, id)} act={act} cls={cls} extra={extra}>
      {body}
    </Section>
  );
  // Your asks (docs/asks.md "Your questions and requests"): what you
  // asked, beside what waits on you; a row per session with open items,
  // its count; the journal below.
  const yoursSec = (
    <AskLayer where="side bar: Your asks">
      {() =>
        sec(
          "yours",
          "Your asks",
          yoursOpen.length,
          <ul className="navList">
            {bySession(yoursOpen).map((g) => (
              <li key={g.key}>
                <button className="navB navYours" onClick={done(() => store.openYourAsks("open", how, groupSkey(g)))} title={`What you asked in ${g.label}`}>
                  <span className="navT">{g.label}</span>
                  <span className="navM">{g.items.length}</span>
                </button>
              </li>
            ))}
            <li>
              <button className="navB navSummary navYours" onClick={done(() => store.openYourAsks(yoursOpen.length ? "open" : "archived", how))} title="Every session's asks; Archived is the journal">
                <span className="navT">{yoursOpen.length ? "All your asks" : "The journal"}</span>
              </button>
            </li>
          </ul>,
        )
      }
    </AskLayer>
  );
  const tasksSec = (
    <AskLayer where="side bar: Tasks">
      {() =>
        sec(
          "plans",
          "Tasks",
          plans.plans.length,
          plans.plans.length > 0 ? (
            <ul className="navList">
              <li>
                <button className="navB navSummary" onClick={done(() => store.openTasks(how))} title="Every task and its tracked work">
                  <span className="navT">{summaryText(tasksOf(m, plans.plans, plans.asks))}</span>
                </button>
              </li>
              {plans.plans.map((p) => (
                <PlanRow key={p.host + "\n" + p.session} p={p} on={hand.plan === p.host + "\n" + p.session} onOpen={done(() => store.openPlan(p.host, p.session, how))} />
              ))}
            </ul>
          ) : (
            <p className="navNone">No tasks.</p>
          ),
        )
      }
    </AskLayer>
  );
  const plus = (
    <button className="navIconBtn" aria-label="New session" title="New session" onClick={done(() => newSession(how))}>
      <IconPlus />
    </button>
  );

  // The session area's split (nav.css): what is above Recent takes 60% at most while Recent has rows; each fades at its foot while it has more below.
  const recentN = view === "projects" || m.all === 0 ? 0 : gr ? gr.folders.reduce((t, f) => t + f.recent.length, 0) : tr!.recent.length;
  const upper = useRef<HTMLDivElement>(null);
  useMoreBelow(upper);

  return (
    <div className="navBody" onPointerEnter={use.onPointerEnter} onPointerDown={use.onPointerDown} onPointerLeave={use.onPointerLeave}>
      <div className={"navTop" + (recentN > 0 ? " hasRecent" : "")}>
        <div className="navUpper" ref={upper}>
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
              {gr ? (
                <GroupedSessions gr={gr} rows={rows} sec={sec} askOf={askOf} queue={queue} asksPins={asksPins} hand={hand} how={how} done={done} all={m.all} sort={<SortBtn sort={sort} />} plus={plus} />
              ) : (
                <>
                  {/* Waiting on you and Tasks always show (Carl 2026-12-17: hidden
                      when empty, nothing said they exist); Waiting on you empty is
                      its heading and a 0, no sentence. */}
                  {sec(
                    "asks",
                    "Waiting on you",
                    waitN,
                    waitN > 0 ? (
                      <>
                        {asksN > 0 && (
                          <AskLayer where="side bar: Waiting on you">
                            {() => (
                              <ul className="navList">
                                {queue.map((it) => (
                                  <QueueRow key={it.key} it={it} on={hand.item === it.key} pinned={isPinned(PIN_SECTION, it.key, asksPins)} onOpen={done(() => store.openQueue(it.key, how))} />
                                ))}
                              </ul>
                            )}
                          </AskLayer>
                        )}
                        {m.waiting.length > 0 && rows(m.waiting)}
                      </>
                    ) : null,
                    undefined,
                    waitN > 0 ? " wait" : "",
                  )}
                  {m.pinned.length > 0 && sec("pinned", "Pinned", m.pinned.length, rows(m.pinned))}
                  {sec("active", "Active", active.length, m.all === 0 ? <p className="navNone">No sessions yet. Start one with +, or with an agent under Hosts.</p> : rows(active), plus, "", <SortBtn sort={sort} />)}
                </>
              )}
            </>
          )}
        </div>
        {view !== "projects" && m.all > 0 && (
          <RecentPane
            groups={gr ? gr.folders.filter((f) => f.recent.length > 0).map((f) => ({ key: f.id, label: f.label, title: `${f.cwd} @ ${f.host}`, rows: f.recent })) : [{ key: "", rows: tr!.recent }]}
            bar={gr ? [...gr.needs, ...gr.pinned, ...gr.folders.flatMap((f) => f.rows)] : [...m.waiting, ...m.pinned, ...active]}
            rows={rows}
            showOf={gr ? recentGroupedShow(gr, askOf) : dimShow}
            foundShow={gr ? foundGroupedShow(gr, askOf) : (_n, recent) => (recent ? { dim: true } : {})}
            lineOf={gr ? (n) => [askOf(n)?.line, askOf(n)?.name].filter(Boolean).join("\n") : undefined}
            folders={!gr}
            all={m.all}
            done={done}
          />
        )}
      </div>
      <Docked m={m} how={how} done={done} now={now} sec={sec} lead={view === "projects" ? null : <>{yoursSec}{tasksSec}</>} />
      <NavFoot spent={m.spent} onDone={onDone} />
      {menu}
    </div>
  );
}

/** A row in Recent: dimmed, otherwise as any (opens, pins, reviews). */
const dimShow = (): RowShow => ({ dim: true });

/** A row in Recent's pane, grouped: under its folder's name, so its name alone (as in its folder), its ask's mark and line, dimmed. */
function recentGroupedShow(gr: Grouped, askOf: (n: NavSession) => RowAsk | undefined) {
  const needs = new Set(gr.needs.map((n) => n.key));
  return (n: NavSession): RowShow => {
    const a = askOf(n);
    return { label: "short", mark: a?.mark, line: a?.line, name: a?.name, meta: a?.meta ?? (needs.has(n.key) ? "needs you" : undefined), brief: needs.has(n.key), dim: true };
  };
}

/** A row the grouped bar's search found: its whole name (no folder's header above it), its ask's mark, line and word; a recent one dimmed. */
function foundGroupedShow(gr: Grouped, askOf: (n: NavSession) => RowAsk | undefined) {
  const needs = new Set(gr.needs.map((n) => n.key));
  return (n: NavSession, recent: boolean): RowShow => {
    const a = askOf(n);
    return { mark: a?.mark, line: a?.line, name: a?.name, meta: a?.meta ?? (needs.has(n.key) ? "needs you" : undefined), dim: recent };
  };
}

/** Active's sort, in its heading: a quiet word, last seen or last activity; a click picks the other (tiers.ts, kept in this browser). */
function SortBtn({ sort }: { sort: "seen" | "activity" }) {
  const seen = sort === "seen";
  return (
    <button
      type="button"
      className="navSort"
      onClick={() => setActiveSort(seen ? "activity" : "seen")}
      title={seen ? "Sorted by when you last looked at each. Click: by when each last did something." : "Sorted by when each last did something. Click: by when you last looked at each."}
      aria-label={seen ? "Active sorted by last seen; sort by last activity" : "Active sorted by last activity; sort by last seen"}
    >
      {seen ? "last seen" : "last activity"}
    </button>
  );
}

/**
 * Recent (docs/product.md principle 12, "Pinned, active, recent": "No
 * fold, pane and search"): not a fold but a pane, the lower part of the
 * session area (what is above it takes 60% of it at most and scrolls, so
 * Recent always shows rows), its heading and search staying while its rows
 * scroll. Grouped, each folder's recent rows are under the folder's name.
 * Its search is a search over the bar's rows: while a query is typed the
 * pane lists every row on the bar it finds (Waiting on you, Pinned and
 * Active ones first, as they show there, then Recent's, dimmed), by title
 * or line, case aside, and by folder too with grouping off; Escape clears
 * it. It ends with All sessions · N.
 */
function RecentPane({ groups, bar, rows, showOf, foundShow, lineOf, folders, all, done }: {
  groups: { key: string; label?: string; title?: string; rows: NavSession[] }[];
  bar: NavSession[]; // every row above Recent's, in the bar's order: the search's first
  rows: (ns: NavSession[], showOf?: (n: NavSession) => RowShow) => ReactNode;
  showOf: (n: NavSession) => RowShow;
  foundShow: (n: NavSession, recent: boolean) => RowShow; // a row the search found
  lineOf?: (n: NavSession) => string; // the line and name a row shows beyond its own (the ask layer's), for the search
  folders: boolean; // the search finds a folder's name too (grouping off)
  all: number;
  done: (f: () => void) => () => void;
}) {
  const [q, setQ] = useState("");
  const body = useRef<HTMLDivElement>(null);
  useMoreBelow(body);
  const mine = groups.flatMap((g) => g.rows);
  const total = mine.length;
  const recentKeys = new Set(mine.map((n) => n.key));
  const found = q.trim() ? uniq([...bar.filter((n) => !recentKeys.has(n.key)), ...mine]).filter((n) => barMatch(n, q, lineOf?.(n), folders)) : [];
  const shown = q.trim() ? found.length : total;
  const clear = () => setQ("");
  return (
    <section className="navRecent" aria-labelledby="navSec-recent" data-sec="recent">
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
              aria-label={folders ? "Search the side bar: title, line or folder" : "Search the side bar: title or line"}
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
            {found.length > 0 && rows(found, (n) => foundShow(n, recentKeys.has(n.key)))}
            {found.length === 0 && <p className="navNone">None match.</p>}
          </>
        ) : (
          groups.map((g) => (
            <Fragment key={g.key}>
              {g.label && (
                <p className="navPaneFolder" title={g.title}>
                  {g.label}
                </p>
              )}
              {g.rows.length > 0 && rows(g.rows, showOf)}
            </Fragment>
          ))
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

type Sec = (id: SectionId, name: string, count: number, body: ReactNode, act?: ReactNode, cls?: string, extra?: ReactNode) => ReactNode;

/**
 * A section: its heading folds it (the chevron turns), its actions show on
 * hover, its count at the right (none at 0). A quiet control (extra, Active's
 * sort) sits after its name, "Active · last seen", apart from the count and
 * the actions.
 */
function Section({ id, name, count, open, act, cls, extra, children }: { id: SectionId; name: string; count: number; open: boolean; act?: ReactNode; cls: string; extra?: ReactNode; children: ReactNode }) {
  return (
    <section className={"navSec" + (open ? " open" : "") + cls} aria-labelledby={"navSec-" + id} data-sec={id}>
      <div className={"navSecHead" + (extra ? " hasExtra" : "")}>
        <button className="navSecBtn" aria-expanded={open} aria-controls={"navSecBody-" + id} onClick={() => toggle(id)}>
          <IconChevron />
          <span id={"navSec-" + id}>{name}</span>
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
        {count > 0 && (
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

/**
 * The sessions grouped by what was asked (grouping.ts on; grouped.ts;
 * docs/product.md principle 12, "Grouping labels, it does not move"):
 * Needs you (Your asks and Tasks are docked, below the line), Pinned, then
 * Active, a section as the flat bar's (its sort after its name), a group
 * per folder under its header, its active rows (a folder with none is
 * drawn only when pinned; its recent rows are in Recent's pane, under its
 * name). A row needing the person is in
 * Needs you with its line and act, and in its folder as its name alone;
 * a state change changes its mark, never its place. The ask layer's parts
 * (askOf, the acts, the queue's own rows) are each held by askSafe or
 * AskLayer: without them every session is still a plain row in its folder.
 */
function GroupedSessions({ gr, rows, sec, askOf, queue, asksPins, hand, how, done, all, sort, plus }: {
  gr: Grouped;
  rows: (ns: NavSession[], showOf?: (n: NavSession) => RowShow, repeat?: boolean) => ReactNode;
  sec: Sec;
  askOf: (n: NavSession) => RowAsk | undefined;
  queue: QueueItem[];
  asksPins: Pin[];
  hand: { item?: string };
  how: How;
  done: (f: () => void) => () => void;
  all: number;
  sort: ReactNode;
  plus: ReactNode;
}) {
  const folds = useFolds();
  const needs = new Set(gr.needs.map((n) => n.key));
  // Its act, primary on the right of its line: the proposal's tab (or its question's), else the queue on it.
  const act = (n: NavSession, a: RowAsk | undefined) =>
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
  const base = (n: NavSession, a: RowAsk | undefined): RowShow => {
    const need = needs.has(n.key);
    return { mark: a?.mark, line: a?.line, name: a?.name, meta: a?.meta ?? (need ? "needs you" : undefined), brief: need };
  };
  const needsShow = (n: NavSession): RowShow => {
    const a = askOf(n);
    return { label: "dot", mark: a?.mark, line: a?.line, name: a?.name, act: act(n, a) };
  };
  const folderShow = (n: NavSession): RowShow => ({ ...base(n, askOf(n)), label: "short" });
  const shownFolders = gr.folders.filter((f) => f.pinned || f.rows.length > 0);
  const plainShow = (n: NavSession): RowShow => base(n, askOf(n));
  // The queue's items whose session has no row in Needs you: their own rows, as Waiting on you's.
  const rest = askSafe("side bar: Needs you", () => queue.filter((it) => it.kind !== "ask" || !needs.has(sessionKey(it.a.host, it.a.agent, it.a.sessionId))), []);
  const count = gr.needs.length + rest.length;
  return (
    <>
      {sec(
        "needs",
        "Needs you",
        count,
        count > 0 ? (
          <>
            {gr.needs.length > 0 && rows(gr.needs, needsShow, true)}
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
          </>
        ) : null,
        undefined,
        count > 0 ? " wait" : "",
      )}
      {gr.pinned.length > 0 && sec("pinned", "Pinned", gr.pinned.length, rows(gr.pinned, plainShow))}
      {/* Active: the folders, under a heading as the flat bar's, its sort after its name; a folder's + starts a session in it. */}
      {sec(
        "active",
        "Active",
        shownFolders.reduce((t, f) => t + f.rows.length, 0),
        all === 0 ? (
          <p className="navNone">No sessions yet. Start one with +, or with an agent under Hosts.</p>
        ) : (
          shownFolders.map((f) => (
            <FolderGroupView key={f.id} f={f} open={isOpen(folds, f.id)} how={how} done={done}>
              {rows(f.rows, folderShow)}
            </FolderGroupView>
          ))
        ),
        plus,
        "",
        sort,
      )}
    </>
  );
}

/**
 * A folder's group: its header a context header, flush left, set apart by
 * weight and space, with no chevron; a click folds it (fold.ts, kept), and
 * nothing folds or opens it by itself. Its rows (its active ones) sit at
 * the header's edge.
 * Pin keeps the folder first (pinned.ts, on the gateway); + starts a
 * session there.
 */
function FolderGroupView({ f, open, how, done, children }: { f: FolderGroup; open: boolean; how: How; done: (fn: () => void) => () => void; children: ReactNode }) {
  usePinned(FOLDER_PINS); // the pin follows the list
  const key = folderPinKey(f.host, f.cwd);
  const pinned = isPinned(FOLDER_PINS, key);
  const agent = (f.rows[0] ?? f.recent[0])?.s.agent;
  const start = done(() => {
    const a = agent || defaultAgentOf(store.hostInfo(f.host))?.name || "";
    store.rememberCwd(f.host, a, f.cwd);
    void store.startSession(f.host, a, f.cwd, how);
  });
  const hid = "navGroup-" + f.id;
  return (
    <section className={"navGroup" + (open ? " open" : "")} aria-labelledby={hid} data-folder={key}>
      <div className="navGroupHead">
        <button className="navGroupBtn" id={hid} aria-expanded={open} onClick={() => toggle(f.id)} title={`${f.cwd} @ ${f.host}: ${open ? "fold" : "unfold"}`}>
          {f.label}
        </button>
        <span className={"navSecAct" + (pinned ? " pinned" : "")}>
          <button className={"navIconBtn navPin" + (pinned ? " on" : "")} aria-label={pinned ? `Unpin ${f.label}` : `Pin ${f.label}`} aria-pressed={pinned} title={pinned ? "Unpin: back in name order" : "Pin: this folder first"} onClick={() => void togglePin({ section: FOLDER_PINS, key, host: f.host, title: f.label })}>
            <PinIcon on={pinned} />
          </button>
          <button className="navIconBtn" aria-label={`New session in ${f.label}`} title={`New session in ${f.cwd} @ ${f.host}`} onClick={start}>
            <IconPlus />
          </button>
        </span>
      </div>
      {open && f.rows.length > 0 && children}
    </section>
  );
}

/** The bottom, under the line that drags: Your asks and Tasks (lead; Carl 2026-12-26: above, they pushed Active out of view on the phone), Scheduled, Background (background/Background.tsx), Windows (each when it has any) and Hosts. */
function Docked({ m, how, done, now, sec, lead }: { m: ReturnType<typeof navModel>; how: How; done: (f: () => void) => () => void; now: number; sec: Sec; lead: ReactNode }) {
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
        {lead}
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

/** A plan: its folder and its goal's first words, its progress, and its open asks in the wait colour. */
/**
 * What the person is in, for the side bar to mark (Carl 2026-12-17: the
 * item in hand is highlighted): the focused window's queue item or ask in
 * full (its queue key), or its plan. A session's row is marked by its
 * window (nav/model.ts current).
 */
export function inHand(st: Pick<store.State, "layout" | "wins">): { item?: string; plan?: string } {
  const id = focusedOf(st.layout);
  const w = id ? st.wins[id] : undefined;
  if (w?.kind !== "plans" || typeof w.view !== "object") return {};
  const v = w.view;
  if ("queue" in v) return v.queue ? { item: v.queue } : {};
  if ("ask" in v) return { item: v.host + "\n" + v.ask };
  if ("yours" in v || "yourAsk" in v) return {};
  return { plan: v.host + "\n" + v.session };
}

function PlanRow({ p, on, onOpen }: { p: Plan; on?: boolean; onOpen: () => void }) {
  const n = planName(p);
  const run = runText(p);
  const tip = [p.goal, `${p.closed} of ${p.total} steps`, run, p.waitingOn && `waiting on ${p.waitingOn}`, spendText(p), p.asks ? asksText(p.asks) + " waiting on you" : "", p.host].filter(Boolean).join(" · ");
  return (
    <li>
      <button className={"navB navPlan" + (on ? " on" : "")} onClick={onOpen} title={tip} aria-current={on ? "true" : undefined}>
        <span className="navT">
          <span className="navFolder">{n.folder}</span>
          {n.short && " " + n.short}
        </span>
        <span className="navM">
          {progressText(p)}
          {run && " · " + run}
          {p.waitingOn && " · waiting on " + shortGoal(p.waitingOn)}
          {p.asks > 0 && <span className="navAsks"> · {asksText(p.asks)}</span>}
        </span>
      </button>
    </li>
  );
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
