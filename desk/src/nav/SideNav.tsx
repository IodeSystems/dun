// The side navigation (docs/dun-acp.md "The side navigation"; Carl
// 2026-12-11: "mobile drawer and desktop collapsible sidenav"): the desk's
// sessions, its other windows, and the hosts with their agents. One
// component in two places: the desktop's rail beside the tiles, expanded
// or collapsed to icons (Ctrl/Cmd+B), and the phone's drawer (Drawer.tsx),
// where every action also closes the drawer.

import { useEffect, useState, type ReactNode } from "react";
import { openBrowser } from "../browser/open";
import { IconBrowser, IconFiles, IconHosts, IconPlug, IconTerminal } from "../EmptyDesk";
import { openMCP } from "../mcp/MCPPanel";
import { pickFolder } from "../FolderPicker";
import { IdentIcon } from "../Ident";
import { identOf } from "../ident";
import { openPrevious } from "../SessionList";
import { useLogged } from "../recent";
import { statusWord } from "../sessions";
import * as store from "../store";
import { openTerminal } from "../term/open";
import { useHostsRefresh } from "../tiles/HostsTile";
import { NoAgents } from "../agents/Agents";
import { navModel, newSessionTarget, sessionTip, type NavHost, type NavSession, type NavWin, type NavWinKind } from "./model";
import { menuProps, SessMenu, SessRow, StatusDot, useUi } from "./SessRows";
import { loadFavorites, useFavorites } from "./favorites";
import "./nav.css";
import * as hostless from "../relay/app";
import { SystemNav } from "../relay/ui";
import { PathBadge } from "../relay/path";
import { HostFixes, hostDownTip, HostStatusNote, useHostStatus } from "../relay/hoststatus";
import { UpdateBadge } from "../tiles/Updates";

type How = "new" | "tab" | "right" | "down";

export interface SideNavProps {
  /** rail: the desktop's, beside the tiles; drawer: the phone's. */
  variant: "rail" | "drawer";
  /** The desktop's icon rail, not the full list. */
  collapsed?: boolean;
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
function openNav(n: NavSession, how: How) {
  if (n.held) store.reopenSession(n.key, how);
  else if (n.l) openPrevious(n.l, how);
  else store.resumeSession(n.s.host, n.s.agent, n.s.id, n.s.cwd, how);
}

/** The switcher on sessions alone: every session, searched by name, last message and folder. */
export function openAll() {
  store.set({ switcher: true, switcherOnly: "sessions" });
}

/** Starts a new session as the rail's + does (model.ts newSessionTarget). */
function newSession(how: How) {
  const st = store.get();
  const t = newSessionTarget(st, store.lastCwd);
  if (t) pickFolder({ ...t, how });
  else store.set({ switcher: true }); // no agent answers: the switcher says why, and has the hosts window
}

export function SideNav({ variant, collapsed = false, onDone }: SideNavProps) {
  const st = store.useStore((s) => s);
  const [refresh, busy] = useHostsRefresh();
  const logged = useLogged(st);
  const favs = useFavorites();
  useEffect(() => void loadFavorites(), [logged]); // read again as the hosts' lists are (another device may have changed them)
  const m = navModel(st, logged, favs);
  const ui = useUi();
  const how: How = variant === "drawer" ? "tab" : "new";
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  const openSession = (n: NavSession) => done(() => openNav(n, how));
  const openWin = (w: NavWin) => done(() => store.focusWin(w.id));
  const all = [...m.favorites, ...m.needsYou, ...m.working, ...m.recent];
  const menu = <SessMenu sessions={[...all, ...m.sessions.filter((n) => !all.includes(n))]} onOpen={(n) => openSession(n)()} />;
  const groups = (
    [
      ["navFavorites", "Favorites", m.favorites],
      ["navNeeds", "Needs you", m.needsYou],
      ["navWorking", "Working", m.working],
      ["navRecent", "Recent", m.recent],
    ] as const
  ).filter(([, , rows]) => rows.length > 0);
  const plus = (
    <button className="navIconBtn" aria-label="New session" title="New session" onClick={done(() => newSession(how))}>
      <IconPlus />
    </button>
  );
  if (collapsed)
    return (
      <>
        <Rail m={m} how={how} openSession={openSession} openWin={openWin} />
        {menu}
      </>
    );

  return (
    <div className="navBody">
      {/* The sessions in groups (docs/dun-acp.md "The side navigation"; Carl
          2026-12-12: "100 sessions, 6 active, 3 favorite, 10 total recent"),
          by each one's state (session.ts sessionState): Favorites, Needs you,
          Working, Recent, each shown when it has any; the rest in the
          switcher, behind All sessions (N)…. */}
      {groups.length === 0 && (
        <section className="navSec" aria-labelledby="navSessions">
          <h2>
            <span id="navSessions">Sessions</span>
            <span className="grow" />
            {plus}
          </h2>
          <p className="navNone">No sessions yet. Start one with an agent below.</p>
        </section>
      )}
      {groups.map(([id, name, rows], i) => (
        <section key={id} className="navSec" aria-labelledby={id}>
          <h2>
            <span id={id}>{name}</span>
            <span className="grow" />
            {i === 0 && plus}
          </h2>
          <ul className="navList">
            {rows.map((n) => (
              <SessRow key={n.key} n={n} onOpen={openSession(n)} ask={ui.ask} />
            ))}
          </ul>
          {i === groups.length - 1 && (
            <button className="navMore" onClick={done(openAll)} title="Every session, the desk's and its hosts': the switcher, on sessions">
              {m.rest > 0 ? `All sessions (${m.rest})…` : "All sessions…"}
            </button>
          )}
        </section>
      ))}

      {m.windows.length > 0 && (
        <section className="navSec" aria-labelledby="navWindows">
          <h2>
            <span id="navWindows">Windows</span>
          </h2>
          <ul className="navList">
            {/* Its title says what it is ("Terminal: dun", "a.go"); its path is the tooltip. */}
            {m.windows.map((w) => (
              <li key={w.id}>
                <button className={"navRow" + (w.current ? " on" : "")} onClick={openWin(w)} aria-current={w.current ? "true" : undefined} title={w.detail ? `${w.title} · ${w.detail}` : w.title}>
                  <span className="navText">
                    <span className="navLabel">{w.title}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}

      <section className="navSec" aria-labelledby="navHosts">
        <h2>
          <span id="navHosts">Hosts</span>
          <span className="grow" />
          <button className="navIconBtn" aria-label="Check the hosts again" title="Check the hosts again" disabled={busy} onClick={refresh}>
            <IconRefresh />
          </button>
          <button className="navIconBtn" aria-label="Hosts & agents window" title="Hosts & agents: the full window" onClick={done(() => store.openHosts(how))}>
            <IconOpen />
          </button>
        </h2>
        {m.hosts.map((h) => (
          <HostBlock key={h.name} h={h} how={how} done={done} />
        ))}
        {hostless.active() && m.hosts.length === 0 && <p className="navNone">No hosts yet. Add one: the app shows the line to run on it.</p>}
        {hostless.active() && <SystemNav done={done} />}
      </section>
      {menu}
    </div>
  );
}

function HostBlock({ h, how, done }: { h: NavHost; how: How; done: (f: () => void) => () => void }) {
  // The tunnel's state is newer than the last /hosts probe.
  const st = useHostStatus(h.name);
  const up = h.reachable && !st?.down;
  // A down host is its name, "offline" and the red ring; why is its
  // tooltip, and its fixes take the ring's place on hover or focus.
  const tip = up ? (h.self ? `${h.name}: this gateway` : h.name) : hostDownTip(h.name, st, h.error);
  return (
    <div className={"navHost" + (up ? "" : " down")} aria-label={"Host " + h.name} role="group">
      {/* Its name flush with the heading; at the right edge a red ring only
          when it is down (a reachable one is the usual case), which its
          Terminal, Browser and MCP buttons (a down one's fixes) replace on
          hover or focus. */}
      <div className="navHostHead" title={tip}>
        <span className="navHostName">{h.name}</span>
        {!up && <span className="navOffline">offline</span>}
        <UpdateBadge h={h.info} onOpen={done} />
        {hostless.active() && h.reachable && <PathBadge label={h.name} onOpen={done} />}
        <span className="grow" />
        <span className="navEnd">
          {up ? <span className="srOnly">reachable</span> : <span className="navDot disconnected" role="img" aria-label={tip} />}
        </span>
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
                className="navRow navAgent"
                onClick={done(() => pickFolder({ host: h.name, agent: a.name, cwd: store.lastCwd(h.name, a.name) || h.home, how }))}
                aria-label={`New session with ${a.what}${a.where ? ` (${a.where})` : ""} @ ${h.name}`}
                title={`New session with ${a.what}${a.where ? ` · ${a.where}` : ""} @ ${h.name} (${a.state}${a.default ? ", the default" : ""})`}
              >
                <span className="navText">
                  <span className="navLabel">{a.what}</span>
                </span>
                <span className="navNew">New session</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// ---- the collapsed rail

function Rail({ m, how, openSession, openWin }: { m: ReturnType<typeof navModel>; how: How; openSession: (n: NavSession) => () => void; openWin: (w: NavWin) => () => void }) {
  const [tip, setTip] = useState<{ text: string; x: number; y: number } | null>(null);
  const tipProps = (text: string) => {
    const show = (e: React.SyntheticEvent<HTMLElement>) => {
      const r = e.currentTarget.getBoundingClientRect();
      setTip({ text, x: r.right + 10, y: r.top + r.height / 2 });
    };
    return { "aria-label": text, onPointerEnter: show, onFocus: show, onPointerLeave: () => setTip(null), onBlur: () => setTip(null) };
  };
  const expand = () => store.set({ sidenav: true });
  return (
    <div className="rail">
      <RailBtn className="railNew" {...tipProps("New session")} onClick={() => newSession(how)}>
        <IconPlus />
      </RailBtn>
      {m.rail.length > 0 && <span className="railSep" />}
      {m.rail.map((n) => (
        <RailBtn
          key={n.key}
          className={"railSess " + n.status + (n.current ? " on" : "") + (n.win ? "" : " closed") + (n.running ? "" : " gone")}
          style={{ "--ident": identColor(n.key) } as React.CSSProperties}
          {...tipProps(sessionTip(n, statusWord[n.status]))}
          {...menuProps(n.key)}
          aria-haspopup="menu"
          onClick={openSession(n)}
        >
          <IdentIcon skey={n.key} size={22} />
          {(n.status === "working" || n.status === "waiting" || n.status === "disconnected" || n.state === "plan-finished") && (
            <span className="railBadge">
              <StatusDot status={n.status} done={n.state === "plan-finished"} />
            </span>
          )}
        </RailBtn>
      ))}
      <RailBtn className="railMore" {...tipProps(m.rest > 0 ? `All sessions (${m.rest})…` : "All sessions…")} onClick={openAll}>
        <IconHistory />
      </RailBtn>
      {m.windows.length > 0 && <span className="railSep" />}
      {m.windows.map((w) => (
        <RailBtn key={w.id} className={w.current ? "on" : ""} {...tipProps(w.detail ? `${w.title} · ${w.detail}` : w.title)} onClick={openWin(w)}>
          {kindIcon(w.kind)}
        </RailBtn>
      ))}
      <span className="grow" />
      {m.hosts.map((h) => (
        <RailBtn key={h.name} className={"railHost" + (h.reachable ? "" : " down")} {...tipProps(`${h.name}: ${h.reachable ? `${h.agents.length} agent${h.agents.length === 1 ? "" : "s"}` : "unreachable"}${h.self ? " · this gateway" : ""}`)} onClick={expand}>
          <IconHosts />
          {!h.reachable && (
            <span className="railBadge">
              <StatusDot status="disconnected" />
            </span>
          )}
        </RailBtn>
      ))}
      {tip && (
        <div className="navTip" role="tooltip" style={{ left: tip.x, top: tip.y }}>
          {tip.text}
        </div>
      )}
    </div>
  );
}

function RailBtn({ className = "", children, ...rest }: { className?: string; children: ReactNode } & React.ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button className={"railBtn " + className} {...rest}>
      {children}
    </button>
  );
}

// ---- icons

function identColor(key: string): string {
  return identOf(key).color;
}

function kindIcon(k: NavWinKind): ReactNode {
  switch (k) {
    case "terminal":
      return <IconTerminal />;
    case "browser":
    case "preview":
      return <IconBrowser />;
    case "hosts":
      return <IconHosts />;
    case "editor":
      return <IconFile />;
    default:
      return <IconFiles />;
  }
}

const svg = { width: 18, height: 18, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 1.8, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

function IconPlus() {
  return (
    <svg {...svg}>
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

function IconRefresh() {
  return (
    <svg {...svg}>
      <path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3M19.5 4.5v4h-4" />
    </svg>
  );
}

function IconOpen() {
  return (
    <svg {...svg}>
      <rect x="4" y="4.5" width="16" height="15" rx="2.5" />
      <path d="M4 9h16" />
    </svg>
  );
}

function IconHistory() {
  return (
    <svg {...svg}>
      <path d="M4.5 12a7.5 7.5 0 1 0 2.2-5.3M4.5 4.5v4h4" />
      <path d="M12 8.5V12l2.5 1.5" />
    </svg>
  );
}

function IconFile() {
  return (
    <svg {...svg}>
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

export function IconMenu() {
  return (
    <svg {...svg} width={22} height={22} strokeWidth={2}>
      <path d="M4 7h16M4 12h16M4 17h16" />
    </svg>
  );
}
