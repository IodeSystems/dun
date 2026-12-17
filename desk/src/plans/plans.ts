// Plans and asks across the system's hosts (docs/dun-acp.md "Plans and
// asks in the desk"; aw4 i_1ma0rwrba00jpkcfb2j31h item 3,
// i_1ma0ssd3ea1nmnc05gctdc items 1 and 3). Each host's gateway lists what
// its dund knows (GET /h/<host>/plans): every session with an open plan,
// its steps, and the asks waiting on the person (`dunctl plan ask`). The
// person answers one in place (POST /plans/answer); dund records it on
// the step and wakes the owner. Kept like recent.ts's lists: read on
// mount and when the hosts change, then every POLL_MS while the page
// shows, and again after an answer.
//
// An ask is one object of four kinds (docs/decisions.md "One ask"):
// choose (options, or images), approve (a document, or an agent's request
// to allow), clarify (readings, or the person's words), outbox. It is the
// session's that asked, shows as a card in that session's chat
// (plans/AskCard.tsx) as in the Asks and on the phone, and is answered by
// one route (POST /plans/answer), so an answer anywhere clears it
// everywhere. A live one (live: an agent's request held open now, a
// permission or a form) is answered with the request's result.

import { useEffect, useSyncExternalStore } from "react";
import { folderName, hostPath, sessionKey, setPlanTitle } from "../hosts";
import { gwFetch } from "../net";
import type { State } from "../store";

export type StepStatus = "todo" | "doing" | "done" | "blocked" | "dropped";
export type AskKind = "choose" | "approve" | "clarify" | "outbox";
const STATUSES: readonly StepStatus[] = ["todo", "doing", "done", "blocked", "dropped"];
const KINDS: readonly AskKind[] = ["choose", "approve", "clarify", "outbox"];

/** A kind as a host names it: the old words (answer: options, a choose; text: words, a clarify) read as the four; anything else is undefined. */
export function kindOf(k: unknown): AskKind | undefined {
  if (k === "answer") return "choose";
  if (k === "text") return "clarify";
  return KINDS.includes(k as AskKind) ? (k as AskKind) : undefined;
}

/** A session as the desk opens it: the agent and id the gateway maps dund's id to. */
export interface PlanSession {
  agent: string;
  sessionId: string;
  name?: string;
  cwd: string;
}

export interface PlanStep {
  id: string;
  title: string;
  status: StepStatus;
  blockedBy?: string;
  readyWhen?: string;
  reason?: string;
  needs: string[];
  owner?: string;
  /** The kind of the open ask on it. */
  ask?: AskKind;
  doneWhen?: string;
  /** Its free Markdown body. */
  body?: string;
  /** Its files: field, as written (relative to the plan's folder; globs allowed). */
  files: string[];
  /** Its report's absolute path, once a report came. */
  result?: string;
  /** Its needs on other plans' steps (docs/sessions.md "Plans that need other plans"). */
  xneeds?: XNeed[];
}

/** A step's need on another plan's step: that plan's session (a plan row's session on the same host), its step, their titles, and "waiting", "met" or "lost". */
export interface XNeed {
  plan: string;
  step: string;
  title: string;
  stepTitle: string;
  state: string;
}

/** Whose move a tracked step is (proto.Move*): the person's, someone named (or another plan), dun's detector (a watch), a schedule, or an agent's. */
export type Move = "you" | "someone" | "checking" | "scheduled" | "agent";
const MOVES: readonly Move[] = ["you", "someone", "checking", "scheduled", "agent"];

/**
 * A tracked step (a step with track:, or a delegated one; docs/plan-format.md
 * "Tracked steps"): its step in the plan it is listed under, the title it is
 * tracked by, its status, whose move it is (none once closed), the session
 * that works it (a plan row's session: a delegated step's owner, else the
 * plan's own) and that session as the desk opens it, the engine child in it
 * that works it, and the tracked step it nests under ("<session>#<step>";
 * none: the top of its session's tree). No desk UI reads it yet.
 */
export interface TrackedStep {
  step: string;
  title: string;
  status: StepStatus;
  move?: Move;
  worker?: string;
  workerSession?: PlanSession;
  /** "child 2": the engine child in worker's session that works it. */
  child?: string;
  parent?: string;
}

export interface Plan extends PlanSession {
  host: string;
  /** dund's id of the owner session. */
  session: string;
  goal: string;
  closed: number;
  total: number;
  asks: number;
  /** "you", a dund session id, or "" (a session's own plan). */
  spawnedBy: string;
  /** The originator, when it is a session dund still has. */
  origin?: PlanSession;
  steps: PlanStep[];
  /** Its owner waits for a running slot (plans.running), or for another owner in its folder. */
  queued?: boolean;
  /** "budget": paused at its spend budget, an ask open; "stopped": the person stopped it there. */
  paused?: string;
  /** Its spend in USD as the gateway reported it, against its budget (0: none). */
  spend?: number;
  budget?: number;
  /** Calls were made and none reported a cost: the budget cannot trip. */
  spendUnknown?: boolean;
  /** The title of the plan it waits on (an open step's need on another plan's step not done). */
  waitingOn?: string;
  /** Its tracked steps, in the plan's order. */
  tracked: TrackedStep[];
}

export interface AskOption {
  label: string;
  detail?: string;
}

export interface PlanAsk extends PlanSession {
  host: string;
  id: string;
  session: string;
  /** Its plan step ("" none: a live ask). */
  step: string;
  stepTitle: string;
  goal: string;
  kind: AskKind;
  question: string;
  options: AskOption[];
  recommend?: string;
  doc?: string;
  docText?: string;
  docFormat?: "markdown" | "text";
  picks: string[];
  at?: string;
  spawnedBy: string;
  origin?: PlanSession;
  /** The owner's reasoning and recommendation. */
  why?: string;
  /** dund's own ask: the plan's spend reached its budget and its owner is paused (notify.ts: a budget pause). */
  budget?: boolean;
  /** An outbox item (kind "outbox"): what would go out as the person (docs/plan-format.md "Outbox items"). */
  outbox?: OutboxView;
  /** A clarify ask's whose call it is ("you", "requester", a name) and why, in one line. */
  decides?: string;
  decidesWhy?: string;
  /** What the ask answers: the original message, in the owner's words. */
  inReplyTo?: string;
  /** A live ask: the agent's request held open now (session/request_permission or elicitation/create), answered with its result. */
  live?: LiveRequest;
}

/** An agent's request as the desk got it. */
export interface LiveRequest {
  method: string;
  params: any;
}

/** An outbox item as the gateway shows it (internal/acpgw/outbox.go outboxRow). */
export interface OutboxView {
  mode: "draft" | "text";
  to: string;
  inReplyTo?: string;
  /** A draft's link and version: the draft is reviewed where it lives. */
  link?: string;
  version?: string;
  /** A text item's words: the person's last revision, or the owner's. */
  text?: string;
  /** The person's revision shown, 0 the owner's words; original is the owner's when rev > 0. */
  rev: number;
  original?: string;
  /** What of its session's MCP calls the publish gate cannot see, in words. */
  ungated: string[];
}

/** An answer as POST /plans/answer takes it. */
export interface AnswerBody {
  id: string;
  choice?: string;
  pick?: number;
  approve?: boolean;
  note?: string;
  /** Rejected, with the note as its reason when there is one. */
  reject?: boolean;
  /** A clarify ask's route: whom to ask (the requester, or someone named). */
  ask?: string;
  /** A live ask's: the request's result (a permission's outcome, a form's action and content). */
  result?: unknown;
}

/** What the person did with an ask, before answerBody checks it. */
export interface AnswerInput {
  choice?: string;
  pick?: number;
  approve?: boolean;
  note?: string;
  reject?: boolean;
  ask?: string;
}

const str = (v: unknown): string | undefined => (typeof v === "string" && v ? v : undefined);
const num = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) ? v : 0);
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string" && !!x) : []);

function toSession(r: any): PlanSession | undefined {
  if (!r || typeof r !== "object" || !str(r.agent) || !str(r.sessionId)) return undefined;
  const s: PlanSession = { agent: r.agent, sessionId: r.sessionId, cwd: str(r.cwd) ?? "" };
  if (str(r.name)) s.name = r.name;
  return s;
}

function toStep(r: any): PlanStep | undefined {
  if (!r || typeof r !== "object" || !str(r.id)) return undefined;
  const s: PlanStep = { id: r.id, title: str(r.title) ?? "", status: STATUSES.includes(r.status) ? r.status : "todo", needs: strs(r.needs), files: strs(r.files) };
  for (const k of ["blockedBy", "readyWhen", "reason", "owner", "doneWhen", "body", "result"] as const) if (str(r[k])) s[k] = r[k];
  if (KINDS.includes(r.ask)) s.ask = r.ask;
  const xs = (Array.isArray(r.xneeds) ? r.xneeds : [])
    .filter((x: any) => x && str(x.plan) && str(x.step))
    .map((x: any): XNeed => ({ plan: x.plan, step: x.step, title: str(x.title) ?? x.plan, stepTitle: str(x.stepTitle) ?? "", state: str(x.state) ?? "waiting" }));
  if (xs.length) s.xneeds = xs;
  return s;
}

function toTracked(r: any): TrackedStep | undefined {
  if (!r || typeof r !== "object" || !str(r.step) || !str(r.title)) return undefined;
  const t: TrackedStep = { step: r.step, title: r.title, status: STATUSES.includes(r.status) ? r.status : "todo" };
  if (MOVES.includes(r.move)) t.move = r.move;
  for (const k of ["worker", "child", "parent"] as const) if (str(r[k])) t[k] = r[k];
  const w = toSession(r.workerSession);
  if (w) t.workerSession = w;
  return t;
}

/** An external need in words: "Write the parser" step 3. */
export const xLabel = (x: XNeed) => `"${x.title}" step ${x.step}`;

/** The need on another plan a step waits on: its first not met (undefined: none, or the step is closed). */
export function xWaiting(s: PlanStep): XNeed | undefined {
  if (s.status === "done" || s.status === "dropped") return undefined;
  return s.xneeds?.find((x) => x.state !== "met");
}

/** A /plans plan row of host's, checked; undefined when it names no session. */
export function toPlan(host: string, r: any): Plan | undefined {
  const s = toSession(r);
  if (!s || !str(r.session)) return undefined;
  const steps = (Array.isArray(r.steps) ? r.steps : []).map(toStep).filter((x: PlanStep | undefined): x is PlanStep => !!x);
  const p: Plan = { ...s, host, session: r.session, goal: str(r.goal) ?? "", closed: num(r.closed), total: num(r.total) || steps.length, asks: num(r.asks), spawnedBy: str(r.spawnedBy) ?? "", steps,
    tracked: (Array.isArray(r.tracked) ? r.tracked : []).map(toTracked).filter((x: TrackedStep | undefined): x is TrackedStep => !!x) };
  const o = toSession(r.origin);
  if (o) p.origin = o;
  if (r.queued === true) p.queued = true;
  if (str(r.paused)) p.paused = r.paused;
  if (typeof r.spend === "number" && Number.isFinite(r.spend)) p.spend = r.spend;
  if (num(r.budget) > 0) p.budget = num(r.budget);
  if (r.spendUnknown === true) p.spendUnknown = true;
  if (str(r.waitingOn)) p.waitingOn = r.waitingOn;
  return p;
}

/** A plan's run in plain words: "queued", "paused" (or "stopped"), "spend unknown"; "" running with nothing to say. */
export function runText(p: Pick<Plan, "queued" | "paused" | "spend" | "spendUnknown">): string {
  const w: string[] = [];
  if (p.paused === "stopped") w.push("stopped");
  else if (p.paused) w.push("paused");
  else if (p.queued) w.push("queued");
  if (p.spendUnknown && p.spend === undefined) w.push("spend unknown");
  return w.join(" · ");
}

/** A plan's spend against its budget, for a tooltip: "$0.42 of $2"; "" none reported. */
export function spendText(p: Pick<Plan, "spend" | "budget">): string {
  if (p.spend === undefined) return "";
  const usd = (v: number) => "$" + (Number.isInteger(v) ? String(v) : v.toFixed(2));
  return p.budget ? `${usd(p.spend)} of ${usd(p.budget)}` : usd(p.spend);
}

/** A /plans ask row of host's, checked; undefined when it lacks what answering needs. */
export function toAsk(host: string, r: any): PlanAsk | undefined {
  const s = toSession(r);
  const live = r?.live && str(r.live.method) ? { method: r.live.method as string, params: r.live.params ?? {} } : undefined;
  if (!s || !str(r.id) || !str(r.session) || (!str(r.step) && !live)) return undefined;
  const a: PlanAsk = {
    ...s,
    host,
    id: r.id,
    session: r.session,
    step: str(r.step) ?? "",
    stepTitle: str(r.stepTitle) ?? "",
    goal: str(r.goal) ?? "",
    kind: kindOf(r.kind) ?? "clarify",
    question: str(r.question) ?? "",
    options: (Array.isArray(r.options) ? r.options : []).filter((o: any) => o && str(o.label)).map((o: any) => (str(o.detail) ? { label: o.label, detail: o.detail } : { label: o.label })),
    picks: strs(r.picks),
    spawnedBy: str(r.spawnedBy) ?? "",
  };
  for (const k of ["recommend", "doc", "docText", "at", "why"] as const) if (str(r[k])) a[k] = r[k];
  if (live) a.live = live;
  if (r.budget === true) a.budget = true;
  if (r.docFormat === "markdown" || r.docFormat === "text") a.docFormat = r.docFormat;
  const o = toSession(r.origin);
  if (o) a.origin = o;
  for (const k of ["decides", "decidesWhy", "inReplyTo"] as const) if (str(r[k])) a[k] = r[k];
  const ob = r.outbox;
  if (a.kind === "outbox" && ob && (ob.mode === "draft" || ob.mode === "text")) {
    a.outbox = { mode: ob.mode, to: str(ob.to) ?? "", rev: num(ob.rev), ungated: strs(ob.ungated) };
    for (const k of ["inReplyTo", "link", "version", "text", "original"] as const) if (str(ob[k])) a.outbox[k] = ob[k];
  }
  return a;
}

/** The asks of session skey (host/agent/sessionId): its cards in its chat. */
export function asksOfSession(asks: PlanAsk[], skey: string): PlanAsk[] {
  return asks.filter((a) => sessionKey(a.host, a.agent, a.sessionId) === skey);
}

/** A session's open request (its chat's) as the live ask it is: what the Asks list has of it, from the chat's side. */
export function liveAskOf(s: { host: string; agent: string; id: string; cwd: string }, r: { method: string; params: any; rid?: string }): PlanAsk {
  const perm = r.method !== "elicitation/create";
  const q = perm ? r.params?.toolCall?.title : r.params?.message;
  return {
    host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd, session: s.id, id: "live:" + (r.rid ?? ""), step: "", stepTitle: "", goal: "",
    kind: perm ? "approve" : "clarify", question: typeof q === "string" && q ? q : "The agent asks", options: [], picks: [], spawnedBy: "",
    live: { method: r.method, params: r.params },
  };
}

/** A choose of images (picked by index), not of options. */
export const picksImages = (a: Pick<PlanAsk, "kind"> & { picks?: string[] }) => a.kind === "choose" && (a.picks?.length ?? 0) > 0;

/** A clarify with readings (and routes), not a plain question. */
export const hasReadings = (a: Pick<PlanAsk, "kind"> & { options?: AskOption[]; decides?: string }) => a.kind === "clarify" && ((a.options?.length ?? 0) > 0 || !!a.decides);

/** An outbox item: kind outbox, its row read. */
export const isOutbox = (a: PlanAsk): a is PlanAsk & { outbox: OutboxView } => a.kind === "outbox" && !!a.outbox;

/** The Outbox's groups: by destination, the newest item's group first, each newest first. */
export function outboxGroups(asks: PlanAsk[]): { to: string; items: PlanAsk[] }[] {
  const groups = new Map<string, PlanAsk[]>();
  for (const a of sortAsks(asks.filter(isOutbox))) {
    const to = a.outbox!.to || "(nowhere named)";
    groups.set(to, [...(groups.get(to) ?? []), a]);
  }
  return [...groups].map(([to, items]) => ({ to, items }));
}

// ---- the marks and states (pure)

export type Mark = "done" | "doing" | "you" | "other" | "todo" | "dropped";

/** Who a step waits on is the person ("you", as planfile.OnPerson reads it). */
export function onPerson(by: string | undefined): boolean {
  return ["you", "person", "the person", "user", "the user", "me"].includes((by ?? "").trim().toLowerCase());
}

/** A step's kind of mark: blocked on the person (or with an ask, or with no one named) is "you". */
export function markOf(s: PlanStep): Mark {
  switch (s.status) {
    case "done":
      return "done";
    case "doing":
      return "doing";
    case "dropped":
      return "dropped";
    case "blocked":
      return s.ask || onPerson(s.blockedBy) || (!s.blockedBy && !s.owner?.startsWith("child ")) ? "you" : "other";
  }
  return "todo";
}

export const MARK_GLYPH: Record<Mark, string> = { done: "✓", doing: "→", you: "!", other: "…", todo: "○", dropped: "–" };

/** A step's short state, as the plan view shows it beside the title. */
export function stateOf(s: PlanStep, steps: PlanStep[]): string {
  const m = markOf(s);
  if (m === "done") return "done";
  if (m === "dropped") return "dropped";
  if (m === "doing") return s.owner?.startsWith("child ") ? s.owner : "doing";
  if (m === "you") return s.ask ? `waiting on you: ${s.ask}` : "waiting on you";
  if (m === "other") return `waiting on ${s.blockedBy ?? "others"}`;
  const x = xWaiting(s);
  if (x) return `waiting on ${xLabel(x)}`;
  const open = s.needs.filter((n) => {
    const d = steps.find((x) => x.id === n);
    return !d || (d.status !== "done" && d.status !== "dropped");
  });
  return open.length ? `needs ${open.join(", ")}` : "ready";
}

/** "4/9". */
export const progressText = (p: Pick<Plan, "closed" | "total">) => `${p.closed}/${p.total}`;

/** "1 ask", "2 asks". */
export const asksText = (n: number) => `${n} ask${n === 1 ? "" : "s"}`;

/** A goal cut to its first three words (the names rule: folder, then a title of 3 words or fewer). */
export function shortGoal(goal: string): string {
  return goal.trim().split(/\s+/).slice(0, 3).join(" ");
}

/** A plan's name: its folder, then its goal's first three words. */
export function planName(p: Pick<Plan, "cwd" | "goal" | "name">): { folder: string; short: string } {
  return { folder: folderName(p.cwd) || p.name || "plan", short: shortGoal(p.goal) };
}

/** The plans, those with asks first (most asks first), then the least done. */
export function sortPlans(ps: Plan[]): Plan[] {
  const left = (p: Plan) => p.total - p.closed;
  return [...ps].sort((a, b) => (b.asks > 0 ? 1 : 0) - (a.asks > 0 ? 1 : 0) || b.asks - a.asks || left(b) - left(a) || a.goal.localeCompare(b.goal));
}

/** The asks, newest first. */
export function sortAsks(as: PlanAsk[]): PlanAsk[] {
  const t = (a: PlanAsk) => (a.at ? Date.parse(a.at) || 0 : 0);
  return [...as].sort((a, b) => t(b) - t(a));
}

/** The open asks of the plans session skey (host/agent/sessionId) spawned. */
export function asksFrom(asks: PlanAsk[], skey: string): PlanAsk[] {
  return asks.filter((a) => a.origin && sessionKey(a.host, a.origin.agent, a.origin.sessionId) === skey);
}

/** A plan's open asks. */
export function asksOf(asks: PlanAsk[], p: Pick<Plan, "host" | "session">): PlanAsk[] {
  return asks.filter((a) => a.host === p.host && a.session === p.session);
}

/** The body an ask's answer posts, or why it cannot go yet. */
export function answerBody(a: Pick<PlanAsk, "id" | "kind"> & Partial<Pick<PlanAsk, "picks" | "options" | "decides">>, v: AnswerInput): AnswerBody | string {
  const note = v.note?.trim() || undefined;
  const b: AnswerBody = { id: a.id };
  if (note) b.note = note;
  // A rejection, on any kind: the reason is optional (with one, the owner
  // revises and it comes back; with none, the owner drops it or finds
  // another way).
  if (v.reject) return { ...b, reject: true };
  switch (a.kind) {
    case "choose":
      if (picksImages(a)) {
        if (v.pick === undefined || v.pick < 0) return "Pick one";
        b.pick = v.pick;
        return b;
      }
      if (!v.choice && !note) return "Pick an option, or write your own words";
      if (v.choice) b.choice = v.choice;
      return b;
    case "approve":
    case "outbox":
      b.approve = true;
      return b;
    case "clarify": {
      if (!hasReadings(a)) {
        if (!note) return "Write your answer";
        return b;
      }
      const who = v.ask?.trim();
      if (v.ask !== undefined) {
        if (!who) return "Name who to ask";
        b.ask = who;
        return b;
      }
      if (!v.choice && !note) return "Pick a reading, or write your own";
      if (v.choice) b.choice = v.choice;
      return b;
    }
  }
}

// ---- the hosts' plans, kept for the page

let plans: Record<string, Plan[]> = {}; // by host
let asks: Record<string, PlanAsk[]> = {}; // by host
let fetched: Record<string, number> = {};
let snap = { plans: [] as Plan[], asks: [] as PlanAsk[] };
const subs = new Set<() => void>();
const FRESH_MS = 20_000;
const POLL_MS = 30_000;
/** How long an answered card shows what was sent before the list is read again. */
const SENT_SHOW_MS = 2_500;

function emit() {
  snap = { plans: sortPlans(Object.values(plans).flat()), asks: sortAsks(Object.values(asks).flat()) };
  for (const f of subs) f();
}

/** Asks host's gateway for its plans and asks (again, once a while old). */
export async function refreshPlans(host: string, force = false): Promise<void> {
  if (!force && Date.now() - (fetched[host] ?? 0) < FRESH_MS) return;
  fetched = { ...fetched, [host]: Date.now() };
  try {
    const r = await gwFetch(hostPath(host, "plans"), { credentials: "same-origin" });
    if (!r.ok) {
      if (r.status === 404 && (plans[host] || asks[host])) {
        // an older gateway: nothing to show
        delete plans[host];
        delete asks[host];
        emit();
      }
      return;
    }
    const j = await r.json();
    plans = { ...plans, [host]: (Array.isArray(j?.plans) ? j.plans : []).map((x: unknown) => toPlan(host, x)).filter((x: Plan | undefined): x is Plan => !!x) };
    asks = { ...asks, [host]: (Array.isArray(j?.asks) ? j.asks : []).map((x: unknown) => toAsk(host, x)).filter((x: PlanAsk | undefined): x is PlanAsk => !!x) };
    emit();
  } catch {
    /* unreachable: as it was */
  }
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => subs.delete(f);
}

/** Every reachable host's plans and asks, read as needed and every POLL_MS while the page shows. */
export function usePlans(st: Pick<State, "hosts">): { plans: Plan[]; asks: PlanAsk[] } {
  const v = useSyncExternalStore(subscribe, () => snap);
  const names = st.hosts.filter((h) => h.reachable).map((h) => h.name).join("\n");
  useEffect(() => {
    const all = (force: boolean) => {
      for (const h of names.split("\n")) if (h) void refreshPlans(h, force);
    };
    all(false);
    const t = setInterval(() => document.visibilityState === "visible" && all(false), POLL_MS); // FRESH_MS < POLL_MS: every user of it shares one read
    return () => clearInterval(t);
  }, [names]);
  return v;
}

/** The plans and asks now, outside React (notify.ts, pwa.ts). */
export const plansNow = () => snap;

/** Calls f after every change of the plans or asks; returns the unsubscribe. */
export const onPlans = (f: () => void) => subscribe(f);

/** Whether host's plans and asks have been read (so an ask not among them is not open). */
export const plansLoaded = (host: string) => host in asks;

/** What is known now, without reading again (a window that only shows it). */
export function usePlansNow(): { plans: Plan[]; asks: PlanAsk[] } {
  return useSyncExternalStore(subscribe, () => snap);
}

/** An error a POST /plans/answer answered with. */
export class AnswerError extends Error {
  constructor(
    msg: string,
    readonly gone: boolean,
  ) {
    super(msg);
  }
}

function dropAsk(host: string, id: string) {
  const l = asks[host];
  if (!l?.some((a) => a.id === id)) return;
  asks = { ...asks, [host]: l.filter((a) => a.id !== id) };
  plans = { ...plans, [host]: (plans[host] ?? []).map((p) => (l.some((a) => a.id === id && a.session === p.session) ? { ...p, asks: Math.max(0, p.asks - 1) } : p)) };
  emit();
}

/** Sends an answer: the gateway's word ("step 5: you chose B"). A gone ask (answered or cancelled elsewhere) is dropped at once. */
export async function answerAsk(host: string, body: AnswerBody): Promise<string> {
  const r = await gwFetch(hostPath(host, "plans/answer"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!r.ok) {
    const why = (await r.text().catch(() => "")).trim();
    if (r.status === 404) {
      dropAsk(host, body.id);
      void refreshPlans(host, true);
      throw new AnswerError(why || "already answered or cancelled", true);
    }
    throw new AnswerError(why || `the host answered ${r.status}`, false);
  }
  const j = await r.json().catch(() => ({}));
  // The card says what was sent for a moment; the next read, which no longer has the ask, takes it away.
  setTimeout(() => void refreshPlans(host, true), SENT_SHOW_MS);
  return typeof j?.sent === "string" ? j.sent : "sent";
}

/** Keeps the person's edit of an outbox text item as its next revision (POST /plans/revise): the revision's number. */
export async function reviseAsk(host: string, id: string, text: string): Promise<number> {
  const r = await gwFetch(hostPath(host, "plans/revise"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id, text }),
  });
  if (!r.ok) {
    const why = (await r.text().catch(() => "")).trim();
    if (r.status === 404) dropAsk(host, id);
    throw new AnswerError(why || `the host answered ${r.status}`, r.status === 404);
  }
  const j = await r.json().catch(() => ({}));
  const rev = num(j?.rev);
  const l = asks[host];
  if (l) {
    asks = { ...asks, [host]: l.map((a) => (a.id === id && a.outbox ? { ...a, outbox: { ...a.outbox, text, rev, original: a.outbox.original ?? a.outbox.text } } : a)) };
    emit();
  }
  return rev;
}

/** The plan an ask is on, and its step. */
export function stepOfAsk(plans: Plan[], a: Pick<PlanAsk, "host" | "session" | "step">): { plan?: Plan; step?: PlanStep } {
  const plan = plans.find((p) => p.host === a.host && p.session === a.session);
  return { plan, step: plan?.steps.find((s) => s.id === a.step) };
}

/** The steps that wait on step id (their needs name it). */
export function waitingOn(steps: PlanStep[], id: string): PlanStep[] {
  return steps.filter((s) => s.needs.includes(id));
}

/** A step's file as an absolute path on its host: relative ones against the plan's folder; a glob is no file (undefined). */
export function filePath(cwd: string, f: string): string | undefined {
  if (/[*?[\]{}]/.test(f)) return undefined;
  if (f.startsWith("/")) return f;
  const base = cwd.replace(/\/+$/, "");
  return base ? `${base}/${f.replace(/^\.\//, "")}` : undefined;
}

/** The route of an ask's n-th image on host. */
export const pickURL = (host: string, id: string, n: number) => hostPath(host, `plans/image?ask=${encodeURIComponent(id)}&n=${n}`);

setPlanTitle((host, session) => {
  const p = snap.plans.find((x) => x.host === host && x.session === session);
  if (!p) return undefined;
  const n = planName(p);
  return [n.folder, n.short].filter(Boolean).join(" ");
}, (host, id) => {
  const a = snap.asks.find((x) => x.host === host && x.id === id);
  return a ? (a.step ? `${folderName(a.cwd)} step ${a.step}` : folderName(a.cwd)) : undefined;
});

/** For tests: host's plans and asks, as a /plans answer would set them. */
export function setPlansForTest(host: string, j: { plans?: unknown[]; asks?: unknown[] }) {
  plans = { ...plans, [host]: (j.plans ?? []).map((x) => toPlan(host, x)).filter((x): x is Plan => !!x) };
  asks = { ...asks, [host]: (j.asks ?? []).map((x) => toAsk(host, x)).filter((x): x is PlanAsk => !!x) };
  fetched = { ...fetched, [host]: Date.now() };
  emit();
}

export function resetPlansForTest() {
  plans = {};
  asks = {};
  fetched = {};
  emit();
}
