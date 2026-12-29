// Waiting on you as a queue (docs/asks.md "Waiting on you: a list and a
// queue"; docs/dun-acp.md "The queue"): every ask, proposal and ask step
// whose owner stopped or ended, one item each, in the order the person
// takes them: what blocks the most work first, then the oldest; a plan's
// items together, so related decisions come in a row; a pinned item on top
// (pinned.ts, section "asks", in the order pinned). Later moves an item
// to the end for this page's life without closing it. Pure: the view
// (QueueView.tsx) and the nav's list read it.

import { subOf } from "../address";
import { folderName, sessionKey } from "../hosts";
import { isProposal, type AskStepItem, type Plan, type PlanAsk, type PlanSession } from "./plans";

/** The section Waiting on you pins its items in (pinned.ts; docs/desk-sections.md "Every item"). */
export const PIN_SECTION = "asks";

export type QueueItem = { kind: "ask"; key: string; a: PlanAsk } | { kind: "step"; key: string; s: AskStepItem };

/** An item's key: its host and id. */
export const askKey = (a: Pick<PlanAsk, "host" | "id">) => a.host + "\n" + a.id;

/** The plan an item belongs to: its ask step's, else its session's. */
function planOf(it: QueueItem): string {
  return it.kind === "ask" ? it.a.host + "\n" + (it.a.plan || it.a.session) : it.s.host + "\n" + it.s.plan;
}

const blocksOf = (it: QueueItem) => (it.kind === "ask" ? it.a.blocks : it.s.blocks);
const atOf = (it: QueueItem) => {
  const at = it.kind === "ask" ? it.a.at : it.s.at;
  return at ? Date.parse(at) || Infinity : Infinity;
};

/**
 * The queue: asks and ask steps, ordered. Plans are ranked by the most any
 * of their items blocks, then their oldest item; within a plan, the same.
 * pinned: keys on top (in the order pinned); later: keys moved to the
 * end (in the order they were moved); answered: the asks the person
 * answered here, out of it at once (plans.ts markAnswered), not at the
 * next read.
 */
export function queueOf(asks: PlanAsk[], steps: AskStepItem[], later: readonly string[] = [], pinned: readonly string[] = [], answered: readonly PlanAsk[] = []): QueueItem[] {
  const done = new Set(answered.map(askKey));
  const items: QueueItem[] = [...asks.filter((a) => !done.has(askKey(a))).map((a): QueueItem => ({ kind: "ask", key: askKey(a), a })), ...steps.map((s): QueueItem => ({ kind: "step", key: s.host + "\n" + s.id, s }))];
  const byItem = (x: QueueItem, y: QueueItem) => blocksOf(y) - blocksOf(x) || atOf(x) - atOf(y);
  const groups = new Map<string, QueueItem[]>();
  for (const it of items) groups.set(planOf(it), [...(groups.get(planOf(it)) ?? []), it]);
  const ranked = [...groups.values()].map((g) => g.sort(byItem)).sort((g, h) => byItem(g[0], h[0]));
  const all = ranked.flat();
  const top = all.filter((it) => pinned.includes(it.key)).sort((x, y) => pinned.indexOf(x.key) - pinned.indexOf(y.key));
  const flat = [...top, ...all.filter((it) => !pinned.includes(it.key))];
  const back = flat.filter((it) => later.includes(it.key)).sort((x, y) => later.indexOf(x.key) - later.indexOf(y.key));
  return [...flat.filter((it) => !later.includes(it.key)), ...back];
}

/** The item after key in q (wrapping), undefined when q has no other. */
export function nextOf(q: QueueItem[], key: string | undefined): QueueItem | undefined {
  const i = q.findIndex((it) => it.key === key);
  if (q.length === 0) return undefined;
  if (i < 0) return q[0];
  return q.length > 1 ? q[(i + 1) % q.length] : undefined;
}

/** An item's row: "<folder> asks: <question>", "<folder> proposes: <use>", "<folder>: <step title>" for an ask step. */
export function itemLabel(it: QueueItem): string {
  if (it.kind === "step") return `${folderName(it.s.parent.cwd) || it.s.parent.name || "A session"}: ${it.s.title || it.s.question}`;
  const a = it.a;
  const who = folderName(a.cwd) || a.name || "A session";
  const what = a.brief?.tldr?.split("\n")[0];
  if (a.review) return `${who}: ${a.goal}, ${a.review.items.length === 1 ? "1 item" : a.review.items.length + " items"}`;
  // The question first: the tl;dr is the briefing's, said under it.
  return isProposal(a) ? `${who} proposes: ${a.question || a.use || a.artifacts[0]?.label || ""}` : `${who} asks: ${a.question || what || a.stepTitle}`;
}

/** What an ask step's or a stale ask's item says of its owner, in a few words; "" an owner at work on it. */
export function itemState(it: QueueItem): string {
  if (it.kind === "step") return it.s.state === "stopped" ? "its owner stopped" : "its owner ended";
  return it.a.stale ? "stale" : "";
}

/**
 * The message the step's parent gets when the person hands it an ended
 * owner's ask, or reopens a stale one with it: the question, the briefing
 * kept, and where the owner's conversation is.
 */
export function handOverText(it: QueueItem): string {
  const lines: string[] = [];
  if (it.kind === "step") {
    const s = it.s;
    lines.push(`[ask] The owner of your step ${s.step} ("${s.title}") ended before the person decided: ${s.question}`);
    lines.push(`Its conversation is session ${s.owner}; its last briefing, below, is in that session's directory beside its plan (brief.json).`);
    lines.push(`Take it over: set delegate: spawn on step ${s.step} again, with what the owner found in its body, and a new owner briefs the person.`);
    if (s.brief) lines.push(briefText(s.brief.question, s.brief.brief));
  } else {
    const a = it.a;
    lines.push(`[ask] The person reopens with you an ask whose plan or step is closed: ${a.question}`);
    if (a.owner?.parentStep) lines.push(`It was step ${a.owner.parentStep} of your plan, owned by session ${a.owner.session ?? a.session}.`);
    lines.push("If it still matters, add an ask step for it (ask:, delegate: spawn, done when: the person decided) with this briefing in its body.");
    lines.push(briefText(a.question, a.brief));
  }
  return lines.join("\n");
}

function briefText(q: string, b: PlanAsk["brief"]): string {
  const out = [`Question: ${q}`];
  if (!b) return out.join("\n");
  if (b.tldr) out.push(`TL;DR: ${b.tldr}`);
  for (const o of b.options) out.push(`- ${o.label}: pros ${o.pros ?? "?"}; cons ${o.cons ?? "?"}; risks ${o.risks ?? "?"}`);
  if (b.recommend) out.push(`Recommended: ${b.recommend}${b.why ? " (" + b.why + ")" : ""}`);
  if (b.risks) out.push(`Risks: ${b.risks}`);
  for (const l of [...b.links, ...b.files]) out.push(`See: ${l}`);
  return out.join("\n");
}

/** An answered ask's state while its owner closes the step: "Answered · <owner> is closing it". */
export function closingText(a: PlanAsk): string {
  return `Answered · ${folderName(a.cwd) || a.name || "its owner"} is closing it`;
}

/**
 * A session and its sub-agents, as Waiting on you filters to them (Carl
 * 2026-12-18: the chat links to its waiting asks, "that filter for that
 * chat (or their subagents)"): its key, its host, and the ids dund and
 * the gateway know it by (its own; the dund id of the plan it holds). A
 * sub-agent is "<id>.<n>" (proto.ChildSession).
 */
export interface Scope {
  key: string;
  host: string;
  ids: string[];
}

/** Session skey's scope: its id, and the dund session of each plan it holds. */
export function scopeOf(skey: string, plans: Pick<Plan, "host" | "agent" | "sessionId" | "session">[]): Scope {
  const [host, , ...rest] = skey.split("/");
  const ids = new Set([rest.join("/")]);
  for (const p of plans) if (sessionKey(p.host, p.agent, p.sessionId) === skey && p.session) ids.add(p.session);
  return { key: skey, host, ids: [...ids].filter(Boolean) };
}

/** Id under sc: "" itself, "2" its sub-agent 2 (address.ts subOf, the one shape read), undefined when it is not under it. */
function under(sc: Scope, id: string | undefined): string | undefined {
  if (!id) return undefined;
  if (sc.ids.includes(id)) return "";
  const sub = subOf(id);
  return sub && sc.ids.includes(sub.parent) ? String(sub.sub) : undefined;
}

/** A sub-agent's number from its id or owner ("d7.2", "child 2"), else the id. */
const subNum = (id: string) => String(subOf(id)?.sub ?? /^child (\d+)$/.exec(id)?.[1] ?? id);

const keyOf = (host: string, s: PlanSession) => sessionKey(host, s.agent, s.sessionId);

/**
 * Who of sc's an item is: "" the session itself, "sub 2" its sub-agent 2
 * (any depth: "sub 2.1"), "spawned <folder>" a session one of its plans
 * spawned; undefined for an item of someone else's.
 */
export function whoIn(it: QueueItem, sc: Scope): string | undefined {
  if (it.kind === "step") {
    const s = it.s;
    if (s.host !== sc.host) return undefined;
    const o = s.ownerSession ? (keyOf(s.host, s.ownerSession) === sc.key ? "" : under(sc, s.ownerSession.sessionId)) : undefined;
    const by = o ?? under(sc, s.owner);
    if (by !== undefined) return by ? "sub " + by : "";
    // The step is the parent's: an ask step of this session's, owned by a sub-agent.
    return keyOf(s.host, s.parent) === sc.key || under(sc, s.parent.sessionId) !== undefined ? "sub " + subNum(s.owner) : undefined;
  }
  const a = it.a;
  if (a.host !== sc.host) return undefined;
  if (keyOf(a.host, a) === sc.key) return "";
  const by = under(sc, a.sessionId) ?? under(sc, a.session);
  if (by !== undefined) return by ? "sub " + by : "";
  if (under(sc, a.owner?.parent) !== undefined) return "sub " + subNum(a.owner?.session || a.sessionId);
  if ((a.origin && keyOf(a.host, a.origin) === sc.key) || under(sc, a.spawnedBy) !== undefined) return "spawned " + (folderName(a.cwd) || a.name || a.session);
  return undefined;
}

/** The items of sc's session and its sub-agents (and the sessions its plans spawned), in q's order. */
export const inScope = (q: QueueItem[], sc: Scope) => q.filter((it) => whoIn(it, sc) !== undefined);

/** "Sub-agent 2", or a spawned session's folder; "" the session itself. */
export function whoWords(who: string): string {
  if (who.startsWith("sub ")) return "Sub-agent " + who.slice(4);
  if (who.startsWith("spawned ")) return who.slice(8);
  return "";
}

/** The line a chat shows for an item it made or its sub-agents made: "Asked you: …", "Sub-agent 2 proposed: …". */
export function chatLine(it: QueueItem, who: string): string {
  const w = whoWords(who);
  const prop = it.kind === "ask" && isProposal(it.a);
  const verb = prop ? "proposed" : "asked you";
  const what = it.kind === "step" ? it.s.title || it.s.question : prop ? it.a.question || it.a.use || it.a.artifacts?.[0]?.label || "" : it.a.question || it.a.stepTitle;
  return `${w ? w + " " + verb : verb[0].toUpperCase() + verb.slice(1)}: ${what.split("\n")[0]}`;
}
