// Where a new session starts (Carl 2026-12-10: "The dun open session should
// use the nice file browser (with search) and have recent locations"). A
// dialog on the host the session will run on: its recent locations (its
// logged sessions' folders and this browser's own, recent.ts), one click
// to start there; the files window's listing of folders (/fs/dirs, under
// the host's home or a session root), its crumbs and its "/" filter; and
// the path itself, to type or paste. Start session here is the primary
// action, on the right; Cancel on its left. A folder that is not there is
// asked about before the start (MissingFolder.tsx): its line above the
// path, and the footer's primary becomes Create directories and start session here.

import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { agentOn, agentsOf, defaultAgentOf, hostPath, tilde } from "./hosts";
import { AgentChoice, AgentSetupNote, AgentZdrAsk, NoAgents } from "./agents/Agents";
import { agentNoZdr, allowForSession, needsYes, startAsks } from "./agents/zdr";
import { ago, localLocations, recentLocations, useLogged } from "./recent";
import * as store from "./store";
import { crumbs, filterEntries, sortEntries } from "./tiles/files";
import type { DirEntry } from "./editor/open";
import { gwFetch } from "./net";
import { markProject } from "./projects/api";
import { NAMES, NONE, externalWords, nameOf, needsConfirm, sandboxesOf, startMeta, type Sandboxes } from "./sandbox";
import { SandboxConfirm } from "./SandboxConfirm";
import { HOST_DEFAULT, PROFILES, defaultProfile, profileMeta, setDefaultProfile } from "./profile";
import { OUTBOX, defaultOutbox, outboxMeta, setDefaultOutbox } from "./outboxSetting";
import { folderState } from "./folders";
import { MissingFolder, useMakeFolder } from "./MissingFolder";

export interface PickRequest {
  host: string;
  agent?: string; // "": the host's default
  cwd?: string;
  how?: "new" | "tab" | "right" | "down";
  /** Pick a folder to mark as a project (Projects' Add project…), not to start a session in. */
  mark?: boolean;
}

let req: PickRequest | null = null;
const subs = new Set<() => void>();

/** Opens the folder picker for a new session with agent on host. */
export function pickFolder(r: PickRequest) {
  req = r;
  store.set({ switcher: false, mode: null });
  for (const f of subs) f();
}

// A start from a place with no question of its own (the switcher, a
// project) that needs the person: asked here (store.startSession).
store.onConfirmStart((x) => pickFolder({ host: x.host, agent: x.agent, cwd: x.cwd, how: x.how }));

/** Marks dir a project on host, shown at once. */
function markIn(host: string, dir: string) {
  markProject(host, dir).then(
    () => store.toast(`${base(dir)} is a project: the side bar's Projects (${navigator.platform.startsWith("Mac") ? "⌘2" : "Ctrl 2"}) shows it`),
    (e) => store.toast(`${base(dir)} was not added: ${(e as Error).message}`, { label: "Retry", run: () => markIn(host, dir) }, 10_000),
  );
}

export function closePicker() {
  req = null;
  for (const f of subs) f();
}

export function pickerOpen(): boolean {
  return req !== null;
}

const join = (dir: string, name: string) => (dir.endsWith("/") ? dir : dir + "/") + name;
const base = (p: string) => p.replace(/\/+$/, "").slice(p.replace(/\/+$/, "").lastIndexOf("/") + 1) || "/";
const editable = (t: EventTarget | null) => t instanceof HTMLElement && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT");

/** A folder that is not there (a 404 from /fs/dirs). */
class Gone extends Error {}

async function dirs(host: string, path: string): Promise<{ entries: DirEntry[]; files: number }> {
  const r = await gwFetch(hostPath(host, "fs/dirs?path=" + encodeURIComponent(path)), { credentials: "same-origin" });
  if (r.status === 404) throw new Gone((await r.text()).trim());
  if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
  const j = await r.json();
  return { entries: j.entries ?? [], files: j.files ?? 0 };
}

/** Whether the folder picker is open. */
export function usePickerOpen(): boolean {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => req,
  ) !== null;
}

export function FolderPicker() {
  const r = useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => req,
  );
  if (!r) return null;
  return <Picker key={r.host + "/" + (r.agent ?? "")} r={r} />;
}

function Picker({ r }: { r: PickRequest }) {
  const st = store.useStore((s) => s);
  const info = store.hostInfo(r.host, st);
  const home = (info?.home ?? "").replace(/\/+$/, "");
  const [picked, setAgent] = useState(r.agent ?? "");
  // The one asked for while the host offers it, else its default (it may
  // have been installed while the picker was open).
  const agent = (picked && agentOn(info, picked) ? picked : defaultAgentOf(info)?.name) ?? "";
  const first = r.cwd || store.lastCwd(r.host, agent) || home || "/";
  // The browser starts where the typed path is; a relative one is shown as
  // typed, browsing from the home.
  const [path, setPath] = useState((first.startsWith("/") ? first : home || "/").replace(/(.)\/+$/, "$1"));
  const [typed, setTyped] = useState(first);
  const [listing, setListing] = useState<{ entries: DirEntry[]; files: number } | null>(null);
  const [error, setError] = useState("");
  const [gone, setGone] = useState(false);
  const [q, setQ] = useState<string | null>(null);
  const [sel, setSel] = useState(0);
  const [busy, setBusy] = useState(false);
  // The sandbox (sandbox.ts): dun's sessions only; the host's default
  // (start: else its minimum) first; one below the minimum is confirmed
  // before the start. An
  // agent other than dun carries none: under a minimum its start is
  // confirmed so too, and it is asked about without zero data retention
  // (agents/zdr.ts) unless blessed; both at once are one approval.
  const [sbx, setSbx] = useState<Sandboxes | null>(null);
  const [sandbox, setSandbox] = useState<string | null>(null);
  const [confirming, setConfirming] = useState<{ cwd: string; zdr: boolean; sandbox: boolean } | null>(null);
  // The folder asked for is not there, or is a file: asked before the start.
  const [absent, setAbsent] = useState<{ cwd: string; state: "missing" | "file" } | null>(null);
  // The work-style profile (profile.ts): any agent's, fixed for the
  // session; the person's default first. Only a host that knows profiles
  // is sent one (sandboxesOf answered /host/sandboxes): an older one would
  // read _meta.dun.profile as a sandbox.
  const [profile, setProfile] = useState(defaultProfile);
  // The outbox (outboxSetting.ts): on or off for the session, beside its
  // profile; the person's default first.
  const [outbox, setOutbox] = useState(defaultOutbox);
  const picked1 = agentOn(info, agent);
  const isDun = picked1?.kind === "dun";
  // An agent other than dun, as its gateway marks it (noZdr: one before
  // the mark checks neither).
  const external = !isDun && !!agentNoZdr(picked1);
  const filterInput = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const logged = useLogged(st);
  const recents = useMemo(() => recentLocations(logged[r.host] ?? [], localLocations(r.host)), [logged, r.host]);

  useEffect(() => {
    let live = true;
    setListing(null);
    setError("");
    setGone(false);
    dirs(r.host, path).then(
      (l) => live && setListing({ entries: sortEntries(l.entries), files: l.files }),
      (e) => {
        if (!live) return;
        setListing({ entries: [], files: 0 });
        setGone(e instanceof Gone);
        setError(String((e as Error).message ?? e));
      },
    );
    return () => {
      live = false;
    };
  }, [r.host, path]);
  useEffect(() => box.current?.focus(), []);
  useEffect(() => {
    if (r.mark) return;
    let live = true;
    sandboxesOf(r.host).then(
      (p) => live && setSbx(p),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [r.host, r.mark]);
  const chosen = sandbox ?? (sbx ? nameOf(sbx.start) : NONE);
  // How it runs (profile, outbox, sandbox): refinements of the start, folded
  // under one line that says what they are now; the folder and Start are the
  // thing in focus (docs/decisions.md "What opens"; the walks stopped at
  // three unexplained choices before the folder).
  const [opts, setOpts] = useState(false);
  const runsHow = [profile !== HOST_DEFAULT && "profile " + profile, outbox !== HOST_DEFAULT && "outbox " + outbox, isDun && sbx && "sandbox " + (chosen === NONE ? "none" : chosen)].filter(Boolean).join(" · ");

  const go = (p: string) => {
    setPath(p);
    setTyped(p);
    setQ(null);
    setSel(0);
    box.current?.focus();
  };
  const start = async (cwd: string, ok: { approval?: string; withoutZdr?: boolean } = {}) => {
    const dir = cwd.trim();
    if (!dir || busy || !agent) return;
    const { approval, withoutZdr } = ok;
    if (dir.startsWith("/")) {
      setBusy(true);
      const there = await folderState(r.host, dir);
      setBusy(false);
      if (there === "missing" || there === "file") {
        setAbsent((a) => (a?.cwd === dir && a.state === there ? a : { cwd: dir, state: there })); // the same question keeps its state (an older host's line)
        return;
      }
    }
    setAbsent(null);
    let dun: store.StartMeta | undefined;
    if (isDun) {
      dun = sbx ? startMeta(sbx, chosen, approval) : undefined;
      if (dun && !approval && needsConfirm(sbx, chosen)) {
        setConfirming({ cwd: dir, zdr: false, sandbox: true }); // the person confirms it first (SandboxConfirm)
        return;
      }
    } else if (external) {
      const zdr = !withoutZdr && startAsks(r.host, picked1);
      const pr = !approval && needsConfirm(sbx, NONE);
      if (zdr || pr) {
        setConfirming({ cwd: dir, zdr, sandbox: pr });
        return;
      }
      const yes = withoutZdr || needsYes(picked1); // asked, or allowed for this session
      if (approval || yes) dun = { ...startMeta(sbx, undefined, approval), ...(yes ? { withoutZdr: true } : {}) };
    }
    if (sbx && !sbx.old && profile !== HOST_DEFAULT) dun = { ...dun, ...profileMeta(profile) };
    if (sbx && !sbx.old && outbox !== HOST_DEFAULT) dun = { ...dun, ...outboxMeta(outbox) };
    setDefaultProfile(profile);
    setDefaultOutbox(outbox);
    setBusy(true);
    store.rememberCwd(r.host, agent, dir);
    closePicker();
    await store.startSession(r.host, agent, dir, r.how ?? (st.phone ? "tab" : "new"), dun);
  };

  // The create, the footer's primary while the folder is missing.
  const mk = useMakeFolder(r.host, absent?.cwd ?? "", () => void start(absent?.cwd ?? typed));

  // Mark as project (docs/dun-acp.md "Projects"): the folder becomes a
  // project, or a subproject of the project holding it.
  // It shows at once (projects/api.ts lists it before the host answers;
  // docs/product.md tenet 9 "Instant"); a refusal says so, with Retry.
  const mark = (cwd: string) => {
    const dir = cwd.trim();
    if (!dir || busy) return;
    setBusy(true);
    closePicker();
    markIn(r.host, dir);
  };

  const root = home && (path === home || path.startsWith(home + "/")) ? home : "/";
  const steps = crumbs(root, path);
  if (root === home && steps.length) steps[0] = { name: "~", path: home };
  const rows = filterEntries(q ?? "", listing?.entries ?? []);
  const cur = Math.min(sel, Math.max(0, rows.length - 1));
  useEffect(() => {
    listRef.current?.querySelector(".frow.on")?.scrollIntoView({ block: "nearest" });
  }, [cur, q]);
  const up = path !== "/" ? path.replace(/\/[^/]*$/, "") || "/" : null;

  const onKey = (e: React.KeyboardEvent) => {
    const inFilter = e.target === filterInput.current;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      if (q !== null) {
        setQ(null);
        box.current?.focus();
      } else closePicker();
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) {
      if (e.key === "Enter") {
        e.preventDefault();
        void (r.mark ? mark(typed) : start(typed));
      }
      return;
    }
    if (!inFilter && editable(e.target)) return;
    if (e.key === "/" && !inFilter) {
      e.preventDefault();
      setQ("");
      setSel(0);
      setTimeout(() => filterInput.current?.focus(), 0);
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setSel(Math.max(0, Math.min(rows.length - 1, cur + (e.key === "ArrowDown" ? 1 : -1))));
    } else if (e.key === "Enter" && rows[cur] && (inFilter || e.target === box.current)) {
      e.preventDefault();
      go(join(path, rows[cur].name));
    } else if (e.key === "Backspace" && !inFilter && up) {
      e.preventDefault();
      go(up);
    }
  };

  const none = !!info && info.reachable && agentsOf(info).length === 0;
  return (
    <div className="scrim" onMouseDown={closePicker}>
      <div className="picker" role="dialog" aria-label={r.mark ? "Add project: which folder" : "New session: where"} ref={box} tabIndex={-1} onKeyDown={onKey} onMouseDown={(e) => e.stopPropagation()}>
        <div className="pkHead">
          <div>
            <h2>{r.mark ? "Add project" : "New session"}</h2>
            <p className="muted small">{r.mark ? "Pick its folder. Its subprojects are folders in it, made from a prompt." : "Pick the folder it works in. The agent reads and changes files there."}</p>
          </div>
          <span className="grow" />
          {!r.mark && (
            <label className="pkAgent">
              <span className="sr">Agent</span>
              <AgentChoice
                h={info}
                value={agent}
                onChange={(n) => {
                  setAgent(n);
                  setConfirming(null);
                }}
              />
            </label>
          )}
          {!r.mark && sbx && (
            <button type="button" className="linkish pkHow" aria-expanded={opts} onClick={() => setOpts(!opts)} title="Profile, outbox and sandbox: how the agent runs, fixed for the session">
              How it runs: {runsHow || "the host's defaults"}
            </button>
          )}
          {opts && (
            <>
          {!r.mark && sbx && !sbx.old && (
            <label className="pkAgent" title="How the agent works, fixed for the session: vanilla is the plain agent; task-driver tracks steps and hands the churn to sub-agents. Your pick is your default.">
              <span className="sr">Profile</span>
              <select className="agSelect" value={profile} onChange={(e) => setProfile(e.target.value)} aria-label="Profile">
                <option value={HOST_DEFAULT}>profile: host's default</option>
                {PROFILES.map((p) => (
                  <option key={p} value={p}>
                    profile: {p}
                  </option>
                ))}
              </select>
              <span className="pkWhy">How the agent works, fixed for the session: vanilla is the plain agent; task-driver tracks steps and hands the churn to sub-agents. Your pick is your default.</span>
            </label>
          )}
          {!r.mark && sbx && !sbx.old && (
            <label className="pkAgent" title="The outbox, fixed for the session: on, the agent is told to propose what publishes as you (a message, a mail, a comment, a PR) and to publish only what you approved; off, no such rule. Your pick is your default.">
              <span className="sr">Outbox</span>
              <select className="agSelect" value={outbox} onChange={(e) => setOutbox(e.target.value)} aria-label="Outbox">
                <option value={HOST_DEFAULT}>outbox: host's default</option>
                {OUTBOX.map((v) => (
                  <option key={v} value={v}>
                    outbox: {v}
                  </option>
                ))}
              </select>
              <span className="pkWhy">The outbox, fixed for the session: on, the agent is told to propose what publishes as you (a message, a mail, a comment, a PR) and to publish only what you approved; off, no such rule. Your pick is your default.</span>
            </label>
          )}
          {!r.mark && isDun && sbx && (
            <label className="pkAgent" title="Its sandbox: agentkit's. The host's default first, else its minimum; one below the minimum is confirmed with your passkey or code.">
              <span className="sr">Sandbox</span>
              <select
                className="agSelect"
                value={chosen}
                onChange={(e) => {
                  setSandbox(e.target.value);
                  setConfirming(null);
                }}
                aria-label="Sandbox"
              >
                {[NONE, ...NAMES].map((n) => (
                  <option key={n} value={n}>
                    sandbox: {n === NONE ? "none" : n}
                    {n === nameOf(sbx.effective) && n !== NONE ? " — minimum" : n === nameOf(sbx.start) && n !== NONE ? " — default" : ""}
                  </option>
                ))}
              </select>
              <span className="pkWhy">Its sandbox: agentkit's. The host's default first, else its minimum; one below the minimum is confirmed with your passkey or code.</span>
            </label>
          )}
            </>
          )}
        </div>
        {!r.mark && none && info && <NoAgents h={info} />}
        {!r.mark && <AgentSetupNote a={agentOn(info, agent)} host={r.host} />}
        {confirming && confirming.sandbox && sbx && (
          <SandboxConfirm
            host={r.host}
            agent={agent}
            name={isDun ? chosen : NONE}
            p={sbx}
            onCancel={() => setConfirming(null)}
            onConfirmed={(req) => void start(confirming.cwd, { approval: req, withoutZdr: confirming.zdr || undefined })}
            {...(isDun ? {} : { words: externalWords(picked1?.title || agent, nameOf(sbx.effective), confirming.zdr ? agentNoZdr(picked1)?.warn : undefined), action: confirming.zdr ? "Start without ZDR or a sandbox" : "Start with no sandbox" })}
          />
        )}
        {confirming && confirming.zdr && !confirming.sandbox && (
          <AgentZdrAsk
            warn={agentNoZdr(picked1)?.warn ?? `${agent} can't honour zero data retention`}
            onAnswer={(a) => {
              const c = confirming;
              setConfirming(null);
              if (a === "deny") return;
              if (a === "session") allowForSession(r.host, agent);
              void start(c.cwd, { withoutZdr: true });
            }}
          />
        )}
        {absent && <MissingFolder host={r.host} cwd={absent.cwd} state={absent.state} old={mk.old} err={mk.err} />}
        <form
          className="pkPath"
          onSubmit={(e) => {
            e.preventDefault();
            void (r.mark ? mark(typed) : start(typed));
          }}
        >
          <label htmlFor="pkPath" className="sr">
            Folder
          </label>
          <input
            id="pkPath"
            className="mono"
            value={typed}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            onChange={(e) => {
              setTyped(e.target.value);
              setAbsent(null);
            }}
            onBlur={() => typed.startsWith("/") && typed !== path && setPath(typed.replace(/(.)\/+$/, "$1"))}
            placeholder="/path/to/project"
          />
        </form>
        <div className="pkBody">
          {recents.length > 0 && (
            <section className="pkRecent" aria-label="Recent locations">
              <h3>Recent</h3>
              <ul>
                {recents.map((x) => (
                  <li key={x.cwd}>
                    <button className={"pkLoc" + (x.cwd === path ? " on" : "")} onClick={() => (r.mark ? go(x.cwd) : void start(x.cwd))} title={r.mark ? `Browse ${x.cwd}` : `Start a session in ${x.cwd}`}>
                      <span className="pkLocName">{base(x.cwd)}</span>
                      <span className="pkLocPath mono">{tilde(x.cwd, home)}</span>
                      <span className="pkLocWhen">{x.at ? ago(x.at) : ""}</span>
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}
          <section className="pkBrowse files" aria-label="Browse folders">
            <div className="filesBar">
              <nav className="crumbs mono" aria-label="Folder">
                {steps.map((c, i) => (
                  <span key={c.path}>
                    {i > 0 && <span className="sep">/</span>}
                    <button type="button" className={i === steps.length - 1 ? "crumb on" : "crumb"} onClick={() => go(c.path)}>
                      {c.name}
                    </button>
                  </span>
                ))}
              </nav>
              <span className="grow" />
              <button type="button" className="tbtn fSearchBtn" aria-pressed={q !== null} onClick={() => (q === null ? (setQ(""), setTimeout(() => filterInput.current?.focus(), 0)) : setQ(null))}>
                Filter <kbd>/</kbd>
              </button>
            </div>
            {q !== null && (
              <div className="fSearch" role="search">
                <input
                  ref={filterInput}
                  value={q}
                  onChange={(e) => {
                    setQ(e.target.value);
                    setSel(0);
                  }}
                  placeholder={`Filter the folders in ${base(path)}`}
                  aria-label="Filter folders"
                  spellCheck={false}
                  autoCapitalize="off"
                />
                <button type="button" className="fClear" aria-label="End the filter (Esc)" onClick={() => setQ(null)}>
                  ×
                </button>
              </div>
            )}
            <div className="fileList" role="list" ref={listRef}>
              {q === null && up && (
                <button type="button" role="listitem" className="frow dir" onClick={() => go(up)}>
                  <span className="ficon">↰</span>
                  <span className="fname">..</span>
                </button>
              )}
              {listing === null && <p className="muted pad">Reading…</p>}
              {error && gone && !absent && <p className="muted pad">{r.mark ? `${path} doesn't exist yet.` : `${path} doesn't exist yet. Start session here offers to create it.`}</p>}
              {error && !gone && <p className="muted pad">Cannot list this folder ({error}). A path typed above still works.</p>}
              {listing && !error && rows.length === 0 && <p className="muted pad">{q ? `No folder here matches “${q}”.` : "No folders here."}</p>}
              {rows.map((e, i) => (
                <button
                  type="button"
                  role="listitem"
                  key={e.name}
                  className={"frow dir" + (e.name.startsWith(".") ? " hidden" : "") + (i === cur && (q !== null || sel > 0) ? " on" : "")}
                  onClick={() => go(join(path, e.name))}
                >
                  <span className="ficon">▸</span>
                  <span className="fname">
                    {e.name}/{e.link ? <span className="muted"> ↗</span> : null}
                  </span>
                </button>
              ))}
            </div>
          </section>
        </div>
        <div className="pkFoot">
          <span className="muted small pkHere">
            {listing && !error ? `${listing.files} file${listing.files === 1 ? "" : "s"} in ${base(typed || path)}` : ""}
          </span>
          {!r.mark && (
            <button type="button" disabled={!typed.trim() || busy} onClick={() => void mark(typed)} title="Make this folder a project (the side bar's Projects), without starting a session">
              Mark as project
            </button>
          )}
          <button type="button" onClick={closePicker}>
            Cancel
          </button>
          {r.mark ? (
            <button type="button" className="primary" disabled={!typed.trim() || busy} onClick={() => void mark(typed)}>
              Mark as project
            </button>
          ) : absent?.state === "missing" && !mk.old ? (
            <button type="button" className="primary" disabled={mk.busy || busy} onClick={() => void mk.create()}>
              Create directories and start session here
            </button>
          ) : (
            <button type="button" className="primary" disabled={!typed.trim() || busy || !agent || absent?.state === "file"} onClick={() => void start(typed)}>
              Start session here
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
