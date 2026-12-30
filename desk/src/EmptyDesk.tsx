// The empty desk: what a desk with no window open shows, centered (Carl
// 2026-12-10: "empty desktop options should be centered and beautiful").
// The sessions closed but still running come first, to pick up again; then
// a new session per agent; then files, a terminal, a browser and the hosts
// list; then the keys that reach everything else. The phone shows it too
// (phone/Phone.tsx), in one column.

import { useEffect, useState } from "react";
import { openBrowser } from "./browser/open";
import { basename, openFiles, roots } from "./editor/open";
import { setFinder } from "./editor/state";
import { pickFolder } from "./FolderPicker";
import { agentsOf, inSetup, modelSetupAction, splitLabel, tilde } from "./hosts";
import { DundSetup, NoAgents } from "./agents/Agents";
import { previousOf, useLogged } from "./recent";
import { PreviousList, SessionList } from "./SessionList";
import { closedRows } from "./sessions";
import * as store from "./store";
import { needsText } from "./asks/model";
import { usePlans } from "./plans/plans";
import { openCard } from "./plans/ChatAsks";
import { queueOf } from "./plans/waitqueue";
import { openTerminal } from "./term/open";
import * as relayApp from "./relay/app";
import { AddFirstHost } from "./tiles/HostWindow";

const mac = typeof navigator !== "undefined" && navigator.platform.startsWith("Mac");

/** An agent's label without its build: "dun v0.26.0-rc.2-285" is "dun". */
export const nameOf = (what: string) => what.replace(/\s+(unstable\s+)?v\d\S*.*$/, "") || what;
/** The build in an agent's label, "v0.26.0-rc.2-285" (with "unstable" when it says so), or "". */
export const buildOf = (what: string) => /\s((?:unstable\s+)?v\d\S*.*)$/.exec(what)?.[1] ?? "";

export function EmptyDesk() {
  const st = store.useStore((s) => s);
  const closed = closedRows(st);
  // The hosts' earlier sessions, newest first: a few, the session list has them all.
  const logged = useLogged(st);
  const previous = Object.values(logged)
    .flatMap((ls) => previousOf(ls, st.sessions))
    .sort((a, b) => Date.parse(b.updated) - Date.parse(a.updated))
    .slice(0, closed.length ? 3 : 5);
  const self = store.hostInfo(st.host, st);
  // A files window needs a session directory (the gateway serves no other):
  // a session's own on this host, else any the gateway has.
  const [gwRoots, setGwRoots] = useState<string[]>([]);
  useEffect(() => {
    let live = true; // an answer after the desk closed sets nothing
    roots(st.host).then(
      (r) => live && setGwRoots(r),
      () => live && setGwRoots([]),
    );
    return () => void (live = false);
  }, [st.host]);
  const filesRoot = Object.values(st.sessions).find((s) => s.workspace === st.host)?.cwd ?? gwRoots[0];
  // Every agent on every host, each host's default first (this host's first).
  const agents = st.hosts.flatMap((h) =>
    h.reachable
      ? agentsOf(h).map((a) => {
          const [what, where] = splitLabel(a);
          return { host: h.name, agent: a.name, what, where, isDefault: !!a.default, cwd: store.lastCwd(h.name, a.name) || h.home || "" };
        })
      : [],
  );
  // Hosts with none, which may get dun.
  const bare = st.hosts.filter((h) => h.reachable && agentsOf(h).length === 0 && h.agentSetup && !inSetup(h));
  // Hosts in setup mode: no dund, so nothing but their setup row (setup.go).
  const setup = st.hosts.filter((h) => h.reachable && inSetup(h));
  const hostless = !!relayApp.useHostless((s) => s.sys);
  const hostCount = st.hosts.length;
  // A dun with no model: nothing works on its host until it has one, so it is said first.
  const needModel = st.hosts.filter((h) => h.reachable && agentsOf(h)[0] && modelSetupAction(agentsOf(h)[0]));
  const how = st.phone ? "tab" : "new";
  const pl = usePlans({ hosts: st.hosts });
  const waiting = pl.asks.length;
  const first = waiting > 0 ? queueOf(pl.asks, pl.askSteps, [], [], pl.answered)[0] : undefined; // Waiting on you's first

  return (
    <div className="ed">
      <div className="edCol">
        <div className="edHead">
          <Mark />
          <h1>{waiting > 0 ? needsText(waiting) : "Nothing open"}</h1>
          <p>{closed.length || previous.length ? "Pick up where you left off, or start something new." : "Start a session with an agent, or open a tool."}</p>
          {/* What waits is the desk's own queue (principle 12: no Asks view to switch to) */}
          {waiting > 0 && (
            <p>
              {/* Its card in the chat that asked, expanded (ChatAsks.tsx openCard); the one-at-a-time walk is the switcher's. */}
              <button type="button" className="edAsks" onClick={() => first && openCard(first.key, how)}>
                Answer the first
              </button>
            </p>
          )}
        </div>

        {closed.length > 0 && (
          <section className="edSec" aria-label="Sessions to reopen">
            <h2>
              Still running <span className="edCount">{closed.length}</span>
            </h2>
            <SessionList rows={closed} how={how} />
          </section>
        )}

        {previous.length > 0 && (
          <section className="edSec" aria-label="Previous sessions">
            <h2>Previous sessions</h2>
            <PreviousList rows={previous} how={how} />
          </section>
        )}

        <section className="edSec" aria-label="New session">
          <h2>New session</h2>
          {needModel.map((h) => (
            <p className="edNote" key={h.name} role="note">
              dun on {h.name} has no model yet: nothing it starts can work until it has one.{" "}
              <button className="primary" onClick={() => (h.self && !hostless ? store.openNewHost(how) : store.openHostWin(h.name, how))}>
                Set up a model
              </button>
            </p>
          ))}
          {setup.map((h) => (
            <DundSetup key={h.name} h={h} />
          ))}
          {agents.length === 0 && setup.length > 0 && bare.length === 0 ? null : agents.length === 0 && hostless && hostCount === 0 ? (
            <AddFirstHost />
          ) : agents.length === 0 && bare.length > 0 ? (
            bare.map((h) => <NoAgents key={h.name} h={h} />)
          ) : agents.length === 0 ? (
            <p className="edNote muted">No agent answers yet. The host's window shows why{hostless ? "" : ", and where agents.json is"}.</p>
          ) : (
            <ul className="edAgents">
              {agents.map((a, i) => (
                <li key={a.host + "/" + a.agent}>
                  <button className="edAgent" onClick={() => pickFolder({ host: a.host, agent: a.agent, cwd: a.cwd, how })} aria-label={`New session: ${a.what}${a.where ? ` (${a.where})` : ""} @ ${a.host} in ${a.cwd}`}>
                    <span className="edAgentIcon" aria-hidden>
                      {a.what.slice(0, 1).toUpperCase()}
                    </span>
                    <span className="edAgentText">
                      {/* The agent and its host lead; its build is a quiet line under them (the
                          start screen's thing in focus is starting: docs/decisions.md "What opens"). */}
                      <span>
                        {nameOf(a.what)} <span className="muted">@ {a.host}</span>
                        {a.isDefault && st.hosts.length > 0 && agents.filter((x) => x.host === a.host).length > 1 && <span className="agDefault"> default</span>}
                      </span>
                      {(buildOf(a.what) || a.where) && <span className="muted small">{[buildOf(a.what), a.where].filter(Boolean).join(" · ")}</span>}
                      {/* The folder it starts in, when it is not the home the folder picker opens at anyway. */}
                      {(tilde(a.cwd, store.homeOf(a.host, st)) || "~") !== "~" && <span className="mono muted small">{tilde(a.cwd, store.homeOf(a.host, st))}</span>}
                    </span>
                    <span className={"edStart" + (i === 0 ? " first" : "")}>Start</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </section>

        <section className="edSec" aria-label="Open">
          <h2>Open</h2>
          <div className="edTools">
            <Tool icon={<IconFiles />} label="Files" sub={filesRoot ? basename(filesRoot) : "needs a session"} disabled={!filesRoot} onClick={() => filesRoot && openFiles(st.host, filesRoot)} />
            <Tool icon={<IconTerminal />} label="Terminal" sub={self?.home ? basename(self.home) : st.host} disabled={!self?.home} onClick={() => self?.home && openTerminal(st.host, self.home, how)} />
            <Tool icon={<IconBrowser />} label="Browser" sub={st.host} disabled={!self?.reachable} onClick={() => void openBrowser(st.host, how)} />
            <Tool icon={<IconHosts />} label="Hosts" sub={`${st.hosts.length} host${st.hosts.length === 1 ? "" : "s"}`} onClick={() => store.openHosts("tab")} />
          </div>
        </section>

        {!st.phone && (
          <div className="edKeys" aria-label="Keys">
            <button onClick={() => store.set({ switcher: true })}>
              <kbd>{mac ? "⌘ K" : "Alt X"}</kbd> switch to anything
            </button>
            <button onClick={() => setFinder(true)}>
              <kbd>{mac ? "⌘ P" : "Ctrl P"}</kbd> find a file
            </button>
            <span>
              <kbd>{mac ? "⌘ K ⌘ K" : "Alt X Alt X"}</kbd> keyboard mode
            </span>
          </div>
        )}
      </div>
    </div>
  );
}

function Tool({ icon, label, sub, onClick, disabled }: { icon: React.ReactNode; label: string; sub: string; onClick: () => void; disabled?: boolean }) {
  return (
    <button className="edTool" onClick={onClick} disabled={disabled}>
      <span className="edToolIcon">{icon}</span>
      <span className="edToolLabel">{label}</span>
      <span className="edToolSub mono">{sub}</span>
    </button>
  );
}

// ---- icons (24px, stroked, as the phone's)

const svg = { width: 22, height: 22, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 1.7, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

function Mark() {
  return (
    <svg className="edMark" width="44" height="44" viewBox="0 0 44 44" aria-hidden>
      <rect x="1" y="1" width="42" height="42" rx="11" fill="#1b2130" stroke="#2f3a52" />
      <rect x="10" y="11" width="11" height="22" rx="3" fill="none" stroke="#5b9cff" strokeWidth="2" />
      <rect x="24" y="11" width="10" height="9" rx="3" fill="none" stroke="#5b9cff" strokeWidth="2" opacity=".65" />
      <rect x="24" y="24" width="10" height="9" rx="3" fill="none" stroke="#5b9cff" strokeWidth="2" opacity=".4" />
    </svg>
  );
}

export function IconFiles() {
  return (
    <svg {...svg}>
      <path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />
    </svg>
  );
}

export function IconTerminal() {
  return (
    <svg {...svg}>
      <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
      <path d="m7.5 10 2.5 2-2.5 2M12.5 15h4" />
    </svg>
  );
}

export function IconBrowser() {
  return (
    <svg {...svg}>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M3.5 12h17M12 3.5c2.4 2.3 3.5 5.1 3.5 8.5s-1.1 6.2-3.5 8.5c-2.4-2.3-3.5-5.1-3.5-8.5s1.1-6.2 3.5-8.5z" />
    </svg>
  );
}

export function IconHosts() {
  return (
    <svg {...svg}>
      <rect x="4" y="4.5" width="16" height="6" rx="2" />
      <rect x="4" y="13.5" width="16" height="6" rx="2" />
      <path d="M7.5 7.5h.01M7.5 16.5h.01" />
    </svg>
  );
}

/** MCP servers & rules: a plug. */
export function IconPlug() {
  return (
    <svg {...svg}>
      <path d="M9 3.5v4M15 3.5v4M6.5 7.5h11v3a5.5 5.5 0 0 1-11 0zM12 16v4.5" />
    </svg>
  );
}
