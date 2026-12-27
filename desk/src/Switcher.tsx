import { useEffect, useMemo, useRef, useState } from "react";
import { browserRows } from "./browser/open";
import { basename, editorWins, openFile, openFiles } from "./editor/open";
import * as editor from "./editor/state";
import { ClipPath } from "./ClipPath";
import { defaultAgentOf, matchHost, sessionName, winSessionKey } from "./hosts";
import { WinIdentIcon } from "./Ident";
import * as keys from "./keys";
import * as prefs from "./keymap/prefs";
import { paletteKeys } from "./keymap/table";
import * as kui from "./keymap/ui";
import { pickFolder } from "./FolderPicker";
import { closeOnPhone } from "./phone/actions";
import { type Status } from "./session";
import { previousOf, sourceText, useLogged } from "./recent";
import { openPrevious } from "./SessionList";
import { sessionRows, sessionSnippet } from "./sessions";
import { lastActive, loggedByKey } from "./nav/model";
import { navMode, openProjects, setNavMode } from "./nav/modes";
import { setSnippetMode, snippetMode, snippetModes } from "./nav/snippet";
import * as store from "./store";
import { terminalRows } from "./term/open";
import * as wm from "./wm";
import { runAction } from "./debug/actions";
import * as relayApp from "./relay/app";
import { openHost } from "./relay/hoststatus";
import { known, switchTo } from "./shell/systems";
import { openCloseDialog, reasonLabel } from "./close/close";
import type { Logged } from "./recent";
import { askSafe } from "./asklayer";
import { planName, usePlans } from "./plans/plans";
import { useYours } from "./yourasks/yourasks";
import type { State } from "./store";

/**
 * The hosts' earlier sessions the desk does not hold, as the switcher
 * lists them: 30 a host (all of them for "All sessions…"); an archived one (Close…) after the others,
 * dimmed, its reason before its snippet ("Done · …").
 */
export function previousRows(logged: Record<string, Logged[]>, sessions: State["sessions"], limit: number | undefined = 30): { l: Logged; detail: string; dim: boolean; rank: number }[] {
  const out: { l: Logged; detail: string; dim: boolean; rank: number }[] = [];
  for (const ls of Object.values(logged))
    for (const l of previousOf(ls, sessions).slice(0, limit)) {
      const snip = sessionSnippet(undefined, l);
      if (!l.archived) out.push({ l, detail: snip, dim: false, rank: 4.2 });
      else out.push({ l, detail: [reasonLabel(l.archived.reason), "archived", l.archived.note, snip].filter(Boolean).join(" · "), dim: true, rank: 4.3 });
    }
  return out;
}

interface Row {
  kind: "session" | "new" | "window" | "command" | "file";
  id?: string; // a window's id, when the row is one (labels repeat)
  host?: string; // what @host filters on
  label: string;
  detail: string;
  // A session's: its folder (shown cut from the left, ClipPath), and what
  // else the search matches besides label and detail (agent, host, folder).
  cwd?: string;
  home?: string;
  find?: string;
  status?: Status;
  rank: number;
  at?: number; // its last activity (ms): among equal ranks, the newest first
  help?: boolean; // the Keyboard shortcuts row: ? alone finds it
  dim?: boolean; // an archived session (Close…): after the others, dimmed
  run: (how: "new" | "tab" | "right" | "down") => void;
}

/**
 * The ask layer's windows as switcher rows: Your asks (what the person
 * asked, with Accept, Drop and Reopen) and its journal; Waiting on you one
 * at a time (the queue), first among the windows while anything waits;
 * each open plan, by its folder and goal, its progress beside it.
 */
export function askRows(p: Pick<ReturnType<typeof usePlans>, "plans" | "asks" | "askSteps">, yoursOpen: number): Row[] {
  const waiting = p.asks.length + p.askSteps.length;
  const rows: Row[] = [
    { kind: "window", label: "Your asks", detail: yoursOpen ? `${yoursOpen} open: what you asked, to accept, drop or reopen` : "what you asked, to accept, drop or reopen", rank: yoursOpen ? 5.3 : 7.2, run: (how) => store.openYourAsks(yoursOpen ? "open" : "all", how) },
    { kind: "window", label: "Your asks: the journal", detail: "what you asked, done: search the words and how each ended", rank: 7.25, run: (how) => store.openYourAsks("archived", how) },
    { kind: "window", label: "Waiting on you, one at a time", detail: waiting ? `${waiting} waiting: each with its briefing, Later and Next` : "nothing waits on you", rank: waiting ? 4.4 : 7.26, run: (how) => store.openQueue("", how) },
  ];
  for (const pl of p.plans) {
    const n = planName(pl);
    rows.push({ kind: "window", host: pl.host, label: `Plan: ${n.folder}${n.short ? " " + n.short : ""}`, detail: [`${pl.closed} of ${pl.total} steps`, pl.goal, pl.host].filter(Boolean).join(" · "), rank: 5.6, run: (how) => store.openPlan(pl.host, pl.session, how) });
  }
  return rows;
}

/** A session row's rank: waiting on the person, then working, then the rest; the desk's before its hosts' earlier ones. */
const sessionRank: Record<Status, number> = { waiting: 0, working: 1, idle: 2, detached: 2, disconnected: 2, ended: 3 };

/**
 * Whether a row matches the query q (lower case): a fuzzy match on its
 * label and detail; a session's on its name, folder, agent and host, or
 * its last message containing q (a fuzzy match on a paragraph of text
 * would match almost anything).
 */
export function rowMatches(q: string, r: Pick<Row, "kind" | "label" | "detail" | "find">): boolean {
  if (r.kind !== "session") return fuzzy(q, `${r.label} ${r.detail}`.toLowerCase());
  return fuzzy(q, `${r.label} ${r.find ?? ""}`.toLowerCase()) || r.detail.toLowerCase().includes(q);
}

/** A fuzzy subsequence match. */
export function fuzzy(q: string, text: string): boolean {
  let i = 0;
  for (const c of text) if (c === q[i]) i++;
  return i === q.length;
}

export function Switcher() {
  const st = store.useStore((s) => s);
  const logged = useLogged(st);
  const [q, setQ] = useState("");
  const [sel, setSel] = useState(0);
  // Opened on sessions alone (the side bar's All sessions…): every one, not the first few per host.
  const [only] = useState(() => store.get().switcherOnly);
  useEffect(() => {
    if (only) store.set({ switcherOnly: undefined });
  }, [only]);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current?.focus(), []);
  useEffect(() => keys.setPaletteQuery(q), [q]);
  useEffect(() => () => keys.setPaletteQuery(""), []);
  prefs.usePrefs();
  // The ask layer's windows, found by name (docs/notes/desk-asks.md phase h:
  // the side bar's Your asks and Tasks went): Your asks and its journal, the
  // queue, and each open plan, also one whose session no row on the bar holds.
  const plans = usePlans(st);
  const yours = useYours(st);

  const all = useMemo<Row[]>(() => {
    const rows: Row[] = [];
    // Every session the desk holds, its window closed or not (sessions.ts),
    // and the earlier ones its hosts have logs of (recent.ts): each by its
    // name, its last message under it, its folder cut from the left
    // (Carl 2026-12-12: "should show last message snippet, should clip dir
    // the other way"). The search matches those and its agent and host.
    const at = lastActive(logged);
    const logs = loggedByKey(logged);
    for (const r of sessionRows(st, at)) {
      const s = r.s;
      const snip = sessionSnippet(s, logs.get(r.key));
      rows.push({
        kind: "session",
        id: r.key,
        host: s.host,
        label: sessionName(s),
        detail: snip,
        cwd: s.cwd,
        home: store.homeOf(s.host, st),
        find: `${s.cwd} ${s.agent} ${s.host} ${s.id}`, // and its id: a session found by the id a log or a link names
        status: r.status,
        rank: sessionRank[r.status],
        at: at.get(r.key),
        run: (how) => store.reopenSession(r.key, how),
      });
    }
    for (const r of previousRows(logged, st.sessions, only ? undefined : 30)) {
      const l = r.l;
      rows.push({
          kind: "session",
          id: `${l.host}/${l.agent}/${l.sessionId}`,
          host: l.host,
          label: sessionName(l),
          detail: r.detail,
          dim: r.dim,
          cwd: l.cwd,
          home: store.homeOf(l.host, st),
          find: `${l.cwd} ${l.agent} ${l.host} ${l.sessionId} ${l.dund || l.listed ? sourceText(l) : ""}`,
          rank: r.rank,
          at: Date.parse(l.updated) || 0,
          run: (how) => openPrevious(l, how), // SessionList.tsx: asks first for one open elsewhere
        });
    }
    for (const w of editorWins(st)) {
      rows.push({ kind: "file", id: w.id, host: w.host, label: `${basename(w.path)} @ ${w.host}`, detail: w.path, rank: 4.5, run: (how) => openFile(w.host, w.path, { how: how === "tab" ? undefined : how }) });
    }
    // A window per host (tiles/HostWindow.tsx), and New host.
    for (const h of st.hosts) rows.push({ kind: "window", label: `Host ${h.name}`, detail: h.reachable ? (h.self ? "this gateway: what runs, its duns, MCP, sessions" : "what runs, its duns, MCP, sessions") : "offline", rank: 5, run: (how) => store.openHostWin(h.name, how) });
    rows.push({ kind: "window", label: "New host", detail: "set up a machine to run agents on", rank: 7.2, run: (how) => store.openNewHost(how) });
    // The hostless app's system, and the way in on an invite-only relay
    // (Carl 2026-12-11: "I cannot get to the invite"): found by name.
    const hl = relayApp.get();
    if (hl.on && hl.sys) {
      rows.push({ kind: "window", label: "System…", detail: `${hl.sys.name}: its devices and hosts, the relay, this device`, rank: 5.1, run: () => relayApp.openDialog({ kind: "system" }) });
      if (hl.invite || hl.admission?.invite) {
        const why = hl.admission ? (hl.admission.admitted ? "this system is admitted" : hl.admission.revoked ? "withdrawn by the relay's operator" : "this relay does not admit this system yet") : hl.admissionError ? "the relay's admission check failed" : "an invite-only relay";
        rows.push({ kind: "window", label: "Redeem an invite", detail: why, rank: hl.admission?.admitted ? 7.5 : 4.5, run: () => relayApp.openDialog({ kind: "system", redeem: true }) });
      }
      rows.push({ kind: "window", label: "Add a device", detail: "a pairing code for another browser", rank: 7.3, run: () => relayApp.openDialog({ kind: "addDevice" }) });
      rows.push({ kind: "window", label: "Devices", detail: `${hl.sys.name}: devices and hosts, the lock, History, Prove isolation`, rank: 5.2, run: (how) => store.openDevices(how) });
      if (hl.lock.state !== "none" && hl.sys.members.some((m) => m.kind === "host")) rows.push({ kind: "command", label: "> Lock this system", detail: "", rank: 7, run: () => void relayApp.lockNow() });
    }
    // Other systems: only a way to switch to each (Carl 2026-12-15: "You
    // may be able to Ctrl+K to switch to a system, but that is IT"). Its
    // name as this origin was given it, nothing else of it; the search
    // reads nothing of it.
    for (const k of known()) rows.push({ kind: "window", label: `Switch to ${k.name}`, detail: "another system", rank: 5.05, run: () => switchTo(k.url) });
    // Every other host's details: why it is down, its fixes, Remove.
    for (const h of st.hosts) if (!h.self) rows.push({ kind: "window", host: h.name, label: `Host ${h.name}: details`, detail: h.reachable ? "connected" : h.error || "not reachable", rank: h.reachable ? 7.6 : 4.7, run: () => openHost(h.name) });
    // A files row per session directory, on its workspace host.
    const dirs = new Map<string, { host: string; dir: string }>();
    for (const w of Object.values(st.wins)) if (w.kind === "session") dirs.set(w.workspace + "\n" + w.cwd, { host: w.workspace, dir: w.cwd });
    for (const { host, dir } of dirs.values()) {
      rows.push({ kind: "window", host, label: `Files: ${basename(dir) || dir} @ ${host}`, detail: dir, rank: 5.5, run: () => openFiles(host, dir) });
    }
    // Terminals: the open ones, one per session directory, one per host (term/open.ts).
    const terms = terminalRows(st);
    for (const r of terms.open) rows.push({ kind: "window", ...r, rank: 4.6 });
    for (const r of [...terms.dirs, ...terms.hosts]) rows.push({ kind: "new", ...r, rank: 6.5 });
    rows.push(...browserRows(st));
    // A new-session row per agent on every host that answered.
    for (const h of st.hosts) {
      if (!h.reachable) continue;
      for (const a of h.agents) {
        const cwd = () => store.lastCwd(h.name, a.name) || h.home || "";
        rows.push({
          kind: "new",
          host: h.name,
          label: `New session: ${a.name} @ ${h.name}`,
          detail: cwd(),
          rank: 6,
          run: (how) => pickFolder({ host: h.name, agent: a.name, cwd: cwd(), how }),
        });
      }
    }
    rows.push(...askSafe("switcher: the asks' windows", () => askRows(plans, yours.filter((it) => !it.archived).length), []));
    const cmd = (label: string, run: () => void) => rows.push({ kind: "command", label: "> " + label, detail: "", rank: 7, run });
    const mac = prefs.mac;
    cmd(`Find a file (${mac ? "⌘P" : "Ctrl P"})`, () => editor.setFinder(true));
    if (!st.phone) cmd(`Side bar: ${st.sidenav ? "collapse" : "expand"} (${mac ? "⌘B" : "Ctrl B"})`, () => store.set({ sidenav: !st.sidenav }));
    // Every key, the keyboard's and the side bar's settings: the one place
    // the desk's help is (no standing hints, Carl 2026-12-12). Found by
    // name, or by ?, without > too.
    // The side bar's Projects view (nav/modes.tsx): the Main / Projects tabs went; found here by name.
    rows.push({ kind: "window", label: navMode() === "projects" ? "Sessions (the side bar)" : "Projects (the side bar)", detail: navMode() === "projects" ? "back to the sessions" : "project folders and their subprojects, across the hosts", rank: 7.1, run: () => (navMode() === "projects" ? setNavMode("main") : openProjects()) });
    rows.push({ kind: "window", label: "Keyboard shortcuts", detail: "every key, and the settings", help: true, rank: 7.4, run: () => kui.openHelp() });
    cmd("Keyboard intro", () => kui.showIntro());
    // Close… where no row shows the session: the focused window's (close/CloseAsk.tsx CloseDialog).
    const fw = st.wins[keys.focusedWin() ?? ""];
    if (fw?.kind === "session" && st.sessions[winSessionKey(fw)]) cmd("Close this session…", () => openCloseDialog(winSessionKey(fw)));
    cmd(prefs.emacsOn() ? "Emacs keys in text boxes: turn off" : "Emacs keys in text boxes: turn on", () => prefs.setEmacs(!prefs.emacsOn()));
    for (const m of snippetModes) if (m.id !== snippetMode()) cmd(`Side bar, under each name: ${m.label.toLowerCase()}`, () => setSnippetMode(m.id));
    cmd(editor.vimOn() ? "Vim keys in editors: turn off" : "Vim keys in editors: turn on", () => editor.setVim(!editor.vimOn()));
    if (!st.phone) {
      // The phone shows one window at a time: no tiling (phone/).
      cmd("Zoom the focused tile", () => store.layout(wm.toggleZoom));
      cmd(`Keyboard mode (${paletteKeys(mac, prefs.altIsMeta())[0]} twice)`, () => store.set({ mode: "window" }));
      cmd("Resize the focused tile", () => store.set({ mode: "resize" }));
    }
    // The debug panel and a bug report (debug/): found by name, no > needed.
    rows.push({ kind: "window", id: "debug", label: "Debug panel", detail: "network, rendering, timings, errors", rank: 8, run: () => runAction("debug.open") });
    rows.push({ kind: "window", label: "Report a bug", detail: "what happened, with the debug report", rank: 8.1, run: () => runAction("debug.report") });
    cmd("Close the focused window", () => {
      const w = keys.focusedWin();
      if (w) (st.phone ? closeOnPhone : store.closeWin)(w);
    });
    if (!st.phone) {
      for (const [d, name] of [["h", "left"], ["j", "down"], ["k", "up"], ["l", "right"]] as const) {
        cmd(`Focus ${name}`, () => store.layout((l) => wm.focusDir(l, d, store.fitNow())));
        cmd(`Move tile ${name}`, () => store.layout((l) => wm.move(wm.commit(l, store.fitNow()), d, store.fitNow())));
      }
    }
    return rows;
  }, [st, logged, only, plans, yours]);

  let query = q.trim().toLowerCase();
  let rows = only ? all.filter((r) => r.kind === "session") : all;
  if (query.startsWith(">")) {
    rows = rows.filter((r) => r.kind === "command");
    query = query.slice(1).trim();
  } else rows = rows.filter((r) => r.kind !== "command");
  const at = query.match(/@(\S*)/);
  if (at) {
    rows = rows.filter((r) => r.host !== undefined && matchHost(at[1], r.host));
    query = query.replace(at[0], "").trim();
  }
  rows = query === "?" ? rows.filter((r) => r.help) : rows.filter((r) => rowMatches(query, r)).sort((a, b) => a.rank - b.rank || (b.at ?? 0) - (a.at ?? 0));
  const cur = Math.min(sel, Math.max(0, rows.length - 1));

  const run = (r: Row | undefined, how: "new" | "tab" | "right" | "down") => {
    store.set({ switcher: false });
    if (r) {
      r.run(keys.takeSplit(how));
      return;
    }
    if (only) return; // a search of sessions starts none
    // Nothing matches: a new session with the text as its first prompt,
    // on the host @host names, else this one, with its default agent.
    const text = (at ? q.replace(new RegExp("@" + at[1].replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "i"), "") : q).trim();
    const h = (at && st.hosts.find((x) => x.reachable && !!defaultAgentOf(x) && matchHost(at[1], x.name))) || store.hostInfo(st.host, st);
    const a = defaultAgentOf(h)?.name;
    if (!text || !h || !a) return;
    void store.startSession(h.name, a, store.lastCwd(h.name, a) || h.home || "", keys.takeSplit(how)).then((sid) => {
      if (!sid) return; // not started, or asked about first (the folder picker)
      const w = keys.focusedWin();
      const win = w ? store.get().wins[w] : undefined;
      if (win?.kind === "session") store.send(winSessionKey(win), text);
    });
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSel(Math.min(cur + 1, rows.length - 1));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setSel(Math.max(cur - 1, 0));
    } else if (e.key === "Enter") {
      e.preventDefault();
      run(rows[cur], e.ctrlKey || e.metaKey ? "right" : e.shiftKey ? "down" : "tab");
    } else if (e.key === "Escape") {
      e.preventDefault(); // the palette's Esc: not the intro's
      store.set({ switcher: false });
    }
  };

  return (
    <div className="scrim" onMouseDown={() => store.set({ switcher: false })}>
      <div className="switcher" role="dialog" aria-label={only ? "All sessions" : "Switcher"} onMouseDown={(e) => e.stopPropagation()}>
        <input
          ref={input}
          aria-label="Switch to"
          // A search, not a sign-in: password managers keep out (1Password
          // offered to fill it on every Ctrl K).
          autoComplete="off"
          data-1p-ignore=""
          data-lpignore="true"
          data-bwignore=""
          data-form-type="other"
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setSel(0);
          }}
          onKeyDown={onKey}
          placeholder={only ? "Sessions: name, last message, folder…" : "Switch to…"}
        />
        <div role="listbox" className="rows">
          {rows.map((r, i) =>
            r.kind === "session" ? (
              <button key={r.id} role="option" aria-selected={i === cur} className={"srow ssess" + (i === cur ? " on" : "") + (r.dim ? " archived" : "")} onClick={() => run(r, "tab")}>
                <span className={"dot " + (r.status ?? "none")} />
                <span className="stext">
                  <span className="sline">
                    <span className="label">{r.label}</span>
                    {r.cwd && <ClipPath className="where mono" path={r.cwd} home={r.home} />}
                  </span>
                  {r.detail && <span className="snip">{r.detail}</span>}
                </span>
              </button>
            ) : (
              <button key={r.id ?? r.kind + r.label + r.detail} role="option" aria-selected={i === cur} className={i === cur ? "srow on" : "srow"} onClick={() => run(r, "tab")}>
                <span className={"dot " + (r.status ?? "none")} />
                {r.id && <WinIdentIcon win={st.wins[r.id]} />}
                <span className="label">{r.label}</span>
                <span className="detail mono">{r.detail}</span>
                <span className="kind">{r.kind}</span>
              </button>
            ),
          )}
          {rows.length === 0 && only && <div className="empty">No session matches.</div>}
          {rows.length === 0 && !only && <div className="empty">Nothing matches. Enter starts a new session with this as its prompt.</div>}
        </div>
      </div>
    </div>
  );
}
