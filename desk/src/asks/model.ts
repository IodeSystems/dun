// The asks' shapes (docs/asks.md "The Asks view", a view since removed:
// docs/notes/desk-asks.md phase g): contexts (the gateway's Projects,
// flat), and in each the asks started there; the desk's ask layer reads
// them (nav/askrows.ts). An ask is
// one root chat and its agent chain, whatever folder each runs in. Which
// chats are asks, their trees, states, signals and needs are the host's
// (internal/hostmodel Derive; model/asks.ts maps its records here): the
// desk derives none of it. What is left here is layout of those records:
// each plan step's runner and the items under it, spawned, linked or
// delivered, each with how it is discussed (stepsOf), and their order.
// Pure, so it is tested.

import { folderName } from "../hosts";
import type { Logged } from "../recent";
import { markOf, titledFor, type Mark, type Plan, type PlanAsk, type PlanSession, type PlanStep } from "../plans/plans";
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
  /** Its chat record's light (proto.Light), the host's: run working, asking, idle or stopped; its outcome once ended. */
  light?: { run: string; outcome?: string };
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

/** What a session's messages hold: its agent's words and the files its tools wrote (a discussion's new version of its file). */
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

/** A path as an absolute one: a relative one against dir. */
export function abs(p: string, dir: string): string {
  if (p.startsWith("/")) return p;
  if (p.startsWith("~")) return p;
  const d = dir.replace(/\/+$/, "");
  return d ? `${d}/${p.replace(/^\.\//, "")}` : p;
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
      if (n.parent === root.id && titledFor(s, n.row?.title) && !items.some((i) => i.node === n)) items.push({ key: "agent:" + n.id, kind: "agent", title: s.title, status: statusOfNode(n), folder: folderIf(n, root.cwd), node: n, owner: n, step: s.id, route: "chat" });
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

const ORDER: Record<AskState, number> = { needs: 0, working: 1, planning: 2, done: 3 };

/** Needs you first, then working, planning, done; the newest first in each. */
export function sortAsks(as: Ask[]): Ask[] {
  return [...as].sort((a, b) => ORDER[a.state] - ORDER[b.state] || b.updated - a.updated);
}

/** "2 need you", "1 needs you". */
export const needsText = (n: number) => (n === 1 ? "1 needs you" : `${n} need you`);
