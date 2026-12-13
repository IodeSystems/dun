// The side bar's Projects mode (nav/modes.tsx; docs/dun-acp.md "Projects
// (as built)"): the projects across the hosts, host → its projects → their
// subprojects, nested as their folders are. Each row: title, status mark,
// its live sessions. A click selects it and shows its prompt, its sessions,
// New subproject (from a prompt) and New session here, and Done (which runs
// its teardown, if its project has one). Done ones sit collapsed under
// "Done (n)".

import { useMemo, useState } from "react";
import { pickFolder } from "../FolderPicker";
import { defaultAgentOf, sessionKey, tilde } from "../hosts";
import { IdentIcon } from "../Ident";
import { ago, previousOf, sourceText, useLogged, type Logged } from "../recent";
import { status } from "../session";
import { openPrevious } from "../SessionList";
import * as store from "../store";
import type { SideNavProps } from "../nav/SideNav";
import { projectAction, unmarkProject, useProjects, type HostProjects, type ProjectNode } from "./api";
import { nodeMark, rows, sessionsByNode, type SessRef, type SessState } from "./model";
import { openNewSubproject } from "./NewSubproject";

type How = "new" | "tab" | "right" | "down";

const deskState = (st: ReturnType<typeof status>): SessState => (st === "disconnected" || st === "detached" ? "idle" : st);

/** The sessions the desk knows of on each host: those it holds, and those the host lists (recent.ts). */
function sessionRefs(st: store.State, logged: Record<string, Logged[]>): SessRef[] {
  const out: SessRef[] = [];
  for (const [key, s] of Object.entries(st.sessions))
    out.push({ host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, title: s.title?.trim() || "", state: deskState(status(s)), key });
  for (const rowsOf of Object.values(logged))
    for (const l of previousOf(rowsOf, st.sessions))
      out.push({
        host: l.host,
        agent: l.agent,
        sessionId: l.sessionId,
        cwd: l.cwd,
        title: l.title || l.prompt || "",
        state: l.live || l.status === "live" ? (l.state === "busy" ? "working" : "idle") : l.status === "idle" ? "idle" : "ended",
        source: l.dund || l.listed ? sourceText(l) : undefined,
        updated: Date.parse(l.updated) || 0,
        logged: l,
      } as SessRef & { logged: Logged });
  return out;
}

export function ProjectsView({ variant, onDone }: SideNavProps) {
  const st = store.useStore((s) => s);
  const how: How = variant === "drawer" ? "tab" : "new";
  const hosts = st.hosts.filter((h) => h.reachable).map((h) => h.name);
  const projects = useProjects(hosts);
  const logged = useLogged(st);
  const refs = useMemo(() => sessionRefs(st, logged), [st, logged]);
  const [sel, setSel] = useState<string | null>(null); // host + "\n" + path
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const [openDone, setOpenDone] = useState<Set<string>>(new Set());
  const done = (f: () => void) => () => {
    f();
    onDone?.();
  };
  const toggle = (set: Set<string>, k: string) => {
    const n = new Set(set);
    if (!n.delete(k)) n.add(k);
    return n;
  };
  const add = (host: string) => pickFolder({ host, cwd: store.homeOf(host), how, mark: true });
  const several = st.hosts.length > 1;

  return (
    <div className="navBody projBody">
      <section className="navSec" aria-labelledby="navProjects">
        <h2>
          <span id="navProjects">Projects</span>
          <span className="grow" />
          {!several && hosts[0] && (
            <button className="navIconBtn" aria-label="Add project…" title="Add project…: mark a folder as a project" onClick={() => add(hosts[0])}>
              <IconPlus />
            </button>
          )}
        </h2>
        {hosts.length === 0 && <p className="navNone">No host answers. The Main side bar lists the hosts.</p>}
        {hosts.map((h) => (
          <HostTree
            key={h}
            host={h}
            p={projects[h]}
            several={several}
            refs={refs}
            sel={sel}
            setSel={setSel}
            collapsed={collapsed}
            toggleCollapsed={(k) => setCollapsed((c) => toggle(c, k))}
            openDone={openDone}
            toggleDone={(k) => setOpenDone((c) => toggle(c, k))}
            how={how}
            done={done}
            onAdd={() => add(h)}
          />
        ))}
      </section>
    </div>
  );
}

interface TreeProps {
  host: string;
  p: HostProjects | undefined;
  several: boolean;
  refs: SessRef[];
  sel: string | null;
  setSel: (s: string | null) => void;
  collapsed: Set<string>;
  toggleCollapsed: (k: string) => void;
  openDone: Set<string>;
  toggleDone: (k: string) => void;
  how: How;
  done: (f: () => void) => () => void;
  onAdd: () => void;
}

function HostTree({ host, p, several, refs, sel, setSel, collapsed, toggleCollapsed, openDone, toggleDone, how, done, onAdd }: TreeProps) {
  const home = p?.home || store.homeOf(host);
  const nodes = p?.projects ?? [];
  const bySess = useMemo(() => sessionsByNode(nodes, host, refs), [nodes, host, refs]);
  const list = rows(nodes, new Set([...openDone].filter((k) => k.startsWith(host + "\n")).map((k) => k.slice(host.length + 1))), new Set([...collapsed].filter((k) => k.startsWith(host + "\n")).map((k) => k.slice(host.length + 1))));
  return (
    <div className="projHost" role="group" aria-label={"Projects on " + host}>
      {several && (
        <div className="navHostHead">
          <span className="dot up" aria-hidden />
          <span className="navHostName">{host}</span>
          <span className="grow" />
          <button className="navIconBtn" aria-label={`Add project on ${host}…`} title={`Add project on ${host}…`} onClick={onAdd}>
            <IconPlus />
          </button>
        </div>
      )}
      {!p && <p className="navNone">Reading…</p>}
      {p?.error && <p className="navHostErr">{p.error}</p>}
      {p && !p.error && nodes.length === 0 && (
        <div className="projEmpty">
          <p>No projects{several ? ` on ${host}` : ""} yet. A project is a folder; its subprojects are folders made from a prompt, each with its own sessions.</p>
          <button className="primary" onClick={onAdd}>
            Add project…
          </button>
        </div>
      )}
      <ul className="navList projTree" role="tree">
        {list.map((r) => {
          if (r.kind === "done") {
            const k = host + "\n" + r.parent;
            return (
              <li key={"done:" + r.parent} role="none">
                <button className="projDoneRow" style={{ paddingLeft: 10 + r.depth * 14 }} aria-expanded={r.open} onClick={() => toggleDone(k)}>
                  <span className={"projChev" + (r.open ? " open" : "")} aria-hidden>
                    ›
                  </span>
                  Done ({r.count})
                </button>
              </li>
            );
          }
          const n = r.n;
          const k = host + "\n" + n.path;
          const ss = bySess.get(n.path) ?? [];
          const m = nodeMark(n, ss);
          const on = sel === k;
          const kids = (n.children?.length ?? 0) > 0;
          const open = !collapsed.has(k);
          return (
            <li key={n.path} role="treeitem" aria-selected={on} aria-expanded={kids ? open : undefined}>
              <div className={"projRow " + m.mark + (on ? " on" : "") + (n.missing ? " missing" : "")} style={{ paddingLeft: 4 + r.depth * 14 }}>
                <button className="projTwisty" aria-label={open ? "Collapse" : "Expand"} tabIndex={-1} disabled={!kids} onClick={() => toggleCollapsed(k)}>
                  {kids && (
                    <span className={"projChev" + (open ? " open" : "")} aria-hidden>
                      ›
                    </span>
                  )}
                </button>
                <button className="projMain" onClick={() => setSel(on ? null : k)} title={`${n.title} · ${n.path} · ${m.word}`}>
                  <span className="navText">
                    <span className="navLabel">{n.title}</span>
                    <span className="navSub">
                      {n.root ? <span className="mono">{tilde(n.path, home)}</span> : n.rel ? <span className="mono">{n.rel}</span> : m.word}
                      {m.total > 0 && ` · ${m.total} session${m.total === 1 ? "" : "s"}`}
                    </span>
                  </span>
                  <Mark mark={m.mark} live={m.live} />
                </button>
              </div>
              {on && <Detail host={host} n={n} home={home} sessions={ss} word={m.word} how={how} done={done} onDeselect={() => setSel(null)} />}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function Mark({ mark, live }: { mark: string; live: number }) {
  switch (mark) {
    case "working":
      return <span className="navSpin" role="img" aria-label={`${live} working`} />;
    case "finishing":
      return <span className="navSpin projFinishing" role="img" aria-label="finishing" />;
    case "waiting":
      return (
        <span className="navWait" role="img" aria-label="waiting on you">
          !
        </span>
      );
    case "stalled":
      return (
        <span className="projStalled" role="img" aria-label="teardown didn't finish">
          !
        </span>
      );
    case "done":
      return (
        <span className="projDoneMark" role="img" aria-label="done">
          ✓
        </span>
      );
    case "idle":
      return <span className="projIdle" role="img" aria-label="sessions idle" />;
    default:
      return null;
  }
}

function Detail({ host, n, home, sessions, word, how, done, onDeselect }: { host: string; n: ProjectNode; home: string; sessions: SessRef[]; word: string; how: How; done: (f: () => void) => () => void; onDeselect: () => void }) {
  const [busy, setBusy] = useState(false);
  const [all, setAll] = useState(false);
  const act = (a: "done" | "retry" | "force-done" | "reopen") => async () => {
    setBusy(true);
    try {
      await projectAction(host, n.path, a);
      if (a === "done" || a === "retry") store.toast(n.teardownFrom ? `Teardown sent: ${n.title} is finishing` : `${n.title} is done`);
    } catch (e) {
      store.toast(`${n.title}: ${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };
  const unmark = async () => {
    try {
      await unmarkProject(host, n.path);
      onDeselect();
      store.toast(`${n.title} is no longer a project (its folder stays)`);
    } catch (e) {
      store.toast((e as Error).message);
    }
  };
  const open = (r: SessRef & { logged?: Logged }) =>
    done(() => {
      if (r.key) store.reopenSession(r.key, how);
      else if (r.logged) openPrevious(r.logged, how);
      else store.resumeSession(host, r.agent, r.sessionId, r.cwd, how);
    });
  const newSession = done(() => {
    const a = defaultAgentOf(store.hostInfo(host))?.name ?? "";
    store.rememberCwd(host, a, n.path);
    void store.startSession(host, a, n.path, how);
  });
  const shown = all ? sessions : sessions.slice(0, 5);
  const finishing = n.status === "finishing";
  return (
    <div className="projDetail" role="region" aria-label={`${n.title}: details`}>
      <div className="projPath mono" title={n.path}>
        {tilde(n.path, home)}
        {n.git?.branch && <span className="projBranch"> · {n.git.branch}</span>}
      </div>
      {n.missing && <p className="projNote bad">The folder is gone.</p>}
      {n.prompt && (
        <details className="projPrompt">
          <summary>{n.prompt.split("\n")[0]}</summary>
          <div className="projPromptAll">{n.prompt}</div>
        </details>
      )}
      <p className={"projNote " + (finishing ? (n.teardown?.stalled ? "bad" : "busy") : "")}>
        {statusLine(n, word, home)}
      </p>
      {n.outcome && n.outcome.status !== "done" && n.outcome.reason && (
        <p className="projNote">
          {n.outcome.status === "open" ? "Kept open" : "Blocked"}: {n.outcome.reason}
          <span className="muted"> · {n.outcome.by || "the agent"}, {ago(Date.parse(n.outcome.at))}</span>
        </p>
      )}
      {sessions.length > 0 && (
        <ul className="navList projSess" aria-label="Its sessions">
          {shown.map((r) => (
            <li key={r.agent + "/" + r.sessionId}>
              <button className={"navRow navSess " + r.state + (r.key ? "" : " closed")} onClick={open(r)} title={`${r.title || r.sessionId} · ${r.agent}${r.source ? ` · ${r.source}` : ""} · ${r.state}`}>
                <IdentIcon skey={sessionKey(host, r.agent, r.sessionId)} size={16} />
                <span className="navText">
                  <span className="navLabel">{r.title || (r.cwd === n.path ? n.title : r.cwd.split("/").pop())}</span>
                  <span className="navSub">
                    {r.source || r.agent} · {r.state === "waiting" ? "waiting on you" : r.state}
                  </span>
                </span>
              </button>
            </li>
          ))}
          {sessions.length > 5 && !all && (
            <li>
              <button className="navMore" onClick={() => setAll(true)}>
                {sessions.length - 5} more…
              </button>
            </li>
          )}
        </ul>
      )}
      <div className="projActions">
        <button onClick={newSession} disabled={n.missing}>
          New session here
        </button>
        <button className="primary" onClick={done(() => openNewSubproject({ host, parent: n, how }))} disabled={n.missing}>
          New subproject
        </button>
      </div>
      <div className="projActions small">
        {n.root && (
          <button className="projLink" onClick={() => void unmark()}>
            Remove from projects
          </button>
        )}
        {!n.root && n.status === "active" && (
          <>
            <button className="projLink" onClick={() => void unmark()}>
              Forget
            </button>
            <span className="grow" />
            <button disabled={busy} onClick={() => void act("done")()} title={n.teardownFrom ? `Runs the teardown from ${n.teardownFrom}` : "Marks it done (no teardown instructions)"}>
              Done{n.teardownFrom ? "…" : ""}
            </button>
          </>
        )}
        {finishing && (
          <>
            <button disabled={busy} onClick={() => void act("reopen")()}>
              Reopen
            </button>
            <button disabled={busy} onClick={() => void act("force-done")()}>
              Mark done anyway
            </button>
            <span className="grow" />
            <button disabled={busy} onClick={() => void act("retry")()}>
              Retry teardown
            </button>
          </>
        )}
        {n.status === "done" && (
          <>
            <span className="grow" />
            <button disabled={busy} onClick={() => void act("reopen")()}>
              Reopen
            </button>
          </>
        )}
      </div>
    </div>
  );
}

function statusLine(n: ProjectNode, word: string, home: string): string {
  if (n.status === "finishing") {
    if (n.teardown?.stalled) return "Teardown didn't finish: its turn ended with no outcome. Retry, mark it done anyway, or reopen it.";
    return `Finishing: the teardown from ${tilde(n.teardown?.from || n.teardownFrom || "", home)} runs${word.includes("waiting") ? " and waits on you" : ""}.`;
  }
  if (n.status === "done") return `Done${n.done ? " " + ago(Date.parse(n.done)) : ""}.`;
  const parts: string[] = [];
  if (n.root) parts.push("A project.");
  else parts.push(`Active since ${ago(Date.parse(n.created))}.`);
  if (n.startupFrom) parts.push(`New subprojects start with ${n.startupFrom.split("/").slice(-2).join("/")}'s startup.`);
  return parts.join(" ");
}

function IconPlus() {
  return (
    <svg width={16} height={16} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" aria-hidden>
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}
