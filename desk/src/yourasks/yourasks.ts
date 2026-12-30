// Your asks (docs/asks.md "Your questions and requests: the other
// direction"): what the person asked the agents, across every host's
// sessions, the mirror of Waiting on you. Each host's gateway lists what
// its dund keeps (GET /h/<host>/asks/yours: every item, open and
// archived); the person's acts go back by POST (accept, drop, reopen,
// archive answered, re-word, split, merge, done when). Read on mount,
// again when the host's model changes, and after an act. The rest of
// this file is pure: the dot, the meta line, the grouping, the filters,
// the counts, the journal's days and the search.

import { useEffect, useSyncExternalStore } from "react";
import { folderName, hostPath, sessionKey } from "../hosts";
import { gwFetch } from "../net";
import type { State } from "../store";
import { followModel, onModelChange } from "../model/store";
import { staleReads } from "../stale";

/** An item's kind: an investigation closes on its report; a meeting is the parent of what its intake list started (docs/notes/intake.md). */
export type YKind = "question" | "request" | "investigation" | "meeting";
const KINDS: readonly YKind[] = ["question", "request", "investigation", "meeting"];
export type YState = "heard" | "working" | "answered" | "done" | "accepted" | "dropped";

export interface YQuote {
  id?: string;
  at: string;
  text: string;
}

export interface YChange {
  at: string;
  state: string;
  by: string;
  what?: string;
}

export interface YSuggestion {
  words: string;
  resolution: string;
  doneWhen: string;
  why: string;
  agent: string;
}

/** An investigation's finding (F20, docs/notes/improve-process.md): its claim, evidence, suggested fix and measure, a command. */
export interface YFinding {
  id: string;
  claim: string;
  evidence: string[];
  fix: string;
  measure: string;
  lesson: string;
  /** The same lesson's first finding in another investigation: a lesson found twice, proposed as a rule change. */
  seen?: { item: string; finding: string; claim: string };
}

/** A lesson's rule change and its outcome: proposed, started (item, the fix ask that adds line to file) or rejected. */
export interface YLesson {
  key: string;
  finding: string;
  state: string;
  file: string;
  line: string;
  item: string;
}

/** One act dund made of the person's approval (proto.Act; docs/notes/improve-process.md "What is trusted"): its line (a finding f1, a lesson's key, an intake line's number), kind, the line as approved, the ask it made, its state (recorded, started, sent, unknown, refused) and why. */
export interface YAct {
  approval: string;
  line: string;
  kind: string;
  text: string;
  ask: string;
  state: string;
  why: string;
}

export interface YourAsk {
  host: string;
  id: string;
  session: string;
  chain: string[];
  agent?: string;
  name: string;
  workspace: string;
  kind: YKind;
  words: string;
  message: YQuote;
  more: YQuote[];
  doneWhen: string;
  doneWhenBy: string;
  progress: string;
  evidence: string[];
  state: YState;
  resolution: string;
  sources: string[];
  steps: string[];
  agents: string[];
  from: string;
  /** A fix's: the finding of its from (an investigation) it fixes (f1). */
  fixes: string;
  merged: string[];
  into: string;
  /** A meeting's: the address of each ask its list started or sent to an owner (ask:ya7). */
  items: string[];
  /** An investigation's report, the file's path. */
  report: string;
  /** Why dund started nothing of the approval on it (an investigation's picks, a meeting's list): the approved text could not be read; "" none. */
  refused: string;
  /** The acts dund made of the person's approvals on it, set by dund only. */
  acts: YAct[];
  /** An investigation's findings, as dund read them from its report, and each lesson's rule change. */
  findings: YFinding[];
  lessons: YLesson[];
  history: YChange[];
  created: string;
  archived?: string;
  waiting: string;
  /** Its first step's watch status line, as dun last wrote it ("" none). */
  watch: string;
  /** Its steps' earliest open deadline (an ISO time, "" none), and what ran at it ("" not yet). */
  deadline: string;
  deadlineDid: string;
  /** Its discussion's suggested change, until the person applies or dismisses it (each "" unchanged). */
  suggestion?: YSuggestion;
  /** Why its session was not told of the person's last confirmation or correction (gone), "" it was. */
  untold: string;
  /** The session as the desk opens it. */
  open: { agent: string; sessionId: string; cwd: string };
}

const str = (v: unknown): string => (typeof v === "string" ? v : "");
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string" && !!x) : []);
const STATES: readonly YState[] = ["heard", "working", "answered", "done", "accepted", "dropped"];
const quote = (q: any): YQuote => ({ id: str(q?.id) || undefined, at: str(q?.at), text: str(q?.text) });

/** One item as the gateway sends it, or undefined when it is not one. */
export function toYourAsk(host: string, r: any): YourAsk | undefined {
  if (!r || typeof r !== "object" || !str(r.id) || !str(r.words)) return undefined;
  const kind: YKind = KINDS.includes(r.kind) ? (r.kind as YKind) : "question";
  const state = STATES.includes(r.state) ? (r.state as YState) : "heard";
  return {
    host,
    id: r.id,
    session: str(r.session),
    chain: strs(r.chain),
    agent: str(r.agent) || undefined,
    name: str(r.name),
    workspace: str(r.workspace),
    kind,
    words: r.words,
    message: quote(r.message),
    more: Array.isArray(r.more) ? r.more.map(quote) : [],
    doneWhen: str(r.done_when),
    doneWhenBy: str(r.done_when_by),
    progress: str(r.progress),
    evidence: strs(r.evidence),
    state,
    resolution: str(r.resolution),
    sources: strs(r.sources),
    steps: strs(r.steps),
    agents: strs(r.agents),
    from: str(r.from),
    fixes: str(r.fixes),
    merged: strs(r.merged),
    into: str(r.into),
    items: strs(r.items),
    report: str(r.report),
    refused: str(r.refused),
    acts: Array.isArray(r.acts) ? r.acts.filter((a: any) => str(a?.line) || str(a?.state)).map((a: any) => ({ approval: str(a.approval), line: str(a.line), kind: str(a.kind), text: str(a.text), ask: str(a.ask), state: str(a.state), why: str(a.why) })) : [],
    findings: Array.isArray(r.findings) ? r.findings.filter((f: any) => str(f?.id)).map((f: any) => ({ id: f.id, claim: str(f.claim), evidence: strs(f.evidence), fix: str(f.fix), measure: str(f.measure), lesson: str(f.lesson), seen: f.seen && str(f.seen.item) ? { item: f.seen.item, finding: str(f.seen.finding), claim: str(f.seen.claim) } : undefined })) : [],
    lessons: Array.isArray(r.lessons) ? r.lessons.filter((l: any) => str(l?.finding)).map((l: any) => ({ key: str(l.key), finding: l.finding, state: str(l.state), file: str(l.file), line: str(l.line), item: str(l.item) })) : [],
    history: Array.isArray(r.history) ? r.history.map((h: any) => ({ at: str(h?.at), state: str(h?.state), by: str(h?.by), what: str(h?.what) || undefined })) : [],
    created: str(r.created),
    archived: str(r.archived) || undefined,
    waiting: str(r.waiting),
    watch: str(r.watch),
    deadline: str(r.deadline),
    deadlineDid: str(r.deadline_did),
    suggestion: r.suggestion && typeof r.suggestion === "object" ? { words: str(r.suggestion.words), resolution: str(r.suggestion.resolution), doneWhen: str(r.suggestion.done_when), why: str(r.suggestion.why), agent: str(r.suggestion.agent) } : undefined,
    untold: str(r.untold),
    open: { agent: str(r.open?.agent), sessionId: str(r.open?.sessionId) || str(r.session), cwd: str(r.open?.cwd) || str(r.workspace) },
  };
}

export const keyOf = (it: Pick<YourAsk, "host" | "id">) => it.host + "\n" + it.id;

/** The item's session's key, as the desk's windows are keyed. */
export const skeyOf = (it: YourAsk) => sessionKey(it.host, it.open.agent, it.open.sessionId);

// ---- the dot, and the meta line

/** The row's dot: grey heard, green (pulsing) working, blue waiting on you, amber answered or done for you to accept; none once archived. */
export type Dot = "heard" | "working" | "you" | "check" | "";

export function dotOf(it: YourAsk): Dot {
  if (it.archived) return "";
  if (it.waiting) return "you";
  switch (it.state) {
    case "working":
      return "working";
    case "answered":
    case "done":
      return "check";
  }
  return "heard";
}

/** When t was, from now: "just now", "4m ago", "3h ago", "yesterday", "3 days ago". */
export function ago(t: string, now: number): string {
  const ms = now - Date.parse(t);
  if (!Number.isFinite(ms)) return "";
  const m = Math.round(ms / 60000);
  if (m < 1) return "just now";
  if (m < 60) return `${m}m ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h}h ago`;
  const d = Math.round(h / 24);
  return d === 1 ? "yesterday" : `${d} days ago`;
}

/** When the item last reached its state. */
export function stateAt(it: YourAsk): string {
  let k = it.history.length;
  while (k > 0 && it.history[k - 1].state === it.state) k--;
  return it.history[k]?.at ?? it.created;
}

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? "" : "s"}`;

/** What works on it: "2 steps, sub-agent 3", "step 3", "sub-agent 1". */
export function workOn(it: Pick<YourAsk, "steps" | "agents">): string {
  const steps = it.steps.length === 1 ? "step " + it.steps[0] : it.steps.length > 1 ? plural(it.steps.length, "step") : "";
  const agents = it.agents.length === 1 ? "sub-agent " + it.agents[0] : it.agents.length > 1 ? "sub-agents " + it.agents.join(", ") : "";
  return [steps, agents].filter(Boolean).join(", ");
}

/** Whether its done when is met, as the agent showed it: a question answered, a request done (with its evidence). */
export const met = (it: Pick<YourAsk, "state">) => it.state === "answered" || it.state === "done" || it.state === "accepted";

/** The time left to a deadline: "2h left", "due in 20m", "deadline passed · escalated"; "" none. */
export function leftOf(deadline: string, did: string, now: number): string {
  const ms = Date.parse(deadline) - now;
  if (!deadline || !Number.isFinite(ms)) return "";
  if (ms <= 0) return did ? "deadline passed · " + did : "deadline passed";
  const m = Math.ceil(ms / 60000);
  if (m < 60) return `due in ${m}m`;
  const h = Math.floor(m / 60);
  if (h < 48) return m % 60 && h < 10 ? `${h}h ${m % 60}m left` : `${h}h left`;
  return `${Math.round(h / 24)} days left`;
}

/** The row's meta line: kind · state, what is on it, its watch's status and the time left, and the done when while it is not met. */
export function metaOf(it: YourAsk, now: number, items: YourAsk[] = []): string {
  if (it.archived) return `${it.kind} · ${endOf(it).word} ${ago(it.archived, now)}`; // a row acted on, kept in the Open list
  const parts: string[] = [it.kind];
  if (it.waiting && !it.archived) parts.push("waiting on you", it.waiting);
  else if (it.state === "answered") parts.push("answered " + ago(stateAt(it), now));
  else if (it.state === "done") parts.push("done", "check it");
  else parts.push(it.state);
  if (!met(it) && !it.waiting) {
    const w = workOn(it);
    if (w) parts.push(w);
    if (it.progress) parts.push(it.progress);
  }
  if (!met(it)) {
    if (it.watch) parts.push(it.watch);
    const left = leftOf(it.deadline, it.deadlineDid, now);
    if (left) parts.push(left);
  }
  if (it.from) {
    const f = items.find((x) => x.host === it.host && x.id === it.from);
    parts.push(f && f.session === it.session ? `from the ${f.kind} above` : f ? `from "${f.words}"` : "from " + it.from);
  }
  if (it.kind !== "question" && !met(it) && it.doneWhen) parts.push("done when: " + it.doneWhen);
  return parts.join(" · ");
}

// ---- sessions, filters, counts

/** A session's label: its folder, then its title ("api · Write the parser"). */
export function sessionLabel(it: Pick<YourAsk, "name" | "workspace" | "open">): string {
  const folder = folderName(it.open.cwd || it.workspace);
  let title = it.name;
  if (folder && title.startsWith(folder)) title = title.slice(folder.length).replace(/^\s*[·:-]\s*/, "");
  return [folder, title].filter(Boolean).join(" · ") || it.open.sessionId;
}

export type YView = "open" | "archived" | "all";

/** The items a view shows. */
export function inView(items: YourAsk[], v: YView): YourAsk[] {
  if (v === "all") return items;
  return items.filter((it) => (v === "archived" ? !!it.archived : !it.archived));
}

/** Whether it was heard in session skey's chat or one of its sub-agents' (or a session it spawned). */
export function inChat(it: YourAsk, skey: string): boolean {
  const [host, , ...rest] = skey.split("/");
  const id = rest.join("/");
  if (it.host !== host || !id) return false;
  if (skeyOf(it) === skey) return true;
  return it.session === id || it.chain.includes(id);
}

/** Session skey's open items, its sub-agents' with them: the count on its window. */
export const openCount = (items: YourAsk[], skey: string) => items.filter((it) => !it.archived && inChat(it, skey)).length;

export interface YGroup {
  key: string;
  /** The root session's id: the coordinator the group's asks are tied to. */
  root: string;
  label: string;
  items: YourAsk[];
}

/** The root session an ask is tied to, its coordinator: the last of its chain (nearest first), else the session it was heard in. */
export const rootSession = (it: Pick<YourAsk, "session" | "chain">) => it.chain.at(-1) ?? it.session;

/** Items by root session (a sub-agent's and a spawned session's under their coordinator's): the root with the latest item first, each root's items in the order they were asked. */
export function bySession(items: YourAsk[]): YGroup[] {
  const groups = new Map<string, YGroup>();
  const last = new Map<string, string>();
  for (const it of [...items].sort((a, b) => a.created.localeCompare(b.created))) {
    const root = rootSession(it);
    const k = it.host + "\n" + root;
    let g = groups.get(k);
    if (!g) groups.set(k, (g = { key: k, root, label: sessionLabel(it), items: [] }));
    if (it.session === root && g.items.every((x) => x.session !== root)) g.label = sessionLabel(it);
    g.items.push(it);
    last.set(k, it.created);
  }
  return [...groups.values()].sort((a, b) => (last.get(b.key) ?? "").localeCompare(last.get(a.key) ?? ""));
}

/** How many sessions have open items, and how many are open: "4 sessions · 9 open". */
export function headCount(items: YourAsk[]): string {
  const open = items.filter((it) => !it.archived);
  const sessions = new Set(open.map((it) => it.host + "\n" + rootSession(it))).size;
  return `${plural(sessions, "session")} · ${open.length} open`;
}

// ---- the journal and the search

/** The archived items by the day they were archived (at: when, for a row kept in place), newest first; "Today · Friday 18 December" for today. */
export function journalDays(items: YourAsk[], now: number, tz?: string, at: (it: YourAsk) => string | undefined = (it) => it.archived): { day: string; items: YourAsk[] }[] {
  const fmt = new Intl.DateTimeFormat("en-GB", { weekday: "long", day: "numeric", month: "long", timeZone: tz });
  const key = new Intl.DateTimeFormat("en-CA", { year: "numeric", month: "2-digit", day: "2-digit", timeZone: tz });
  const today = key.format(new Date(now));
  const out: { day: string; k: string; items: YourAsk[] }[] = [];
  for (const it of items.filter((x) => at(x)).sort((a, b) => (at(b) ?? "").localeCompare(at(a) ?? ""))) {
    const d = new Date(at(it)!);
    const k = key.format(d);
    let g = out[out.length - 1];
    if (!g || g.k !== k) out.push((g = { k, day: (k === today ? "Today · " : "") + fmt.format(d).replace(",", ""), items: [] }));
    g.items.push(it);
  }
  return out.map(({ day, items }) => ({ day, items }));
}

/**
 * What a list shows, kept rows (store.YoursList) in place: a row acted on
 * stays in the section it was in before the act (kept "" the open list,
 * else the journal at that time), whatever its state now.
 */
export function listed(items: YourAsk[], kept: Record<string, string> = {}): { open: YourAsk[]; journal: YourAsk[]; at: (it: YourAsk) => string | undefined } {
  const was = (it: YourAsk) => kept[keyOf(it)];
  return {
    open: items.filter((it) => (was(it) === undefined ? !it.archived : was(it) === "")),
    journal: items.filter((it) => (was(it) === undefined ? !!it.archived : was(it) !== "")),
    at: (it) => was(it) || it.archived,
  };
}

/** The open count across hosts for the side bar's line, undefined before any host's items were read. */
export function openNow(items: YourAsk[]): number | undefined {
  if (Object.keys(byHost).length === 0) return undefined;
  return items.filter((it) => !it.archived).length;
}

/**
 * The person's own words in a discussion's chat (session key): what they
 * typed there, not dun's or another session's messages. They go with a
 * confirmation or a correction to the session the ask was heard in.
 */
export function saidIn(items: readonly { kind: string; text?: string; from?: string; auto?: boolean; instr?: unknown }[] | undefined): string[] {
  return (items ?? []).filter((i) => i.kind === "user" && !i.from && !i.auto && !i.instr && !!i.text?.trim()).map((i) => i.text!.trim());
}

/** How an archived item ended: accepted, dropped, merged, archived; the person's note on a drop; "reopened" once it is open again. */
export function endOf(it: YourAsk): { word: string; note: string } {
  if (!it.archived) return { word: "reopened", note: "" };
  const last = [...it.history].reverse().find((h) => h.by === "you");
  if (it.into) return { word: "merged", note: "" };
  if (it.state === "accepted") return { word: "accepted", note: "" };
  if (it.state === "dropped") return { word: "dropped", note: last?.what ?? "" };
  return { word: "archived", note: "" };
}

/** The time of day, "21:15". */
export function clock(t: string, tz?: string): string {
  const d = new Date(t);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", timeZone: tz }).format(d);
}

/** Whether it matches q: its words (and the messages that refined it), its resolution, its session's name; case ignored. */
export function matches(it: YourAsk, q: string): boolean {
  const n = q.trim().toLowerCase();
  if (!n) return true;
  return [it.words, it.resolution, sessionLabel(it), it.name, ...it.more.map((m) => m.text)].some((s) => s.toLowerCase().includes(n));
}

/** text cut into what matches q (marked) and what does not, for a highlight. */
export function marks(text: string, q: string): { t: string; on: boolean }[] {
  const n = q.trim().toLowerCase();
  if (!n) return [{ t: text, on: false }];
  const out: { t: string; on: boolean }[] = [];
  const low = text.toLowerCase();
  let i = 0;
  for (let j = low.indexOf(n); j >= 0; j = low.indexOf(n, i)) {
    if (j > i) out.push({ t: text.slice(i, j), on: false });
    out.push({ t: text.slice(j, j + n.length), on: true });
    i = j + n.length;
  }
  if (i < text.length) out.push({ t: text.slice(i), on: false });
  return out;
}

// ---- the hosts' items, kept for the page

let byHost: Record<string, YourAsk[]> = {};
let fetched: Record<string, number> = {};
let reading: Record<string, Promise<void> | undefined> = {};
let again: Record<string, boolean> = {};
let snap: YourAsk[] = [];
const subs = new Set<() => void>();
const FRESH_MS = 20_000;

function emit() {
  snap = Object.values(byHost).flat();
  for (const f of subs) f();
}

/** Puts host's items as given (tests). */
export function setYoursForTest(host: string, rows: unknown[]) {
  byHost = { ...byHost, [host]: rows.map((r) => toYourAsk(host, r)).filter((x): x is YourAsk => !!x) };
  emit();
}

export function resetYoursForTest() {
  byHost = {};
  fetched = {};
  reading = {};
  again = {};
  stale.reset();
  emit();
}

/** Reads host's items (again once a while old; forced, always: after the read under way, when one is). */
export function refreshYours(host: string, force = false): Promise<void> {
  if (reading[host]) {
    if (force) again[host] = true;
    return reading[host]!;
  }
  if (!force && Date.now() - (fetched[host] ?? 0) < FRESH_MS) return Promise.resolve();
  fetched = { ...fetched, [host]: Date.now() };
  const p = (async () => {
    try {
      const r = await gwFetch(hostPath(host, "asks/yours"), { credentials: "same-origin" });
      if (!r.ok) return;
      const j = await r.json();
      byHost = { ...byHost, [host]: (Array.isArray(j?.items) ? j.items : []).map((x: unknown) => toYourAsk(host, x)).filter((x: YourAsk | undefined): x is YourAsk => !!x) };
      emit();
    } catch {
      /* unreachable: as it was */
    } finally {
      reading[host] = undefined;
    }
    if (again[host]) {
      delete again[host];
      await refreshYours(host, true);
    }
  })();
  reading[host] = p;
  return p;
}

function subscribe(f: () => void) {
  subs.add(f);
  return () => subs.delete(f);
}

// A host whose items were read reads them again when its model changes (a
// request of the person's is a record of it; model/store.ts: an event,
// nothing on a clock).
const stale = staleReads({ started: (h) => fetched[h] ?? 0, busy: (h) => reading[h], read: (h) => refreshYours(h, true) });
onModelChange((h) => void (fetched[h] && stale.mark(h))); // a busy model pushes many times a second: one read per gap (stale.ts)

/** Every reachable host's items, read as needed and again when its model changes. */
export function useYours(st: Pick<State, "hosts">): YourAsk[] {
  const v = useSyncExternalStore(subscribe, () => snap);
  const names = st.hosts.filter((h) => h.reachable).map((h) => h.name).join("\n");
  useEffect(() => {
    for (const h of names.split("\n"))
      if (h) {
        void refreshYours(h);
        followModel(h);
      }
  }, [names]);
  return v;
}

/** The items now, without reading again. */
export const yoursNow = () => snap;

/** The person's act on item (or a session's, for archive_answered): the items it changed, put in at once. */
export async function actOn(host: string, body: { op: string; item?: string; of?: string; words?: string[]; into?: string; note?: string; said?: string[] }): Promise<YourAsk[]> {
  const r = await gwFetch(hostPath(host, "asks/yours"), {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!r.ok) throw new Error((await r.text().catch(() => "")).trim() || `the host answered ${r.status}`);
  const j = await r.json().catch(() => ({}));
  const got = (Array.isArray(j?.items) ? j.items : []).map((x: unknown) => toYourAsk(host, x)).filter((x: YourAsk | undefined): x is YourAsk => !!x);
  const have = byHost[host] ?? [];
  const ids = new Set(got.map((g: YourAsk) => g.id));
  byHost = { ...byHost, [host]: [...have.filter((x) => !ids.has(x.id)), ...got] };
  emit();
  void refreshYours(host, true);
  return got;
}

/** A finding's fix ask in words: "the fix: done" or "the fix: not done", and the done check's result: its evidence ("`grep -c x f` passed") when done, its progress when not. */
export function fixWords(fix: YourAsk): { state: string; result: string } {
  const done = fix.state === "done" || fix.state === "accepted";
  if (done) return { state: "the fix: done", result: fix.evidence.find((e) => e.endsWith(" passed")) || fix.evidence[0] || "" };
  return { state: "the fix: not done", result: fix.progress };
}

/** An act's state in words, when it is not its ask's: "starting", "sent to its ask's session", "unknown: <why>", "refused: <why>"; "" when started (its ask says the rest). */
export function actWords(a: YAct): string {
  switch (a.state) {
    case "started":
      return "";
    case "pending":
    case "recorded":
      return "starting";
    case "sent":
      return "sent to its ask's session";
    case "unknown":
      return "unknown: " + (a.why || "see whether it started");
    case "refused":
      return "refused: " + (a.why || "not started");
  }
  return a.state;
}

/** A lesson's rule change in words: "a rule change is proposed", "its rule's fix: ask:ya9", "you rejected its rule". */
export function lessonWords(l: YLesson | undefined): string {
  if (l?.state === "started") return "its rule's fix: " + (l.item || "started");
  if (l?.state === "rejected") return "you rejected its rule";
  return "a rule change is proposed";
}
