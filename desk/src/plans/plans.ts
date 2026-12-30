// Plans and asks across the system's hosts (docs/dun-acp.md "Plans and
// asks in the desk"; aw4 i_1ma0rwrba00jpkcfb2j31h item 3,
// i_1ma0ssd3ea1nmnc05gctdc items 1 and 3). Each host's gateway lists what
// its dund knows (GET /h/<host>/plans): every session with an open plan,
// its steps, and the asks waiting on the person (an `ask:` on a plan step). The
// person answers one in place (POST /plans/answer); dund records it on
// the step and wakes the owner. Kept like recent.ts's lists: read on
// mount and when the hosts change, then again when the host's model
// changes (model/store.ts onModelChange: a push, an event; nothing on a
// clock), and after an answer.
//
// An ask is one object of three kinds (docs/decisions.md "One ask"):
// choose (options, or images), approve (a document, an agent's request to
// allow, or a proposal: artifacts for a use), clarify (readings, or the
// person's words). It is the
// session's that asked, shows as a card in that session's chat
// (plans/AskCard.tsx) as in the Asks and on the phone, and is answered by
// one route (POST /plans/answer), so an answer anywhere clears it
// everywhere. A live one (live: an agent's request held open now, a
// permission or a form) is answered with the request's result.

import { useEffect, useSyncExternalStore } from "react";
import { subOf } from "../address";
import { folderName, hostPath, sessionKey, setPlanTitle } from "../hosts";
import { gwFetch } from "../net";
import { GqlError, gql, long, orOld, toLong } from "../gql/client";
import { AnswerPlanDocument, DiscussReviewDocument, ReverseDecisionDocument, WithdrawPlanDocument } from "../gql/graphql";
import { track } from "../model/changes";
import { followModel, onModelChange } from "../model/store";
import { touch } from "../nav/tiers";
import { staleReads } from "../stale";
import type { State } from "../store";

export type StepStatus = "todo" | "doing" | "done" | "blocked" | "dropped";
/** model: dund's own ask, a spawn's move to a costlier or unknown-price model (docs/dun-acp.md "Model approvals (as built)"): its options are MODEL_ONCE, MODEL_SESSION, MODEL_DENY. */
export type AskKind = "choose" | "approve" | "clarify" | "model";
const STATUSES: readonly StepStatus[] = ["todo", "doing", "done", "blocked", "dropped"];
const KINDS: readonly AskKind[] = ["choose", "approve", "clarify", "model"];
/** A model ask's choices, as dund names them (proto.ModelAllowOnce, ModelAllowSession, ModelDeny); its options' labels, in this order, say what each grants ("Allow big instead of small, this session"). */
export const MODEL_ONCE = "Allow once";
export const MODEL_SESSION = "Allow for this session";
export const MODEL_DENY = "Deny";
const MODEL_CHOICES = [MODEL_ONCE, MODEL_SESSION, MODEL_DENY];

/** A model ask's three options' labels, once, session, deny: its own, else the choices' names. */
export function modelLabels(a: Pick<PlanAsk, "options">): [string, string, string] {
  const l = (i: number) => a.options?.[i]?.label || MODEL_CHOICES[i];
  return [l(0), l(1), l(2)];
}

/** A kind as a host names it: the old words (answer: options, a choose; text: words, a clarify) read as the three; anything else is undefined. */
export function kindOf(k: unknown): AskKind | undefined {
  if (k === "answer") return "choose";
  if (k === "text") return "clarify";
  return KINDS.includes(k as AskKind) ? (k as AskKind) : undefined;
}

/** An outbox item: an ask whose inReplyTo names the message it will publish as (docs/dun-acp.md "Outbox and proposals"). */
export function isOutbox(a: Pick<PlanAsk, "inReplyTo">): boolean {
  return !!a.inReplyTo;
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
  /** Its report's first line, and done when's last check (proto.OpenPlanStep): never the report's text. */
  summary?: string;
  check?: StepCheck;
  /** Its needs on other plans' steps (docs/sessions.md "Plans that need other plans"). */
  xneeds?: XNeed[];
  /** A running step's clock, the host's (docs/product.md "Every task is time-boxed"): when it started and when its time box ends, RFC3339. */
  started?: string;
  boxAt?: string;
  /** A step for review's latest critic verdict (docs/plan-format.md "review"): "pass (round 1)", "2 findings, sent back (round 1)". */
  critic?: string;
}

/** Done when's check as it last ran (proto.StepCheck): its command, its exit, and whether it passed; command "": done when names none, no check ran. */
export interface StepCheck {
  command: string;
  exit: number;
  ok: boolean;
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
 * none: the top of its session's tree). A watch follows the outcome
 * (docs/decisions.md): was is the title the delegating plan still has when
 * the owner renamed its root (title is then the owner's), watch the watch
 * now, retargeted its latest change of command.
 */
export interface TrackedStep {
  step: string;
  title: string;
  was?: string;
  status: StepStatus;
  move?: Move;
  worker?: string;
  /** A sub-agent's is its own session, "<session>.<n>". */
  workerSession?: PlanSession;
  parent?: string;
  watch?: string;
  retargeted?: Retarget;
}

/** A change of a step's watch: command (proto.Retarget): before, after, when (RFC3339), and the step body's note then. */
export interface Retarget {
  from: string;
  to: string;
  at: string;
  note?: string;
}

/** A watch command as a row names it: its space folded, cut to 40 characters (plansvc.ShortTarget). */
export function shortTarget(cmd: string): string {
  const s = cmd.trim().split(/\s+/).join(" ");
  return s.length > 40 ? s.slice(0, 39).trimEnd() + "…" : s;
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
  /** Every step closed (the listing's finished): nothing of it is open or waits on the person. */
  finished?: boolean;
  /** Its tracked steps, in the plan's order. */
  tracked: TrackedStep[];
}

/**
 * The id store.openAgent takes for a step's owner: a spawned child's session
 * id for owner "child <id>" (6d); an older engine's in-process child's
 * session, "<dund id>.<n>", for owner "child n"; else the session's dund id
 * (docs/sessions.md "Sub-agents are sessions").
 */
export function agentId(session: string, owner?: string): string {
  const m = /^child (\S+)$/.exec(owner?.trim() ?? "");
  if (!m) return session;
  return /^\d+$/.test(m[1]) ? `${session}.${m[1]}` : m[1];
}

/** A sub-agent's session as stepWorker reads it: its id, "<parent>.<n>", and its row's title. */
export interface SubTitle {
  id: string;
  title?: string;
}

/** Sub-agent title names step s: an older dund titled a step's in-process sub-agent by the step's title (legacy rows). */
export const titledFor = (s: { title?: string }, title: string | undefined) => !!title?.trim() && title.trim() === s.title?.trim();

/**
 * Who works, or worked, step s of plan p, as store.openAgent takes it. In
 * order: the step's owner "child N", its sub-agent's own session
 * "<session>.<N>"; the tracked worker when it is another session (a
 * delegated step's owner, or a sub-agent); the newest sub-agent of the
 * session titled for the step (subs), since the harness clears "child N"
 * once the step's child ends (internal/harness/agents.go stepEnded); else
 * the plan's own session.
 */
export function stepWorker(p: Pick<Plan, "session" | "tracked">, s: { id?: string; title?: string; owner?: string }, subs: SubTitle[] = []): string {
  const owner = agentId(p.session, s.owner);
  if (owner !== p.session) return owner;
  const t = s.id ? p.tracked?.find((x) => x.step === s.id)?.worker : undefined;
  if (t && t !== p.session) return t;
  const num = (id: string) => {
    const sub = subOf(id);
    return sub?.parent === p.session ? sub.sub : 0;
  };
  let best: SubTitle | undefined;
  for (const x of subs) if (num(x.id) && titledFor(s, x.title) && (!best || num(x.id) > num(best.id))) best = x;
  return best?.id ?? p.session;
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
  /** GET /plans left a closed ask's docText out: readAsk has it. */
  trimmed?: boolean;
  docFormat?: "markdown" | "text";
  picks: string[];
  at?: string;
  spawnedBy: string;
  origin?: PlanSession;
  /** The owner's reasoning and recommendation. */
  why?: string;
  /** dund's own ask: the plan's spend reached its budget and its owner is paused (notify.ts: a budget pause). */
  budget?: boolean;
  /** A proposal's artifacts (an approve ask; docs/plan-format.md "Proposals") and what they are for. */
  artifacts?: ArtifactView[];
  use?: string;
  /** A proposal's version (1 as proposed, one more a revision): an approval names the version shown. */
  version?: number;
  /** Its revisions, in order (plansvc revise.go). */
  edits?: ProposalEdit[];
  /** A closed ask (the listing's closed; docs/asks.md "Closed asks"): answered, a proposal taken back, an ask whose step was dropped, or a question its agent closed, decided for the person; shown on its step and in Your asks' Answered, never waiting on the person. */
  status?: "answered" | "withdrawn" | "dropped" | "decided";
  /** An answered ask's answer as its host recorded it. */
  answer?: AskAnswer;
  /** A closed ask's step now: what happened after. */
  outcome?: { status: string; account?: string };
  /** A decided question's decision: the account its agent closed the step with. */
  account?: string;
  /** A clarify ask's whose call it is ("you", "requester", a name) and why, in one line. */
  decides?: string;
  decidesWhy?: string;
  /** What the ask answers: the original message, in the owner's words. */
  inReplyTo?: string;
  /** The session the ask waits on, and its name ("" or absent: you); toWhy how it came there (owner first). Only that session answers it. */
  to?: string;
  toName?: string;
  toWhy?: string;
  /** A live ask: the agent's request held open now (session/request_permission or elicitation/create), answered with its result. */
  live?: LiveRequest;
  /** The owner's briefing (docs/asks.md): tl;dr, options with pros, cons and risks, the recommendation and why, links and files. */
  brief?: Brief;
  /** Who owns it: its session, and the parent's plan and step that handed it the question. */
  owner?: AskOwner;
  /** The queue's (internal/acpgw askqueue.go): the plan it belongs to, how many open steps wait on it there, and stale (that plan or step is no longer open). */
  plan?: string;
  blocks: number;
  stale?: boolean;
  /** A session review's proposal (internal/acpgw reviewprops.go): its kind, the reviewed session's name, its items, approved by number. Its session is its discussion's, once one started (none before). */
  review?: ReviewAsk;
}

export interface ReviewAsk {
  kind: string; // harness, project
  of: string;
  /** A harness review's: the session's task, in a few generic words. */
  taskKind?: string;
  items: ReviewItem[];
}

/** A review's item; a harness review's carry its text, sort (defect or friction), cost and whether it recurs. */
export interface ReviewItem {
  n: number;
  title: string;
  body?: string;
  sort?: string;
  cost?: string;
  recurs?: boolean;
}

/** An ask's briefing (proto.Brief). */
export interface Brief {
  tldr?: string;
  options: BriefOption[];
  recommend?: string;
  why?: string;
  risks?: string;
  links: string[];
  files: string[];
}

export interface BriefOption {
  label: string;
  pros?: string;
  cons?: string;
  risks?: string;
}

/** Who owns an ask (proto.AskOwner as the gateway names it). */
export interface AskOwner {
  session?: string;
  plan?: string;
  step?: string;
  parent?: string;
  parentStep?: string;
}

/** An owner's question as kept beside its plan (proto.AskBrief). */
export interface KeptBrief {
  question: string;
  options: string[];
  brief?: Brief;
  at?: string;
}

/**
 * An ask step whose owner has no ask open and will not open one by itself
 * (internal/acpgw askqueue.go): stopped (its engine does not run: opening
 * its chat starts it again) or ended (its plan is gone, the step not
 * decided: the step's parent takes it over).
 */
export interface AskStepItem {
  host: string;
  id: string;
  plan: string;
  parent: PlanSession;
  step: string;
  title: string;
  question: string;
  owner: string;
  ownerSession?: PlanSession;
  state: "stopped" | "ended";
  brief?: KeptBrief;
  blocks: number;
  at?: string;
}

/** An agent's request as the desk got it. */
export interface LiveRequest {
  method: string;
  params: any;
}

/** One artifact of a proposal as the gateway shows it (internal/acpgw/plans.go artifactRow): a link at its version, or a text. */
export interface ArtifactView {
  label: string;
  name?: string;
  link?: string;
  version?: string;
  text?: string;
  /** A text's MIME type (proto.Artifact mime): how it shows (artifact/kind.ts). None from an engine before it. */
  mime?: string;
}

/** A closed ask's answer (proto.AskAnswer): who ("" the person, else the session it waited on), when, the words its owner was told, what was picked or written. */
export interface AskAnswer {
  by: string;
  at: string;
  words: string;
  choice?: string;
  pick?: number;
  note?: string;
  ask?: string;
  rejected: boolean;
}

/** An answer as POST /plans/answer takes it. */
/** What the person reads of a proposal at one version (proto.ProposalFace). */
export interface ProposalFace {
  title: string;
  use?: string;
  why?: string;
  tldr?: string;
  risks?: string;
  artifacts?: { name?: string; link?: string; version?: string; text?: string; mime?: string }[];
  /** A question's (dunctl revise --question/--option): its text and options. */
  question?: string;
  options?: string[];
}

/** One change to a proposal (proto.ProposalEdit): revised (before and after) or withdrawn (a reason), by whom, when. */
export interface ProposalEdit {
  kind: "revised" | "withdrawn";
  version: number;
  by: string;
  at: string;
  reason?: string;
  before?: ProposalFace;
  after?: ProposalFace;
}

function toEdit(x: any): ProposalEdit | undefined {
  if (!x || (x.kind !== "revised" && x.kind !== "withdrawn") || typeof x.version !== "number") return undefined;
  const e: ProposalEdit = { kind: x.kind, version: x.version, by: str(x.by) ?? "", at: str(x.at) ?? "" };
  if (str(x.reason)) e.reason = x.reason;
  for (const k of ["before", "after"] as const) if (x[k] && typeof x[k] === "object") e[k] = { ...x[k], title: str(x[k].title) ?? "" };
  return e;
}

/** The fields edit e changed, each old → new; artifacts by count, text and MIME type; a question's options joined ", " (proto FaceDiff). A question that is the title's change is said once, as the title. */
export function editChanges(e: ProposalEdit): { field: string; was: string; now: string }[] {
  const b = e.before, a = e.after;
  if (!b || !a) return [];
  const out: { field: string; was: string; now: string }[] = [];
  for (const k of ["title", "use", "why", "tldr", "risks", "question"] as const) {
    const x = (b[k] ?? "").trim(), y = (a[k] ?? "").trim();
    if (x === y) continue;
    if (k === "question" && out.some((c) => c.field === "title" && c.was === x && c.now === y)) continue;
    out.push({ field: k, was: x, now: y });
  }
  const opts = (f: ProposalFace) => (Array.isArray(f.options) ? f.options.filter((o) => typeof o === "string").join(", ") : "");
  if (opts(b) !== opts(a)) out.push({ field: "options", was: opts(b), now: opts(a) });
  const art = (f: ProposalFace) => (f.artifacts ?? []).map((x) => x.link ? x.link + (x.version ? " at " + x.version : "") : (x.name ? x.name + ": " : "") + (x.mime ? "(" + x.mime + ") " : "") + (x.text ?? "")).join("\n\n");
  if (art(b) !== art(a)) out.push({ field: "artifacts", was: art(b), now: art(a) });
  return out;
}

export interface AnswerBody {
  id: string;
  /** A proposal's version on screen: an approval of another is refused, with what changed. */
  version?: number;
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
  /** A review's proposal: the items approved, by number (none: all). */
  items?: number[];
  /** A harness review's: the report the person sent (Report a bug), which approves the items. */
  report?: { issue: string; url?: string };
  /** An approval of a document: the text shown, whose hash (sha256:<hex>) goes as doc_hash; never sent itself. dund refuses an approval of another text: it changed since the person read it. */
  shown?: string;
}

/** What the person did with an ask, before answerBody checks it. */
export interface AnswerInput {
  choice?: string;
  pick?: number;
  approve?: boolean;
  note?: string;
  reject?: boolean;
  ask?: string;
  /** A review's proposal: the items to approve, by number. */
  items?: number[];
  /** A harness review's: the report sent. */
  report?: { issue: string; url?: string };
}

const str = (v: unknown): string | undefined => (typeof v === "string" && v ? v : undefined);
const num = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) ? v : 0);
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string" && !!x) : []);

/** A call an agent made for the person (the listing's decisions; docs/asks.md "Decided for you", F13): who (its session, step), what (question, choice), why, the evidence, when, its source; reversed once the person reversed it. */
export interface Decision extends PlanSession {
  host: string;
  id: string;
  session: string;
  spawnedBy: string;
  step: string;
  question: string;
  choice: string;
  why: string;
  evidence: string[];
  at: string;
  source: "ask" | "brief" | "deadline" | "agent";
  /** The closed ask it was, for source ask. */
  ask: string;
  reversed?: { by: string; at: string; words: string };
}

const sources = ["ask", "brief", "deadline", "agent"] as const;

export function toDecision(host: string, r: any): Decision | undefined {
  const s = toSession(r);
  if (!s || !str(r.id) || !str(r.session) || !str(r.question) || !str(r.choice) || !sources.includes(r.source)) return undefined;
  const d: Decision = { ...s, host, id: r.id, session: r.session, spawnedBy: str(r.spawnedBy) ?? "", step: str(r.step) ?? "", question: r.question, choice: r.choice,
    why: str(r.why) ?? "", evidence: strs(r.evidence), at: str(r.at) ?? "", source: r.source, ask: str(r.ask) ?? "" };
  if (r.reversed && str(r.reversed.at)) d.reversed = { by: str(r.reversed.by) ?? "", at: r.reversed.at, words: str(r.reversed.words) ?? "" };
  return d;
}

function toSession(r: any): PlanSession | undefined {
  if (!r || typeof r !== "object" || !str(r.agent) || !str(r.sessionId)) return undefined;
  const s: PlanSession = { agent: r.agent, sessionId: r.sessionId, cwd: str(r.cwd) ?? "" };
  if (str(r.name)) s.name = r.name;
  return s;
}

function toStep(r: any): PlanStep | undefined {
  if (!r || typeof r !== "object" || !str(r.id)) return undefined;
  const s: PlanStep = { id: r.id, title: str(r.title) ?? "", status: STATUSES.includes(r.status) ? r.status : "todo", needs: strs(r.needs), files: strs(r.files) };
  for (const k of ["blockedBy", "readyWhen", "reason", "owner", "doneWhen", "body", "result", "summary", "started", "boxAt", "critic"] as const) if (str(r[k])) s[k] = r[k];
  if (r.check && typeof r.check.command === "string") s.check = { command: r.check.command, exit: typeof r.check.exit === "number" ? r.check.exit : 0, ok: r.check.ok === true };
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
  for (const k of ["worker", "parent", "was", "watch"] as const) if (str(r[k])) t[k] = r[k];
  const w = toSession(r.workerSession);
  if (w) t.workerSession = w;
  const rt = r.retargeted;
  if (rt && typeof rt === "object" && str(rt.from) && str(rt.to)) {
    t.retargeted = { from: rt.from, to: rt.to, at: str(rt.at) ? rt.at : "" };
    if (str(rt.note)) t.retargeted.note = rt.note;
  }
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
  if (r.finished === true) p.finished = true;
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

/** A briefing as a host sends it (proto.Brief), checked; undefined when it holds nothing. */
export function toBrief(r: any): Brief | undefined {
  if (!r || typeof r !== "object") return undefined;
  const b: Brief = {
    options: (Array.isArray(r.options) ? r.options : []).filter((o: any) => o && str(o.label)).map((o: any) => {
      const x: BriefOption = { label: o.label };
      for (const k of ["pros", "cons", "risks"] as const) if (str(o[k])) x[k] = o[k];
      return x;
    }),
    links: strs(r.links),
    files: strs(r.files),
  };
  for (const k of ["tldr", "recommend", "why", "risks"] as const) if (str(r[k])) b[k] = r[k];
  return b.tldr || b.why || b.risks || b.options.length || b.links.length || b.files.length ? b : undefined;
}

/** A /plans askSteps row of host's, checked. */
export function toAskStep(host: string, r: any): AskStepItem | undefined {
  const parent = toSession(r?.parent);
  if (!parent || !str(r.id) || !str(r.plan) || !str(r.step) || !str(r.owner) || (r.state !== "stopped" && r.state !== "ended")) return undefined;
  const it: AskStepItem = { host, id: r.id, plan: r.plan, parent, step: r.step, title: str(r.title) ?? "", question: str(r.question) ?? "", owner: r.owner, state: r.state, blocks: num(r.blocks) };
  const o = toSession(r.ownerSession);
  if (o) it.ownerSession = o;
  if (str(r.at)) it.at = r.at;
  if (r.brief && str(r.brief.question)) {
    it.brief = { question: r.brief.question, options: strs(r.brief.options) };
    const b = toBrief(r.brief.brief);
    if (b) it.brief.brief = b;
    if (str(r.brief.at)) it.brief.at = r.brief.at;
  }
  return it;
}

/** A /plans ask row of host's, checked; undefined when it lacks what answering needs. */
export function toAsk(host: string, r: any): PlanAsk | undefined {
  const review = toReview(r?.review);
  // A review's proposal has no session until its discussion starts.
  const s = toSession(r) ?? (review && str(r.agent) ? { agent: r.agent, sessionId: "", cwd: str(r.cwd) ?? "", ...(str(r.name) ? { name: r.name } : {}) } : undefined);
  const live = r?.live && str(r.live.method) ? { method: r.live.method as string, params: r.live.params ?? {} } : undefined;
  // On no step: a live ask, a review's proposal, or dund's model ask.
  if (!s || !str(r.id) || !str(r.session) || (!str(r.step) && !live && !review && r.kind !== "model")) return undefined;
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
    blocks: num(r.blocks),
  };
  for (const k of ["recommend", "doc", "docText", "at", "why", "plan"] as const) if (str(r[k])) a[k] = r[k];
  if (r.trimmed === true) a.trimmed = true;
  const b = toBrief(r.brief);
  if (b) a.brief = b;
  if (r.owner && typeof r.owner === "object") {
    const o: AskOwner = {};
    for (const k of ["session", "plan", "step", "parent", "parentStep"] as const) if (str(r.owner[k])) o[k] = r.owner[k];
    a.owner = o;
  }
  if (r.stale === true) a.stale = true;
  if (live) a.live = live;
  if (review) a.review = review;
  if (r.budget === true) a.budget = true;
  if (r.docFormat === "markdown" || r.docFormat === "text") a.docFormat = r.docFormat;
  const o = toSession(r.origin);
  if (o) a.origin = o;
  for (const k of ["decides", "decidesWhy", "inReplyTo", "to", "toName", "toWhy"] as const) if (str(r[k])) a[k] = r[k];
  if (str(r.use)) a.use = r.use;
  if (typeof r.version === "number" && r.version > 0) a.version = r.version;
  const edits = (Array.isArray(r.edits) ? r.edits : []).map(toEdit).filter((e: ProposalEdit | undefined): e is ProposalEdit => !!e);
  if (edits.length > 0) a.edits = edits;
  if (r.status === "answered" || r.status === "withdrawn" || r.status === "dropped" || r.status === "decided") a.status = r.status;
  if (r.answer && typeof r.answer === "object" && str(r.answer.words)) {
    const x = r.answer;
    a.answer = { by: str(x.by) ?? "", at: str(x.at) ?? "", words: x.words, choice: str(x.choice), note: str(x.note), ask: str(x.ask), rejected: x.rejected === true, ...(typeof x.pick === "number" ? { pick: x.pick } : {}) };
  }
  if (r.outcome && typeof r.outcome === "object" && str(r.outcome.status)) a.outcome = { status: r.outcome.status, account: str(r.outcome.account) };
  if (str(r.account)) a.account = r.account;
  const arts = (Array.isArray(r.artifacts) ? r.artifacts : []).filter((x: any) => x && (str(x.link) || typeof x.text === "string"));
  if (arts.length > 0) {
    a.artifacts = arts.map((x: any, i: number) => {
      const v: ArtifactView = { label: str(x.label) ?? str(x.name) ?? str(x.link) ?? "text " + (i + 1) };
      for (const k of ["name", "link", "version", "text", "mime"] as const) if (typeof x[k] === "string" && x[k] !== "") v[k] = x[k];
      return v;
    });
  }
  return a;
}

function toReview(x: any): ReviewAsk | undefined {
  if (!x || typeof x !== "object" || !str(x.kind) || !Array.isArray(x.items)) return undefined;
  const items = x.items
    .filter((i: any) => i && typeof i.n === "number" && str(i.title))
    .map((i: any): ReviewItem => {
      const it: ReviewItem = { n: i.n, title: i.title };
      for (const k of ["body", "sort", "cost"] as const) if (str(i[k])) it[k] = i[k];
      if (i.recurs === true) it.recurs = true;
      return it;
    });
  if (!items.length) return undefined;
  const r: ReviewAsk = { kind: x.kind, of: str(x.of) ?? "", items };
  if (str(x.taskKind)) r.taskKind = x.taskKind;
  return r;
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
    live: { method: r.method, params: r.params }, blocks: 0,
  };
}

/** A choose of images (picked by index), not of options. */
export const picksImages = (a: Pick<PlanAsk, "kind"> & { picks?: string[] }) => a.kind === "choose" && (a.picks?.length ?? 0) > 0;

/** A clarify with readings (and routes), not a plain question. */
export const hasReadings = (a: Pick<PlanAsk, "kind"> & { options?: AskOption[]; decides?: string }) => a.kind === "clarify" && ((a.options?.length ?? 0) > 0 || !!a.decides);

/** A proposal: an approve ask with its artifacts. */
export const isProposal = (a: PlanAsk): a is PlanAsk & { artifacts: ArtifactView[] } => a.kind === "approve" && (a.artifacts?.length ?? 0) > 0;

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
  if (m === "doing") return s.owner?.startsWith("child ") ? "sub-agent " + s.owner.slice(6) : "doing";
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
export function answerBody(a: Pick<PlanAsk, "id" | "kind"> & Partial<Pick<PlanAsk, "picks" | "options" | "decides" | "version" | "docText">>, v: AnswerInput): AnswerBody | string {
  const note = v.note?.trim() || undefined;
  const b: AnswerBody = { id: a.id };
  if (a.version) b.version = a.version;
  if (note) b.note = note;
  // A rejection, on any kind: the reason is optional (with one, the owner
  // revises and it comes back; with none, the owner drops it or finds
  // another way).
  if (v.reject) return { ...b, reject: true };
  switch (a.kind) {
    case "model":
      if (!v.choice || (!modelLabels({ options: a.options ?? [] }).includes(v.choice) && !MODEL_CHOICES.includes(v.choice))) return "Allow it once, for this session, or deny it";
      b.choice = v.choice;
      return b;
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
      b.approve = true;
      if (a.docText !== undefined) b.shown = a.docText;
      if (v.items) {
        if (v.items.length === 0) return "Pick at least one item";
        b.items = v.items;
      }
      if (v.report) b.report = v.report.url ? { issue: v.report.issue, url: v.report.url } : { issue: v.report.issue };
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
let askSteps: Record<string, AskStepItem[]> = {}; // by host: the ask steps whose owner stopped or ended
let closed: Record<string, PlanAsk[]> = {}; // by host: the proposals withdrawn or dropped, shown on their step
let finished: Record<string, Plan[]> = {}; // by host: the plans every step of which is closed, apart from plans
let decisions: Record<string, Decision[]> = {}; // by host: the calls agents made for the person, newest first
let fetched: Record<string, number> = {};
// The asks the person answered from this page, by host and id, and when:
// gone from the queue at once, and kept as "closing" while the step that
// handed the owner its question is open (closing). Carl 2026-12-18: the
// queue waited for the next read, and for the owner's turn, to see it.
let answered: Record<string, { a: PlanAsk; n: number }> = {};
let marks = 0; // answered's count: n orders them, and a read knows the marks made before it
// A read under way per host, and whether a forced one came while it ran:
// one read at a time, so an older one never lands after a newer (it put
// an answered ask back), and a forced one is never skipped: it runs once
// the one under way is done.
let reading: Record<string, Promise<void>> = {};
const settled = new Set<string>(); // the hosts a read of has ended, however it ended
// Per host: how many reads have started, and the number of the last that ended.
// A window that opened at started[h] = n trusts only a read numbered past n.
let started: Record<string, number> = {};
// The hosts whose last read was a 503: their gateway's dund did not answer
// in time. Their last lists stay, said to be the last (QueueView, AskFullView).
let slow = new Set<string>();
let ended: Record<string, number> = {};
let again: Record<string, boolean> = {};
/**
 * What the hosts list. asks are the person's: what Needs you counts and
 * Waiting on you queues. elsewhere are the open asks that wait on a
 * session (owner first: to set), shown only on their plan's card and in
 * Your asks, as "Waiting on X" (docs/asks.md "Owner first").
 */
export interface Snap {
  plans: Plan[];
  asks: PlanAsk[];
  elsewhere: PlanAsk[];
  askSteps: AskStepItem[];
  answered: PlanAsk[];
  closed: PlanAsk[];
  finished: Plan[];
  decisions: Decision[];
  /** The hosts slow to answer: what they list is what they last said. */
  slow: string[];
}
let snap: Snap = { plans: [], asks: [], elsewhere: [], askSteps: [], answered: [], closed: [], finished: [], decisions: [], slow: [] };
const subs = new Set<() => void>();
const FRESH_MS = 20_000;

const keyOf = (a: Pick<PlanAsk, "host" | "id">) => a.host + "\n" + a.id;

/** Whether answered ask a's owner is still closing it: the step that handed the owner its question is open, and not back in the queue as an ask step. */
function closing(a: PlanAsk, ps: Plan[], steps: AskStepItem[]): boolean {
  const o = a.owner;
  if (!o?.parent || !o.parentStep) return false;
  if (steps.some((s) => s.host === a.host && s.plan === o.parent && s.step === o.parentStep)) return false;
  const st = ps.find((p) => p.host === a.host && p.session === o.parent)?.steps.find((x) => x.id === o.parentStep);
  return !!st && st.status !== "done" && st.status !== "dropped";
}

function emit() {
  const all = sortPlans(Object.values(plans).flat());
  const steps = Object.values(askSteps).flat();
  const listed = new Set(Object.values(asks).flat().map(keyOf));
  const done: PlanAsk[] = [];
  for (const [k, m] of Object.entries(answered)) {
    if (listed.has(k) || closing(m.a, all, steps)) done.push(m.a);
    else delete answered[k];
  }
  const open = sortAsks(Object.values(asks).flat());
  snap = { plans: all, asks: open.filter((a) => !a.to), elsewhere: open.filter((a) => !!a.to), askSteps: steps, answered: done.sort((x, y) => answered[keyOf(y)].n - answered[keyOf(x)].n), closed: Object.values(closed).flat(), finished: Object.values(finished).flat(), decisions: Object.values(decisions).flat(), slow: [...slow].sort() };
  for (const f of subs) f();
}

/** Marks ask id on host answered from this page: the queue goes on at once, and shows it closing while its owner closes the step. */
export function markAnswered(host: string, id: string) {
  const a = (asks[host] ?? []).find((x) => x.id === id);
  if (!a || answered[keyOf(a)]) return;
  answered = { ...answered, [keyOf(a)]: { a, n: ++marks } };
  emit();
}

/** Asks host's gateway for its plans and asks (again, once a while old; forced, always: after the read under way, when one is). */
export function refreshPlans(host: string, force = false): Promise<void> {
  const busy = reading[host];
  if (busy) {
    if (force) again[host] = true;
    return busy;
  }
  if (!force && Date.now() - (fetched[host] ?? 0) < FRESH_MS) return Promise.resolve();
  let p: Promise<void> | undefined = undefined;
  const n = (started[host] = (started[host] ?? 0) + 1);
  p = (async () => {
    try {
      await readPlans(host);
    } finally {
      if (reading[host] === p) delete reading[host];
      settled.add(host);
      ended = { ...ended, [host]: n };
      emit(); // a window waiting on a read says what it found
    }
    if (again[host]) {
      delete again[host];
      await refreshPlans(host, true);
    }
  })();
  reading[host] = p;
  return p;
}

async function readPlans(host: string): Promise<void> {
  const before = marks;
  fetched = { ...fetched, [host]: Date.now() };
  try {
    const r = await gwFetch(hostPath(host, "plans"), { credentials: "same-origin" });
    if (r.status === 503) {
      slow.add(host); // dund did not answer the gateway in time: the last lists stay
      return;
    }
    slow.delete(host);
    if (!r.ok) {
      if (r.status === 404 && (plans[host] || asks[host])) {
        // an older gateway: nothing to show
        delete plans[host];
        delete asks[host];
        delete askSteps[host];
        delete closed[host];
        delete finished[host];
        delete decisions[host];
        emit();
      }
      return;
    }
    const j = await r.json();
    plans = { ...plans, [host]: (Array.isArray(j?.plans) ? j.plans : []).map((x: unknown) => toPlan(host, x)).filter((x: Plan | undefined): x is Plan => !!x) };
    asks = { ...asks, [host]: (Array.isArray(j?.asks) ? j.asks : []).map((x: unknown) => toAsk(host, x)).filter((x: PlanAsk | undefined): x is PlanAsk => !!x) };
    finished = { ...finished, [host]: (Array.isArray(j?.finished) ? j.finished : []).map((x: unknown) => toPlan(host, x)).filter((x: Plan | undefined): x is Plan => !!x).map((x: Plan) => ({ ...x, finished: true })) };
    closed = { ...closed, [host]: (Array.isArray(j?.closed) ? j.closed : []).map((x: unknown) => toAsk(host, x)).filter((x: PlanAsk | undefined): x is PlanAsk => !!x && !!x.status) };
    decisions = { ...decisions, [host]: (Array.isArray(j?.decisions) ? j.decisions : []).map((x: unknown) => toDecision(host, x)).filter((x: Decision | undefined): x is Decision => !!x) };
    askSteps = { ...askSteps, [host]: (Array.isArray(j?.askSteps) ? j.askSteps : []).map((x: unknown) => toAskStep(host, x)).filter((x: AskStepItem | undefined): x is AskStepItem => !!x) };
    // Still open in a read made after it was marked: the answer did not take (an engine that queued the message).
    for (const a of asks[host]) if ((answered[keyOf(a)]?.n ?? Infinity) <= before) delete answered[keyOf(a)];
    emit();
  } catch {
    /* unreachable: as it was */
  }
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => subs.delete(f);
}

// A host whose plans were read reads them again when its model changes: a
// plan, a step, an ask is a change of its model (docs/model.md "When").
onModelChange((h) => void (fetched[h] && plansStale(h)));

/** Host's lists are stale (a model push): read again within the stale rule (stale.ts). A person's read (refreshPlans force) does not wait. */
const stale = staleReads({ started: (h) => fetched[h] ?? 0, busy: (h) => reading[h], read: (h) => refreshPlans(h, true) });
export const plansStale = (host: string) => stale.mark(host);
export { STALE_GAP_MS } from "../stale";

/** Every reachable host's plans and asks, read as needed and again when its model changes. */
export function usePlans(st: Pick<State, "hosts">): Snap {
  const v = useSyncExternalStore(subscribe, () => snap);
  const names = st.hosts.filter((h) => h.reachable).map((h) => h.name).join("\n");
  useEffect(() => {
    for (const h of names.split("\n"))
      if (h) {
        void refreshPlans(h);
        followModel(h);
      }
  }, [names]);
  return v;
}

/** The plans and asks now, outside React (notify.ts, pwa.ts). */
export const plansNow = () => snap;

/** Whether session id is plan p's or in its tree: a sub-agent ("<p>.<n>"), or a session it spawned. */
const inTree = (p: Pick<Plan, "session">, a: Pick<PlanAsk, "session" | "spawnedBy">) => a.session === p.session || a.session.startsWith(p.session + ".") || a.spawnedBy === p.session;

/**
 * The ask on plan p's step s (s.id): an open one first (waiting on the
 * person, or on a session: owner first), else a closed one; the plan's own
 * session first, then any session in its tree, or an owner's ask handed up
 * to the step (a.owner.parent and parentStep). open: the listed open asks
 * (asks and elsewhere), closed: the closed ones; both the listing's by
 * default. The plan view, the side bar's trees and its rows look a step's
 * ask up by this one rule (Carl 2026-12-30: a "waiting on you" row did
 * nothing on click).
 */
export function stepAskOf(p: Pick<Plan, "host" | "session">, s: { id?: string }, open: PlanAsk[] = [...snap.asks, ...snap.elsewhere], closed: PlanAsk[] = snap.closed): PlanAsk | undefined {
  if (!s.id) return undefined;
  // own: the plan's session's ask on the step; else one in its tree on it, or one handed up to it (its owner's ask, a.owner: "owner first").
  const handed = (a: PlanAsk) => a.owner?.parent === p.session && a.owner.parentStep === s.id;
  const on = (l: PlanAsk[], own: boolean) => l.findLast((a) => a.host === p.host && (own ? a.step === s.id && a.session === p.session : (a.step === s.id && inTree(p, a)) || handed(a)));
  const opened = open.filter((a) => !a.status);
  return on(opened, true) ?? on(opened, false) ?? on(closed, true) ?? on(closed, false);
}

/** Calls f after every change of the plans or asks; returns the unsubscribe. */
export const onPlans = (f: () => void) => subscribe(f);

/** Whether host's plans and asks have been read (so an ask not among them is not open). */
export const plansLoaded = (host: string) => host in asks;

/** The number of host's last read started: pass it to askMissing as since, then start a read. */
export const readMark = (host: string) => started[host] ?? 0;

/**
 * Why an ask (or a plan) is not among host's: "gone" (answered or
 * withdrawn, or the plan removed: its plans were read), "unread" (its host is unreachable, or its read ended with no
 * list: an older gateway, an error) or "reading". A window never waits on
 * "Reading…" for good (principle 12, "Two layers").
 * With since (readMark when the window opened), only a read started after
 * it says "gone": an older list may predate the ask. Until that read ends,
 * and while any read of host runs, it is "reading".
 */
export function askMissing(host: string, reachable: boolean, since?: number): "gone" | "unread" | "reading" | "slow" {
  if (reachable && since !== undefined && (host in reading || (ended[host] ?? 0) <= since)) return "reading";
  if (reachable && slow.has(host)) return "slow"; // its last read was a 503: what it lists is old
  if (plansLoaded(host)) return "gone";
  return !reachable || settled.has(host) ? "unread" : "reading";
}

// The asks read one by one (GET /plans/ask), by keyOf: null, none there
// (or an older gateway). A window that opens an ask shows what the lists
// have at once and reads it by itself, never waiting on a whole listing.
let byOne: Record<string, PlanAsk | null> = {};
let byOneReading: Record<string, Promise<void>> = {};

/** Reads ask id on host by itself (GET /plans/ask): one read at a time per ask. */
export function readAsk(host: string, id: string): Promise<void> {
  const k = keyOf({ host, id });
  const busy = byOneReading[k];
  if (busy) return busy;
  const p = (async () => {
    try {
      const r = await gwFetch(hostPath(host, "plans/ask") + "?id=" + encodeURIComponent(id), { credentials: "same-origin" });
      if (r.status === 503) return; // slow: what the lists have stands
      const j = r.ok ? await r.json() : undefined;
      byOne = { ...byOne, [k]: (j?.ask && toAsk(host, j.ask)) || null };
      emit();
    } catch {
      /* unreachable: as it was */
    } finally {
      delete byOneReading[k];
    }
  })();
  byOneReading[k] = p;
  return p;
}

/**
 * Ask id on host as read by itself, read when need is set (undefined: not
 * read yet, null: none there). A window merges it over what the lists
 * have: the lists' copy is the newer once a listing comes after it.
 */
export function useAsk(host: string, id: string, need: boolean): PlanAsk | null | undefined {
  useSyncExternalStore(subscribe, () => snap);
  useEffect(() => void (need && readAsk(host, id)), [host, id, need]);
  return byOne[keyOf({ host, id })];
}

/** What is known now, without reading again (a window that only shows it). */
export function usePlansNow(): Snap {
  return useSyncExternalStore(subscribe, () => snap);
}

/** An error POST /plans/answer (or the mutation answerPlan) answered with. */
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

/**
 * The person answered ask id (from the queue, a proposal's card, the
 * chat): its session counts as used, back to the side bar's Active
 * (nav/tiers.ts touch). The answer carries the ask's id; its session is
 * from, else the ask as this host listed it.
 */
function askUsed(host: string, id: string, from?: PlanSession) {
  const a = from ?? asks[host]?.find((x) => x.id === id) ?? closed[host]?.find((x) => x.id === id);
  if (a?.sessionId) touch(sessionKey(host, a.agent, a.sessionId));
}

/** An answer in a word or two, as its pending mark says it. */
export function answerWhat(b: AnswerBody): string {
  if (b.reject || b.approve === false) return "send back";
  if (b.approve) return "approve";
  if (b.choice) return b.choice;
  if (b.ask) return "ask " + b.ask;
  return "answer";
}

/** A refusal that means the answer no longer applies (gone, or the proposal changed: its bar says so): dropped from the desk's changes, not failed. */
const answerGone = (e: unknown) => (e instanceof AnswerError && e.gone) || isStale(e);

/**
 * Sends an answer: the gateway's word ("step 5: you chose B"). A gone ask
 * (answered or cancelled elsewhere) is dropped at once. It is one of the
 * desk's changes (model/changes.ts) from the click until the host answers:
 * refused, failed in place, with a Retry.
 */
export function answerAsk(host: string, body: AnswerBody, from?: PlanSession): Promise<string> {
  askUsed(host, body.id, from);
  return track({ host, id: "q:" + body.id, kind: "answer", what: answerWhat(body) }, () => sendAnswer(host, body), answerGone);
}

/**
 * A refusal of an answer or a withdrawal, from its status: a 404 is gone
 * (answered or cancelled elsewhere), dropped at once and the list read
 * again; any other is a failure in the host's words.
 */
function refused(host: string, id: string, status: number, why: string, gone: string): AnswerError {
  if (status === 404) {
    dropAsk(host, id);
    void refreshPlans(host, true);
    return new AnswerError(why || gone, true);
  }
  return new AnswerError(why || `the host answered ${status}`, false);
}

/** The mutation's refusal as the route's: a GqlError with a status is the host's word; anything else is not reaching it. */
function refusedOp(host: string, id: string, gone: string) {
  return (e: unknown): never => {
    if (e instanceof GqlError && e.status) throw refused(host, id, e.status, e.message, gone);
    throw e;
  };
}

/** The hash of a document's text as dund names it (plansvc.DocHash): "sha256:<hex>" of its UTF-8 bytes; undefined where the browser has no digest. */
export async function docHash(text: string): Promise<string | undefined> {
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) return undefined;
  const sum = new Uint8Array(await subtle.digest("SHA-256", new TextEncoder().encode(text)));
  return "sha256:" + Array.from(sum, (x) => x.toString(16).padStart(2, "0")).join("");
}

/** POST /plans/answer's body, as the mutation answerPlan takes it: the known fields only. */
const answerInput = (b: AnswerBody & { doc_hash?: string }) => ({
  id: b.id,
  version: b.version == null ? undefined : toLong(b.version),
  choice: b.choice,
  pick: b.pick == null ? undefined : toLong(b.pick),
  approve: b.approve,
  note: b.note,
  reject: b.reject,
  ask: b.ask,
  result: b.result,
  items: b.items?.map(toLong),
  report: b.report,
  docHash: b.doc_hash,
});

async function sendAnswer(host: string, shownBody: AnswerBody): Promise<string> {
  const { shown, ...rest } = shownBody;
  const body: AnswerBody & { doc_hash?: string } = rest;
  if (shown !== undefined) body.doc_hash = await docHash(shown);
  const gone = "already answered or cancelled";
  const sent = await orOld(
    host,
    () => gql(host, AnswerPlanDocument, { body: answerInput(body) }).then((d) => d.dun.v1.answerPlan?.sent ?? "sent", refusedOp(host, body.id, gone)),
    async () => {
      const r = await gwFetch(hostPath(host, "plans/answer"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!r.ok) throw refused(host, body.id, r.status, (await r.text().catch(() => "")).trim(), gone);
      const j = await r.json().catch(() => ({}));
      return typeof j?.sent === "string" ? j.sent : "sent";
    },
  );
  markAnswered(host, body.id); // the queue goes on now
  // The card says what was sent until the next read, which no longer has the ask: the host's model changing with the answer reads it (onModelChange above).
  return sent;
}

/** The person reverses decision id with their words (the mutation reverseDecision): the words go to the deciding session as a work item naming it, and the record is marked reversed. The host's refusal is the error, in its words. */
export async function reverseDecision(host: string, id: string, words: string): Promise<string> {
  const d = await gql(host, ReverseDecisionDocument, { body: { id, words } });
  void refreshPlans(host, true); // the record, reversed
  return d.dun.v1.reverseDecision?.sent ?? "reversed";
}

/** The decisions by root session (host and root, as Your asks keys its groups), newest first in each; a root archived (hidden) is left out. */
export function decisionsByRoot(ds: Decision[], plans: Pick<Plan, "host" | "session" | "spawnedBy">[], hidden: (host: string, root: string) => boolean = () => false): Map<string, Decision[]> {
  const out = new Map<string, Decision[]>();
  for (const d of ds) {
    const root = rootOfAsk(d, plans);
    if (hidden(d.host, root)) continue;
    const k = d.host + "\n" + root;
    out.set(k, [...(out.get(k) ?? []), d]);
  }
  for (const l of out.values()) l.sort((x, y) => y.at.localeCompare(x.at));
  return out;
}

/** The person withdraws pending proposal id, with a one-line reason (POST /plans/withdraw): its step is dropped and its agent told. One of the desk's changes until the host answers, as answerAsk. */
export function withdrawAsk(host: string, id: string, reason: string, from?: PlanSession): Promise<string> {
  askUsed(host, id, from);
  return track({ host, id: "q:" + id, kind: "withdraw", what: "withdraw" }, () => sendWithdraw(host, id, reason), answerGone);
}

async function sendWithdraw(host: string, id: string, reason: string): Promise<string> {
  const gone = "already answered or withdrawn";
  const sent = await orOld(
    host,
    () => gql(host, WithdrawPlanDocument, { body: { id, reason } }).then((d) => d.dun.v1.withdrawPlan?.sent ?? "withdrawn", refusedOp(host, id, gone)),
    async () => {
      const r = await gwFetch(hostPath(host, "plans/withdraw"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id, reason }),
      });
      if (!r.ok) throw refused(host, id, r.status, (await r.text().catch(() => "")).trim(), gone);
      const j = await r.json().catch(() => ({}));
      return typeof j?.sent === "string" ? j.sent : "withdrawn";
    },
  );
  markAnswered(host, id); // the next read, on the model's change, takes it away
  return sent;
}

/** Whether an answer's refusal is the proposal changed since it was shown (plansvc revise.go ErrStale). */
export const isStale = (e: unknown) => e instanceof AnswerError && /changed since it was shown/.test(e.message);

/**
 * A review's discussion (docs/asks.md "A review is a proposal"): its
 * sub-agent n (0 none yet) and its parent, the host's session for the
 * review's discussions, found (start false: nothing starts) or started
 * (POST /reviews/discuss); why not, as a string.
 */
export async function discussReview(host: string, id: string, start: boolean): Promise<{ id: string; s: PlanSession } | string> {
  type Found = { n?: number | string | null; sessionId?: string | null; agent?: string | null; parent?: string | null; name?: string | null; cwd?: string | null };
  const j = await orOld<Found | string>(
    host,
    () => gql(host, DiscussReviewDocument, { body: { id, start } }).then((d) => d.dun.v1.discussReview ?? {}),
    async () => {
      const r = await gwFetch(hostPath(host, "reviews/discuss"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id, start }),
      });
      if (!r.ok) return (await r.text().catch(() => "")).trim() || `the host answered ${r.status}`;
      return r.json().catch(() => ({}));
    },
  ).catch((e) => (e as Error).message || "The discussion did not start.");
  if (typeof j === "string") return j;
  // The discussion's session: the gateway's sessionId (6e: a spawned one),
  // else an older gateway's sub-agent n of the host, "<host>.<n>".
  const n = long(j?.n) ?? 0;
  const sid = j?.sessionId || (n && !Number.isNaN(n) ? `${j.parent ?? ""}.${n}` : "");
  return { id: sid, s: { agent: j.agent ?? "", sessionId: j.parent ?? "", name: j.name ?? undefined, cwd: j.cwd ?? "" } };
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
  const a = [...snap.asks, ...snap.elsewhere].find((x) => x.host === host && x.id === id);
  return a ? (a.step ? `${folderName(a.cwd)} step ${a.step}` : folderName(a.cwd)) : undefined;
});

/** For tests: host's plans and asks, as a /plans answer would set them. */
export function setPlansForTest(host: string, j: { plans?: unknown[]; asks?: unknown[]; askSteps?: unknown[]; finished?: unknown[]; closed?: unknown[]; decisions?: unknown[] }) {
  plans = { ...plans, [host]: (j.plans ?? []).map((x) => toPlan(host, x)).filter((x): x is Plan => !!x) };
  finished = { ...finished, [host]: (j.finished ?? []).map((x) => toPlan(host, x)).filter((x): x is Plan => !!x).map((x) => ({ ...x, finished: true })) };
  asks = { ...asks, [host]: (j.asks ?? []).map((x) => toAsk(host, x)).filter((x): x is PlanAsk => !!x) };
  askSteps = { ...askSteps, [host]: (j.askSteps ?? []).map((x) => toAskStep(host, x)).filter((x): x is AskStepItem => !!x) };
  closed = { ...closed, [host]: (j.closed ?? []).map((x) => toAsk(host, x)).filter((x): x is PlanAsk => !!x && !!x.status) };
  decisions = { ...decisions, [host]: (j.decisions ?? []).map((x) => toDecision(host, x)).filter((x): x is Decision => !!x) };
  fetched = { ...fetched, [host]: Date.now() };
  emit();
}

export function resetPlansForTest() {
  plans = {};
  finished = {};
  closed = {};
  decisions = {};
  settled.clear();
  started = {};
  ended = {};
  slow = new Set();
  stale.reset();
  byOne = {};
  byOneReading = {};
  asks = {};
  askSteps = {};
  fetched = {};
  answered = {};
  reading = {};
  again = {};
  emit();
}

/** The root session of an ask's session: up its plans' spawners ("you" and "" end it) and a sub-agent's "<parent>.<n>", to the top (docs/product.md: asks are tied to root sessions). */
export function rootOfAsk(a: Pick<PlanAsk, "host" | "session" | "spawnedBy">, plans: Pick<Plan, "host" | "session" | "spawnedBy">[]): string {
  let id = a.session;
  const seen = new Set<string>();
  for (;;) {
    if (seen.has(id)) return id;
    seen.add(id);
    const sub = /^([^.#]+)\.([1-9]\d*)$/.exec(id);
    if (sub) {
      id = sub[1];
      continue;
    }
    const by = plans.find((p) => p.host === a.host && p.session === id)?.spawnedBy ?? (id === a.session ? a.spawnedBy : "");
    if (!by || by === "you" || by === id) return id;
    id = by;
  }
}

/** When a closed ask closed, as near as its record says: its answer's time, its last edit's, else when it was asked. */
export function closedAt(a: PlanAsk): string {
  return a.answer?.at || a.edits?.at(-1)?.at || a.at || "";
}

/** The closed asks by root session (host and root, as Your asks keys its groups), newest first in each; a root archived (hidden) is left out. */
export function answeredByRoot(closed: PlanAsk[], plans: Pick<Plan, "host" | "session" | "spawnedBy">[], hidden: (host: string, root: string) => boolean = () => false): Map<string, PlanAsk[]> {
  const out = new Map<string, PlanAsk[]>();
  for (const a of closed) {
    const root = rootOfAsk(a, plans);
    if (hidden(a.host, root)) continue;
    const k = a.host + "\n" + root;
    out.set(k, [...(out.get(k) ?? []), a]);
  }
  for (const l of out.values()) l.sort((x, y) => closedAt(y).localeCompare(closedAt(x)));
  return out;
}
