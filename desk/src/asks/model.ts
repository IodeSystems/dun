// The Asks view's shapes (docs/asks.md "The Asks view"): contexts (the
// gateway's Projects, flat), and in each the asks started there. An ask is
// one root chat and its agent chain, whatever folder each runs in. Which
// chats are asks, their trees, states, signals and needs are the host's
// (internal/hostmodel Derive; model/asks.ts maps its records here): the
// desk derives none of it. What is left here is layout of those records:
// each plan step's runner and the items under it, spawned, linked or
// delivered, each with how it is discussed (stepsOf), the list's order and
// groups, the rail. Pure, so it is tested.

import { folderName } from "../hosts";
import type { Logged } from "../recent";
import { isProposal, markOf, type Mark, type Plan, type PlanAsk, type PlanSession, type PlanStep } from "../plans/plans";
import type { YourAsk } from "../yourasks/yourasks";

export interface Context {
  host: string;
  path: string; // "" the folders in no project
  title: string;
}

export type AskState = "needs" | "working" | "planning" | "done";

/** One session of a chain: dund's id, how the desk opens it, its row and its plan when known. */
export interface Node {
  host: string;
  id: string;
  open: PlanSession;
  cwd: string;
  parent?: string;
  row?: Logged;
  plan?: Plan;
}

/** Something waiting on the person in an ask: an ask (a proposal, a question, a live request), a step waiting on them with no ask open, or one of their asks to check. */
export type Need = { kind: "ask"; ask: PlanAsk } | { kind: "step"; node: Node; step: PlanStep } | { kind: "yours"; it: YourAsk };

/** How an item is discussed (docs/asks.md "Items and their discussions"). */
export type Route =
  /** its own card and its discussion (a proposal, an ask, a review): fully covered */
  | "own"
  /** it is a session: its own chat */
  | "chat"
  /** a file or a link: its own discussion, keyed item:<ref>, on its owner */
  | "item"
  /** anything else: the owning step's discussion, the item quoted as the first message */
  | "step";

export type ItemKind = "agent" | "owner" | "linked" | "ask" | "file" | "url" | "report";

/** An item under a step (or under the ask itself): spawned, linked or delivered. */
export interface Item {
  key: string;
  kind: ItemKind;
  title: string;
  /** Its state in a word: running, done, waiting, met, or "" none. */
  status: string;
  /** A file or link: the ask wrote it, or only names it. */
  made?: "wrote" | "refers to";
  /** Its folder when it is not the ask's. */
  folder?: string;
  /** A session item's node; an ask item's ask. */
  node?: Node;
  ask?: PlanAsk;
  /** A file's absolute path, a link's URL. */
  ref?: string;
  /** The session that owns it: whose discussion it is. */
  owner: Node;
  /** The step it came from ("" the ask itself). */
  step: string;
  route: Route;
}

export interface Runner {
  /** "root", "sub 2", "owner". */
  label: string;
  node?: Node;
  folder?: string;
}

export interface StepView {
  step: PlanStep;
  mark: Mark;
  /** Its own steps it needs: "after 1, 2" (none: ""). */
  after: string;
  runner: Runner;
  items: Item[];
}

export interface Ask {
  key: string;
  host: string;
  root: Node;
  context?: Context;
  tree: Node[];
  state: AskState;
  title: string;
  words: string;
  signal: string;
  /** What it needs from the person in a few words: "approve", "review 3 items", "answer". */
  need: string;
  needs: Need[];
  steps: StepView[];
  /** Items under the ask itself: what the person added to its artifacts (data.ts addedOf); none from the model. */
  items: Item[];
  /** The chats the ask started in other folders that no step names (childrenOf): its panel's "Started here". */
  children?: Item[];
  /** What it started that keeps it from Done, the path from its child down to the deepest open node (the host's AskView.waits, phase e); empty when none. */
  waits?: Node[];
  /** Other asks' steps that link to it ("from <ask> · step N"). */
  linkedFrom: { ask: string; title: string; step: string }[];
  updated: number;
  /** A change asked for and not confirmed yet (the desk's own, or its host's record pending): what, and, refused, why and its Retry. Drawn with a quiet mark. */
  pending?: { what: string; error?: string; retry?: () => void };
  /** Its chat is known, its content not in yet (its record loading): drawn in its shape, never as done. */
  loading?: boolean;
}

/** What a session's messages hold: its agent's words and the files its tools wrote (a discussion's new version of its file, AskPane). */
export interface SessionText {
  said: string[];
  wrote: string[];
}

const nodeKey = (host: string, id: string) => host + "\n" + id;
export const askKeyOf = (host: string, id: string) => nodeKey(host, id);

const within = (dir: string, p: string) => {
  const d = dir.replace(/\/+$/, "") || "/";
  return p === d || p.startsWith(d === "/" ? "/" : d + "/");
};

/** The context a folder is in: the deepest whose path holds it, on its host. */
export function contextOf(cs: Context[], host: string, cwd: string): Context | undefined {
  let best: Context | undefined;
  for (const c of cs) if (c.host === host && c.path && within(c.path, cwd) && (!best || c.path.length > best.path.length)) best = c;
  return best;
}

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? "" : "s"}`;

/** A step's own needs, as "after 1, 2". */
const afterOf = (s: PlanStep) => (s.needs.length ? "after " + s.needs.join(", ") : "");

const statusOfNode = (n: Node): string => {
  const st = n.row?.state;
  if (st === "busy" || n.row?.activity === "working" || n.row?.activity === "plan-working") return "running";
  if (st === "asking" || n.row?.activity === "waiting") return "waiting";
  if (n.plan) return `${n.plan.closed}/${n.plan.total}`;
  return n.row?.activity === "done" ? "done" : "idle";
};

const folderIf = (n: Node | undefined, cwd: string) => (n && n.cwd && n.cwd !== cwd ? n.cwd : undefined);

/** A path that names a variable ("$DUN_PLAN", or one a tool made absolute, "/w/work/$DUN_PLAN"): no file of its own. */
export const isVarPath = (p: string) => /(^|\/)\$\w/.test(p);

/** A path as an absolute one: a relative one against dir. */
export function abs(p: string, dir: string): string {
  if (p.startsWith("/")) return p;
  if (p.startsWith("~")) return p;
  const d = dir.replace(/\/+$/, "");
  return d ? `${d}/${p.replace(/^\.\//, "")}` : p;
}

/** A path as the ask's folder sees it: relative inside it. */
export function shortPath(p: string, cwd: string): string {
  const d = cwd.replace(/\/+$/, "");
  return d && p.startsWith(d + "/") ? p.slice(d.length + 1) : p;
}

/** The step views of the root's plan: each step's runner and its items (layout of the host's records: nodeOf finds a chat outside the tree by its id). */
export function stepsOf(root: Node, tree: Node[], asks: PlanAsk[], nodeOf: (id: string) => Node | undefined): StepView[] {
  const plan = root.plan;
  if (!plan) return [];
  const byId = new Map(tree.map((n) => [n.id, n]));
  return plan.steps.map((s) => {
    const items: Item[] = [];
    let runner: Runner = { label: "root" };
    const child = s.owner?.startsWith("child ") ? s.owner.slice(6) : "";
    const tracked = plan.tracked.find((t) => t.step === s.id && t.worker && t.worker !== plan.session);
    if (child) {
      const n = byId.get(`${root.id}.${child}`);
      runner = { label: "sub " + child, node: n, folder: folderIf(n, root.cwd) };
      if (n) items.push({ key: "agent:" + n.id, kind: "agent", title: n.row?.title || s.title, status: statusOfNode(n), folder: folderIf(n, root.cwd), node: n, owner: n, step: s.id, route: "chat" });
    } else if (tracked) {
      const n = byId.get(tracked.worker!) ?? nodeOf(tracked.worker!);
      runner = { label: "owner", node: n, folder: n ? folderIf(n, root.cwd) : tracked.workerSession?.cwd !== root.cwd ? tracked.workerSession?.cwd : undefined };
      if (n) items.push({ key: "owner:" + n.id, kind: "owner", title: tracked.title, status: tracked.status === "done" ? "done" : statusOfNode(n), folder: runner.folder, node: n, owner: n, step: s.id, route: "chat" });
    }
    // A hosted sub-agent named for this step (dund names a step's sub-agent by its title) that the step's owner field does not name.
    for (const n of tree) {
      if (n.parent === root.id && n.row?.title === s.title && !items.some((i) => i.node === n)) items.push({ key: "agent:" + n.id, kind: "agent", title: s.title, status: statusOfNode(n), folder: folderIf(n, root.cwd), node: n, owner: n, step: s.id, route: "chat" });
    }
    for (const x of s.xneeds ?? []) items.push({ key: "linked:" + x.plan + "#" + x.step, kind: "linked", title: `${x.title} · step ${x.step}`, status: x.state, owner: root, step: s.id, route: "step" });
    for (const a of asks) {
      const mine = a.step === s.id && a.session === plan.session;
      const handed = a.owner?.parent === plan.session && a.owner?.parentStep === s.id;
      if (mine || handed) items.push({ key: "ask:" + a.id, kind: "ask", title: a.question || a.stepTitle, status: a.status ? "" : "waiting", ask: a, owner: root, step: s.id, route: "own" });
    }
    for (const f of s.files) {
      if (/[*?[\]{}]/.test(f)) continue;
      const ref = abs(f, plan.cwd);
      items.push({ key: "file:" + ref, kind: "file", title: f, status: "", made: "wrote", ref, owner: runner.node ?? root, step: s.id, route: "item" });
    }
    if (s.result) {
      items.push({ key: "report:" + s.result, kind: "report", title: "report", status: "", made: "wrote", ref: s.result, owner: runner.node ?? root, step: s.id, route: "item" });
    }
    // Only what is declared (the plan's files, its report, its asks): the
    // files and links a chat names are not listed (Carl 2026-12-22: "TOO
    // MUCH"); the person adds one from the chat (data.ts addArtifact).
    return { step: s, mark: markOf(s), after: afterOf(s), runner, items };
  });
}

/**
 * The ask's children that no step names: each chat in its tree started by
 * another (spawned: a plan owner, or a subproject's session a chat started
 * with dun_subproject; docs/notes/stream-children.md, phase a) that no
 * step's items open. One line each in the ask's panel, opening its chat;
 * without it such a child would be in no list at all. Hosted sub-agents
 * are left to their steps and How it went, as before.
 */
export function childrenOf(root: Node, tree: Node[], steps: StepView[]): Item[] {
  const named = new Set(steps.flatMap((s) => s.items.map((i) => i.node?.id).filter((id): id is string => !!id)));
  return tree
    .filter((n) => n !== root && !!n.row?.spawnedBy && !named.has(n.id))
    .map((n) => ({ key: "child:" + n.id, kind: "owner" as const, title: childTitle(n), status: statusOfNode(n), folder: folderIf(n, root.cwd), node: n, owner: n, step: "", route: "chat" as const }));
}

/**
 * A Started here chat's words: its folder's name first, the name its ask's
 * chat calls it by ("I started fix-login"), then its own title: "fix-login:
 * Fix the login bug in api". A title that is its folder's name, or leads
 * with it, is said once.
 */
function childTitle(n: Node): string {
  const name = folderName(n.cwd);
  const t = (n.row?.title ?? "").trim();
  if (!name) return t;
  if (!t || t === name || t.startsWith(name)) return t || name;
  return name + ": " + t;
}

/** The words for a wait's path: each node by its folder where it works in another than its parent's, else its title ("fix-signup › add-tests"), as the host's signal says it. */
export function waitWords(root: Node, path: Node[]): string {
  let cwd = root.cwd;
  return path
    .map((n) => {
      const name = n.cwd && n.cwd !== cwd ? folderName(n.cwd) : n.row?.title || n.id;
      cwd = n.cwd;
      return name;
    })
    .join(" › ");
}

/** A Started here chat's short name: its folder's (the Open button's label). */
export const childName = (it: Pick<Item, "node" | "title">) => (it.node ? folderName(it.node.cwd) : "") || it.title;

const ORDER: Record<AskState, number> = { needs: 0, working: 1, planning: 2, done: 3 };

/** Needs you first, then working, planning, done; the newest first in each. */
export function sortAsks(as: Ask[]): Ask[] {
  return [...as].sort((a, b) => ORDER[a.state] - ORDER[b.state] || b.updated - a.updated);
}

/** An ask's group in the list: planning is listed with working. */
export const groupOf = (a: Pick<Ask, "state">): "needs" | "working" | "done" => (a.state === "planning" ? "working" : a.state);

export const GROUPS = [
  { id: "needs", label: "Needs you" },
  { id: "working", label: "Working" },
  { id: "done", label: "Done" },
] as const;

/** A context's counts for the rail. */
export function countsOf(as: Ask[], c: Context): { needs: number; working: number } {
  const mine = as.filter((a) => sameContext(a.context, c));
  return { needs: mine.filter((a) => a.state === "needs").length, working: mine.filter((a) => groupOf(a) === "working").length };
}

export const sameContext = (a: Context | undefined, c: Context) => (a ? a.host === c.host && a.path === c.path : c.path === "");

/** The contexts as the rail lists them: the projects, then "Other folders" when an ask is in none. */
export function railOf(cs: Context[], as: Ask[], host: string): Context[] {
  const out = [...cs];
  if (as.some((a) => !a.context)) out.push({ host, path: "", title: "Other folders" });
  return out;
}

/** "2 need you", "1 needs you". */
export const needsText = (n: number) => (n === 1 ? "1 needs you" : `${n} need you`);

/** The step an item came from, for its reverse link: "from <ask> · step N" ("from <ask>" for the ask's own). */
export const fromText = (a: Pick<Ask, "title">, it: Pick<Item, "step">) => `from ${a.title}${it.step ? " · step " + it.step : ""}`;

/** The item an ask opens on: the first need's, else the step doing, else nothing. */
export function focusOf(a: Ask): string | undefined {
  const n = a.needs[0];
  if (n?.kind === "ask") return "ask:" + n.ask.id;
  if (n?.kind === "step") return "step:" + n.step.id;
  if (n?.kind === "yours") return "yours:" + n.it.id;
  return undefined;
}

/** How it went: its tool calls (when its chat is loaded) and its sub-agents. */
export function howText(tools: number | undefined, a: Pick<Ask, "tree">): string {
  const subs = a.tree.length - 1;
  return ["How it went", tools ? plural(tools, "action") : "", subs ? plural(subs, "helper") : ""].filter(Boolean).join(" · "); // plain words (round 1: "tool call", "sub-agent" were jargon)
}

/** An ask's artifacts, one line each in its panel: what waits for review (a proposal's, an ask's with artifacts), the plan's files and reports, then what the person added; each once. */
export function artifactsOf(a: Pick<Ask, "needs" | "steps" | "items" | "root">): Item[] {
  const out: Item[] = [];
  const seen = new Set<string>();
  const add = (it: Item) => {
    const k = it.ref ? "ref:" + it.ref : it.key;
    if (seen.has(k)) return;
    seen.add(k);
    out.push(it);
  };
  for (const n of a.needs)
    if (n.kind === "ask" && (isProposal(n.ask) || (n.ask.artifacts?.length ?? 0) > 0)) add({ key: "ask:" + n.ask.id, kind: "ask", title: n.ask.question || n.ask.stepTitle, status: "waiting", ask: n.ask, owner: a.root, step: n.ask.step ?? "", route: "own" });
  for (const s of a.steps) for (const it of s.items) if (it.kind === "file" || it.kind === "report" || (it.kind === "ask" && it.ask && (isProposal(it.ask) || (it.ask.artifacts?.length ?? 0) > 0))) add(it);
  for (const it of a.items) add(it);
  return out;
}

/** An item the person added to an ask's artifacts: a file (absolute) or a link. */
export function addedItem(root: Node, ref: string): Item {
  const url = /^[a-z][a-z0-9+.-]*:\/\//i.test(ref);
  return { key: "ref:" + ref, kind: url ? "url" : "file", title: url ? ref : shortPath(ref, root.cwd), status: "", made: "refers to", ref, owner: root, step: "", route: "item" };
}
