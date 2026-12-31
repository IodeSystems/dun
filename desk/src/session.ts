// A session's state, folded from ACP's session/update notifications (and
// the gateway's _dunacp/ ones). Pure, so it can be tested and replayed.

import type { Archived } from "./close/close";
import { sessionKey } from "./hosts";
import type { Queued } from "./queue";
import { outcomeText } from "./forms/form";
import { blockImage, refName, type ImageRef } from "./images/ref";

export type Item =
  // images: the message's image blocks (images/ref.ts), shown after its text
  | { kind: "user"; text: string; steered?: boolean; qid?: string; from?: string; images?: ImageRef[]; instr?: Instr; auto?: boolean; queue?: QueueMark } // steered: sent while a turn ran (queue.ts); qid: the queued message it was (queue.ts), its row's key, so delivering it moves no row; from: another session's message (msgFrom); instr: a project's startup or teardown (instrOf); auto: dun or dund sent it in the person's place (autoTag); queue: a message dun queued while a turn ran (applyNotes's _dun/queue)
  // started, ended: a thought seen live, its first and last chunk's times (ms)
  // nudge: said in the turn of the gateway's rename nudge (names.go), the agent's own business: not drawn
  // mid: the agent's messageId for its message (internal/acp agentText: one a turn); a chunk of another starts a message of its own
  | { kind: "agent" | "thought"; text: string; images?: ImageRef[]; started?: number; ended?: number; nudge?: boolean; mid?: string }
  | { kind: "tool"; id: string; nudge?: boolean }
  | { kind: "note"; text: string; nudge?: boolean }
  // A form the agent asked (the gateway's _dunacp/form) and, once settled,
  // its outcome (_dunacp/form_done), as a line: never a secret's value.
  | { kind: "form"; formId: string; message: string; schema?: any; outcome?: string }
  // A question this desk answered (a permission), folded to one line
  // (forms/ChoiceList.tsx Answered): what was asked, the answer, and what
  // it was about (a command), shown again on a click. This desk's only.
  | { kind: "answered"; question: string; answer: string; no?: boolean; detail?: string };

/** A message dun queued while a turn runs, as dun says it (docs/acp.md,
 *  "The queue is said to the client"): its id is dun's, and its state is
 *  queued (the row waits in the conversation, above the composer) or
 *  delivered (the model has it; the row settled where it rendered). */
export interface QueueMark {
  id: string;
  state: "queued" | "delivered";
}

export interface ToolCall {
  id: string;
  title: string;
  kind?: string;
  status: string; // pending, in_progress, completed, failed
  content: ToolPart[]; // what the call produced: text, edits, terminals
  locations: { path: string; line?: number }[];
  rawInput?: any; // the agent's own input to the tool (a command, a pattern)
  // A command's exit code, when the agent's rawOutput says one (exitCode,
  // exit_code, exitStatus.exitCode, returncode): a non-zero one is a
  // failure even when the call's status says completed (tools/groups.ts isFailed).
  exit?: number;
  // When this desk saw it start and finish (ms), for calls seen live; a
  // replayed log carries no times, so its calls have none.
  started?: number;
  ended?: number;
  name?: string; // the agent's own name for the tool (dun's ask_user, bash), when it says one
  // The ACP updates that made it (tool_call, tool_call_update), as sent,
  // the last RAW_KEPT: the tool window's debugging view (tools/ToolWin.tsx).
  raw?: any[];
}

/** How many of a call's ACP updates it keeps (ToolCall.raw). */
export const RAW_KEPT = 30;
const withRaw = (old: any[] | undefined, u: any): any[] => [...(old ?? []), u].slice(-RAW_KEPT);

/** A command's exit code from a tool call's rawOutput, if it says one. */
export function exitOf(r: any): number | undefined {
  if (!r || typeof r !== "object") return undefined;
  const c = r.exitCode ?? r.exit_code ?? r.exitStatus?.exitCode ?? r.returncode ?? r.returnCode;
  return typeof c === "number" && Number.isFinite(c) ? c : undefined;
}

/** One piece of a tool call's content (ACP ToolCallContent), kept whole. */
export type ToolPart =
  | { type: "text"; text: string }
  | { type: "diff"; path: string; oldText: string | null; newText: string }
  | { type: "terminal"; terminalId: string }
  | { type: "image"; img: ImageRef }; // an image block, or a resource that is an image (images/ref.ts)

export interface PlanEntry {
  content: string;
  status: string; // pending, in_progress, completed
  priority?: string;
  /** dun's (internal/acp convert.go entryMeta): a step a spawned child works names its session (6f); an older dun acp's in-process child N, "child", and the step's own title; one waiting on you its step id. */
  _meta?: { dun?: { session?: string; child?: number; title?: string; status?: string; waitingOn?: string; step?: string } };
}

export interface Mode {
  id: string;
  name: string;
  description?: string;
}

export interface Command {
  name: string;
  description?: string;
  hint?: string; // what to type after it, when it takes input
}

/** ACP's AvailableCommand as the desk keeps it. */
export function toCommand(c: any): Command | null {
  if (!c || typeof c.name !== "string" || !c.name) return null;
  const hint = c.input?.hint ?? c.input?.unstructured?.hint;
  return { name: c.name.replace(/^\//, ""), description: typeof c.description === "string" ? c.description : undefined, hint: typeof hint === "string" && hint ? hint : undefined };
}

export interface Ask {
  method: string; // session/request_permission or elicitation/create
  params: any;
  answer: (result: any) => void;
  rid?: string; // the request's id (JSON), which $/cancel_request names
}

/** What an open question is about, in a line (previews, the overview). */
export function askTitle(a: Ask): string {
  if (a.method === "elicitation/create") return String(a.params?.message || "The agent asks");
  return a.params?.toolCall?.title ?? "The agent asks";
}

/** A session config option (ACP's SessionConfigOption) as the desk keeps
 *  it: a select's choices flattened, each with its group's name. */
export interface ConfigChoice {
  value: string;
  name: string;
  description?: string;
  group?: string;
  meta?: any; // its _meta: dun's {"dun": {"noZdr": "no ZDR", "warn": "…"}} on a model that cannot honour zero retention
}

interface ConfigBase {
  id: string;
  name: string;
  description?: string;
  category?: string; // model, mode, thought_level, or the agent's own (_turn_cap)
  meta?: any; // its _meta: dun's {"dun": {"goalPending": true}} on Run until
}

export type ConfigOption = (ConfigBase & { type: "select"; current: string; choices: ConfigChoice[] }) | (ConfigBase & { type: "boolean"; current: boolean });

/** The session's context and spend (ACP usage_update): tokens in the
 *  context of size, and the cost so far; estimate: dun priced it itself
 *  (the cost's _meta.estimate). */
/** One turn's own totals (_meta.dun.turn on a usage_update): its prompt,
 *  cached and completion tokens, and its cost when a round reported one. */
export interface TurnTotal {
  turn: number;
  prompt: number;
  cached?: number;
  cacheWrite?: number;
  completion: number;
  cost?: number;
  currency?: string;
  costed?: number;
  mixed?: boolean;
}

export interface Usage {
  used: number;
  size: number;
  cost?: { amount: number; currency: string; estimate: boolean };
  /** The model the gateway said answered the last turn, when it is not the
   *  one asked for (_meta.dun.answeredBy); absent once answered as asked. */
  answeredBy?: string;
  /** Per-turn totals, keyed by turn number (_meta.dun.turn); kept across
   *  usage_updates that carry no turn (mid-turn ones). */
  turns?: Record<number, TurnTotal>;
}

/** A usage_update as the desk keeps it, or undefined when it says nothing. */
/** A timing as dun sends it: the phase running, the time so far, and when
 *  done the whole in a line. */
export interface Phases {
  scope: "startup" | "turn" | string;
  running?: string;
  elapsedMs: number;
  done?: boolean;
  summary?: string;
  at?: number; // when the desk got it (ms): a start that says nothing for long is not shown (phasesStatus)
}

/** A background job of the session (dun's, session_info_update's
 *  _meta.dun.jobs): its command, state, when it started and ended, its
 *  exit code, who started it ("main" or "child N"), the step it is at. */
export interface Job {
  id: number;
  cmd: string;
  state: "running" | "done" | "failed" | "stopped";
  started: string; // RFC 3339
  ended?: string;
  exit?: number;
  owner: string;
  step?: string;
}

const jobStates = new Set(["running", "done", "failed", "stopped"]);

/** The jobs a session_info_update carries: the whole list (running and
 *  those ended in the last ten minutes), [] for none; undefined when it
 *  says nothing of them (the key absent: no change). A job it cannot read
 *  is left out. */
export function toJobs(u: any): Job[] | undefined {
  const list = u?._meta?.dun?.jobs;
  if (!Array.isArray(list)) return undefined;
  const out: Job[] = [];
  for (const j of list) {
    if (!j || typeof j !== "object" || typeof j.id !== "number" || typeof j.cmd !== "string" || !jobStates.has(j.state) || typeof j.started !== "string") continue;
    const job: Job = { id: j.id, cmd: j.cmd, state: j.state, started: j.started, owner: typeof j.owner === "string" && j.owner ? j.owner : "main" };
    if (typeof j.ended === "string" && j.ended) job.ended = j.ended;
    if (typeof j.exit === "number") job.exit = j.exit;
    if (typeof j.step === "string" && j.step) job.step = j.step;
    out.push(job);
  }
  return out;
}

/** dund's config edit word in a session_info_update's _meta, if it carries it. */
export function toCfgReload(u: any): { waiting: boolean; asking: boolean; restarted: boolean; error?: string } | undefined {
  const m = u?._meta?.["dun/config"];
  if (!m || typeof m !== "object") return undefined;
  return { waiting: !!m.waiting, asking: !!m.asking, restarted: !!m.restarted, error: typeof m.error === "string" && m.error ? m.error : undefined };
}

/** The quiet line for a session's config edit state, if any. */
export function cfgReloadStatus(s: Pick<Session, "cfgReload">): string | undefined {
  if (s.cfgReload?.error) return s.cfgReload.error;
  if (s.cfgReload?.waiting && s.cfgReload.asking) return "config changed · restarts after your answer"; // a question holds it (Carl 2026-12-18)
  if (s.cfgReload?.waiting) return "config changed · restarts when idle";
  return undefined;
}

/** The phases in a session_info_update's _meta, if it carries them. */
export function toPhases(u: any): Phases | undefined {
  const m = u?._meta?.["dun/phases"];
  if (!m || typeof m !== "object" || typeof m.scope !== "string") return undefined;
  return {
    scope: m.scope,
    running: typeof m.running === "string" && m.running ? m.running : undefined,
    elapsedMs: Number(m.elapsedMs) || 0,
    done: !!m.done,
    summary: typeof m.summary === "string" && m.summary ? m.summary : undefined,
  };
}

/** How long a start that is not done is shown with no update: dun's start
 *  takes seconds, and each phase is an update. Past it the bridge lost the
 *  done (or the engine is stuck, which its log says): the line goes rather
 *  than say a stale phase for good. */
export const STARTUP_STALE_MS = 60_000;

/** The start is still to be shown: not done, the session has had no turn
 *  (hadTurn), and an update came within STARTUP_STALE_MS of now. */
export function startupLive(s: Pick<Session, "startup" | "hadTurn">, now = Date.now()): boolean {
  const st = s.startup;
  return !!st && !st.done && !s.hadTurn && (st.at === undefined || now - st.at <= STARTUP_STALE_MS);
}

/** A session's start, for its status line while the host has not answered
 *  it (store.ts startSession); undefined once it has. */
export function startWords(s: Pick<Session, "starting" | "host">): string | undefined {
  if (!s.starting) return undefined;
  if (s.starting.error) return "did not start";
  return s.starting.connecting ? `connecting to ${s.host}…` : "starting the agent…";
}

/** What dun is doing before it can answer, for the session's status line:
 *  "Starting dun: tools… 0.4s", or the turn's "Preparing: prompt build…";
 *  undefined once there is nothing to wait on. A start is shown only while
 *  it is live (startupLive): never once the session has had a turn or a
 *  done, nor once it has said nothing for STARTUP_STALE_MS (Carl,
 *  2026-12-11: "Starting dun: setup… 0.3s" stayed for good). */
export function phasesStatus(s: Pick<Session, "startup" | "turnPhases" | "working" | "hadTurn">, now = Date.now()): string | undefined {
  const secs = (ms: number) => (ms / 1000).toFixed(1) + "s";
  if (s.startup && startupLive(s, now)) return `Starting dun: ${s.startup.running ?? "…"}… ${secs(s.startup.elapsedMs)}`;
  if (s.working && s.turnPhases && !s.turnPhases.done && s.turnPhases.running)
    return `Preparing: ${s.turnPhases.running}… ${secs(s.turnPhases.elapsedMs)}`;
  return undefined;
}

export function toUsage(u: any): Usage | undefined {
  const used = Number(u?.used);
  const size = Number(u?.size);
  if (!Number.isFinite(used) || !Number.isFinite(size)) return undefined;
  const c = u?.cost;
  const amount = Number(c?.amount);
  const t = u?._meta?.dun?.turn;
  const turn = t && typeof t === "object" && Number.isInteger(t.turn) && t.turn > 0 && Number.isFinite(Number(t.prompt)) && Number.isFinite(Number(t.completion))
    ? { turn: t.turn, prompt: Number(t.prompt), cached: Number.isFinite(Number(t.cached)) && Number(t.cached) ? Number(t.cached) : undefined,
        cacheWrite: Number.isFinite(Number(t.cache_write)) && Number(t.cache_write) ? Number(t.cache_write) : undefined,
        completion: Number(t.completion),
        cost: Number.isFinite(Number(t.cost)) && Number(t.cost) ? Number(t.cost) : undefined,
        currency: typeof t.cur === "string" && t.cur ? t.cur : undefined,
        costed: Number.isFinite(Number(t.costed)) && Number(t.costed) ? Number(t.costed) : undefined,
        mixed: t.mixed === true ? true : undefined } as TurnTotal
    : undefined;
  return {
    used,
    size,
    cost: c && Number.isFinite(amount) ? { amount, currency: typeof c.currency === "string" ? c.currency : "", estimate: c?._meta?.estimate === true } : undefined,
    answeredBy: typeof u?._meta?.dun?.answeredBy === "string" && u._meta.dun.answeredBy ? u._meta.dun.answeredBy : undefined,
    turns: turn ? { [turn.turn]: turn } : undefined,
  };
}

/** configOptions as the desk keeps them; one it cannot read is left out. */
export function toConfig(list: any): ConfigOption[] {
  if (!Array.isArray(list)) return [];
  const out: ConfigOption[] = [];
  for (const o of list) {
    if (!o || typeof o.id !== "string") continue;
    const base = {
      id: o.id,
      name: typeof o.name === "string" && o.name ? o.name : o.id,
      description: typeof o.description === "string" ? o.description : undefined,
      category: typeof o.category === "string" ? o.category : undefined,
      meta: o._meta ?? undefined,
    };
    if (o.type === "boolean") {
      out.push({ ...base, type: "boolean", current: o.currentValue === true });
      continue;
    }
    if (o.type !== "select" || !Array.isArray(o.options)) continue;
    const choices: ConfigChoice[] = [];
    for (const c of o.options) {
      if (Array.isArray(c?.options)) {
        for (const g of c.options) if (typeof g?.value === "string") choices.push({ value: g.value, name: g.name ?? g.value, description: g.description, group: c.name ?? c.group, meta: g._meta ?? undefined });
      } else if (typeof c?.value === "string") choices.push({ value: c.value, name: c.name ?? c.value, description: c.description, meta: c._meta ?? undefined });
    }
    out.push({ ...base, type: "select", current: String(o.currentValue ?? ""), choices });
  }
  return out;
}

// detached: the desk holds it but has not attached (session/load) since
// the page loaded or the connection came back: no window shows it, so it
// waits for one (store.ts "Attaching"). Not an error: it runs on its host
// as before, the desk just is not following it.
export type Status = "idle" | "working" | "waiting" | "disconnected" | "detached" | "ended";

export interface Session {
  id: string; // the agent's session id
  key: string; // the desk's: host, agent and id (hosts.ts sessionKey)
  host: string; // where its agent runs
  workspace: string; // where its files are (store.ts Win); equal to host today
  agent: string;
  cwd: string;
  title?: string;
  items: Item[];
  tools: Record<string, ToolCall>;
  plan: PlanEntry[];
  modes: Mode[];
  mode?: string;
  config: ConfigOption[]; // the session's config options (model, effort, …)
  configBusy?: string[]; // options whose set_config_option is on its way (a model switch takes a while)
  usage?: Usage; // the last usage_update: context and cost
  jobs?: Job[]; // its background jobs (session_info_update's _meta.dun.jobs); undefined until dun sends them
  // dun's start, phase by phase, and the last turn's work before its first
  // model request (session_info_update's _meta "dun/phases"; docs/acp.md).
  startup?: Phases;
  turnPhases?: Phases;
  // dund's word on a config edit (session_info_update's _meta "dun/config";
  // docs/sessions-and-dund.md "Config edits"): waiting to restart on it, or
  // a config file that does not parse. Undefined: nothing to say.
  cfgReload?: { waiting?: boolean; asking?: boolean; error?: string };
  hadTurn?: boolean; // the agent has answered or a prompt ended: dun's start is over (phasesStatus)
  commands: Command[];
  working: boolean;
  turnEnded?: boolean; // the last prompt finished: the next chunk is a new message
  /** The engine did not start, why, and whether what waits first is the person's message (_dun/start_failed): said under their last message, else at the end of the chat (startFailedAt). A replay says it again; an engine started since clears it. */
  startFailed?: { reason: string; person: boolean };
  nudging?: boolean; // the gateway's rename nudge's turn runs: what it says is marked nudge, and not drawn
  connected: boolean;
  ended?: string;
  clearedAt?: number; // items before this index predate the last /clear
  conversation?: string; // the conversation this session is in now (dun's _dun/reset): the one the desk is showing
  stopped?: number; // times its agent stopped since the desk last reached it; reattach retries
  // A windowed load (the gateway's _dun/window, internal/acpgw/window.go):
  // the newest window's first seq and whether older entries lie below it.
  // "earlier" pages them in from the gateway (store.ts loadOlder) once the
  // client-side window has reached its top.
  firstSeq?: number;
  hasOlder?: boolean;
  // An older window landed (store.ts loadOlder): its first seq, its items
  // and when. The tile restores the view to where "earlier" was asked for —
  // on this, not on an item count, which a streamed chunk changes too
  // (SessionTile).
  pageLanded?: { seq: number; at: number; n: number };
  // The older pages above the newest window, oldest first: each one's item
  // count and the seq the items below it start at. Back at the newest, the
  // tile lets go of them (store.ts letGoOlder); "earlier" pages them in again.
  pages?: { seq: number; n: number }[];
  // The log was replaced wholesale (a reattach's windowed replay, store.ts
  // load): when. The tile keeps the person's view across it (SessionTile).
  replacedAt?: number;
  retry?: string; // why the last reattach failed, while it is retried
  // Its start has not answered yet (store.ts startSession: its id made on
  // this device, its window open at once): connecting, the host's
  // connection not open yet; error, why it did not start (Retry starts it
  // again). Undefined: started, or never started here.
  starting?: { at: number; connecting?: boolean; error?: string };
  detached?: boolean; // not attached since the page loaded or the connection came back: attached when a window shows it (store.ts "Attaching")
  // The install the session started on is gone or changed (the gateway's
  // pin, internal/acpgw/pin.go): not retried; the person picks.
  pin?: PinIssue;
  ask?: Ask;
  // Messages sent while the agent works that the model does not have yet,
  // floating above the message bar (queue.ts): this desk's only.
  queued: Queued[];
  stopping?: boolean; // Stop (or Send now) was asked: what is sent waits for the next prompt
  loop?: Loop; // its dun_loop, from the gateway's _dunacp/loop (internal/acpgw/loops.go)
  // Its marks (internal/acpgw/archive.go, _dunacp/session_mark): archived
  // with a reason (Close…), and the id of the session it reviews.
  archived?: Archived;
  reviewOf?: string;
}

/** A session's loop: the gateway sends it prompt every so often. */
export interface Loop {
  every: string; // "5m"
  prompt: string;
  next?: string; // when it fires next (RFC 3339)
  gate?: string; // a command that must exit 0 before each firing (internal/acpgw/loopgate.go)
  skips?: number; // firings its gate held back
  lastExit?: number; // the gate's last exit code (-1: timed out)
}

/** A loop as a tooltip: "Loops every 5m, if `make check` passes: check CI". */
export function loopTip(l: Loop): string {
  const gate = l.gate ? `, if \`${l.gate}\` passes` : "";
  const skipped = l.skips ? ` (skipped ${l.skips} ${l.skips === 1 ? "time" : "times"}; last exit ${l.lastExit === -1 ? "timed out" : l.lastExit})` : "";
  return `Loops every ${l.every}${gate}: ${l.prompt}${skipped}`;
}

function toLoop(l: any): Loop | undefined {
  if (!l || typeof l !== "object" || typeof l.every !== "string" || typeof l.prompt !== "string") return undefined;
  const out: Loop = { every: l.every, prompt: l.prompt, next: typeof l.next === "string" ? l.next : undefined };
  if (typeof l.gate === "string" && l.gate) out.gate = l.gate;
  if (typeof l.skips === "number" && l.skips > 0) out.skips = l.skips;
  if (typeof l.lastExit === "number") out.lastExit = l.lastExit;
  return out;
}

/** An agent install as a session's pin names it. */
export interface PinnedAgent {
  id: string;
  version?: string;
  path?: string;
  label?: string;
}

/** The gateway's codeAgentChanged error's data, with its message. */
export interface PinIssue {
  reason: "gone" | "version" | string;
  message: string;
  pinned: PinnedAgent;
  current?: PinnedAgent;
  default?: PinnedAgent;
  failed?: string; // why going on with the default did not work
}

/** The JSON-RPC code of a session whose install is gone or changed. */
export const CODE_AGENT_CHANGED = -32050;

export function newSession(id: string, agent: string, cwd: string, host = "", workspace = host): Session {
  return { id, key: sessionKey(host, agent, id), host, workspace, agent, cwd, items: [], tools: {}, plan: [], modes: [], config: [], commands: [], working: false, connected: true, queued: [] };
}

/**
 * Where a session stands for the person (Carl 2026-12-12: "active,
 * waiting for user interaction, waiting for user, plan finished, working
 * on plan (subagents active), archived, and deleted"), derived from what
 * the desk has: interaction, a permission or question waits on them;
 * plan-finished, the turn ended with every plan entry completed; working,
 * a turn runs; plan-working, a turn runs on a plan (an entry not done) or
 * with subagents; your-turn, the turn ended and nothing is asked; archived,
 * put away (nothing sets it yet: archive with a reason plugs in here). A
 * deleted one is not the desk's (ended: its log is gone), so it has none.
 * The side bar groups by it (nav/model.ts).
 */
export type SessState = "interaction" | "plan-finished" | "working" | "plan-working" | "your-turn" | "archived";

export function sessionState(s: Pick<Session, "ask" | "working" | "plan" | "tools" | "archived">, o: { archived?: boolean } = {}): SessState {
  if (o.archived || s.archived) return "archived"; // Close… (internal/acpgw/archive.go)
  if (s.ask) return "interaction";
  if (s.working) return subagents(s) > 0 || s.plan.some((e) => e.status !== "completed") ? "plan-working" : "working";
  if (s.plan.length > 0 && s.plan.every((e) => e.status === "completed")) return "plan-finished";
  return "your-turn";
}

/**
 * How many subagents run in a session's turn: its tool calls still running
 * whose input names a subagent (Claude Code's Task tool: subagent_type).
 * Zero for an agent that says nothing of the kind.
 */
export function subagents(s: Pick<Session, "working" | "tools">): number {
  if (!s.working) return 0;
  let n = 0;
  for (const t of Object.values(s.tools)) if ((t.status === "pending" || t.status === "in_progress") && typeof t.rawInput?.subagent_type === "string") n++;
  return n;
}

export function status(s: Session): Status {
  if (s.ended) return "ended";
  if (!s.connected) return s.detached ? "detached" : "disconnected";
  if (s.ask) return "waiting";
  return s.working ? "working" : "idle";
}

function blockText(b: any): string {
  if (!b || typeof b !== "object") return "";
  switch (b.type) {
    case "text": {
      // A file attached as text (attach.ts) is named, not shown whole.
      const m = /^<attachment name="([^"]*)">\n[\s\S]*\n<\/attachment>$/.exec(b.text ?? "");
      return m ? "\n📎 " + m[1] : (b.text ?? "");
    }
    case "image":
      return "\n📎 image";
    case "audio":
      return "[audio]";
    case "resource_link":
      return `[${b.name ?? b.uri}]`;
    case "resource":
      // A file the person attached is named, not shown whole.
      if (typeof b.resource?.uri === "string" && b.resource.uri.startsWith("attachment:///")) {
        return "\n📎 " + decodeURIComponent(b.resource.uri.slice("attachment:///".length));
      }
      return b.resource?.text ?? `[${b.resource?.uri ?? "resource"}]`;
    default:
      return "";
  }
}

/** A tool call content item as a part, or null when it says nothing. */
export function toolPart(c: any): ToolPart | null {
  if (!c) return null;
  if (c.type === "content") {
    const img = blockImage(c.content);
    if (img) return { type: "image", img };
    const text = blockText(c.content);
    return text ? { type: "text", text } : null;
  }
  if (c.type === "diff") return { type: "diff", path: c.path ?? "", oldText: c.oldText ?? null, newText: c.newText ?? "" };
  if (c.type === "terminal") return { type: "terminal", terminalId: String(c.terminalId ?? "") };
  return null;
}

const parts = (cs: any[]): ToolPart[] => cs.map(toolPart).filter((p): p is ToolPart => !!p);

/** A tool call's content as one line of text (previews). */
export function partText(p: ToolPart): string {
  if (p.type === "text") return p.text;
  if (p.type === "diff") return `${p.path}: ${p.oldText === null ? "new file" : "edited"}`;
  if (p.type === "image") return "🖼 " + refName(p.img);
  return "terminal";
}

// A copy of a session that owns its items and tools once it changes them,
// so a batch of updates (a replay) copies each once, not once per update.
// Items are never changed in place: a changed item is a new object, so a
// row that shows an unchanged one need not render again.
class Draft {
  s: Session;
  now?: number; // the time of a live update (applyNotes's now); undefined in a replay
  private ownItems = false;
  private ownTools = false;
  constructor(s: Session) {
    this.s = { ...s };
  }
  items(): Item[] {
    if (!this.ownItems) {
      this.s.items = this.s.items.slice();
      this.ownItems = true;
    }
    return this.s.items;
  }
  tools(): Record<string, ToolCall> {
    if (!this.ownTools) {
      this.s.tools = { ...this.s.tools };
      this.ownTools = true;
    }
    return this.s.tools;
  }
}

/** A message dun or dund sent in the person's place (internal/harness,
 *  autoTag): the leading [tag] says it, so the desk shows it lightly
 *  (muted, not the person's bubble). */
const autoTag = /^\[[a-z][a-z0-9/_ .-]*\]/;

/** The desk's own mark on a prompt's user_message_chunk (store.ts,
 *  prompt): the id of the queued message it was, so its row stays. */
export const queuedMeta = "desk/queued";

/** A queued message as the log will draw it once sent (queue.ts): the same
 *  item its prompt's chunks make, keyed by its id. */
export function queuedItem(id: string, blocks: any[]): Item | undefined {
  const s = blocks.reduce((w: Session, content) => applyUpdate(w, { sessionUpdate: "user_message_chunk", content, _meta: { [queuedMeta]: id } }), newSession("", "", ""));
  return s.items[0];
}

/** A user_message_chunk's mark from the gateway (internal/acpgw/steer.go):
 *  sent while a turn ran; part is the block's index in its message. */
export function steeredPart(u: any): number | undefined {
  const m = u?._meta?.["dunacp/steered"];
  return m && typeof m === "object" ? Number(m.part ?? 0) : undefined;
}

/** Another session's message (internal/acpgw/msg.go): the sender, from the
 *  block's _meta, and its text without the header the model reads. */
export function msgFrom(u: any): { name: string; text: string } | undefined {
  const f = u?.content?._meta?.["dunacp/from"];
  if (!f || typeof f !== "object") return undefined;
  let text = blockText(u.content);
  if (text.startsWith("[Message from")) {
    const i = text.indexOf("\n\n");
    if (i >= 0) text = text.slice(i + 2);
  }
  return { name: String(f.name ?? "another session"), text };
}

/** A project's startup or teardown instructions (internal/acpgw/projectsrun.go). */
export interface Instr {
  kind: string; // startup, teardown
  from: string; // the project's title
  file: string;
}

/** A prompt block that is a project's startup or teardown instructions:
 *  its mark, and its text without the header the model reads. The desk
 *  shows it collapsed, the person's own prompt (its next block) as the
 *  message. */
export function instrOf(u: any): { instr: Instr; text: string } | undefined {
  const m = u?.content?._meta?.["dunacp/instructions"];
  if (!m || typeof m !== "object") return undefined;
  let text = blockText(u.content);
  if (text.startsWith("[")) {
    const i = text.indexOf("\n\n");
    if (i >= 0) text = text.slice(i + 2);
  }
  return { instr: { kind: String(m.kind ?? ""), from: String(m.from ?? "the project"), file: String(m.file ?? "") }, text };
}

/** The step a sub-agent's brief gives it ("Work step 1 of your parent's plan:" … "## 1 [>] Check the README"), its title; undefined for any other message. */
export function briefStep(text: string): string | undefined {
  if (!/^Work step \S+ of your parent's plan/.test(text.trimStart())) return undefined;
  const m = /^#{2,3} \S+ \[.\] (.+)$/m.exec(text);
  return m ? m[1].trim() : undefined;
}

/** Appends a chunk, joining it to the last item when it is of the same
 *  kind. A steered message's first part starts a message of its own; the
 *  rest join it, and nothing else does. Another session's message is one of
 *  its own, and nothing joins it. */
function chunk(d: Draft, kind: "user" | "agent" | "thought", text: string, steered?: number, from?: string, img?: ImageRef | null, instr?: Instr, qid?: string, mid?: string) {
  const items = d.s.items;
  const last = items[items.length - 1];
  const auto = kind === "user" && autoTag.test(text); // dun or dund's own message: its own item, shown lightly
  const lastSteered = last?.kind === "user" && !!last.steered;
  const lastFrom = last?.kind === "user" && (!!last.from || !!last.instr || !!last.auto);
  // A queued message's blocks join each other and nothing else: each is the
  // row it was while queued (a steered one's parts say it: steered > 0).
  const sameQ = kind !== "user" || steered !== undefined || (last?.kind === "user" ? last.qid : undefined) === qid;
  // Another message of the agent's (its messageId changed) is one of its own.
  const sameMsg = kind !== "agent" || last?.kind !== "agent" || last.mid === mid;
  const join = sameQ && sameMsg && !from && !instr && !auto && !lastFrom && !!last && last.kind === kind && !d.s.turnEnded && (steered === undefined ? !lastSteered : steered > 0 && lastSteered);
  if (join) {
    const it = d.items();
    const l = last as { text: string; images?: ImageRef[] };
    const timed = kind === "thought" && d.now !== undefined && (last as { started?: number }).started !== undefined;
    it[it.length - 1] = { ...last, text: l.text + text, ...(img ? { images: [...(l.images ?? []), img] } : {}), ...(timed ? { ended: d.now } : {}) } as Item;
    return;
  }
  const item: Item = kind === "user" && steered !== undefined ? { kind, text, steered: true } : { kind, text };
  if (kind === "user" && qid) (item as { qid?: string }).qid = qid;
  if (kind === "user" && from) (item as { from?: string }).from = from;
  if (kind === "user" && instr) (item as { instr?: Instr }).instr = instr;
  if (kind === "user" && auto) (item as { auto?: boolean }).auto = true;
  if (img) (item as { images?: ImageRef[] }).images = [img];
  if (kind === "thought" && d.now !== undefined) Object.assign(item, { started: d.now, ended: d.now }); // a thought seen live is timed
  if (kind === "agent" && mid) (item as { mid?: string }).mid = mid;
  if (kind === "user") d.s.nudging = false;
  else if (d.s.nudging) (item as { nudge?: boolean }).nudge = true;
  // A sub-agent's first message is its parent's brief for a step: with no
  // title of its own yet, it is named by that step, not only by the folder
  // its parent shares (desk-subagents' first round: the helper's window
  // read "greet", as its parent's did).
  if (kind === "user" && !d.s.title && !items.some((x) => x.kind === "user")) {
    const step = briefStep(text);
    if (step) d.s.title = step;
  }
  d.items().push(item);
  d.s.turnEnded = false;
}

/** A prompt's turn ended: the next chunk starts a message of its own, so
 *  two prompts with no answer between them are two bubbles. */
export function endTurn(s: Session): Session {
  return { ...s, working: false, turnEnded: true, stopping: false, hadTurn: true };
}

/** The session has had a turn (the agent said something, or a prompt
 *  ended): dun's start is over, whatever its last phases said. */
function hadTurn(d: Draft) {
  d.s.hadTurn = true;
}

/** A note in the conversation (the gateway's, such as a session restored
 * from its log); the next chunk starts a new message. */
export function addNote(s: Session, text: string): Session {
  return { ...s, items: [...s.items, { kind: "note", text }], turnEnded: true };
}

const finished = (st: string) => st === "completed" || st === "failed";

/** Times a call seen live: started when it is first seen past pending
 *  (dun's update to in_progress at its dispatch; a round's later calls
 *  wait pending), ended when it first finishes. */
function timed(t: ToolCall, seen: ToolCall | undefined, now: number | undefined) {
  if (seen?.started !== undefined) t.started = seen.started;
  else if (now !== undefined && t.status !== "pending" && (!seen || seen.status === "pending")) t.started = now;
  if (seen?.ended !== undefined) t.ended = seen.ended;
  else if (now !== undefined && t.started !== undefined && finished(t.status)) t.ended = now;
}

function step(d: Draft, u: any) {
  switch (u?.sessionUpdate) {
    case "user_message_chunk": {
      const part = steeredPart(u);
      const sid = u?._meta?.["dunacp/steered"]?.id;
      // Delivered: it is in the log now, no longer queued (queue.ts); the
      // row it had while queued is this message's (its qid).
      if (part === 0 && typeof sid === "string" && d.s.queued.some((q) => q.id === sid)) d.s.queued = d.s.queued.filter((q) => q.id !== sid);
      const lid = u?._meta?.[queuedMeta];
      const qid = typeof sid === "string" ? sid : typeof lid === "string" ? lid : undefined;
      const ins = instrOf(u);
      if (ins) return chunk(d, "user", ins.text, part, undefined, null, ins.instr);
      // The gateway's rename nudge (internal/acpgw/names.go): a quiet line, not the person's message.
      if (u?.content?._meta?.["dunacp/nudge"]) {
        // Not drawn, nor what the agent says to it (Carl's first desk
        // round, 2026-12-19): the name shows in the side bar and the title.
        d.items().push({ kind: "note", text: "Asked the agent to name this session.", nudge: true });
        d.s.turnEnded = true;
        d.s.nudging = true;
        return;
      }
      const from = msgFrom(u);
      const img = from ? null : blockImage(u.content);
      return chunk(d, "user", img ? "" : from ? from.text : blockText(u.content), part, from?.name, img, undefined, qid);
    }
    case "agent_message_chunk": {
      hadTurn(d);
      // dun's account at a turn's end of what waits and what is left open
      // (internal/acp turnNoteMeta): the desk has its own (the asks'
      // lines, Waiting on you, the plan), and as text it stayed in the
      // chat after the answer, still "waiting" (Carl's first desk round).
      if (u.content?._meta?.["dun/turnNote"]) return;
      // An image is shown, not named (its blockText).
      const img = blockImage(u.content);
      return chunk(d, "agent", img ? "" : blockText(u.content), undefined, undefined, img, undefined, undefined, typeof u.messageId === "string" ? u.messageId : undefined);
    }
    case "agent_thought_chunk":
      hadTurn(d);
      return chunk(d, "thought", blockText(u.content));
    case "tool_call": {
      hadTurn(d);
      const t: ToolCall = {
        id: u.toolCallId,
        title: u.title ?? "tool",
        kind: u.kind,
        status: u.status ?? "pending",
        content: parts(u.content ?? []),
        locations: u.locations ?? [],
        rawInput: u.rawInput,
        exit: exitOf(u.rawOutput),
        name: typeof u.name === "string" && u.name ? u.name : undefined,
        raw: withRaw(d.s.tools[u.toolCallId]?.raw, u),
      };
      const seen = d.s.tools[t.id];
      timed(t, seen, d.now);
      d.tools()[t.id] = t;
      if (!seen) d.items().push(d.s.nudging ? { kind: "tool", id: t.id, nudge: true } : { kind: "tool", id: t.id });
      return;
    }
    case "tool_call_update": {
      const old = d.s.tools[u.toolCallId] ?? { id: u.toolCallId, title: "tool", status: "pending", content: [], locations: [] };
      const t: ToolCall = {
        ...old,
        title: u.title ?? old.title,
        kind: u.kind ?? old.kind,
        status: u.status ?? old.status,
        content: u.content ? parts(u.content) : old.content,
        locations: u.locations ?? old.locations,
        rawInput: u.rawInput ?? old.rawInput,
        exit: exitOf(u.rawOutput) ?? old.exit,
        raw: withRaw(old.raw, u),
      };
      const seen = d.s.tools[t.id];
      timed(t, seen, d.now);
      d.tools()[t.id] = t;
      if (!seen) d.items().push(d.s.nudging ? { kind: "tool", id: t.id, nudge: true } : { kind: "tool", id: t.id });
      return;
    }
    case "plan":
      d.s.plan = u.entries ?? [];
      return;
    case "available_commands_update":
      d.s.commands = (u.availableCommands ?? []).map(toCommand).filter((c: Command | null): c is Command => !!c);
      return;
    case "current_mode_update":
      d.s.mode = u.currentModeId;
      return;
    case "config_option_update":
      d.s.config = toConfig(u.configOptions);
      return;
    case "usage_update": {
      const next = toUsage(u);
      if (!next) break;
      // A usage_update with no turn (a mid-turn one) keeps the per-turn
      // totals already read; one with a turn adds or replaces that turn.
      d.s.usage = next.turns ? { ...next, turns: { ...d.s.usage?.turns, ...next.turns } } : { ...next, turns: d.s.usage?.turns };
      return;
    }
    case "session_info_update": {
      d.s.title = u.title ?? d.s.title;
      const jobs = toJobs(u);
      if (jobs) d.s.jobs = jobs;
      const cr = toCfgReload(u);
      if (cr) {
        d.s.cfgReload = cr.waiting || cr.error ? { waiting: cr.waiting, asking: cr.asking || undefined, error: cr.error } : undefined;
        if (cr.restarted) {
          d.items().push({ kind: "note", text: "Restarted on the config change." });
          d.s.turnEnded = true;
        }
      }
      const ph = toPhases(u);
      // A start that is not done, after a turn, is stale (a bridge before
      // 2026-12-11 sent the one held at session/new at the first prompt,
      // after the done): the done one, with its summary, stays.
      if (ph?.scope === "startup") {
        if (!ph.done && d.s.hadTurn) return;
        d.s.startup = { ...ph, at: d.now ?? Date.now() };
      } else if (ph?.scope === "turn") d.s.turnPhases = ph;
      return;
    }
  }
}

/** Folds one session/update's `update` into s. */
export function applyUpdate(s: Session, u: any): Session {
  const d = new Draft(s);
  step(d, u);
  return d.s;
}

/** A notification of the session from the gateway, as it was sent. */
export interface Note {
  method: string;
  params: any;
}

/** Folds the session's notifications (session/update and the gateway's
 *  _dunacp/ ones) into s at once: a replay of a long log is one change,
 *  not one per message. now: a live notification's time (tool calls are
 *  timed by it); none for a replay. */
export function applyNotes(s: Session, notes: Note[], now?: number): Session {
  const d = new Draft(s);
  d.now = now;
  for (const n of notes) {
    switch (n.method) {
      case "session/update":
        step(d, n.params?.update);
        break;
      case "_dunacp/prompt_started":
        d.s.working = true;
        break;
      case "_dunacp/prompt_done":
        hadTurn(d);
        d.s.working = false;
        d.s.turnEnded = true;
        d.s.nudging = false;
        d.s.stopping = false;
        break;
      case "_dunacp/session_restored": // brought back from the gateway's log after a restart
        d.items().push({ kind: "note", text: String(n.params?.message ?? "Restored from the gateway's log.") });
        hadTurn(d);
        d.s.turnEnded = true;
        break;
      case "_dunacp/session_stopped": // Stop all: what it ended (internal/acpgw/stopall.go)
        if (n.params?.message) d.items().push({ kind: "note", text: String(n.params.message) });
        d.s.turnEnded = true;
        break;
      case "_dunacp/loop":
        d.s.loop = toLoop(n.params?.loop);
        break;
      case "_dunacp/session_mark":
        d.s.archived = n.params?.archived && typeof n.params.archived.reason === "string" ? n.params.archived : undefined;
        d.s.reviewOf = typeof n.params?.reviewOf === "string" && n.params.reviewOf ? n.params.reviewOf : undefined;
        break;
      case "_dunacp/form": {
        const p = n.params ?? {};
        d.items().push({ kind: "form", formId: String(p.formId ?? ""), message: String(p.message ?? ""), schema: p.requestedSchema });
        d.s.turnEnded = true;
        break;
      }
      case "_dunacp/form_done": {
        const id = String(n.params?.formId ?? "");
        const it = d.items();
        for (let i = it.length - 1; i >= 0; i--) {
          const x = it[i];
          if (x.kind === "form" && x.formId === id) {
            it[i] = { ...x, outcome: outcomeText(x.schema, n.params) };
            break;
          }
        }
        break;
      }
      case "_dun/reset":
        // dun's /clear: a new conversation from here; the tile folds what
        // came before (the model no longer sees it), and names the
        // conversation the clear started as the one being shown. The
        // context figure resets with the conversation (used is 0 until
        // the successor's first usage_update); the session's lifetime
        // spend does not, so the cost is kept.
        d.s.clearedAt = d.items().length;
        if (typeof n.params?.conversation === "string" && n.params.conversation) d.s.conversation = n.params.conversation;
        if (d.s.usage) d.s.usage = { ...d.s.usage, used: 0, answeredBy: undefined };
        break;
      case "_dunacp/window": // a windowed load's seq range: what "older" pages from
        d.s.firstSeq = typeof n.params?.first === "number" ? n.params.first : undefined;
        d.s.hasOlder = !!n.params?.hasOlder;
        break;
      case "_dunacp/agent_exited":
        // The agent's process stopped (its gateway restarted, or it
        // crashed): the session is not over. The desk reattaches
        // (store.ts, retryLoad) and a session/load starts the agent again;
        // what the person queued meanwhile is sent then.
        d.s.working = false;
        d.s.ask = undefined;
        d.s.connected = false;
        d.s.stopped = (d.s.stopped ?? 0) + 1;
        break;
      case "_dun/queue": {
        // A message dun queued while a turn runs (docs/acp.md, "The queue
        // is said to the client"): its row is drawn here — in the
        // conversation, above the composer, in the order dun queued them —
        // and stays where it rendered: delivery settles the row in place
        // (no second row), withdrawal takes it back. The id is dun's; the
        // strip's own entries are never said here (a steered message is
        // said by _dun/steering alone), so no row is drawn twice. An echo
        // with no id is said not at all; a state the desk does not know
        // draws nothing.
        const p = n.params ?? {};
        if (typeof p.id !== "string" || !p.id) break;
        const items = d.items();
        if (p.state === "queued") {
          const text = typeof p.text === "string" ? p.text : "";
          // This desk's own prompt, drawn when it was sent (store.ts
          // prompt: its qid) and taken by dun into a turn the desk did not
          // know was running (a sub-agent's first turn, its brief): that
          // row is the message's, so it carries dun's id and no second row
          // is drawn (an item chat's first message showed twice,
          // i_1manwx2yw8dndazbxktayj).
          let mine = -1;
          for (let i = items.length - 1; i >= 0; i--) {
            const x = items[i];
            if (x.kind === "user" && x.qid && !x.queue && x.text.trim() === text.trim()) {
              mine = i;
              break;
            }
          }
          if (mine >= 0) items[mine] = { ...(items[mine] as Extract<Item, { kind: "user" }>), queue: { id: p.id, state: "queued" } };
          else items.push({ kind: "user", text, queue: { id: p.id, state: "queued" } });
          d.s.turnEnded = true; // the next chunk is a message of its own
        } else if (p.state === "delivered") {
          for (let i = items.length - 1; i >= 0; i--) {
            const x = items[i];
            if (x.kind === "user" && x.queue && x.queue.id === p.id) {
              items[i] = { ...x, queue: { id: x.queue.id, state: "delivered" } };
              break;
            }
          }
        } else if (p.state === "withdrawn") {
          d.s.items = items.filter((x) => !(x.kind === "user" && x.queue?.id === p.id));
        }
        break;
      }
      case "_dun/start_failed": {
        // The engine did not start (docs/dun-acp.md "A failed start"): what
        // waits is saved. Session state, not an item's: a replay says it
        // again, and an empty reason (an engine started since) clears it;
        // the reply lands as any.
        const reason = typeof n.params?.reason === "string" ? n.params.reason.trim() : "";
        d.s.startFailed = reason ? { reason, person: n.params?.person === true } : undefined;
        break;
      }
    }
  }
  return d.s;
}

/** Where the start failure's line goes (Session.startFailed): the index of
 *  the person's last message when what waits first is theirs, -1 at the
 *  end of the chat (what waits is not theirs), undefined for none. */
export function startFailedAt(s: Pick<Session, "items" | "startFailed">): number | undefined {
  if (!s.startFailed) return undefined;
  if (!s.startFailed.person) return -1;
  for (let i = s.items.length - 1; i >= 0; i--) {
    const x = s.items[i];
    if (x.kind === "user" && !x.auto && !x.instr) return i;
  }
  return -1;
}

/** The line for a start that failed (Session.startFailed): the same words
 *  as the TUI's (internal/tui startFailedLine). */
export function startFailedLine(reason: string): string {
  return `The engine did not start: ${reason.trim().replace(/[.\s]+$/, "")}. Your message waits.`;
}

/** Takes in session/new's or session/load's result. */
export function applyInfo(s: Session, info: any): Session {
  const modes = info?.modes;
  const out = modes ? { ...s, modes: modes.availableModes ?? [], mode: modes.currentModeId } : s;
  return Array.isArray(info?.configOptions) ? { ...out, config: toConfig(info.configOptions) } : out;
}
