// The desk's state: the hosts and their agents, a connection per agent per
// host, the sessions, the windows and their tiling. One store; React reads
// it with useSyncExternalStore.

import { useSyncExternalStore } from "react";
import { AcpConn, AcpError, agentURL, onWake, type ConnState } from "./acp";
import { agentOn, connKey, cwdKey, defaultAgentOf, hostPath, migrateWins, sessionKey, sessionName, type AgentInfo, type DundStatus, type HostInfo } from "./hosts";
import { sessionYes, startAsks } from "./agents/zdr";
import { focusedOf, phoneNow, syncMru } from "./phone/model";
import { onBrowserNote } from "./browser/open";
import { applySessionsNote, dropLogged, loggedNow, noteLocation, patchLogged, refreshLogged } from "./recent";
import { modelReconnected, onModelNote, readModel } from "./model/store";
import { liveHooks, liveRetry, liveWake, trustNote, wantsPushes } from "./model/live";
import { GqlError, gql, hostVersions, orOld, routeShape } from "./gql/client";
import {
  ArchiveSessionDocument,
  DeleteSessionDocument,
  DownstreamDocument,
  FollowAgentDocument,
  InstallDunDocument,
  RefreshAgentsDocument,
  RestartEngineDocument,
  SetDefaultAgentDocument,
  SetupDocument,
  SetupModelDocument,
  StartSetupDocument,
  StopAllDocument,
  StopEngineDocument,
  StopLoopDocument,
} from "./gql/graphql";
import { isFavorite, removeFavorite } from "./nav/favorites";
import { touch, type RecentSection } from "./nav/tiers";
import * as drafts from "./drafts";
import { closedLine, letGo, notEmpty, type CloseAnswer } from "./emptyclose";
import { attachFirst, keptOf, reopened, type Kept } from "./sessions";
import { addNote, applyInfo, applyNotes, applyUpdate, CODE_AGENT_CHANGED, endTurn, newSession, queuedMeta, type Item, type Note, type PinIssue, type Session } from "./session";
import { blocksOf, held, merged, queuedId, route, steerCaps, steeredNotes, undelivered, withState, without, type Queued, type SteerCaps } from "./queue";
import * as wm from "./wm";
import { newSessionId } from "./sessionid";
import { KIND_ASK, readAddress, subOf, type Address } from "./address";
import { moveKept, readKept, reconcile, writeKept, type Sent } from "./keptqueue";
import { gwFetch } from "./net";
import * as timings from "./debug/timings";
import * as hostless from "./relay/app";
import { reasonLabel, type Archived, type Reason } from "./close/close";
import { plansNow, refreshPlans, type PlanAsk, type SubTitle } from "./plans/plans";
import { askName, type Res } from "./artifact/res";
import { textKind } from "./artifact/kind";
import { noteOpened } from "./artifact/opened";

/**
 * The side bar's first width (Carl 2026-12-26, the bar grouped by
 * responsibility): wide enough for a row's title and its second line's
 * state and folder; the person's dragged width is kept. A saved 248, the
 * old first width (and the least), is taken as never dragged.
 */
export const SIDENAV_W = 312;
const savedWidth = (w: number | undefined) => (w === undefined || w === 248 ? SIDENAV_W : w);

export type { AgentInfo, HostInfo } from "./hosts";

// Every window but New host and Debug is on a host (hosts.ts). A session has
// two: host, where its agent runs (its ACP connection), and workspace,
// where its files (and later terminals and browser) are: where it started.
// They are equal today; a session moved to another agent or host keeps its
// workspace, so anything about its files uses workspace, never host.
// label: the person's name for a window that is not a chat (its tab's
// Rename…, tiles/TabMenu.tsx), desk state saved with the desk; a chat's
// name is its session's title (recent.ts renameSession).
export type Win = WinOf & { label?: string };
type WinOf =
  | { id: string; kind: "host"; host: string } // tiles/HostWindow.tsx: one per host (docs/dun-acp.md "A window per host")
  | { id: string; kind: "newhost" } // tiles/NewHost.tsx: setting up a host, the same window as a setup
  | { id: string; kind: "hostsec"; host: string } // tiles/HostSecurity.tsx: a host's user, folders, sandbox and trust runs
  | { id: string; kind: "devices" } // tiles/Devices.tsx: the system's devices, the lock, History, Prove isolation
  | { id: string; kind: "plans"; view: PlansView } // plans/PlansWin.tsx: the queue, an ask in full, Your asks, or one plan (one window per desk)
  | { id: string; kind: "artifact"; host: string; ask: string; n: number; name: string; /** A chat's resource as a tab (artifact/ResourceWin.tsx, openResource): the chat's session key; the resource on top, its own chat under it. */ of?: string; /** A file's absolute path (ask "", n -1), whether the chat wrote it or names it, and its plan step. */ path?: string; made?: "wrote" | "refers to"; step?: string; /** Its own chat's session key, once there is one; and how many of its messages were on screen when the tab last showed (its "N new"). */ chat?: string; seen?: number } // artifact/ArtifactWin.tsx: an ask's artifact on its own, beside the discussion (n: the proposal's artifact, -1 the ask's document)
  | { id: string; kind: "overview" } // overview/OverviewWin.tsx: the responsibility-first view — what the person owns, across every plan and host
  | { id: string; kind: "recent"; section: RecentSection } // nav/RecentWin.tsx: one side bar section's Recent, searchable (one per section)
  | { id: string; kind: "usage"; host: string } // usage/UsageWin.tsx: a session's, a run's or a period's tokens and cost, from the host's /usage route (one per host)
  | { id: string; kind: "debug" } // debug/: the debug panel (Ctrl K "Debug panel"; debug.toggle)
  | { id: string; kind: "session"; host: string; workspace: string; agent: string; sessionId: string; cwd: string; /** A start the host has not answered yet (its id made here, sessionid.ts): a reload starts it again (store.ts startSession). */ start?: StartMeta }
  | { id: string; kind: "tool"; host: string; agent: string; sessionId: string; cwd: string; call: string; job?: { id: number; owner: string } } // tools/ToolWin.tsx: one tool call of a session, whole; or one of its background jobs (job: its id and owner, call "job:<owner>:<id>"; tools/JobView.tsx)
  | { id: string; kind: "editor"; host: string; path: string; peek?: boolean } // editor/; peek: opened from the conversation, Back closes it (phone/actions.ts goBack)
  | { id: string; kind: "files"; host: string; root: string; path: string; peek?: boolean } // tiles/FilesTile.tsx; peek as above
  | { id: string; kind: "terminal"; host: string; cwd: string; shell?: string; title?: string } // term/: shell is the gateway's id once started; title, what the shell names itself (OSC 0/2)
  | { id: string; kind: "browser"; host: string; browser: string; agent?: string; sessionId?: string; named?: string; engine?: string } // browser/ (named: the named browser it is in; profile in a layout before 2026-12-17) ("" browser: not opened yet, the chooser)
  | { id: string; kind: "preview"; host: string; path?: string; port?: number; urlPath?: string; peek?: boolean }; // preview/: an HTML file's folder, or a loopback port, on host; peek as above

export type Mode = null | "window" | "resize";

// AuthInfo is the gateway's /auth/info: whether sign-in with the identity
// provider is on, and whether this browser is signed in by a session.
export interface AuthInfo {
  oidc: boolean;
  issuer?: string;
  session: boolean;
  email?: string;
}

export interface State {
  authed: boolean | null; // null: not known yet
  auth: AuthInfo;
  error?: string;
  host: string; // the desk's gateway's own host name
  hosts: HostInfo[]; // /hosts: this host first
  conns: Record<string, ConnState>; // by connKey(host, agent)
  sessions: Record<string, Session>; // by sessionKey(host, agent, id)
  wins: Record<string, Win>;
  layout: wm.Layout;
  mode: Mode;
  sidenav: boolean; // the desktop's side bar shown, else hidden (nav/NavResize.tsx); Ctrl/Cmd+B
  sidenavW: number; // its width (px), at least NAV_MIN: dragged wider at its edge; SIDENAV_W at first
  switcher: boolean;
  switcherOnly?: "sessions"; // the switcher opens on sessions alone (the side bar's All sessions…); it clears it
  desk: string;
  toast?: string;
  toastAction?: ToastAction; // a button in the toast (Undo), while it shows
  phone: boolean; // the phone view (phone/), not the tiles
  mru: string[]; // the windows, most recently used first (phone/model.ts)
  popout: string | null; // this page is one window popped out of the desk (popout.ts): its id
  popped: Record<string, true>; // the desk's windows shown in their own browser window (popout.ts)
  flash?: string; // the window an open found already open: it pulses for FLASH_MS (openOnce)
  popoutDone?: "back" | "closed" | "missing"; // a pop-out whose window went back or closed (when it cannot close itself), or that the desk does not have
  /** What the person sent to a chat not made yet (a discussion before its sub-agent exists), by its pending key: queued at once, kept on this device (keptqueue.ts) and moved into the chat's queue once it exists (adoptPending). */
  pendingQ?: Record<string, Queued[]>;
}

/** The key a popped-out window is kept under in this browser (popout.ts). */
export const POPOUT_KEY = "dun-acp.popout.";

/** The window this page shows on its own (?win=<id>), else null: the desk. */
export const popoutId: string | null = typeof location !== "undefined" ? new URLSearchParams(location.search).get("win") || null : null;

let state: State = {
  authed: null,
  auth: { oidc: false, session: false },
  host: location.host,
  hosts: [],
  conns: {},
  sessions: {},
  wins: {},
  layout: wm.empty,
  mode: null,
  sidenav: true,
  sidenavW: SIDENAV_W,
  switcher: false,
  desk: "Main",
  phone: phoneNow() && !popoutId, // a pop-out is one tile, however narrow
  mru: [],
  popout: popoutId,
  popped: {},
};

const subs = new Set<() => void>();

export function get(): State {
  return state;
}

export function set(patch: Partial<State> | ((s: State) => Partial<State>)) {
  const p = typeof patch === "function" ? patch(state) : patch;
  const was = state.sessions;
  state = { ...state, ...p };
  if ("sessions" in p && p.sessions !== was) keepQueues(was, state.sessions);
  // The tab each folded tile shows, kept with the saved layout (wm.remember).
  if ("layout" in p && deskFit && !state.phone) state.layout = wm.remember(state.layout, deskFit);
  if ("layout" in p || "wins" in p) state.mru = syncMru(state.mru, Object.keys(state.wins), focusedOf(state.layout));
  for (const f of subs) f();
  if ("layout" in p || "wins" in p || "mru" in p || "sidenav" in p || "sidenavW" in p) saveSoon();
  if ("layout" in p || "wins" in p) attachShown();
}

/** Calls f after every change; returns the unsubscribe. */
export function subscribe(f: () => void): () => void {
  subs.add(f);
  return () => subs.delete(f);
}

export function useStore<T>(sel: (s: State) => T): T {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => sel(state),
    () => sel(state), // server rendering (tests)
  );
}

function setSession(key: string, f: (s: Session) => Session) {
  set((st) => (st.sessions[key] ? { sessions: { ...st.sessions, [key]: f(st.sessions[key]) } } : {}));
}

// ---- The composer's queue, kept on this device (keptqueue.ts) until the
// host has each message: written whenever a session's queue changes, and
// with the prompts on their way (sent) until their turn answers.

// This page's prompts on their way, by session; and what an earlier page
// sent that its host had not answered (kept), checked against the log once
// it loads.
const sentOf = new Map<string, Sent[]>();
const sentBefore = new Map<string, Sent[]>();

function keepQueues(was: Record<string, Session>, now: Record<string, Session>) {
  for (const [k, v] of Object.entries(now)) if (was[k]?.queued !== v.queued) keepQueue(k);
}

function keepQueue(key: string) {
  const s = state.sessions[key];
  if (!s) return;
  writeKept(key, { queued: held(s.queued), sent: [...(sentBefore.get(key) ?? []), ...(sentOf.get(key) ?? [])] });
}

/** A session's record made on this page: what this device kept for it,
 *  the held messages first, the sent ones checked against its log once it
 *  loads (reconciled). */
function withKept(v: Session): Session {
  const k = readKept(v.key);
  if (k.sent.length) sentBefore.set(v.key, k.sent);
  return k.queued.length ? { ...v, queued: [...k.queued, ...v.queued.filter((q) => !k.queued.some((x) => x.id === q.id))] } : v;
}

/** The session's log is in: a message an earlier page sent that the log
 *  has was delivered and is forgotten; one it does not have is held again,
 *  to go next. Never this page's own prompts (they are answered). */
function reconciled(key: string, v: Session): Session {
  const sent = sentBefore.get(key);
  if (!sent?.length) return v;
  sentBefore.delete(key);
  const q = reconcile({ queued: held(v.queued), sent }, v.items);
  const rest = v.queued.filter((x) => x.state !== "queued");
  return { ...v, queued: [...rest, ...q] };
}

/** A toast's one button: Undo after removing sessions from the list. */
export interface ToastAction {
  label: string;
  run: () => void;
}

let toastTimer: ReturnType<typeof setTimeout> | undefined;
/** Shows text at the bottom for a while (ms), with a button if action is given. */
export function toast(text: string, action?: ToastAction, ms = action ? 6000 : 3000) {
  set({ toast: text, toastAction: action });
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => set({ toast: undefined, toastAction: undefined }), ms);
}

/** The toast's button was pressed: it runs once, and the toast goes. */
export function runToastAction() {
  const a = state.toastAction;
  clearTimeout(toastTimer);
  set({ toast: undefined, toastAction: undefined });
  a?.run();
}

// ---- hosts

/** host's row of /hosts, if the gateway knows it. */
export function hostInfo(host: string, st = state): HostInfo | undefined {
  return st.hosts.find((h) => h.name === host);
}

/** This gateway's own host's agents. */
export function selfAgents(st = state): AgentInfo[] {
  return hostInfo(st.host, st)?.agents ?? [];
}

/** A host's home directory: where a new session starts by default. */
export function homeOf(host: string, st = state): string {
  return hostInfo(host, st)?.home ?? "";
}

/** The directory the last new session with agent on host started in. */
export function lastCwd(host: string, agent: string): string {
  const v = localStorage.getItem(cwdKey(host, agent));
  if (v) return v;
  // Before hosts, the desk kept one per agent, on its own host.
  return host === state.host ? (localStorage.getItem("dun-acp.cwd." + agent) ?? "") : "";
}

export function rememberCwd(host: string, agent: string, cwd: string) {
  localStorage.setItem(cwdKey(host, agent), cwd);
}

/**
 * Drives dun's model setup for a dun agent on host from the desk: dun
 * --setup's steps (provider URL, optional key, model) over
 * POST /h/<host>/setup-model — host-routed like every host's routes, so a
 * relay-only host works. The key rides only in this request: it is never
 * stored (not in the store, not in localStorage) and never echoed back
 * (the reply carries keySet, not the key). After a save the hosts are
 * fetched again, so the agent shows configured — re-detection needs
 * nothing, /agents reads dun's config per request. Returns the problem
 * if there was one, null when the setup saved.
 */
export async function setupModel(host: string, url: string, key: string, model: string): Promise<string | null> {
  const why = await orOld<string | null>(
    host,
    () => gql(host, SetupModelDocument, { body: { url, key, model } }).then(
      () => null,
      (e) => {
        if (e instanceof GqlError) return e.message || `setup-model: ${e.status}`;
        throw e;
      },
    ),
    async () => {
      const r = await api(hostPath(host, "setup-model"), {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ url, key, model }),
      });
      return r.ok ? null : (await r.text()) || `setup-model: ${r.status}`;
    },
  ).catch((e) => (e as Error).message);
  if (why !== null) return why;
  await refreshHosts().catch(() => {});
  return null;
}

// ---- the gateway

async function api(path: string, init?: RequestInit): Promise<Response> {
  const r = await gwFetch(path, { credentials: "same-origin", ...init });
  if (r.status === 401) {
    set({ authed: false });
    throw new Error("not logged in");
  }
  return r;
}

export async function loadAuthInfo() {
  try {
    const r = await gwFetch("/auth/info", { credentials: "same-origin" });
    if (r.ok) set({ auth: { oidc: false, session: false, ...(await r.json()) } });
  } catch {
    // an older gateway, or none: the token form is enough
  }
}

/** Asks the gateway for its hosts again (each with its agents, or why it is unreachable). */
export async function refreshHosts(fresh = false): Promise<void> {
  const r = await api(fresh ? "/hosts?fresh=1" : "/hosts"); // fresh: past the gateway's probe cache (Try again)
  if (!r.ok) throw new Error(`/hosts: ${r.status}`);
  const j = await r.json();
  const hosts: HostInfo[] = j.hosts ?? [];
  for (const h of hosts) if (h.os) localStorage.setItem(HOST_OS_KEY + h.name, h.os); // for the restart line while it is down
  hostVersions(hosts); // a host whose version changed is asked for /api/ again (gql/client.ts)
  set({ authed: true, hosts, host: j.self || location.host });
}

const HOST_OS_KEY = "dun-acp.hostos.";

/** A host's OS as its gateway last said (gateway mode), "" not known. */
export const hostOS = (name: string) => localStorage.getItem(HOST_OS_KEY + name) ?? "";

/** Removes a host from the gateway's hosts.json (gateway mode: the desk's "Remove from hosts.json"). */
export async function unlistHost(name: string): Promise<void> {
  const r = await api(`/hosts/${encodeURIComponent(name)}`, { method: "DELETE" });
  if (!r.ok) throw new Error((await r.text()).trim() || `the gateway answered ${r.status}`);
  localStorage.removeItem(HOST_OS_KEY + name);
  await refreshHosts(true);
}

// ---- a host's agents (internal/acpgw/agents.go)

/** host's row with what its /agents (or an action's answer) says now. */
function patchHost(name: string, a: any) {
  set((st) => ({
    hosts: st.hosts.map((h) =>
      h.name !== name
        ? h
        : { ...h, agents: a.agents ?? h.agents, defaultAgent: a.defaultAgent, failed: a.failed, agentSetup: a.agentSetup, install: a.install, detected: a.detected, updates: a.updates ?? h.updates, dund: a.dund },
    ),
  }));
}

/** The Longs in GET /agents' answer, as numbers (gql/client.ts routeShape). */
const AGENTS_LONGS = ["available", "done", "older", "total", "waiting"] as const;

/** POST /agents/<act>'s mutation (apiops.go registerHostOps). Slow ones (a detection) go alone. */
function agentsOp(host: string, action: string, body: { id?: string; kind?: string }): Promise<any> {
  const vars = { body };
  const shape = (a: unknown) => routeShape<any>(a, AGENTS_LONGS);
  const alone = { alone: true };
  switch (action) {
    case "refresh":
      return gql(host, RefreshAgentsDocument, {}, alone).then((d) => shape(d.dun.v1.refreshAgents));
    case "default":
      return gql(host, SetDefaultAgentDocument, vars).then((d) => shape(d.dun.v1.setDefaultAgent));
    case "follow":
      return gql(host, FollowAgentDocument, vars, alone).then((d) => shape(d.dun.v1.followAgent));
    default:
      return gql(host, InstallDunDocument, vars).then((d) => shape(d.dun.v1.installDun));
  }
}

async function agentsCall(host: string, action?: string, body?: { id?: string; kind?: string }): Promise<any> {
  const route = async () => {
    const init: RequestInit | undefined = action ? { method: "POST", body: JSON.stringify(body ?? {}), headers: { "Content-Type": "application/json" } } : undefined;
    const r = await api(hostPath(host, action ? `agents/${action}` : "agents"), init);
    if (!r.ok) throw new Error((await r.text()).trim() || `${r.status}`);
    return r.json();
  };
  const a = action ? await orOld(host, () => agentsOp(host, action, body ?? {}), route) : await route();
  patchHost(host, a);
  return a;
}

/** Finds host's agents again (what failed is tried again). */
export function refreshAgents(host: string): Promise<any> {
  return agentsCall(host, "refresh");
}

/** Makes id the agent New session on host starts with. */
export function setDefaultAgent(host: string, id: string): Promise<any> {
  return agentsCall(host, "default", { id });
}

/** Moves id's sessions whose dun acp is an older build to the dun installed, now; one in a turn moves at its end. */
export function followBridges(host: string, id: string): Promise<any> {
  return agentsCall(host, "follow", { id });
}

/**
 * Installs dun on host from its signed release (the host checks it), and
 * follows the install until it is done; the host's row then lists it.
 */
export async function installDun(host: string): Promise<void> {
  try {
    await agentsCall(host, "install", { kind: "dun" });
  } catch (e) {
    toast(`Install dun on ${host}: ${(e as Error).message}`);
    return;
  }
  for (;;) {
    await new Promise((r) => setTimeout(r, 600));
    let a: any;
    try {
      a = await agentsCall(host);
    } catch {
      continue; // the host may be busy; asked again
    }
    if (a.install?.state === "running") continue;
    if (a.install?.state === "done") toast(`dun ${a.install.version ?? ""} is installed on ${host}.`);
    return;
  }
}

// ---- setup mode (internal/acpgw/setup.go): a host whose gateway has no dund it can use

/** host's dund as its gateway says now; in setup mode it serves no agent. */
function patchDund(host: string, d: DundStatus) {
  set((st) => ({ hosts: st.hosts.map((h) => (h.name === host ? { ...h, dund: d, agents: d.up ? h.agents : [] } : h)) }));
}

/** dund is usable on host again: its agents and its model are read now, no reload. */
async function leftSetup(host: string) {
  await refreshHosts(true).catch(() => {});
  await readModel(host, true);
  liveRetry(host); // its subscriptions, refused in setup mode (model/live.ts)
}

/** A _dun/model push with "setup": the host entered setup mode, or left it. */
export function onSetupNote(host: string, d: DundStatus) {
  if (d.up) return void leftSetup(host);
  patchDund(host, d);
}

const following = new Map<string, { ac: AbortController; n: number }>();

/**
 * Follows host's setup mode while a screen shows it: the query
 * setup(wait) or GET /setup?wait=1 (setupRead) answers when the status
 * changes (no timer of the desk's own). Ends when
 * dund is usable (the host's agents and model are read then), when the
 * last screen showing it stops, or on an error (the host's row keeps what
 * it said last).
 */
export function followSetup(host: string): () => void {
  let f = following.get(host);
  if (f) f.n++;
  else {
    const ac = new AbortController();
    const mine = { ac, n: 1 };
    f = mine;
    following.set(host, mine);
    void (async () => {
      let key = hostsNow().find((h) => h.name === host)?.dund?.key ?? "";
      try {
        while (!ac.signal.aborted) {
          const d = await setupRead(host, key, ac.signal);
          if (!d) return;
          key = d.key ?? "";
          if (d.up) return void (await leftSetup(host));
          patchDund(host, d);
        }
      } catch {
        /* stopped, or the host is out of reach: its row stays as it was */
      } finally {
        if (following.get(host) === mine) following.delete(host);
      }
    })();
  }
  const held = f;
  let done = false;
  return () => {
    if (done) return;
    done = true;
    if (--held.n === 0) {
      held.ac.abort();
      if (following.get(host) === held) following.delete(host);
    }
  };
}

/** DundStatus' Long fields (gat's decimal strings). */
const setupLongs = ["done", "total"] as const;

/**
 * Host's setup status once it changes from key (the query setup(wait)
 * where the path serves /api/, else GET /setup?wait=1); undefined when
 * the host refused (the follower stops). Throws when stopped or not
 * reached.
 */
async function setupRead(host: string, key: string, signal: AbortSignal): Promise<DundStatus | undefined> {
  return orOld(
    host,
    async () => {
      try {
        return routeShape<DundStatus>((await gql(host, SetupDocument, { wait: true, have: key }, { signal })).dun.v1.setup, setupLongs);
      } catch (e) {
        if (e instanceof GqlError && e.status === 401) set({ authed: false });
        if (e instanceof GqlError && e.status) return undefined;
        throw e;
      }
    },
    async () => {
      const r = await api(hostPath(host, `setup?wait=1&have=${encodeURIComponent(key)}`), { signal });
      return r.ok ? ((await r.json()) as DundStatus) : undefined;
    },
  );
}

/** The setup row's action: Set up (install dun if missing, start dund) or Restart an old dund (the mutation startSetup where the path serves /api/, else POST /setup). */
export async function setupDund(host: string): Promise<void> {
  let d: DundStatus;
  try {
    d = await orOld(
      host,
      // Alone: an install or a start is slow.
      () =>
        gql(host, StartSetupDocument, {}, { alone: true }).then(
          (x) => routeShape<DundStatus>(x.dun.v1.startSetup, setupLongs),
          (e) => {
            if (e instanceof GqlError && e.status === 401) set({ authed: false });
            throw e;
          },
        ),
      async () => {
        const r = await api(hostPath(host, "setup"), { method: "POST" });
        if (!r.ok) throw new Error((await r.text()).trim() || String(r.status));
        return (await r.json()) as DundStatus;
      },
    );
  } catch (e) {
    return void toast(`dund on ${host}: ${(e as Error).message}`);
  }
  if (d.up) return leftSetup(host);
  patchDund(host, d);
}

const hostsNow = () => get().hosts;

export async function boot() {
  if (await hostless.detect()) {
    // The hostless app: no gateway of its own; its system's hosts, through
    // the relay (relay/app.ts). With no system yet, App shows the first
    // visit (relay/ui.tsx), which calls afterSystem.
    set({ auth: { oidc: false, session: false } });
    const ready = await hostless.load();
    // Locked (relay/ui.tsx Locked): the desk boots once it is unlocked.
    hostless.onUnlock(() => void afterSystem());
    if (!ready) {
      set({ authed: true });
      return;
    }
    return afterSystem();
  }
  await loadAuthInfo();
  try {
    await refreshHosts();
  } catch (e) {
    if (state.authed !== false) set({ error: String(e) });
    return;
  }
  await loadDesk();
}

/** The hostless app has a system now (made, joined or loaded): its hosts and the desk. */
export async function afterSystem() {
  set({ authed: true });
  await refreshHosts().catch((e) => set({ error: String(e) }));
  if (!loaded) await loadDesk();
}

export async function login(token: string): Promise<string | null> {
  const r = await gwFetch("/login", { method: "POST", body: token, credentials: "same-origin" });
  if (!r.ok) return (await r.text()) || `login: ${r.status}`;
  set({ authed: null });
  await boot();
  return null;
}

// signIn goes to the identity provider, which comes back to the desk.
export function signIn() {
  location.assign("/auth/login?return=" + encodeURIComponent(location.pathname + location.search));
}

// logOut ends the signed-in session and shows the login page.
export async function logOut() {
  await gwFetch("/auth/logout", { method: "POST", credentials: "same-origin" });
  location.assign("/");
}

// ---- desks

interface Saved {
  v: 1;
  layout: wm.Layout;
  wins: Record<string, Win>;
  mru?: string[];
  hints?: boolean; // an older desk's key hints bar, no longer shown: read and ignored
  sidenav?: boolean;
  sidenavW?: number;
  kept?: Kept[]; // sessions with no window, still running (sessions.ts)
}

let saveTimer: ReturnType<typeof setTimeout> | undefined;
let loaded = false;
function saveNow(keepalive = false) {
  clearTimeout(saveTimer);
  saveTimer = undefined;
  if (state.popout) return; // a pop-out shows the desk's window; the desk is the desk's to save
  const body: Saved = { v: 1, layout: wm.unzoom(state.layout), wins: state.wins, mru: state.mru, sidenav: state.sidenav, sidenavW: state.sidenavW, kept: keptOf(state) };
  void api(`/desks/${encodeURIComponent(state.desk)}`, { method: "PUT", body: JSON.stringify(body), keepalive }).catch(() => {});
}
function saveSoon() {
  if (!loaded) return;
  clearTimeout(saveTimer);
  saveTimer = setTimeout(() => saveNow(), 400);
}
// A change still waiting is saved as the page goes: a reload, a closed
// tab, or a phone switching to another app.
if (typeof addEventListener === "function") {
  const flush = () => saveTimer !== undefined && saveNow(true);
  addEventListener("pagehide", flush);
  addEventListener("visibilitychange", () => document.visibilityState === "hidden" && flush());
}

async function loadDesk() {
  if (state.popout) return loadPopout(state.popout);
  let saved: Saved | null = null;
  try {
    const r = await api(`/desks/${encodeURIComponent(state.desk)}`);
    if (r.ok) saved = await r.json();
  } catch {
    /* a new desk */
  }
  // A desk saved with every window closed stays empty (App.tsx's empty
  // desk); its closed sessions are kept.
  if (saved?.v === 1 && saved.layout) {
    // Windows saved before they named a host are on this one.
    const wins = migrateWins(saved.wins, state.host);
    // The windows' sessions are attached (the focused one first, a few at
    // a time); the kept ones are held as they were saved, not attached,
    // until a window shows them, but for those that were busy
    // (docs/dun-acp.md "Attaching on a reconnect").
    const kept = (saved.kept ?? []).filter((k) => !Object.values(wins).some((w) => w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === sessionKey(k.host, k.agent, k.sessionId)));
    set((st) => {
      const sessions = { ...st.sessions };
      for (const k of kept) {
        const key = sessionKey(k.host, k.agent, k.sessionId);
        if (!sessions[key]) sessions[key] = withKept({ ...newSession(k.sessionId, k.agent, k.cwd, k.host, k.workspace || k.host), title: k.title, connected: false, detached: !k.busy || undefined });
      }
      return { sessions };
    });
    const sw = Object.values(wins).filter((w): w is Extract<Win, { kind: "session" }> => w.kind === "session");
    const order = attachFirst({ wins, layout: saved.layout, sessions: {} }, sw.map((w) => sessionKey(w.host, w.agent, w.sessionId)), () => false);
    const rank = (w: Extract<Win, { kind: "session" }>) => {
      const i = order.indexOf(sessionKey(w.host, w.agent, w.sessionId));
      return i < 0 ? order.length : i;
    };
    set({ wins, layout: saved.layout, mru: saved.mru ?? [], sidenav: saved.sidenav ?? true, sidenavW: savedWidth(saved.sidenavW) });
    for (const w of sw.sort((a, b) => rank(a) - rank(b))) reattach(w);
    for (const k of kept) if (k.busy) void load(k.host, k.agent, k.sessionId, k.cwd, true, k.workspace || k.host);
  }
  // A new desk opens empty: the side navigation (nav/SideNav.tsx) lists the
  // hosts and their agents, and the empty desk offers a new session. The
  // hosts window is still in the switcher and among the empty desk's tools.
  loaded = true;
}

/**
 * A pop-out's one window (popout.ts): as the desk left it in this browser
 * when it popped it out, else as the saved desk has it. Only its own
 * session is attached; nothing is saved.
 */
async function loadPopout(id: string) {
  let win: Win | undefined;
  try {
    win = JSON.parse(localStorage.getItem(POPOUT_KEY + id) ?? "null") ?? undefined;
  } catch {
    /* not kept: the saved desk's */
  }
  if (!win) {
    try {
      const r = await api(`/desks/${encodeURIComponent(state.desk)}`);
      if (r.ok) win = ((await r.json()) as Saved).wins?.[id];
    } catch {
      /* none */
    }
  }
  loaded = true;
  if (!win) return set({ popoutDone: "missing" });
  const wins = migrateWins({ [id]: win }, state.host);
  set({ wins, layout: wm.open(wm.empty, id), sidenav: false });
  const w = wins[id];
  if (w?.kind === "session") reattach(w);
}

// ---- agents and sessions

const conns = new Map<string, AcpConn>();

function conn(host: string, agent: string): AcpConn {
  const key = connKey(host, agent);
  let c = conns.get(key);
  if (c) return c;
  c = new AcpConn(`${agent} @ ${host}`, {
    notify: (method, p) => onNotify(host, agent, method, p),
    request: (method, p, id) => onRequest(host, agent, method, p, id),
    state: (s) => onConnState(host, agent, s),
  }, agentURL(host, agent), () => wantsPushes(host));
  conns.set(key, c);
  c.start();
  return c;
}

// The subscriptions (model/live.ts) set whether host's connections ask for
// ACP's host-wide pushes, and carry the setup note as the push does.
liveHooks({
  pushes: async (host) => {
    await Promise.all([...conns].filter(([k]) => k.startsWith(host + "/")).map(([, c]) => c.askPushes?.()));
  },
  setup: (host, d) => onSetupNote(host, d),
});
onWake(liveWake);

/** Tests only: host's agent's connection went s (closed, or open again). */
export function connStateForTest(host: string, agent: string, s: ConnState) {
  onConnState(host, agent, s);
}

/** Tests only: host's agent's connection is c (a fake with a state and request). */
/** Keeps a question this desk answered, folded to one line in the session's log (forms/ChoiceList.tsx Answered). */
export function noteAnswered(key: string, item: Extract<Item, { kind: "answered" }>) {
  setSession(key, (s) => ({ ...s, items: [...s.items, item] }));
}

/** Takes a gateway's notification as a connection would (tests). */
export function handleNotifyForTest(host: string, agent: string, method: string, p: any) {
  onNotify(host, agent, method, p);
}

/** Takes a gateway's request as a connection would (tests): what the desk answers. */
export function handleRequestForTest(host: string, agent: string, method: string, p: any, rid = ""): Promise<unknown> {
  return onRequest(host, agent, method, p, rid);
}

/** Brings back a saved session window as a page load does (tests). */
export function reattachForTest(w: Extract<Win, { kind: "session" }>) {
  reattach(w);
}

export function setConnForTest(host: string, agent: string, c: Pick<AcpConn, "state" | "request"> | null) {
  if (c) conns.set(connKey(host, agent), c as AcpConn);
  else conns.delete(connKey(host, agent));
}

function whenOpen(c: AcpConn): Promise<void> {
  if (c.state === "open") return Promise.resolve();
  return new Promise((resolve) => {
    const f = () => {
      if (c.state === "open") {
        subs.delete(f);
        resolve();
      }
    };
    subs.add(f);
  });
}

function onConnState(host: string, agent: string, s: ConnState) {
  set((st) => ({ conns: { ...st.conns, [connKey(host, agent)]: s } }));
  const mine = Object.values(state.sessions).filter((x) => x.host === host && x.agent === agent && !x.ended);
  if (s === "closed") {
    for (const x of mine) if (x.ask) asked.add(x.key); // attached at once when it is back: the question is asked again
    for (const x of mine) setSession(x.key, (v) => ({ ...v, connected: false, ask: undefined }));
    for (const k of pendingAsks.keys()) if (k.startsWith(connKey(host, agent) + " ")) pendingAsks.delete(k); // asked again on reattach
  }
  if (s === "open") {
    void modelReconnected(host).then(() => liveRetry(host)); // the host's model's changes missed while it was down (model/store.ts); then its subscriptions, if they are down (model/live.ts)
    noSteer.delete(connKey(host, agent)); // maybe another agent now: try again
    // Reattach: the gateway replays what we missed and re-asks open
    // questions. Only what a window shows and what is busy, a few at a
    // time; the rest stay as they were, not attached, until a window shows
    // them (docs/dun-acp.md "Attaching on a reconnect").
    const down = mine.filter((x) => !x.connected && !x.pin);
    const now = attachFirst(state, down.map((x) => x.key), busy);
    const go = new Set(now);
    for (const x of down) if (!go.has(x.key) && !loading.has(x.key)) detach(x.key);
    for (const k of now) attach(k);
  }
}

// ---- Attaching (docs/dun-acp.md "Attaching on a reconnect")
//
// A session/load of a session its gateway does not hold (it restarted)
// starts the session's agent, so a desk that attached every session it
// holds on a reconnect woke them all at once: sixty engines in a second on
// 2026-12-11, which swamped dund and the provider. The desk attaches at
// once only the sessions a window shows and those busy (working, or with
// a question open), the focused one first and at most ATTACH_AT_ONCE
// session/loads at a time; the others are held as they were, detached,
// and attached when a window shows them.

/** How many session/loads the desk has on the way at once. */
export const ATTACH_AT_ONCE = 3;

let attachingNow = 0;
const attachWait: (() => void)[] = [];

/** Waits for one of the ATTACH_AT_ONCE places; first: ahead of those waiting (the person opened it). Returns its release. */
function attachSlot(first: boolean): Promise<() => void> {
  return new Promise((resolve) => {
    const go = () => {
      attachingNow++;
      let done = false;
      resolve(() => {
        if (done) return;
        done = true;
        attachingNow--;
        attachWait.shift()?.();
      });
    };
    if (attachingNow < ATTACH_AT_ONCE) go();
    else if (first) attachWait.unshift(go);
    else attachWait.push(go);
  });
}

// Sessions that had a question open when their connection closed: busy,
// so attached at once when it is back.
const asked = new Set<string>();

/** Working, or waiting on the person: attached at once, window or not. */
function busy(s: Session): boolean {
  return s.working || !!s.ask || asked.has(s.key);
}

/** Whether session key is attached at once rather than when a window shows it. */
function wanted(key: string): boolean {
  return attachFirst(state, [key], busy).length > 0;
}

/** Holds session key as it is, not attached, until a window shows it. */
function detach(key: string) {
  const r = retries.get(key);
  if (r) clearTimeout(r.t);
  retries.delete(key);
  setSession(key, (v) => ({ ...v, connected: false, retry: undefined, detached: true }));
}

/** Attaches session key (session/load) unless it is, or cannot be. */
function attach(key: string, first = false) {
  const s = state.sessions[key];
  if (!s || s.ended || s.connected || s.pin || s.starting || loading.has(key)) return; // a starting one is its start's (beginStart)
  void load(s.host, s.agent, s.id, s.cwd, true, s.workspace, undefined, first);
}

/** Attaches the detached sessions a window on the desk shows, ahead of the others. */
function attachShown() {
  for (const w of Object.values(state.wins)) {
    if (w.kind !== "session") continue;
    const key = sessionKey(w.host, w.agent, w.sessionId);
    if (state.sessions[key]?.detached && !loading.has(key) && wm.leafOf(state.layout, w.id)) attach(key, true);
  }
}

function onNotify(host: string, agent: string, method: string, p: any) {
  if (method === "$/cancel_request") return withdrawn(host, agent, p?.requestId); // answered on another desk, or the agent withdrew it
  if (method === "_dunacp/sessions") return applySessionsNote(host, p); // the side bar's rows and loops (recent.ts)
  if (method === "_dun/model" && p?.setup) return onSetupNote(host, p.setup); // the host entered or left setup mode
  if (method === "_dun/model") return onModelNote(host, p); // the host's model's changes (model/store.ts)
  if (method === "_dunacp/trust") return trustNote(host, p?.event); // the host's trust changed (model/live.ts: once, whichever path brought it)
  // A proposal revised or withdrawn (internal/acp/proposaledit.go): the asks are read again now, so the card shows the new version, or goes.
  if (method === "_dun/proposal_edit") return void refreshPlans(host, true);
  if (!p?.sessionId) return;
  timings.note(host, agent, method, p); // the debug panel's Timings (debug/)
  if (method === "_dunacp/browser") return onBrowserNote(host, agent, p); // the agent used its browser
  const key = sessionKey(host, agent, p.sessionId);
  // Not logged, so not in a replay: what dun says of a queued message is
  // taken as it comes, a load running or not.
  if (method === "_dun/steering") return onSteering(key, p);
  // A replay (session/load) is folded in at once when it is answered.
  const replay = replays.get(key);
  if (replay) {
    replay.push({ method, params: p });
    return;
  }
  if (!state.sessions[key]) return;
  // _dun/queue (a message dun queued while a turn runs) needs no case here:
  // it falls through to applyNotes below, which draws its row in the
  // conversation (session.ts). The strip above the composer carries this
  // desk's own held and steering messages, which dun never says in
  // _dun/queue, so no message is drawn twice.
  // Another desk closed or deleted it (internal/acpgw/archive.go): this one lets it go too.
  if (method === "_dunacp/session_mark" && (p.archived || p.deleted)) return dropSession(key);
  setSession(key, (s) => applyNotes(s, [{ method, params: p }], Date.now()));
  if (method === "_dunacp/prompt_done") void drain(key); // another desk's turn ended
  if (method === "_dunacp/agent_exited") retryLoad(key); // reattach: session/load starts it again
}

// Reattaching after the agent stopped, or after a session/load failed:
// retried with backoff until it works or the person ends the session.
// Messages typed meanwhile wait in the queue and are sent once it is back.
const retries = new Map<string, { n: number; t: ReturnType<typeof setTimeout> }>();
const RETRY_MS = [250, 500, 1000, 2000, 4000]; // as the connection's (acp.ts RETRY_MAX_MS)
function retryLoad(key: string) {
  const r = retries.get(key);
  if (r) clearTimeout(r.t);
  const n = r ? r.n + 1 : 0;
  const t = setTimeout(() => {
    const s = state.sessions[key];
    if (!s || s.ended || s.connected || s.pin) {
      retries.delete(key);
      return;
    }
    if (!wanted(key)) return detach(key); // its window closed meanwhile: attached when one shows it
    void load(s.host, s.agent, s.id, s.cwd, true, s.workspace);
  }, RETRY_MS[Math.min(n, RETRY_MS.length - 1)]);
  retries.set(key, { n, t });
}

/** Resumes an ended session: session/load starts its agent again (dun reattaches; others are rebuilt from the log). */
export function resume(key: string) {
  const s = state.sessions[key];
  if (!s) return;
  setSession(key, (v) => ({ ...v, ended: undefined, connected: false, retry: undefined, pin: undefined, stopped: 1 }));
  retryNow(key);
}

/**
 * Not now, for a session whose install is gone or changed: its windows
 * close; it stays in the session list as it is, and opening it again asks
 * again.
 */
export function leavePinned(key: string) {
  for (const w of Object.values(state.wins)) if (w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === key) closeWin(w.id);
}

/**
 * Goes on with a session whose install is gone or changed (its pin) on
 * target, the host's default unless named: the same agent as it is now, or
 * another, which the session moves to (the gateway moves its log, and
 * rebuilds it there). The session's windows follow it.
 */
export async function continueOn(key: string, target?: string) {
  const s = state.sessions[key];
  if (!s?.pin) return;
  const to = target ?? s.pin.default?.id;
  if (!to) return;
  const pin = s.pin;
  if (to === s.agent) {
    setSession(key, (v) => ({ ...v, pin: undefined, retry: undefined, ended: undefined }));
    const err = await load(s.host, s.agent, s.id, s.cwd, true, s.workspace, { accept: true });
    if (err) setSession(key, (v) => ({ ...v, pin: { ...pin, failed: err } }));
    return;
  }
  const nkey = sessionKey(s.host, to, s.id);
  set((st) => {
    const sessions = { ...st.sessions };
    delete sessions[key];
    sessions[nkey] = { ...s, key: nkey, agent: to, pin: undefined, connected: false, retry: undefined, ended: undefined };
    const wins = { ...st.wins };
    for (const w of Object.values(wins)) if (w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === key) wins[w.id] = { ...w, agent: to };
    return { sessions, wins };
  });
  const err = await load(s.host, to, s.id, s.cwd, true, s.workspace, { from: s.agent });
  if (!err) return;
  // Not moved: back where it was, saying why.
  set((st) => {
    const sessions = { ...st.sessions };
    const moved = sessions[nkey];
    delete sessions[nkey];
    sessions[key] = { ...(moved ?? s), key, agent: s.agent, connected: false, pin: { ...pin, failed: err } };
    const wins = { ...st.wins };
    for (const w of Object.values(wins)) if (w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === nkey) wins[w.id] = { ...w, agent: s.agent };
    return { sessions, wins };
  });
}

/** Reattaches session key now (the "Retry now" on a session that is reconnecting). */
export function retryNow(key: string) {
  const r = retries.get(key);
  if (r) clearTimeout(r.t);
  retries.delete(key);
  const s = state.sessions[key];
  if (s && !s.ended) void load(s.host, s.agent, s.id, s.cwd, true, s.workspace);
}

// The agent's open questions, by connection and request id: withdrawn
// ($/cancel_request) when another desk answered first or the agent took
// it back. Every desk on a session has the question; the first answer wins
// (internal/acpgw/forms.go).
const pendingAsks = new Map<string, { key: string; reject: (e: Error) => void }>();

function onRequest(host: string, agent: string, method: string, p: any, rid = ""): Promise<unknown> {
  const key = p?.sessionId ? sessionKey(host, agent, p.sessionId) : "";
  const isAsk = method === "session/request_permission" || method === "elicitation/create";
  if (isAsk && key && !state.sessions[key]) {
    // A session this desk does not hold (closed, or not loaded yet): not
    // answered. A gateway up to v0.25.0 failed the request on the last
    // desk's error, and dun then parked its question as text:
    // the ask_user ran on with nothing in Waiting on you (Carl
    // 2026-12-17). Left open, it stays a live ask, answered from the Asks.
    return new Promise(() => {});
  }
  if (method === "session/request_permission" && p?._meta?.["dunacp/proposal"]) {
    // A pending proposal, asked of every ACP client by the gateway
    // (internal/acpgw/proposalperm.go): the desk has it as the proposal
    // card from /plans, answered there, and the gateway withdraws this.
    // Not shown as a chat line; the card is fetched now.
    void refreshPlans(host, true);
    return new Promise(() => {});
  }
  if (isAsk && key && state.sessions[key]) {
    const pk = connKey(host, agent) + " " + rid;
    // Sent again after a session/load: the desk shows it already.
    if (rid && pendingAsks.has(pk) && state.sessions[key].ask?.rid === rid) return new Promise(() => {});
    return new Promise((resolve, reject) => {
      pendingAsks.set(pk, { key, reject });
      setSession(key, (s) => ({
        ...s,
        ask: {
          method,
          params: p,
          rid,
          answer: (result) => {
            pendingAsks.delete(pk);
            touch(key); // answered: back to the side bar's Active (nav/tiers.ts)
            setSession(key, (v) => (v.ask?.rid === rid ? { ...v, ask: undefined } : v));
            resolve(result);
          },
        },
      }));
    });
  }
  return Promise.reject(new AcpError({ code: -32601, message: `the desk does not handle ${method}` }));
}

function withdrawn(host: string, agent: string, requestId: unknown) {
  const rid = JSON.stringify(requestId);
  const pk = connKey(host, agent) + " " + rid;
  const a = pendingAsks.get(pk);
  if (!a) return;
  pendingAsks.delete(pk);
  setSession(a.key, (v) => (v.ask?.rid === rid ? { ...v, ask: undefined } : v));
  a.reject(new AcpError({ code: -32800, message: "withdrawn" }));
}

// Sessions with a session/load on the way, so a reconnect does not ask twice.
const loading = new Set<string>();

// The notifications of a session/load's replay, by session key, until it
// is answered: a long log is then one change of state and one render, not
// one per message (docs/dun-acp.md, "Long sessions").
const replays = new Map<string, Note[]>();

// The newest window a windowed session/load asks for (the gateway's
// _dun/window; internal/acpgw/window.go): its entries coalesce, so 400 of
// them is a screenful or two of a long session, not the whole log.
const WINDOW_ENTRIES = 400;

// One older page at a time per session, so a scroll-up burst asks once.
const olderLoading = new Set<string>();

/** Pages an older window of a windowed load in from the gateway
 *  (_dun/session_window): the entries below the session's first seq, folded
 *  and put above what is shown. The tile's scroll anchoring keeps the view. */
export async function loadOlder(s: Session): Promise<void> {
  const key = s.key;
  if (olderLoading.has(key) || s.firstSeq == null || !s.hasOlder) return;
  olderLoading.add(key);
  try {
    const c = conn(s.host, s.agent);
    await whenOpen(c);
    const res: any = await c.request("_dun/session_window", { sessionId: s.id, before: s.firstSeq, count: WINDOW_ENTRIES });
    const notes: Note[] = (res.entries ?? []).map((e: any) => ({ method: e.method, params: e.params }));
    const older = applyNotes(newSession(s.id, s.agent, s.cwd, s.host, s.workspace), notes);
    const n = older.items.length;
    setSession(key, (v) => ({
      ...v,
      items: [...older.items, ...v.items],
      // The page's calls: its rows draw them. One the newer items also
      // have (its end came after the window's start) is theirs.
      tools: { ...older.tools, ...v.tools },
      clearedAt: v.clearedAt !== undefined ? v.clearedAt + n : undefined,
      firstSeq: typeof res.first === "number" ? res.first : v.firstSeq,
      hasOlder: !!res.hasOlder,
      pages: v.firstSeq != null ? [{ seq: v.firstSeq, n }, ...(v.pages ?? [])] : v.pages,
      // The page landed: the tile restores the view to where it was when
      // "earlier" was asked for (SessionTile's olderAnchor). This is the
      // only event that means the page's items are in — an item count is
      // not, since a streamed chunk arriving meanwhile also changes it.
      pageLanded: { seq: typeof res.first === "number" ? res.first : -1, at: Date.now(), n },
    }));
  } catch {
    // The page stays as it is; the next scroll up tries again.
  } finally {
    olderLoading.delete(key);
  }
}

/** Lets go of the older pages held above item index keep (loadOlder's,
 *  whole pages, oldest first), so a long session read back to its start
 *  and then followed again does not hold all of it. "earlier" pages them
 *  in again from the gateway. Nothing before the last /clear's index goes
 *  past it: its fold counts from there. */
export function letGoOlder(key: string, keep: number): void {
  const v = state.sessions[key];
  if (!v?.pages?.length) return;
  let m = 0;
  let drop = 0;
  const limit = Math.min(keep, v.clearedAt ?? Infinity);
  while (m < v.pages.length && drop + v.pages[m].n <= limit) drop += v.pages[m++].n;
  if (m === 0) return;
  setSession(key, (s) => ({
    ...s,
    items: s.items.slice(drop),
    clearedAt: s.clearedAt !== undefined ? s.clearedAt - drop : undefined,
    firstSeq: v.pages![m - 1].seq,
    hasOlder: true,
    pages: v.pages!.slice(m),
  }));
}

/** The session's install is gone or changed: what the gateway said. */
function pinIssueOf(e: unknown): PinIssue | null {
  if (!(e instanceof AcpError) || e.rpc.code !== CODE_AGENT_CHANGED) return null;
  const d: any = e.rpc.data ?? {};
  return { reason: d.reason ?? "gone", message: e.rpc.message, pinned: d.pinned ?? { id: "" }, current: d.current, default: d.default };
}

/** session/load's override of the session's pin (internal/acpgw/pin.go). */
interface LoadMeta {
  accept?: boolean; // the same agent, as it is now
  from?: string; // moved here from this agent
}

// With meta (a pin override), a failure is not retried: the load would
// then be a plain one, which could attach to another session of the same
// id there; its message is returned instead.
//
// first: the person asked for it (a window shows it): ahead of the
// session/loads waiting for a place (ATTACH_AT_ONCE).
async function load(host: string, agent: string, sessionId: string, cwd: string, again = false, workspace = host, meta?: LoadMeta, first = !!meta): Promise<string | undefined> {
  const key = sessionKey(host, agent, sessionId);
  const shown = () => set((st) => ({ sessions: { ...st.sessions, [key]: withKept({ ...newSession(sessionId, agent, cwd, host, workspace), connected: false }) } }));
  if (loading.has(key)) {
    // Closed while its load waits on its host, and opened again: shown again; the load in flight fills it.
    if (!again && !state.sessions[key]) shown();
    return;
  }
  loading.add(key);
  let release = () => {};
  try {
    const c = conn(host, agent);
    if (!again) {
      // Shown at once, as disconnected until its host answers (a host
      // that is down may take a while).
      shown();
    } else {
      setSession(key, (v) => (v.detached ? { ...v, detached: undefined } : v));
    }
    await whenOpen(c);
    release = await attachSlot(first);
    // Removed, ended or attached while it waited: nothing to do.
    const cur = state.sessions[key];
    if (!cur || cur.ended || cur.connected) return;
    // The replay rebuilds it from the start; what was shown stays until it
    // is in, so a reconnect does not empty the log meanwhile.
    const notes: Note[] = [];
    replays.set(key, notes);
    const fresh = () => newSession(sessionId, agent, cwd, host, workspace);
    try {
      const params: any = { sessionId, cwd, mcpServers: [], _meta: { "_dun/window": WINDOW_ENTRIES } };
      if (meta) params._meta["dunacp/agent"] = meta;
      const info = await c.request("session/load", params);
      replays.delete(key);
      // The info first: the log's later updates (a mode, a config option
      // changed since) win over session/new's. An open question stays.
      // replacedAt: the log was replaced wholesale (a reattach's windowed
      // replay), so the tile knows to keep the person's view (SessionTile).
      // What is queued stays, but for what the replay has delivered: the
      // agent took it while the desk was away (or as the load ran).
      setSession(key, (s) => {
        const v = applyNotes(applyInfo(fresh(), info), notes);
        return reconciled(key, { ...v, queued: undelivered(s.queued, v.items), ask: s.ask, connected: true, pin: undefined, replacedAt: Date.now() });
      });
      asked.delete(key);
      const r = retries.get(key);
      if (r) clearTimeout(r.t);
      retries.delete(key);
      void drain(key); // a turn that ended while the desk was away; what was queued meanwhile
    } catch (e) {
      replays.delete(key);
      const pin = pinIssueOf(e);
      if (pin) {
        // Its install is gone or changed: not retried, and not started on
        // another without the person (SessionTile's choice).
        void refreshHosts(); // the host's agents changed
        const r = retries.get(key);
        if (r) clearTimeout(r.t);
        retries.delete(key);
        setSession(key, (s) => ({ ...replayed(s, notes.length ? applyNotes(fresh(), notes) : s), connected: false, retry: undefined, pin }));
        return;
      }
      if (meta) {
        setSession(key, (s) => ({ ...s, connected: false, retry: undefined }));
        return (e as Error).message;
      }
      // Not the end: the host may be restarting, or the agent slow to come
      // back. Shown as reconnecting, retried; the person can end it.
      setSession(key, (s) => ({ ...replayed(s, notes.length ? applyNotes(fresh(), notes) : s), connected: false, retry: (e as Error).message }));
      retryLoad(key);
    }
  } finally {
    replays.delete(key);
    loading.delete(key);
    release();
  }
}

function reattach(w: Extract<Win, { kind: "session" }>) {
  if (w.start) {
    // Its start had not answered when the page went: started again under
    // its id (beginStart), or loaded if the host has it by now.
    const key = sessionKey(w.host, w.agent, w.sessionId);
    set((st) => ({ sessions: { ...st.sessions, [key]: withKept({ ...newSession(w.sessionId, w.agent, w.cwd, w.host, w.workspace), connected: false, starting: { at: Date.now() } }) } }));
    void beginStart(key, Object.keys(w.start).length ? w.start : undefined, true);
    return;
  }
  void load(w.host, w.agent, w.sessionId, w.cwd, false, w.workspace);
}

/** Starts a session; dun is its _meta.dun (a sandbox and the person's confirmation of it: sandbox.ts). */
/** What a session/new carries in its _meta.dun: the sandbox and its confirmation (sandbox.ts), and the person's yes to an agent without zero data retention (agents/zdr.ts). */
export interface StartMeta {
  sandbox?: string;
  sandboxApproval?: string;
  /** The work-style profile (profile.ts); on a host from before 2026-12-17, the sandbox's key (sandbox.ts startMeta), never both. */
  profile?: string;
  profileApproval?: string;
  /** The outbox on or off for the session (outboxSetting.ts); none: the host's default. */
  outbox?: boolean;
  withoutZdr?: boolean;
}

// A start that needs the person (an agent asked about without ZDR, or one
// below the minimum) from a place with no question of its own (the
// switcher, a project): the folder picker asks it (FolderPicker.tsx sets
// this).
let confirmStart: ((r: { host: string; agent: string; cwd: string; how: wm.How }) => void) | null = null;
export function onConfirmStart(f: typeof confirmStart) {
  confirmStart = f;
}

// The gateway's refusals of a start that needs the person
// (internal/acpgw/sandbox.go, externalagent.go).
const CODE_SANDBOX_CONFIRM = -32051;
const CODE_AGENT_ZDR = -32052;

// A session/new whose device-made id the host already has (a reload that
// started it again as its first start ran): it is loaded instead
// (internal/acpgw/deviceid.go, internal/acp).
const CODE_SESSION_TAKEN = -32053;

/**
 * Starts a session (docs/product.md tenet 9 "Instant"): its id is made
 * here (sessionid.ts), so its window opens at once, its state in place
 * ("starting the agent…"), and its composer takes messages meanwhile (they
 * wait in its queue, kept on this device: keptqueue.ts); the session/new
 * runs behind it under that id (beginStart). Its id, or undefined when it
 * did not start (no agent, or handed to the folder picker to confirm).
 */
export async function startSession(host: string, agent: string, cwd: string, how: wm.How = "new", dun?: StartMeta): Promise<string | undefined> {
  if (!agent) agent = defaultAgentOf(hostInfo(host))?.name ?? "";
  if (!agent) {
    toast(`No ACP agent on ${host}: its window offers to install dun.`);
    return;
  }
  const asked = !!dun?.withoutZdr || !!dun?.sandboxApproval || !!dun?.profileApproval;
  const a = agentOn(hostInfo(host), agent);
  if (!asked && confirmStart && startAsks(host, a)) {
    confirmStart({ host, agent, cwd, how });
    return;
  }
  if (!dun?.withoutZdr && sessionYes(host, a)) dun = { ...dun, withoutZdr: true }; // the person's Allow for this session
  const sid = newSessionId();
  const key = sessionKey(host, agent, sid);
  noteLocation(host, cwd); // recent.ts
  const win: Win = { id: wm.newId("w"), kind: "session", host, workspace: host, agent, sessionId: sid, cwd, start: dun ?? {} };
  set((st) => ({
    sessions: { ...st.sessions, [key]: { ...newSession(sid, agent, cwd, host), connected: false, starting: { at: Date.now() } } },
    wins: { ...st.wins, [win.id]: win },
    layout: placed(st, win.id, how),
  }));
  void beginStart(key, dun, asked);
  return sid;
}

/** Starts a session whose window shows already (startSession, a reload's
 *  restartStart, Retry): session/new under its id. */
async function beginStart(key: string, dun: StartMeta | undefined, asked: boolean) {
  const s0 = state.sessions[key];
  if (!s0) return;
  const { host, agent, id: sid, cwd } = s0;
  const c = conn(host, agent);
  if (c.state !== "open") setSession(key, (v) => ({ ...v, starting: { at: v.starting?.at ?? Date.now(), connecting: true } }));
  await whenOpen(c);
  if (!state.sessions[key]?.starting) return; // closed, or started, meanwhile
  setSession(key, (v) => ({ ...v, starting: { at: v.starting?.at ?? Date.now() } }));
  let res: any;
  const t0 = timings.newStart();
  try {
    res = await c.request("session/new", { cwd, mcpServers: [], _meta: { dun: { ...dun, id: sid } } });
  } catch (e) {
    const code = e instanceof AcpError ? e.rpc.code : 0;
    if (code === CODE_SESSION_TAKEN) {
      // Started already (an earlier page's start): load it.
      startedAs(key);
      setSession(key, (v) => ({ ...v, starting: undefined }));
      void load(host, agent, sid, cwd, true, host, undefined, true);
      return;
    }
    if (!asked && confirmStart && (code === CODE_SANDBOX_CONFIRM || code === CODE_AGENT_ZDR)) {
      // The person confirms it in the folder picker, which starts it anew.
      dropStart(key);
      confirmStart({ host, agent, cwd, how: "new" });
      return;
    }
    setSession(key, (v) => ({ ...v, starting: { at: v.starting?.at ?? Date.now(), error: (e as Error).message } }));
    return;
  }
  // A host from before device-made ids names the session itself: the
  // window, the record and what is queued move to its id.
  const named: string = res.sessionId || sid;
  timings.newDone(host, agent, named, t0);
  const to = named === sid ? key : sessionKey(host, agent, named);
  if (to !== key) rekey(key, to, named);
  startedAs(to);
  setSession(to, (v) => ({ ...applyInfo(v, res), connected: true, starting: undefined }));
  void drain(to); // what was typed while it started
}

/** Its start answered: the window keeps no pending start. */
function startedAs(key: string) {
  set((st) => {
    let changed = false;
    const wins = { ...st.wins };
    for (const w of Object.values(wins)) {
      if (w.kind === "session" && w.start && sessionKey(w.host, w.agent, w.sessionId) === key) {
        const { start: _, ...rest } = w;
        wins[w.id] = rest as Win;
        changed = true;
      }
    }
    return changed ? { wins } : {};
  });
}

/** A start handed back (to be confirmed): its window and record go. */
function dropStart(key: string) {
  const ids = Object.values(state.wins).filter((w) => w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === key).map((w) => w.id);
  set((st) => {
    const wins = { ...st.wins };
    let layout = st.layout;
    for (const id of ids) {
      delete wins[id];
      layout = wm.close(layout, id);
    }
    const sessions = { ...st.sessions };
    delete sessions[key];
    return { wins, layout, sessions };
  });
  writeKept(key, { queued: [], sent: [] });
}

/** Session from's record and windows are session id's now (key to). */
function rekey(from: string, to: string, id: string) {
  moveKept(from, to);
  set((st) => {
    const v = st.sessions[from];
    if (!v) return {};
    const sessions = { ...st.sessions, [to]: { ...v, id, key: to } };
    delete sessions[from];
    const wins = { ...st.wins };
    for (const w of Object.values(wins)) if (w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === from) wins[w.id] = { ...w, sessionId: id };
    return { sessions, wins };
  });
  for (const f of rekeyed) f(from, to);
}

const rekeyed = new Set<(from: string, to: string) => void>();
/** Calls f when a starting session's key changes (an older host named it): asks/data.ts follows its new ask. */
export function onRekey(f: (from: string, to: string) => void): () => void {
  rekeyed.add(f);
  return () => rekeyed.delete(f);
}

/** Starts again a session whose start failed (its window's Retry), or one an earlier page started (reattach). */
export function retryStart(key: string) {
  const s = state.sessions[key];
  if (!s) return;
  const w = Object.values(state.wins).find((x): x is Extract<Win, { kind: "session" }> => x.kind === "session" && sessionKey(x.host, x.agent, x.sessionId) === key);
  setSession(key, (v) => ({ ...v, connected: false, starting: { at: Date.now() } }));
  void beginStart(key, w?.start && Object.keys(w.start).length ? w.start : undefined, true);
}

/** A session rebuilt from a replay, with what was queued but for what the
 *  replay has delivered. */
function replayed(s: Session, v: Session): Session {
  return { ...v, queued: undelivered(s.queued, v.items) };
}

/** What an agent takes in a prompt besides text (its initialize answer). */
export function promptCaps(host: string, agent: string): { image?: boolean; embeddedContext?: boolean } {
  return conn(host, agent).init?.agentCapabilities?.promptCapabilities ?? {};
}

/** Sends the messages as one prompt (queue.ts, merged). The log draws
 *  each as its own message: a queued one keeps the row it had while
 *  queued (its id, session.ts queuedMeta), so sending it moves no row. */
async function prompt(key: string, msgs: { text: string; atts: any[]; id?: string }[]) {
  const s = state.sessions[key];
  if (!s) return;
  const m = merged(msgs);
  const blocks = blocksOf(m.text, m.atts);
  if (blocks.length === 0) return;
  const c = conn(s.host, s.agent);
  const chunks = msgs.flatMap((q) => blocksOf(q.text, q.atts).map((content) => ({ sessionUpdate: "user_message_chunk", content, ...(q.id ? { _meta: { [queuedMeta]: q.id } } : {}) })));
  // Out of the queue and into the log at once: one state, so no render between has neither.
  // Kept on this device as sent until the host answers (keptqueue.ts).
  const ids = new Set(msgs.map((q) => q.id).filter(Boolean));
  const sent: Sent[] = msgs.map((q) => ({ id: q.id ?? queuedId(), text: q.text, atts: q.atts }));
  sentOf.set(key, [...(sentOf.get(key) ?? []), ...sent]);
  setSession(key, (v) => ({ ...chunks.reduce((w, u) => applyUpdate(w, u), v), queued: v.queued.filter((x) => !ids.has(x.id)), working: true }));
  const turnDone = timings.promptStart(s.host, s.agent, s.id);
  const answered = () => {
    const left = (sentOf.get(key) ?? []).filter((x) => !sent.includes(x));
    if (left.length) sentOf.set(key, left);
    else sentOf.delete(key);
    keepQueue(key);
  };
  try {
    await c.request("session/prompt", { sessionId: s.id, prompt: blocks });
    turnDone();
  } catch (e) {
    const pin = pinIssueOf(e);
    if (pin) setSession(key, (v) => ({ ...addNote(v, "The prompt was not sent: the session's agent install changed."), connected: false, pin }));
    else setSession(key, (v) => addNote(v, `The prompt failed: ${(e as Error).message}`));
  } finally {
    answered();
    setSession(key, endTurn);
    void drain(key);
  }
}

// Agents (by connKey) that answered _session/steering with -32601: their
// messages during a turn wait for its end. Not known until tried; forgotten
// when the connection opens again (the agent may have been replaced).
const noSteer = new Set<string>();

/** What the session's agent says it does with steering (queue.ts). */
export function steerCapsOf(key: string): SteerCaps {
  const s = state.sessions[key];
  return steerCaps(s ? conn(s.host, s.agent).init : null);
}

/**
 * Sends what the person wrote (docs/dun-acp.md, "Messages while the agent
 * works"): with no turn running, as a prompt, with anything the desk holds
 * first; during a turn, into it as steering, or held for its end when the
 * agent takes no steering, an image is attached, or the turn is stopping.
 * Either way it waits at the log's end, marked, until the agent has it.
 */
export function send(key: string, text: string, attached: any[] = []) {
  const s = state.sessions[key];
  if (!s || s.ended || blocksOf(text, attached).length === 0) return;
  touch(key); // used: back to the side bar's Active, as the newest (nav/tiers.ts)
  if (!s.connected) {
    // Reconnecting (the host restarting, the agent starting again): it
    // waits in the queue and goes once the session is back (drain).
    setSession(key, (v) => ({ ...v, queued: [...v.queued, { id: queuedId(), text, atts: attached, state: "queued" }] }));
    if (s.detached) attach(key, true);
    return;
  }
  const ck = connKey(s.host, s.agent);
  const r = route(s.working, noSteer.has(ck) ? false : undefined, attached, s.stopping);
  if (r.how === "prompt") {
    void prompt(key, [...held(s.queued), { text, atts: attached }]);
    return;
  }
  const item: Queued = { id: queuedId(), text, atts: attached, state: r.how === "steer" ? "sending" : "queued" };
  setSession(key, (v) => ({ ...v, queued: [...v.queued, item] }));
  if (r.how === "queue") {
    if (r.why === "image") toast("An image can't go into a running turn: queued for its end.");
    return;
  }
  void steer(key, item);
}

/**
 * Send now (⌘↵ / Ctrl+↵, or "now" on a queued message): stops the turn and
 * sends what is queued, this message last, as the next prompt. With no turn
 * running it is Send. dun takes back the messages it was holding for the
 * turn as it stops (withdrawn): they go in the same prompt.
 */
export function sendNow(key: string, text = "", attached: any[] = []) {
  const s = state.sessions[key];
  if (!s || s.ended) return;
  touch(key);
  if (!s.working) {
    if (blocksOf(text, attached).length > 0 || held(s.queued).length > 0) send(key, text, attached);
    return;
  }
  if (blocksOf(text, attached).length > 0) {
    const item: Queued = { id: queuedId(), text, atts: attached, state: "queued" };
    setSession(key, (v) => ({ ...v, queued: [...v.queued, item] }));
  }
  cancel(key);
}

async function steer(key: string, item: Queued) {
  const s = state.sessions[key];
  if (!s) return;
  const c = conn(s.host, s.agent);
  const ck = connKey(s.host, s.agent);
  const blocks = blocksOf(item.text, item.atts);
  try {
    await c.request("_session/steering", { sessionId: s.id, prompt: blocks, _meta: { "dun/steeringId": item.id } });
    if (steerCaps(c.init).notifications) {
      // The agent says when the model has it (onSteering); until then it
      // waits. It may have said so already.
      setSession(key, (v) => ({ ...v, queued: v.queued.map((q) => (q.id === item.id && q.state === "sending" ? { ...q, state: "steered" } : q)) }));
    } else {
      // Nothing more will be said: taken is as delivered as it gets.
      setSession(key, (v) => ({ ...applyNotes(v, steeredNotes(v.id, blocks, item.id)), queued: without(v.queued, item.id) }));
    }
    return;
  } catch (e) {
    if (e instanceof AcpError && e.rpc.code === -32601) {
      if (!noSteer.has(ck)) toast(`${s.agent} takes no messages during a turn: queued for its end.`);
      noSteer.add(ck);
    } else {
      toast(`Queued for the turn's end: ${(e as Error).message}`);
    }
  }
  setSession(key, (v) => ({ ...v, queued: withState(v.queued, item.id, "queued") }));
  void drain(key); // the turn may have ended meanwhile
}

// Steered messages the person removed: their withdrawal is not put back.
const dropping = new Set<string>();

/** dun's _dun/steering: a message it held was taken back (withdrawn). The
 *  person's own removal drops it; a Stop holds it for the next prompt;
 *  anything else (another client's unqueue, or the person removing a
 *  message beside it) sends it into the turn again. Delivery needs nothing
 *  here: the gateway's logged user_message_chunk carries the id. */
function onSteering(key: string, p: any) {
  if (p?.state !== "withdrawn" || typeof p.id !== "string") return;
  const s = state.sessions[key];
  const q = s?.queued.find((x) => x.id === p.id);
  if (!s || !q) return;
  if (dropping.delete(p.id)) {
    setSession(key, (v) => ({ ...v, queued: without(v.queued, p.id) }));
    return;
  }
  if (s.working && !s.stopping) {
    setSession(key, (v) => ({ ...v, queued: withState(v.queued, p.id, "sending") }));
    void steer(key, q);
    return;
  }
  setSession(key, (v) => ({ ...v, queued: withState(v.queued, p.id, "queued") }));
  void drain(key);
}

/** Sends what the desk holds as the next prompt, once no turn runs. */
async function drain(key: string) {
  const s = state.sessions[key];
  if (!s || s.working || s.ended || !s.connected || s.ask) return;
  const qs = held(s.queued);
  if (qs.length === 0) return;
  await prompt(key, qs);
}

// ---- A chat not made yet (docs/asks.md "One discussion per item": a
// discussion's first message shows at once, Carl 2026-12-28). What the
// person sends to it is queued under its pending key, the same Queued
// items as a session's queue, kept on this device as one (keptqueue.ts),
// until the chat exists: then each moves into its queue as the same item
// (its id), delivered as any queued message. A failed start keeps them.

/** Pending chat key's queue: this page's, else what this device kept (a reload). */
export function pendingQueue(key: string): Queued[] {
  return state.pendingQ?.[key] ?? readKept(key).queued;
}

/** Pending chat key's kept queue into this page's state (a reload): shown, and adopted once its chat exists. */
export function loadPending(key: string) {
  if (state.pendingQ?.[key]) return;
  const qs = readKept(key).queued;
  if (qs.length) set({ pendingQ: { ...state.pendingQ, [key]: qs } });
}

function setPending(key: string, qs: Queued[]) {
  const { [key]: _, ...rest } = state.pendingQ ?? {};
  set({ pendingQ: qs.length ? { ...rest, [key]: qs } : rest });
  writeKept(key, { queued: qs, sent: [] });
}

/** Queues text for pending chat key, at once. */
export function queuePending(key: string, text: string, attached: any[] = []) {
  if (blocksOf(text, attached).length === 0) return;
  setPending(key, [...pendingQueue(key), { id: queuedId(), text, atts: attached, state: "queued" }]);
}

/** Marks pending chat key's messages ids said (dun took them as the chat's first message: sent nowhere again) or not (they go through its queue, adoptPending). */
export function sayPending(key: string, ids: string[], said: boolean) {
  setPending(key, pendingQueue(key).map((q) => (ids.includes(q.id) ? { ...q, state: said ? "steered" : "queued" } : q)));
}

/**
 * Moves pending chat from's queue into session to's, each the same item,
 * and delivers it as any queued message: drained when the session is idle
 * and connected, steered into a running turn, else held until it
 * connects. A said one (sayPending) is the chat's first message already:
 * it is sent nowhere, and leaves the pending chat once the chat's log
 * shows it (or its reply), so the message never leaves the screen.
 */
export function adoptPending(from: string, to: string) {
  const all = pendingQueue(from);
  const s = state.sessions[to];
  if (!all.length || !s) return;
  const replied = s.items.some((it) => it.kind === "agent");
  const said = all.filter((q) => q.state === "steered");
  const left = said.filter((q) => !replied && !s.items.some((it) => it.kind === "user" && it.text.includes(q.text.trim())));
  const qs = all.filter((q) => q.state !== "steered");
  if (!qs.length && left.length === said.length) return;
  const fresh = qs.filter((q) => !s.queued.some((x) => x.id === q.id));
  setPending(from, left);
  if (!fresh.length) return;
  const steering = s.connected && s.working && route(true, noSteer.has(connKey(s.host, s.agent)) ? false : undefined, fresh.flatMap((q) => q.atts), s.stopping).how === "steer";
  setSession(to, (v) => ({ ...v, queued: [...v.queued, ...fresh.map((q): Queued => ({ ...q, state: steering ? "sending" : "queued" }))] }));
  if (steering) for (const q of fresh) void steer(to, { ...q, state: "sending" });
  else void drain(to);
}

/** Takes back a queued message before the model has it. One the agent
 *  holds is taken back with _session/unsteer, which takes back all of the
 *  session's (dun has no way to take back one); the others are sent again. */
export function unqueue(key: string, id: string) {
  const s = state.sessions[key];
  if (!s && pendingQueue(key).some((x) => x.id === id)) return setPending(key, without(pendingQueue(key), id)); // a chat not made yet
  const q = s?.queued.find((x) => x.id === id);
  if (!s || !q) return;
  if (q.state === "queued") {
    setSession(key, (v) => ({ ...v, queued: without(v.queued, id) }));
    return;
  }
  if (q.state !== "steered" || !steerCapsOf(key).unsteer) return;
  dropping.add(id);
  conn(s.host, s.agent)
    .request("_session/unsteer", { sessionId: s.id })
    .catch((e) => {
      dropping.delete(id);
      toast(`Could not take it back: ${(e as Error).message}`);
    });
}

export function cancel(key: string) {
  const s = state.sessions[key];
  if (!s) return;
  if (s.working) setSession(key, (v) => ({ ...v, stopping: true }));
  // The person's Stop ends the turn whoever started it: one begun before
  // this desk opened the session, or with the agent's process asleep
  // (dun's _meta["dun/stopTurn"]; docs/acp.md "session/cancel"). Carl
  // 2026-12-17: a dunctl ask ran on under Stop.
  conn(s.host, s.agent).notify("session/cancel", { sessionId: s.id, _meta: { "dun/stopTurn": true } });
}

/** What runs downstream of a session (the gateway's query downstream
 *  where the path serves /api/, else _dunacp/session/downstream;
 *  internal/acpgw/stopall.go): its sub-agents, commands, tool calls and
 *  tasks, theirs too. */
export interface Downstream {
  count: number;
  agents: number;
  commands: number;
  calls: number;
  tasks: number;
}

/** What runs downstream of session sessionId of agent on host; null when
 *  the gateway does not say (no such route, an error, no answer within
 *  waitMs): then Stop is Stop alone. */
export async function downstreamOf(host: string, agent: string, sessionId: string, waitMs = 2000): Promise<Downstream | null> {
  let t: ReturnType<typeof setTimeout> | undefined;
  try {
    const ask = orOld<Downstream>(
      host,
      async () => routeShape<Downstream>((await gql(host, DownstreamDocument, { agent, sessionId })).dun.v1.downstream, ["count", "agents", "commands", "calls", "tasks"]),
      () => conn(host, agent).request<Downstream>("_dunacp/session/downstream", { sessionId }),
    );
    const late = new Promise<null>((ok) => (t = setTimeout(() => ok(null), waitMs)));
    const d = await Promise.race([ask, late]);
    return d && typeof d.count === "number" ? d : null;
  } catch {
    return null;
  } finally {
    clearTimeout(t);
  }
}

/**
 * Stop all (Carl 2026-12-17: "Stop should have two layers"): the turn,
 * then everything downstream: sub-agents (children first), commands
 * (their process groups), tool calls, tasks. The gateway does it through
 * the agent (no pids from here) and says what ended in the session, a
 * line every desk shows (_dunacp/session_stopped). The error's words, or
 * null.
 */
export async function stopAll(host: string, agent: string, sessionId: string): Promise<string | null> {
  const s = Object.values(state.sessions).find((v) => v.host === host && v.agent === agent && v.id === sessionId);
  if (s?.working) setSession(s.key, (v) => ({ ...v, stopping: true }));
  try {
    await orOld(
      host,
      () => gql(host, StopAllDocument, { body: { agent, sessionId } }, { alone: true }), // slow: it waits for the kills
      () => conn(host, agent).request("_dunacp/session/stop_all", { sessionId }),
    );
  } catch (e) {
    if (s) setSession(s.key, (v) => ({ ...v, stopping: false }));
    return (e as Error).message || "It did not stop.";
  }
  return null;
}

/** Sets a session config option (ACP session/set_config_option); the
 *  agent answers with every option, the change shown at once. */
/** meta rides on the request as its _meta: dun's {"dun": {"withoutZdr":
 *  true}} is the person's confirmation of a model pick without zero data
 *  retention (docs/dun-acp.md "The data policy"). */
export async function setConfig(key: string, configId: string, value: string | boolean, meta?: Record<string, unknown>) {
  const s = state.sessions[key];
  const opt = s?.config.find((o) => o.id === configId);
  if (!s || !opt) return;
  const was = opt.current;
  const put = (v: Session, cur: string | boolean) => v.config.map((o) => (o.id === configId ? ({ ...o, current: cur } as typeof o) : o));
  // Shown at once, and as on its way: a model switch restarts dun's engine
  // and can take two minutes.
  setSession(key, (v) => ({ ...v, config: put(v, value), configBusy: [...(v.configBusy ?? []), configId] }));
  const done = (v: Session): Session => ({ ...v, configBusy: (v.configBusy ?? []).filter((x) => x !== configId) });
  try {
    const params: Record<string, unknown> = typeof value === "boolean" ? { sessionId: s.id, configId, type: "boolean", value } : { sessionId: s.id, configId, value };
    if (meta) params._meta = meta;
    const res: any = await conn(s.host, s.agent).request("session/set_config_option", params);
    setSession(key, (v) => done(Array.isArray(res?.configOptions) ? applyInfo(v, { configOptions: res.configOptions }) : v));
  } catch (e) {
    // Refused (-32602 a value it does not take, -32600 not now, -32603 it
    // failed): the picker goes back, the agent's words in a toast.
    setSession(key, (v) => done({ ...v, config: put(v, was) }));
    toast(`${opt.name}: ${(e as Error).message}`);
  }
}

export async function setMode(key: string, modeId: string) {
  const s = state.sessions[key];
  if (!s) return;
  try {
    await conn(s.host, s.agent).request("session/set_mode", { sessionId: s.id, modeId });
    setSession(key, (v) => ({ ...v, mode: modeId }));
  } catch (e) {
    toast(`mode: ${(e as Error).message}`);
  }
}

// ---- windows

export function layout(f: (l: wm.Layout) => wm.Layout) {
  set((st) => ({ layout: f(st.layout) }));
}

/** The desk's size (App.tsx measures its main area); null on the phone and before the desk shows. */
export let deskFit: wm.Fit | null = null;
export function setDeskFit(f: wm.Fit | null) {
  deskFit = f;
  if (f && !state.phone && wm.remember(state.layout, f) !== state.layout) set({ layout: state.layout });
}

/** The desk's size for wm's operations (undefined before the desk shows). */
export const fitNow = () => deskFit ?? undefined;

export const NO_ROOM = "No room for a split there: it opened as a tab.";

/**
 * The desk after opening window id as how says (wm.place): a new window
 * ("new") goes in a new leftmost column, or the leftmost tile when none
 * fits; a split the person asked for that has no room is a tab, and a
 * toast says so. Everything is a tab on the phone.
 */
export function placed(st: Pick<State, "layout" | "phone">, id: string, how: wm.How): wm.Layout {
  if (st.phone) return wm.open(st.layout, id, "tab");
  const r = wm.place(st.layout, id, how, deskFit ?? undefined);
  if (r.fell) queueMicrotask(() => toast(NO_ROOM));
  return r.layout;
}

// Session chats drawn inside another window (a queue item's owner chat,
// an ask's discussion: tiles/SessionTile.tsx in discussion mode): by
// session key, each window drawing it and how many of its panes do.
const embeds = new Map<string, Map<string, number>>();

/** Window win draws session key's chat inside it, until the returned function says it stopped (SessionTile). */
export function showsSession(win: string, key: string): () => void {
  const m = embeds.get(key) ?? new Map<string, number>();
  embeds.set(key, m);
  m.set(win, (m.get(win) ?? 0) + 1);
  return () => {
    const n = (m.get(win) ?? 1) - 1;
    if (n > 0) m.set(win, n);
    else m.delete(win);
    if (!m.size && embeds.get(key) === m) embeds.delete(key);
  };
}

/** A thing a window shows: its window's id, a test on the windows, or a session's chat wherever it is drawn. */
export type Same = string | ((w: Win) => boolean) | { session: string };

/** Window w is session key's own window. */
export const isSessionWin = (key: string) => (w: Win) => w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === key;

/**
 * The window already open for a thing (same): one in the layout (a
 * popped-out one's tile stays there). A session's chat: its own window,
 * else a window drawing it inside (showsSession).
 */
export function openWinOf(same: Same, st: Pick<State, "wins" | "layout"> = state): Win | undefined {
  const shown = (id: string) => (st.wins[id] && wm.leafOf(st.layout, id) ? st.wins[id] : undefined);
  if (typeof same === "string") return shown(same);
  if (typeof same === "function") return Object.values(st.wins).find((w) => same(w) && !!wm.leafOf(st.layout, w.id));
  const own = openWinOf(isSessionWin(same.session), st);
  if (own) return own;
  for (const id of embeds.get(same.session)?.keys() ?? []) if (shown(id)) return shown(id);
  return undefined;
}

/** How long a window found already open pulses (styles.css .flashWin). */
export const FLASH_MS = 600;
let flashT: ReturnType<typeof setTimeout> | undefined;

/**
 * Opens a thing once (docs/ux-desk.md "One window per thing"): a window
 * already open for it (openWinOf) is not made again. again, if given,
 * turns it to what was asked (a view, a line); then it comes up: its tab
 * to the front (the phone's screen), a popped-out one's browser window
 * focused, and it pulses once. Else make opens a new one. Every opener
 * goes through here. True when it was already open.
 */
export function openOnce(same: Same, make: () => void, again?: (w: Win) => void): boolean {
  const had = openWinOf(same);
  if (!had) {
    make();
    return false;
  }
  again?.(had);
  showAgain(had.id);
  return true;
}

/** Window id comes up and pulses once (openOnce). */
function showAgain(id: string) {
  layout((l) => wm.activate(l, id));
  if (state.popped[id]) popoutHooks.show?.(id);
  clearTimeout(flashT);
  set({ flash: id });
  flashT = setTimeout(() => state.flash === id && set({ flash: undefined }), FLASH_MS);
}

/**
 * Closes window id. A session's window is hidden, not ended: the session
 * keeps running and stays in the switcher and the session list (sessions.ts).
 * A session with nothing in it goes with its last window (emptyclose.ts).
 */
export function closeWin(id: string) {
  const empty = emptyOnClose(id);
  const popped = !!state.popped[id];
  if (state.wins[id]?.kind === "session" && !state.phone && !empty) toast(KEEPS_RUNNING);
  set((st) => {
    const wins = { ...st.wins };
    delete wins[id];
    return { wins, layout: wm.close(st.layout, id) };
  });
  // A pop-out showing it lets go of it first (popout.ts), so the gateway
  // does not count it as another desk.
  if (empty) void (popped && popoutHooks.left ? popoutHooks.left(id) : Promise.resolve()).then(() => closeEmpty(empty));
}

/**
 * Names window id label on this desk (its tab's Rename…, tiles/TabMenu.tsx):
 * desk state, saved with the desk; "" goes back to its own title. A chat's
 * name is its session's (recent.ts renameSession), not this.
 */
export function setWinLabel(id: string, label: string) {
  set((st) => {
    const w = st.wins[id];
    if (!w || w.kind === "session") return {};
    const { label: _, ...rest } = w;
    return { wins: { ...st.wins, [id]: (label ? { ...rest, label } : rest) as Win } };
  });
}

/** Set by popout.ts. left: waits until window id's pop-out let go of its session (or a while). show: focuses window id's pop-out. */
export const popoutHooks: { left?: (id: string) => Promise<void>; show?: (id: string) => void } = {};

/**
 * Lets go of session window w's session on its gateway (a pop-out's page,
 * before it closes): _dunacp/session/leave. Waits at most a moment.
 */
export function leaveSession(w: Win | undefined): Promise<void> {
  if (!w || w.kind !== "session") return Promise.resolve();
  const c = conns.get(connKey(w.host, w.agent));
  if (!c || c.state !== "open") return Promise.resolve();
  const asked = c.request("_dunacp/session/leave", { sessionId: w.sessionId }).then(
    () => {},
    () => {},
  );
  return Promise.race([asked, new Promise<void>((r) => setTimeout(r, 1500))]);
}

const KEEPS_RUNNING = "Closed; the session keeps running.";

/**
 * The session whose last window id is, when closing it leaves the session
 * empty as the desk sees it (emptyclose.ts): its key, else null. Not in a
 * pop-out's page: its desk decides, when the pop-out says it closed.
 */
export function emptyOnClose(id: string, st = state): string | null {
  const w = st.wins[id];
  if (!w || w.kind !== "session" || st.popout) return null;
  const key = sessionKey(w.host, w.agent, w.sessionId);
  const s = st.sessions[key];
  if (!s) return null;
  const otherWindow = Object.values(st.wins).some((x) => x.id !== id && x.kind === "session" && sessionKey(x.host, x.agent, x.sessionId) === key);
  return notEmpty(s, { draft: drafts.hasDraft(key), otherWindow }) ? null : key;
}

/**
 * Asks session key's gateway to close it as empty (emptyclose.ts): closed
 * (dun deleted it), or another desk has it, and this desk lets it go; kept,
 * it stays as any closed window's session does.
 */
export async function closeEmpty(key: string): Promise<void> {
  const s = state.sessions[key];
  if (!s) return;
  let a: CloseAnswer | null = null;
  try {
    a = await conn(s.host, s.agent).request("_dunacp/session/close_empty", { sessionId: s.id });
  } catch {
    /* an older gateway: as before */
  }
  if (!a || !letGo(a)) {
    if (!state.phone) toast(KEEPS_RUNNING);
    return;
  }
  const line = closedLine(s.id, a);
  console.info("dun-acp: " + line);
  dropLogged(s.host, s.agent, s.id);
  drafts.dropDraft(key);
  set((st) => {
    if (Object.values(st.wins).some((w) => w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === key && !a.closed)) return {}; // opened again meanwhile, and still there
    const sessions = { ...st.sessions };
    delete sessions[key];
    const wins = { ...st.wins };
    let layout = st.layout;
    for (const w of Object.values(st.wins)) {
      if (w.kind !== "session" || sessionKey(w.host, w.agent, w.sessionId) !== key) continue;
      delete wins[w.id];
      layout = wm.close(layout, w.id);
    }
    return { sessions, wins, layout };
  });
  if (!state.phone) toast(a.closed ? "Closed the empty session: nothing was in it, so it is gone." : "Closed the window; another desk still has the session.");
}

/** The debug panel's window (debug/; the action debug.toggle): opens it at the right, or closes it. */
export function toggleDebug(open = !wm.leafOf(state.layout, DEBUG_WIN)) {
  if (!open) {
    if (state.wins[DEBUG_WIN]) closeWin(DEBUG_WIN);
    return;
  }
  const w: Win = { id: DEBUG_WIN, kind: "debug" };
  openOnce(DEBUG_WIN, () => set((st) => ({ wins: { ...st.wins, [DEBUG_WIN]: w }, layout: placed(st, DEBUG_WIN, "new") })));
}

/** The debug panel's window id: one per desk. */
export const DEBUG_WIN = "debug";

/** A host's window id: one per host. */
export const hostWinId = (host: string) => "host:" + host;

/** Opens host's window (tiles/HostWindow.tsx), or shows it if open. */
export function openHostWin(host: string, how: wm.How = "new") {
  const id = hostWinId(host);
  const w: Win = { id, kind: "host", host };
  openOnce(
    (x) => x.kind === "host" && x.host === host,
    () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: placed(st, id, how) })),
  );
}

/** A host's Security window's id: one per host. */
export const hostSecWinId = (host: string) => "hostsec:" + host;

/** Opens host's Security window (tiles/HostSecurity.tsx), or shows it if open. */
export function openHostSec(host: string, how: wm.How = "new") {
  const id = hostSecWinId(host);
  const w: Win = { id, kind: "hostsec", host };
  openOnce(id, () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: placed(st, id, how) })));
}

/** The New host window's id: one per desk. */
export const NEWHOST_WIN = "newhost";

/** Opens the New host window (tiles/NewHost.tsx): the setup of a host. */
export function openNewHost(how: wm.How = "new") {
  const w: Win = { id: NEWHOST_WIN, kind: "newhost" };
  openOnce(NEWHOST_WIN, () => set((st) => ({ wins: { ...st.wins, [NEWHOST_WIN]: w }, layout: placed(st, NEWHOST_WIN, how) })));
}

/** What the Plans window shows: Waiting on you as a queue at one item (plans/QueueView.tsx; "" the first; of: only a session's and its sub-agents', by its key), one ask in full, Your asks, or the plan of host's dund session (at one of its steps). Its list ("asks", "proposals") and the Tasks ("tasks") went (docs/notes/desk-asks.md phase h): a saved one opens the queue (hosts.ts migrateWins). */
export type PlansView =
  | { host: string; session: string; step?: string }
  | { host: string; ask: string }
  | { queue: string; of?: string; after?: boolean } // after: opened by an answer in the item pane, which closes once nothing is left
  | YoursList // yourasks/YourAsksView.tsx: Your asks, or its journal
  | { host: string; yourAsk: string; back?: YoursList }; // yourasks/AskItemView.tsx: one of your asks; back: the list it was opened from

/**
 * The Your asks list as its window shows it: the view, of (one chat's), and
 * kept: the rows the person acted on since opening the list, each by its
 * key (yourasks.ts keyOf) to when it was archived before the act ("" open).
 * A kept row stays where it was, showing its new state, until the person
 * leaves the list (another view, another window's content) or closes it.
 */
export type YoursList = { yours: "open" | "archived" | "all"; of?: string; kept?: Record<string, string> };

/** The Plans window's id: one per desk (plans/PlansWin.tsx). */
export const PLANS_WIN = "plans";

/** The Overview window's id: one per desk (overview/OverviewWin.tsx). */
export const OVERVIEW_WIN = "overview";

/** The Usage & Cost window's id for a host: one per host (usage/UsageWin.tsx). */
export const usageWinId = (host: string) => "usage:" + host;

/** Opens the Usage & Cost window for host (the desk's own host, else the first host, when none is named), or shows it if open. */
export function openUsage(host?: string, how: wm.How = "new") {
  const h = host ?? state.hosts.find((x) => x.self)?.name ?? state.hosts[0]?.name;
  if (!h) return;
  const id = usageWinId(h);
  const w: Win = { id, kind: "usage", host: h };
  openOnce(id, () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: placed(st, id, how) })));
}

/** Opens the Overview window (overview/OverviewWin.tsx), or turns the open one to it. */
export function openOverview(how: wm.How = "new") {
  const w: Win = { id: OVERVIEW_WIN, kind: "overview" };
  openOnce(OVERVIEW_WIN, () => set((st) => ({ wins: { ...st.wins, [OVERVIEW_WIN]: w }, layout: placed(st, OVERVIEW_WIN, how) })));
}

/** A section's Recent window id: one per section (nav/RecentWin.tsx). */
export const recentWinId = (section: RecentSection) => "recent:" + section;

/** Opens section's Recent window (nav/RecentWin.tsx; the side bar's "Recent (N)"), or shows it if open. */
export function openRecent(section: RecentSection, how: wm.How = "new") {
  const id = recentWinId(section);
  const w: Win = { id, kind: "recent", section };
  openOnce(id, () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: placed(st, id, how) })));
}

// The phone's views of the Plans window before this one, for Back
// (phone/actions.ts goBack): an ask opened from the inbox replaces it in
// place, and Back returns to the inbox.
let plansHist: PlansView[] = [];

/** Back within the Plans window on the phone: true when it turned to the view before. */
export function plansBack(): boolean {
  const v = plansHist.pop();
  const w = state.wins[PLANS_WIN];
  if (!v || !w || w.kind !== "plans") return false;
  set((st) => ({ wins: { ...st.wins, [PLANS_WIN]: { id: PLANS_WIN, kind: "plans", view: v } } }));
  return true;
}

/** Opens the Plans window on view, or turns the open one to it; one already on view comes up as openOnce shows it. back: a return to the view before (an item back to its list): the phone's Back history drops that view, and gets no new entry. */
export function openPlans(view: PlansView, how: wm.How = "new", back = false) {
  const w: Win = { id: PLANS_WIN, kind: "plans", view };
  const was = state.wins[PLANS_WIN];
  if (back) {
    if (plansHist.length && "yours" in plansHist[plansHist.length - 1]) plansHist = plansHist.slice(0, -1);
  } else if (state.phone && was?.kind === "plans" && JSON.stringify(was.view) !== JSON.stringify(view)) plansHist = [...plansHist.slice(-20), was.view];
  openOnce(
    (x) => x.id === PLANS_WIN && x.kind === "plans" && JSON.stringify(x.view) === JSON.stringify(view),
    () => {
      if (!openWinOf(PLANS_WIN)) return set((st) => ({ wins: { ...st.wins, [PLANS_WIN]: w }, layout: placed(st, PLANS_WIN, how) }));
      set((st) => ({ wins: { ...st.wins, [PLANS_WIN]: w } })); // another view: the window turns to it
      layout((l) => wm.activate(l, PLANS_WIN));
    },
  );
}

/**
 * One ask in full: the Full Ask View (docs/asks.md "Where an ask renders",
 * increment b), the ask's conversation beside the chat that asked
 * (openResource, artifact/ResourceWin.tsx), its card the first entry, its
 * head and state over it. A chat the desk does not hold, or an ask the
 * listing does not have yet: the one column (plans/AskFullView.tsx) in
 * the item pane (openItemPane), the phone's whole screen, as before.
 */
export function openAskFull(host: string, ask: string, known?: PlanAsk) {
  const st = plansNow();
  const a = known ?? [...st.asks, ...st.elsewhere, ...st.answered, ...st.closed].find((x) => x.host === host && x.id === ask); // known: as the caller read it (the host's model's, before /plans lists it)
  const of = a && !a.live ? sessionKey(a.host, a.agent, a.sessionId) : "";
  if (a && state.sessions[of]) return openResource(of, { key: "ask:" + a.id, kind: a.kind === "approve" ? "proposal" : "question", name: askName(a), ask: a });
  openItemPane({ host, ask });
}


/**
 * The item pane (docs/dun-acp.md "The queue"): on the desktop the Plans
 * window, reused, beside what it was opened from (right of the focused
 * pane when it is not in the layout), never zoomed: the side bar's list
 * and the chat stay in view (Carl 2026-12-30: the zoom hid them). The
 * phone: its window, the whole screen.
 */
function openItemPane(view: PlansView) {
  openPlans(view, state.wins[PLANS_WIN] && wm.leafOf(state.layout, PLANS_WIN) ? "new" : "right"); // the phone places every window as its screen (placed)
}

/** After an answer in the item pane (the desktop): the queue there, at its next item; it closes the pane once nothing is left (QueueView). */
export function itemAnswered() {
  if (state.phone || !wm.leafOf(state.layout, PLANS_WIN)) return;
  openPlans({ queue: "", after: true }, "new");
}

/** The item pane has nothing left to show (QueueView): it closes on the desktop; the phone shows that nothing waits. */
export function itemPaneEmpty() {
  if (!state.phone) closeWin(PLANS_WIN);
}

/**
 * An ask's artifact in a window of its own (artifact/ArtifactWin.tsx; Carl
 * 2026-12-17: the artifact is large, open it in another tab or window):
 * beside the window it was opened from, its discussion left where it was;
 * its tile's pop-out takes it to its own browser window. n is the
 * proposal's artifact, -1 the ask's document. The phone has no room
 * beside: the ask in full, one column; a page (an HTML text, opened by
 * its name, ProposalDoc) is its window, the whole screen as every phone
 * window is (placed), the page filling it.
 */
export function openArtifact(host: string, ask: string, n: number, name: string) {
  if (state.phone) {
    const x = n < 0 ? undefined : plansNow().asks.find((a) => a.host === host && a.id === ask)?.artifacts?.[n];
    if (!x || x.link || textKind(x.name || x.label, x.mime, x.text) !== "html") return openAskFull(host, ask);
  }
  const same = (w: Win) => w.kind === "artifact" && w.host === host && w.ask === ask && w.n === n;
  openOnce(same, () => {
    const id = Object.values(state.wins).find(same)?.id ?? wm.newId("art");
    const w: Win = { id, kind: "artifact", host, ask, n, name };
    set((st) => {
      // Beside the asks (the queue is often maximized: it gives the room up).
      const from = wm.leafOf(st.layout, PLANS_WIN);
      const l = wm.focus(wm.unzoom(st.layout), from?.id ?? st.layout.focus);
      return { wins: { ...st.wins, [id]: w }, layout: placed({ ...st, layout: l }, id, "right") };
    });
  });
}

/**
 * A chat's resource as a tab (docs/product.md "Every resource is a node
 * with its own chat, opened as a tab"; artifact/ResourceWin.tsx): of is
 * the chat's session key. One already open is focused. A new one joins
 * the tile holding the chat's other resource tabs, else a new tile to the
 * chat's right, so the chat stays where it is; the phone's is one screen,
 * its tabs a strip under the title bar. A job opens in its tool window,
 * placed the same way. Closing a tab closes only the view.
 */
/**
 * Opens r, a resource of chat of, as a tab beside the chat. It is recorded
 * as opened from the chat (artifact/opened.ts: the chat's details list only
 * what the person opened); keep false opens what the details list anyway
 * (its jobs), unrecorded.
 */
export function openResource(of: string, r: Res, keep = true) {
  const s = state.sessions[of];
  if (!s) return;
  if (keep) void noteOpened(of, { ...r, host: r.ask?.host ?? s.host });
  if (r.kind === "job" && r.job) {
    const id = "tool:" + of + ":job:" + r.job.owner + ":" + r.job.id;
    const w: Win = { id, kind: "tool", host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, call: "job:" + r.job.owner + ":" + r.job.id, job: { id: r.job.id, owner: r.job.owner } };
    openOnce(id, () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: besideChat(st, of, id) })));
    return;
  }
  const same = (w: Win) => w.kind === "artifact" && w.of === of && winResKey(w) === r.key;
  openOnce(same, () => {
    const id = Object.values(state.wins).find(same)?.id ?? wm.newId("res");
    const w: Win = r.path
      ? { id, kind: "artifact", host: s.host, ask: "", n: -1, name: r.name, of, path: r.path, made: r.made ?? "refers to", ...(r.step ? { step: r.step } : {}) }
      : { id, kind: "artifact", host: r.ask?.host ?? s.host, ask: r.ask?.id ?? "", n: -1, name: r.name, of };
    set((st) => ({ wins: { ...st.wins, [id]: w }, layout: besideChat(st, of, id) }));
  });
}

/** A resource tab's identity among its chat's resources (artifact/res.ts Res.key): its file, else its ask. */
export const winResKey = (w: { path?: string; ask: string }) => (w.path ? "file:" + w.path : "ask:" + w.ask);

/** The windows that are chat of's resource tabs (and its jobs'), in the order the desk holds them. */
export function resourceWins(st: Pick<State, "wins">, of: string): Win[] {
  return Object.values(st.wins).filter((w) => (w.kind === "artifact" && w.of === of) || (w.kind === "tool" && !!w.job && w.id.startsWith("tool:" + of + ":job:")));
}

/** Where a chat's resource tab id goes: beside its other resource tabs, else right of the chat. */
function besideChat(st: State, of: string, id: string): wm.Layout {
  if (st.phone) return wm.open(st.layout, id, "tab");
  const unzoomed = wm.unzoom(st.layout);
  const res = resourceWins(st, of).find((w) => w.id !== id && wm.leafOf(st.layout, w.id));
  const resLeaf = res && wm.leafOf(st.layout, res.id);
  if (resLeaf) return wm.open(wm.focus(unzoomed, resLeaf.id), id, "tab");
  const chat = Object.values(st.wins).find((w) => w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === of);
  const leaf = chat && wm.leafOf(st.layout, chat.id);
  return placed({ ...st, layout: leaf ? wm.focus(unzoomed, leaf.id) : st.layout }, id, "right");
}

/** A resource tab's own chat found or started (key), or how much of it is on screen (seen). */
export function noteResource(id: string, p: { chat?: string; seen?: number }) {
  const w = state.wins[id];
  if (w?.kind !== "artifact") return;
  if ((p.chat === undefined || p.chat === w.chat) && (p.seen === undefined || p.seen === w.seen)) return;
  set((st) => ({ wins: { ...st.wins, [id]: { ...w, ...p } } }));
}

/**
 * The queue's item on screen (plans/QueueView.tsx): the Plans window's view
 * follows Next, Later and an item resolved, so the side bar marks the item
 * in hand. Not a step for the phone's Back.
 */
export function queueShows(key: string) {
  const w = state.wins[PLANS_WIN];
  if (w?.kind !== "plans" || typeof w.view !== "object" || !("queue" in w.view) || w.view.queue === key) return;
  const of = w.view.of;
  set((st) => ({ wins: { ...st.wins, [PLANS_WIN]: { ...w, view: of ? { queue: key, of } : { queue: key } } } }));
}

/**
 * Waiting on you as a queue, at the item key (plans/waitqueue.ts: host, a
 * new line, the id; "" the first): one at a time, Next and Later; the
 * phone's is the whole screen. of: a session's key, to show only its items
 * and its sub-agents' (a chat's "N waiting on you", its "open" lines).
 */
export function openQueue(key = "", how: wm.How = "new", of?: string) {
  const view: PlansView = of ? { queue: key, of } : { queue: key };
  if (how === "new") openItemPane(view);
  else openPlans(view, how); // a place the person chose (a drag, a menu's "to the right")
}

/** Back from the queue to session key's chat (its "Back to the chat"): the queue is no longer full screen, the session's window comes up. */
export function backToChat(key: string) {
  if (!state.sessions[key]) return;
  if (wm.zoomed(state.layout, PLANS_WIN)) layout(wm.unzoom);
  // Its own window: the queue drawing the chat is what it leaves.
  openOnce(isSessionWin(key), () => set((st) => reopened(st, key, state.phone ? "tab" : "new", undefined, placed)));
}

/** Opens Your asks (yourasks/YourAsksView.tsx): the open items, the journal or all; of: one chat's and its sub-agents'. */
export const openYourAsks = (view: "open" | "archived" | "all" = "open", how: wm.How = "new", of?: string) => openPlans(of ? { yours: view, of } : { yours: view }, how);

/** Opens one of your asks (yourasks/AskItemView.tsx). */
export const openYourAsk = (host: string, id: string, how: wm.How = "new", back?: YoursList) => openPlans(back ? { host, yourAsk: id, back } : { host, yourAsk: id }, how);

/** From one of your asks back to the list it was opened from (Open, when none): its rows acted on kept in place. */
export const backToYours = (list: YoursList = { yours: "open" }) => openPlans(list, "new", true);

/** The side bar's "Your asks" line: the Plans window as it is when it shows Your asks or one of them (the person's place kept), else Your asks, Open. */
export function showYourAsks(how: wm.How = "new") {
  openOnce(
    (w) => w.id === PLANS_WIN && w.kind === "plans" && ("yours" in w.view || "yourAsk" in w.view),
    () => openYourAsks("open", how),
  );
}

// ---- a sub-agent's chat: a session of its own

export { agentId } from "./plans/plans";

/** Where a dund session is on host, as the desk opens it: a plan's owner or originator it lists, else a session it holds by that id. */
function agentSession(host: string, id: string): { agent: string; sessionId: string; cwd: string } | undefined {
  for (const p of plansNow().plans) {
    if (p.host !== host) continue;
    if (p.session === id) return p;
    if (p.spawnedBy === id && p.origin) return p.origin;
  }
  const s = Object.values(state.sessions).find((x) => x.host === host && x.id === id);
  return s && { agent: s.agent, sessionId: s.id, cwd: s.cwd };
}

/** The children of dund session `session` on host, as its host lists them (recent.ts Logged.spawnedBy): plans.ts stepWorker's subs. */
export function subAgentsOf(host: string, session: string): SubTitle[] {
  return (loggedNow()[host] ?? []).filter((l) => l.spawnedBy === session).map((l) => ({ id: l.sessionId, title: l.title }));
}

/** Where a window opened from the desk goes: beside ("new"); on the phone, a tab, the screen. */
export function besideHow(): wm.How {
  return state.phone ? "tab" : "new";
}

/**
 * Opens the chat of whoever works a step (Carl 2026-12-17: a tracked step's
 * click lands in the chat of whoever works it): id is an address
 * (address.ts), plans.ts stepWorker's: an owner session's, or a
 * sub-agent's own session "<owner>.<n>" ("<owner>#<n>" is step n of
 * <owner>'s plan: it opens <owner>). A
 * sub-agent is a session of its own (Carl 2026-12-28: it opens as its own
 * tab, never its parent's): it opens by its own row on its host's list,
 * else on its parent's agent and folder. how: as the caller opens others;
 * a tab on the phone. False, with a toast saying why, when the desk knows
 * neither.
 */
export function openAgent(host: string, id: string, how: wm.How = besideHow()): boolean {
  const a = readAddress(id);
  if (!a || a.kind) {
    toast("That session is not on this desk's hosts.");
    return false;
  }
  const h = a.host || host;
  const sub = subOf(a.id);
  const own = (loggedNow()[h] ?? []).find((l) => l.sessionId === a.id); // a spawned child is a row of its own (SpawnedBy)
  if (own) {
    resumeSession(h, own.agent, own.sessionId, own.cwd, how);
    return true;
  }
  const s = agentSession(h, sub?.parent ?? a.id);
  if (!s) {
    toast(sub ? `Sub-agent ${sub.sub} is not on this desk: neither it nor its parent session is on ${h}'s lists.` : "That session is not on this desk's hosts.");
    return false;
  }
  resumeSession(h, s.agent, sub ? a.id : s.sessionId, s.cwd, how);
  return true;
}

/**
 * Opens what an address in a chat names (address.ts proseAddress): one of
 * your asks, a plan ask, or a step of a session's plan, in the Plans
 * window. host is the chat's; the address's @host wins.
 */
export function openAddress(host: string, a: Address, how: wm.How = "new") {
  const h = a.host || host;
  if (a.kind === KIND_ASK) {
    if (a.id.startsWith("ya")) openYourAsk(h, a.id, how);
    else openPlans({ host: h, ask: a.id }, how);
    return;
  }
  if (a.kind) return;
  openPlans(a.step ? { host: h, session: a.id, step: a.step } : { host: h, session: a.id }, how);
}

/** Opens tool call call of session skey in a window of its own (tools/ToolWin.tsx), or brings its window up. */
export function openTool(skey: string, call: string, how: wm.How = state.phone ? "tab" : "new") {
  const s = state.sessions[skey];
  if (!s) return;
  const id = "tool:" + skey + ":" + call;
  const w: Win = { id, kind: "tool", host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, call };
  openOnce(id, () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: placed(st, id, how) })));
}

/**
 * Opens a Background row's tool call, or background job, in the tool
 * window (docs/desk-sections.md "Background"): its session is held,
 * attached, so the window follows it live; the window says so while the
 * session's log loads.
 */
export function openRunning(host: string, agent: string, sessionId: string, cwd: string, run: { call: string } | { job: { id: number; owner: string } }, how: wm.How = state.phone ? "tab" : "new") {
  const skey = holdOwner(host, agent, sessionId, cwd);
  const call = "call" in run ? run.call : `job:${run.job.owner}:${run.job.id}`;
  const id = "tool:" + skey + ":" + call;
  const w: Win = { id, kind: "tool", host, agent, sessionId, cwd, call, ...("job" in run ? { job: run.job } : {}) };
  openOnce(id, () => set((st) => ({ wins: { ...st.wins, [id]: w }, layout: placed(st, id, how) })));
}

/** The method an agent offers for a job's output or its kill (initialize's agentCapabilities._meta["dun/jobOutput"], ["dun/jobKill"]; internal/acp/jobctl.go). */
export function jobMethodOf(host: string, agent: string, cap: "dun/jobOutput" | "dun/jobKill"): string | null {
  const m = conns.get(connKey(host, agent))?.init?.agentCapabilities?._meta?.[cap];
  return typeof m?.method === "string" && m.method ? m.method : null;
}

/** A background job's output so far (its log's end); null when the agent offers none or does not answer. */
export async function jobOutput(host: string, agent: string, sessionId: string, job: { id: number; owner: string }): Promise<{ text: string; truncated: boolean; state?: string } | null> {
  const method = jobMethodOf(host, agent, "dun/jobOutput");
  const c = conns.get(connKey(host, agent));
  if (!method || !c || c.state !== "open") return null;
  try {
    const r: any = await c.request(method, { sessionId, jobId: job.id, owner: job.owner });
    return { text: typeof r?.text === "string" ? r.text : "", truncated: !!r?.truncated, state: typeof r?.state === "string" ? r.state : undefined };
  } catch {
    return null;
  }
}

/** Kills a background job and everything it started (/jobs kill: its process group). Whether it was. */
export async function killJob(host: string, agent: string, sessionId: string, job: { id: number; owner: string }): Promise<boolean> {
  const method = jobMethodOf(host, agent, "dun/jobKill");
  const c = conns.get(connKey(host, agent));
  if (!method || !c || c.state !== "open") return false;
  try {
    await c.request(method, { sessionId, jobId: job.id, owner: job.owner });
    return true;
  } catch (e) {
    toast(`The job was not killed: ${(e as Error).message}`);
    return false;
  }
}

/**
 * Stops a dun session's engine (Stop engine): the gateway runs the host's
 * `dun session <id> stop` (internal/acpgw/restartengine.go); the
 * conversation is kept, and the next message starts it again. The id may
 * be dund's own (a Background engine row the desk does not hold). The
 * error's words, or null.
 */
export async function stopEngine(host: string, agent: string, sessionId: string): Promise<string | null> {
  try {
    await orOld(
      host,
      () => gql(host, StopEngineDocument, { body: { agent, sessionId } }, { alone: true }), // slow: dund stops the engine
      () => conn(host, agent).request("_dunacp/session/stop_engine", { sessionId }),
    );
  } catch (e) {
    return (e as Error).message || "The engine did not stop.";
  }
  return null;
}

/** Holds a sub-agent's owner session, attached: loaded when the desk does not hold it, attached when it is held detached. Its key. */
export function holdOwner(host: string, agent: string, sessionId: string, cwd: string): string {
  const key = attachSession(host, agent, sessionId, cwd);
  if (state.sessions[key]?.detached) attach(key, true);
  return key;
}

/** The method that ends one tool call, when the session's agent offers it
 *  (initialize's agentCapabilities._meta["dun/toolEnd"]; docs/acp.md). */
export function toolEndOf(key: string): string | null {
  const s = state.sessions[key];
  const m = s ? conn(s.host, s.agent).init?.agentCapabilities?._meta?.["dun/toolEnd"] : null;
  return typeof m?.method === "string" && m.method ? m.method : null;
}

/** Ends tool call callId alone: the model gets an error result with the reason, and the turn goes on. */
export async function endToolCall(key: string, callId: string, reason: string): Promise<boolean> {
  const s = state.sessions[key];
  const method = toolEndOf(key);
  if (!s || !method) return false;
  const c = conn(s.host, s.agent);
  if (c.state !== "open") return false;
  try {
    await c.request(method, { sessionId: s.id, toolCallId: callId, reason: reason.trim() });
    return true;
  } catch (e) {
    toast(`The call was not ended: ${(e as Error).message}`);
    return false;
  }
}

/** The method that asks a call's open question again, when the session's agent offers it
 *  (initialize's agentCapabilities._meta["dun/askAgain"]; docs/acp.md "Asking a call's question again"). */
export function askAgainOf(key: string): string | null {
  const s = state.sessions[key];
  const m = s ? conn(s.host, s.agent).init?.agentCapabilities?._meta?.["dun/askAgain"] : null;
  return typeof m?.method === "string" && m.method ? m.method : null;
}

/** Asks call callId's question again, when the agent still waits on it: null when it did, else why not. */
export async function askAgain(key: string, callId: string): Promise<string | null> {
  const s = state.sessions[key];
  const method = askAgainOf(key);
  if (!s || !method) return "The agent cannot ask it again.";
  const c = conn(s.host, s.agent);
  if (c.state !== "open") return "The agent is not connected.";
  try {
    await c.request(method, { sessionId: s.id, toolCallId: callId });
    return null;
  } catch (e) {
    return (e as Error).message;
  }
}

/** The method that discusses one item in a sub-agent of the session that asked it
 *  (initialize's agentCapabilities._meta["dun/discuss"]; internal/acp/discuss.go);
 *  null when its agent has none, or its connection has not said yet. */
export function discussOf(host: string, agent: string): string | null {
  const m = conns.get(connKey(host, agent))?.init?.agentCapabilities?._meta?.["dun/discuss"];
  return typeof m?.method === "string" && m.method ? m.method : null;
}

/** Resolves once session key is loaded (connected), or gone. */
function whenConnected(key: string): Promise<void> {
  const ok = () => !state.sessions[key] || state.sessions[key].connected;
  if (ok()) return Promise.resolve();
  return new Promise((resolve) => {
    const unsub = subscribe(() => {
      if (ok()) {
        unsub();
        resolve();
      }
    });
  });
}

/** What a discussion is of: a plan step's item (its ask's id), one of the person's asks (Your asks' id), a session review (its id: its host asks the gateway, plans.discussReview), or a file or link a message named (its path or URL, whether the ask wrote it, and the step it is under: harness discussitem.go). */
export type DiscussOf = { step: string; ask: string } | { yours: string } | { review: string } | { item: string; made: "wrote" | "refers to"; underStep: string };

/**
 * The sub-agent that discusses an item of session key (Carl 2026-12-18:
 * one discussion per proposal; 2026-12-19: one per ask of yours too;
 * docs/asks.md "One discussion per item"): the one there is, or with start
 * a new one. Its session id ("" none yet: a spawned session since 6e, an
 * older engine's sub-agent "<session>.<n>") and said, null when the session's
 * agent has no discussions, or why not; started: this call started it. say is the person's first message:
 * a discussion this call starts takes it as its first, with no kickoff
 * turn, and said is true (2026-12-28); an engine older than say, or a
 * discussion there already, answers no said, and the caller sends it.
 */
export async function discuss(key: string, of: DiscussOf, start: boolean, say?: string): Promise<{ id: string; started: boolean; said: boolean } | null | string> {
  if ("review" in of) return null; // not a session's: plans.discussReview
  const s0 = state.sessions[key];
  if (!s0) return null;
  // Its agent says whether it discusses in initialize: before the session
  // is connected that is not known yet, and "no discussions" was answered
  // for an agent that has them (the owner's chat opened in its place).
  await whenConnected(key);
  const s = state.sessions[key];
  if (!s) return null;
  const c = conn(s.host, s.agent);
  const method = discussOf(s.host, s.agent);
  if (!method) return null;
  try {
    const what = "item" in of ? { step: "item:" + of.item, item: JSON.stringify({ kind: of.made === "wrote" ? "wrote" : "refers", step: of.underStep }) } : of;
    const r: any = await c.request(method, { sessionId: s.id, ...what, start, ...(say?.trim() ? { say } : {}) });
    const id = typeof r?.session === "string" && r.session ? r.session : typeof r?.agent === "number" && r.agent > 0 ? `${s.id}.${r.agent}` : "";
    return { id, started: r?.started === true, said: r?.said === true };
  } catch (e) {
    return (e as Error).message || "The discussion did not start.";
  }
}

/**
 * Opens (or brings up) the window of whoever made a tool window's call or
 * job: the session's, or its sub-agent's ("child N"): the sub-agent's own
 * session "<session>.<N>", the window openAgent and Background open.
 */
export function openMaker(w: { host: string; agent: string; sessionId: string; cwd: string }, owner?: string) {
  const n = owner && /^child (\d+)$/.exec(owner);
  resumeSession(w.host, w.agent, n ? `${w.sessionId}.${n[1]}` : w.sessionId, w.cwd, state.phone ? "tab" : "new");
}

/** One plan: its steps, its owner and originator, its open asks. */
export const openPlan = (host: string, session: string, how: wm.How = "new") => openPlans({ host, session }, how);

/** The Devices window's id: one per desk. */
export const DEVICES_WIN = "devices";

/** Opens the Devices window (tiles/Devices.tsx), or shows it if open. */
export function openDevices(how: wm.How = "new") {
  const w: Win = { id: DEVICES_WIN, kind: "devices" };
  openOnce(DEVICES_WIN, () => set((st) => ({ wins: { ...st.wins, [DEVICES_WIN]: w }, layout: placed(st, DEVICES_WIN, how) })));
}

/** The hosts' entry (the side bar's gear, the empty desk's Hosts): this gateway's window, else the first host's, else New host. */
export function openHosts(how: wm.How = "new") {
  const h = state.hosts.find((x) => x.self) ?? state.hosts[0];
  if (h) openHostWin(h.name, how);
  else openNewHost(how);
}

export function focusWin(id: string) {
  layout((l) => wm.activate(l, id));
}

/** Shows session key: its window, else a window drawing its chat (openWinOf), else a new one (sessions.ts). */
export function reopenSession(key: string, how: wm.How = "new") {
  openOnce({ session: key }, () => set((st) => reopened(st, key, how, undefined, placed)));
}

/**
 * Opens a session the desk does not hold, from its host's logs (recent.ts):
 * session/load reattaches a live one, and brings back an earlier one
 * (reloaded by its agent, or rebuilt from the log by the gateway).
 */
/** Holds a session without a window of its own (a view that draws it inside, plans/AskFullView.tsx): loaded as resumeSession loads it. Its key. */
export function attachSession(host: string, agent: string, sessionId: string, cwd: string): string {
  const key = sessionKey(host, agent, sessionId);
  if (!state.sessions[key]) void load(host, agent, sessionId, cwd, false, host, undefined, true);
  return key;
}

export function resumeSession(host: string, agent: string, sessionId: string, cwd: string, how: wm.How = "new") {
  const key = sessionKey(host, agent, sessionId);
  if (!state.sessions[key]) void load(host, agent, sessionId, cwd, false, host, undefined, true);
  reopenSession(key, how);
}

/**
 * Forks one of an agent's own sessions (one another client may have open,
 * SessionList.tsx ForkAsk): a new session from the conversation so far. Its
 * host loads the fork as it makes it, so session/load here replays the
 * history from the host's log; the original stays as it is.
 */
export async function forkSession(host: string, agent: string, sessionId: string, cwd: string, how: wm.How = "new") {
  const c = conn(host, agent);
  await whenOpen(c);
  let res: any;
  try {
    res = await c.request("session/fork", { sessionId, cwd, mcpServers: [] });
  } catch (e) {
    toast(`Could not fork the session: ${(e as Error).message}`);
    return;
  }
  noteLocation(host, cwd);
  resumeSession(host, agent, res.sessionId, cwd, how);
}

// ---- removing sessions from the list

/**
 * What removing sessions from the list did, for its undo: the sessions as
 * they were, in the desk's order, and which had a window.
 */
export interface Released {
  order: string[]; // the desk's session keys before, in order
  gone: Session[];
  hadWin: string[]; // keys whose window was open
  deleted: Set<string>; // empty ones its host deleted (nothing to bring back)
}

/**
 * Removes sessions from the desk's list without ending them (the side
 * bar's ×, its menu's Remove from list, a row's swipe, Remove N; docs/
 * dun-acp.md "Removing sessions from the side bar"): the desk drops them
 * and their windows, and tells each one's gateway it lets go
 * (_dunacp/session/leave), which keeps the session and its log; the
 * gateway's own idle stop puts its agent to sleep (30 min by default) as
 * for any session. The host's list then has it, so All sessions…
 * brings it back with its history. One with nothing in it goes as closing
 * its last window would (emptyclose.ts): close_empty. A toast says so,
 * with Undo, unless quiet.
 */
export function releaseSessions(keys: string[], quiet = false): Released | null {
  const st = state;
  const gone = keys.map((k) => st.sessions[k]).filter((s): s is Session => !!s);
  if (!gone.length) return null;
  const goneKeys = new Set(gone.map((s) => s.key));
  const r: Released = {
    order: Object.keys(st.sessions),
    gone,
    hadWin: gone.filter((s) => Object.values(st.wins).some((w) => w.kind === "session" && sessionKey(w.host, w.agent, w.sessionId) === s.key && wm.leafOf(st.layout, w.id))).map((s) => s.key),
    deleted: new Set(),
  };
  const empty = new Set(gone.filter((s) => notEmpty(s, { draft: drafts.hasDraft(s.key), otherWindow: false }) === "").map((s) => s.key));
  for (const k of goneKeys) {
    const t = retries.get(k);
    if (t) clearTimeout(t.t);
    retries.delete(k);
  }
  set((st) => {
    const sessions = { ...st.sessions };
    const wins = { ...st.wins };
    let layout = st.layout;
    for (const k of goneKeys) delete sessions[k];
    for (const w of Object.values(st.wins)) {
      if (w.kind !== "session" || !goneKeys.has(sessionKey(w.host, w.agent, w.sessionId))) continue;
      delete wins[w.id];
      layout = wm.close(layout, w.id);
    }
    return { sessions, wins, layout };
  });
  const hosts = new Set<string>();
  const told = gone.map(async (s) => {
    if (s.ended) return;
    const c = conns.get(connKey(s.host, s.agent));
    if (!c || c.state !== "open") return; // the gateway lets go as the connection ends
    hosts.add(s.host);
    if (empty.has(s.key)) {
      try {
        const a: CloseAnswer = await c.request("_dunacp/session/close_empty", { sessionId: s.id });
        if (a?.closed) {
          console.info("dun-acp: " + closedLine(s.id, a));
          r.deleted.add(s.key);
          dropLogged(s.host, s.agent, s.id);
          drafts.dropDraft(s.key);
          return;
        }
      } catch {
        /* an older gateway: let go as for any */
      }
    }
    await c.request("_dunacp/session/leave", { sessionId: s.id }).catch(() => {});
  });
  void Promise.all(told).then(() => {
    for (const h of hosts) void refreshLogged(h, true); // Previous sessions lists them now
  });
  if (!quiet) {
    const one = gone.length === 1 ? `“${sessionName(gone[0])}”` : `${gone.length} sessions`;
    toast(`Removed ${one} from the list. All sessions… has ${gone.length === 1 ? "it" : "them"}.`, { label: "Undo", run: () => restoreSessions(r) });
  }
  return r;
}

/**
 * Undoes releaseSessions: the sessions are the desk's again, where they
 * were in its list, and their windows opened again, which attaches them
 * (session/load); the others are held detached, as on a reconnect; those
 * deleted as empty stay gone.
 */
export function restoreSessions(r: Released) {
  const back = r.gone.filter((s) => !r.deleted.has(s.key) && !state.sessions[s.key]);
  if (!back.length) return;
  set((st) => {
    const add = new Map(back.map((s) => [s.key, s.ended ? s : { ...s, connected: false, detached: true }]));
    const sessions: Record<string, Session> = {};
    for (const k of r.order) {
      const v = add.get(k) ?? st.sessions[k];
      if (v) sessions[k] = v;
    }
    for (const [k, v] of Object.entries(st.sessions)) if (!sessions[k]) sessions[k] = v;
    return { sessions, wins: st.wins }; // wins: saved with the desk again (kept)
  });
  // Attached as on a reconnect: those it opens a window for, and the busy.
  for (const s of back) {
    if (r.hadWin.includes(s.key)) reopenSession(s.key, "new");
    else if (!s.ended && busy(s)) attach(s.key);
  }
}

/** Stops session key's loop (its dun_loop; internal/acpgw/loops.go). */
export async function stopLoop(key: string): Promise<void> {
  const s = state.sessions[key];
  if (!s?.loop) return;
  try {
    await orOld(
      s.host,
      () => gql(s.host, StopLoopDocument, { body: { agent: s.agent, sessionId: s.id } }),
      () => conn(s.host, s.agent).request("_dunacp/loop/stop", { sessionId: s.id }),
    );
    setSession(key, (v) => ({ ...v, loop: undefined }));
  } catch (e) {
    toast(`Could not stop the loop: ${(e as Error).message}`);
  }
}

// ---- closing and deleting (docs/dun-acp.md "Closing, archiving and deleting sessions")
// Each asks its gat mutation where the path to the host serves /api/, else
// the ACP method (gql/client.ts orOld; docs/dun-acp.md "The mutations and
// the reads"). So do downstreamOf, stopAll, stopEngine and stopLoop.

/** Drops session key and its windows from the desk. */
function dropSession(key: string) {
  drafts.dropDraft(key);
  const t = retries.get(key);
  if (t) clearTimeout(t.t);
  retries.delete(key);
  set((st) => {
    if (!st.sessions[key]) return {};
    const sessions = { ...st.sessions };
    delete sessions[key];
    const wins = { ...st.wins };
    let layout = st.layout;
    for (const w of Object.values(st.wins)) {
      if (w.kind !== "session" || sessionKey(w.host, w.agent, w.sessionId) !== key) continue;
      delete wins[w.id];
      layout = wm.close(layout, w.id);
    }
    return { sessions, wins, layout };
  });
}

/** What _dunacp/session/archive answers (internal/acpgw/archive.go). */
interface ArchiveAnswer {
  archived: Archived;
  reviewError?: string;
  /** The reviews start in the background (internal/acpgw reviews.go). */
  reviewing?: boolean;
}

/**
 * Closes session key with a reason (Close…): its gateway keeps the reason,
 * stops its loop and lets it go, keeping its log, so it stays searchable
 * and resumable (the switcher lists it, dimmed); the desk drops it and its
 * windows. review starts a review session (internal/acpgw/review.go),
 * which the desk holds and attaches without opening a window: it shows in
 * the side bar, working, then waiting on the person. A session whose
 * agent has ended is dropped even when its host cannot be told.
 */
export async function closeSession(key: string, reason: Reason, note: string, review: boolean, stand?: Session): Promise<boolean> {
  const s = state.sessions[key] ?? stand; // stand: a session the desk does not hold (a host's log row, a favorite)
  if (!s) return true;
  let a: ArchiveAnswer | undefined;
  try {
    const params = { sessionId: s.id, reason, note: note || undefined, review, title: sessionName(s), cwd: s.cwd };
    a = await orOld<ArchiveAnswer>(
      s.host,
      async () => routeShape<ArchiveAnswer>((await gql(s.host, ArchiveSessionDocument, { body: { agent: s.agent, ...params } })).dun.v1.archiveSession, []),
      () => conn(s.host, s.agent).request("_dunacp/session/archive", params),
    );
  } catch (e) {
    if (!s.ended) {
      toast(`Could not close the session: ${(e as Error).message}`);
      return false;
    }
  }
  dropSession(key);
  // Its host's row says archived at once: out of every side bar group (a favorite too) before the host lists it again.
  patchLogged(s.host, s.agent, s.id, { archived: a?.archived ?? { reason, note: note || undefined, at: new Date().toISOString() } });
  let line = `Closed “${sessionName(s)}” · ${reasonLabel(reason)}.`;
  if (a?.reviewing) line += " Reviewing it in the background.";
  else if (a?.reviewError) line += ` The review did not start: ${a.reviewError}`;
  toast(line);
  void refreshLogged(s.host, true);
  return true;
}

/** Whether session s runs on dun, whose engine Restart engine restarts (its host's agent says). */
export function onDun(s: Pick<Session, "host" | "agent">, st = state): boolean {
  return agentOn(hostInfo(s.host, st), s.agent)?.kind === "dun";
}

/**
 * Restarts session key's engine (Restart engine…): the gateway runs the
 * host's `dun session <id> restart` (internal/acpgw/restartengine.go); dund
 * stops the engine, an open question suspended, and starts it again on the
 * same conversation. Then the desk loads the session again. The error's
 * words, or null.
 */
export async function restartEngine(key: string, stand?: Session): Promise<string | null> {
  const s = state.sessions[key] ?? stand;
  if (!s) return "The session is gone.";
  try {
    await orOld(
      s.host,
      () => gql(s.host, RestartEngineDocument, { body: { agent: s.agent, sessionId: s.id } }, { alone: true }), // slow: dund restarts the engine
      () => conn(s.host, s.agent).request("_dunacp/session/restart_engine", { sessionId: s.id }),
    );
  } catch (e) {
    return (e as Error).message || "The engine did not restart.";
  }
  // Loaded again: the gateway replays it, and the new engine's state comes after.
  if (state.sessions[key]) {
    setSession(key, (v) => ({ ...v, connected: false }));
    retryNow(key);
  }
  return null;
}

/**
 * Deletes session key for good (Delete…): its gateway removes its log and
 * its title, loop and archive, and ends it; the agent's own files (Claude
 * Code's transcripts, dun's session files) stay. The desk drops it.
 */
export async function deleteSession(key: string, stand?: Session): Promise<boolean> {
  const s = state.sessions[key] ?? stand;
  if (!s) return true;
  try {
    // The mutation's mark reaches this desk's connection too: dropping
    // the session twice does nothing.
    await orOld(
      s.host,
      () => gql(s.host, DeleteSessionDocument, { body: { agent: s.agent, sessionId: s.id } }, { alone: true }), // slow: it waits for the agent's session/close
      () => conn(s.host, s.agent).request("_dunacp/session/delete", { sessionId: s.id }),
    );
  } catch (e) {
    if (!s.ended) {
      toast(`Could not delete the session: ${(e as Error).message}`);
      return false;
    }
  }
  dropLogged(s.host, s.agent, s.id);
  dropSession(key);
  if (isFavorite(key)) void removeFavorite(key).catch(() => {}); // its gateway removed its own; this desk's gateway may be another
  return true;
}
