// The side navigation (docs/dun-acp.md "The side navigation"; Carl
// 2026-12-11: "mobile drawer and desktop collapsible sidenav"): the desk's
// sessions, its other windows, and the hosts with their agents. One
// component in two places: the desktop's rail beside the tiles, expanded
// or collapsed to icons (Ctrl/Cmd+B), and the phone's drawer (Drawer.tsx),
// where every action also closes the drawer.

import { useState, type ReactNode } from "react";
import { openBrowser } from "../browser/open";
import { IconBrowser, IconFiles, IconHosts, IconPlug, IconTerminal } from "../EmptyDesk";
import { openMCP } from "../mcp/MCPPanel";
import { pickFolder } from "../FolderPicker";
import { tilde } from "../hosts";
import { IdentIcon, WinIdentIcon } from "../Ident";
import { identOf } from "../ident";
import { openPrevious, openSessionList } from "../SessionList";
import { sourceText, useLogged } from "../recent";
import { statusWord } from "../sessions";
import * as store from "../store";
import { openTerminal } from "../term/open";
import { useHostsRefresh } from "../tiles/HostsTile";
import { NoAgents } from "../agents/Agents";
import { navModel, newSessionTarget, runningElsewhere, sessionTip, type NavHost, type NavSession, type NavWin, type NavWinKind } from "./model";
import { menuProps, SessMenu, SessRow, useUi } from "./SessRows";
import "./nav.css";
import * as hostless from "../relay/app";
import { SystemNav } from "../relay/ui";
import { PathBadge } from "../relay/path";
import { HostStatusNote, useHostStatus } from "../relay/hoststatus";
import { UpdateBadge } from "../tiles/Updates";

type How = "tab" | "right" | "down";

const base = (p: string) => p.replace(/\/+$/, "").split("/").pop() || p || "/";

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
  const m = navModel(st, logged);
  const elsewhere = runningElsewhere(logged, st.sessions);
  const ui = useUi();
  const [showOlder, setShowOlder] = useState(false);
  const how: How = variant === "drawer" ? "tab" : "right";
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  const openSession = (n: NavSession) => done(() => store.reopenSession(n.key, how));
  const openWin = (w: NavWin) => done(() => store.focusWin(w.id));
  const menu = <SessMenu sessions={m.sessions} onOpen={(n) => openSession(n)()} />;
  if (collapsed)
    return (
      <>
        <Rail m={m} how={how} openSession={openSession} openWin={openWin} />
        {menu}
      </>
    );

  const home = (host: string) => store.homeOf(host, st);
  return (
    <div className="navBody">
      <section className="navSec" aria-labelledby="navSessions">
        <h2>
          <span id="navSessions">Sessions</span>
          {m.sessions.length > 0 && <span className="navCount">{m.sessions.length}</span>}
          <span className="grow" />
          {m.clearable.length > 0 && (
            <button
              className="navClear"
              aria-label={`Remove ${m.clearable.length} ended or idle session${m.clearable.length === 1 ? "" : "s"} from the list`}
              title="Remove the ended sessions and the closed idle ones from the list: they stay on their hosts, under Previous sessions"
              onClick={() => store.releaseSessions(m.clearable)}
            >
              Remove {m.clearable.length}
            </button>
          )}
          <button className="navIconBtn" aria-label="New session" title="New session" onClick={done(() => newSession(how))}>
            <IconPlus />
          </button>
        </h2>
        {m.sessions.length === 0 ? (
          <p className="navNone">No sessions yet. Start one with an agent below.</p>
        ) : (
          <ul className="navList">
            {m.listed.map((n) => (
              <SessRow key={n.key} n={n} home={home(n.s.host)} size={variant === "drawer" ? 24 : 18} onOpen={openSession(n)} ask={ui.ask} />
            ))}
            {m.older.length > 0 && (
              <li>
                <button className="navOlder" aria-expanded={showOlder} onClick={() => setShowOlder(!showOlder)} title="Closed sessions idle for over 3 days, and ended ones over a day old">
                  <span className="navOlderCaret" aria-hidden>
                    {showOlder ? "▾" : "▸"}
                  </span>
                  {m.older.length} older
                </button>
              </li>
            )}
            {showOlder && m.older.map((n) => <SessRow key={n.key} n={n} home={home(n.s.host)} size={variant === "drawer" ? 24 : 18} onOpen={openSession(n)} ask={ui.ask} />)}
          </ul>
        )}
        {elsewhere.length > 0 && (
          <>
            <h3 className="navSubHead">Running elsewhere</h3>
            <ul className="navList" aria-label="Sessions running elsewhere">
              {elsewhere.map((l) => {
                const tip = `${l.title || l.prompt || l.sessionId} · ${sourceText(l)} · ${l.agent} @ ${l.host}: open it here too`;
                return (
                  <li key={l.host + "/" + l.sessionId}>
                    <button className="navRow navSess closed" onClick={done(() => openPrevious(l, how))} aria-label={tip} title={tip}>
                      <span className="navSrc" aria-hidden>
                        {(l.source || "dun").slice(0, 1).toUpperCase()}
                      </span>
                      <span className="navText">
                        <span className="navLabel">{l.title || l.prompt || base(l.cwd)}</span>
                        <span className="navSub">
                          {sourceText(l)} · <span className="mono">{tilde(l.cwd, home(l.host)) || "~"}</span>
                        </span>
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </>
        )}
        <button className="navMore" onClick={done(openSessionList)}>
          Previous sessions…
        </button>
      </section>

      {m.windows.length > 0 && (
        <section className="navSec" aria-labelledby="navWindows">
          <h2>
            <span id="navWindows">Windows</span>
            <span className="navCount">{m.windows.length}</span>
          </h2>
          <ul className="navList">
            {m.windows.map((w) => {
              // Its folder under the title, unless the title already says it ("Terminal: ~").
              const sub = w.detail ? tilde(w.detail, w.win.kind === "hosts" || w.win.kind === "debug" ? "" : home(w.win.host)) : "";
              return (
                <li key={w.id}>
                  <button className={"navRow" + (w.current ? " on" : "")} onClick={openWin(w)} aria-current={w.current ? "true" : undefined} title={w.detail ? `${w.title} · ${w.detail}` : w.title}>
                    <span className="navKind">{kindIcon(w.kind)}</span>
                    <span className="navText">
                      <span className="navLabel">{w.title}</span>
                      {sub && !w.title.endsWith(sub) && <span className="navSub mono">{sub}</span>}
                    </span>
                    <WinIdentIcon win={w.win} size={14} />
                  </button>
                </li>
              );
            })}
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
  return (
    <div className={"navHost" + (up ? "" : " down")} aria-label={"Host " + h.name} role="group">
      <div className="navHostHead">
        <span className={"dot " + (up ? "up" : "disconnected")} aria-label={up ? "reachable" : "unreachable"} />
        <span className="navHostName" title={h.self ? `${h.name}: this gateway` : h.name}>
          {h.name}
        </span>
        {h.self && <span className="navHostSelf">this gateway</span>}
        <UpdateBadge h={h.info} onOpen={done} />
        {hostless.active() && h.reachable && <PathBadge label={h.name} onOpen={done} />}
        <span className="grow" />
        <button className="navIconBtn" disabled={!h.reachable || !h.home} aria-label={`Terminal on ${h.name}`} title={`Terminal on ${h.name}, in ${h.home || "its home"}`} onClick={done(() => openTerminal(h.name, h.home, how))}>
          <IconTerminal />
        </button>
        <button className="navIconBtn" disabled={!h.reachable} aria-label={`Browser on ${h.name}`} title={`Browser on ${h.name}: its localhost is ${h.name}'s`} onClick={done(() => void openBrowser(h.name, how))}>
          <IconBrowser />
        </button>
        <button className="navIconBtn" disabled={!h.reachable} aria-label={`MCP servers and rules on ${h.name}`} title={`MCP servers & rules on ${h.name}: for every agent's sessions`} onClick={done(() => openMCP({ host: h.name }))}>
          <IconPlug />
        </button>
      </div>
      {!h.self && <HostStatusNote name={h.name} onOpen={done} />}
      {!h.reachable && h.self && <p className="navHostErr">Unreachable{h.error ? `: ${h.error}` : ""}</p>}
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
                <span className="navAgentIcon" aria-hidden>
                  {a.what.slice(0, 1).toUpperCase()}
                </span>
                <span className="navText">
                  <span className="navLabel">{a.what}</span>
                  <span className="navSub">
                    {a.where ? `${a.where} · ` : ""}
                    {a.state}
                  </span>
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
      {m.sessions.length > 0 && <span className="railSep" />}
      {m.listed.map((n) => (
        <RailBtn
          key={n.key}
          className={"railSess " + n.status + (n.current ? " on" : "") + (n.win ? "" : " closed")}
          style={{ "--ident": identColor(n.key) } as React.CSSProperties}
          {...tipProps(sessionTip(n, statusWord[n.status]))}
          {...menuProps(n.key)}
          aria-haspopup="menu"
          onClick={openSession(n)}
        >
          <IdentIcon skey={n.key} size={22} />
          {n.status === "working" && <span className="railBadge"><span className="navSpin" /></span>}
          {n.status === "waiting" && <span className="railBadge"><span className="navWait">!</span></span>}
          {n.status === "disconnected" && <span className="railBadge"><span className="dot disconnected" /></span>}
        </RailBtn>
      ))}
      <RailBtn className="railMore" {...tipProps("Previous sessions…")} onClick={openSessionList}>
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
          <span className="railBadge">
            <span className={"dot " + (h.reachable ? "up" : "disconnected")} />
          </span>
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
