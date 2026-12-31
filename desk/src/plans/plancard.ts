// The plan card's rows (docs/asks.md "The plan is one card in the chat";
// docs/graphs/plan-card.yaml increment 2): a chat's plan as one row per
// node, its title, its state word, its worker, folded under it. From the
// host's model (the chat's node's plan, each worker's state by
// nav/asktree.ts chatState) when it has the chat, else from the session's
// plan entries (ACP plan, dun's _meta.dun), so the card works with the ask
// layer absent. A sub-agent is never a row: it is its node's worker. Pure.

import { subOf } from "../address";
import { folderName } from "../hosts";
import type { Ask, Node } from "../asks/model";
import { chatState } from "../nav/asktree";
import { agentWord, threeWords } from "../nav/tree";
import type { PlanEntry } from "../session";
import { planAgent, planWaitStep } from "../tiles/composer";
import type { ChatAskLine } from "./ChatAsks";
import { stepWorker } from "./plans";

/** A node's state: what its word says. */
export type NodeState = "you" | "working" | "on" | "blocked" | "todo" | "done" | "dropped";

export interface PlanRow {
  key: string;
  title: string;
  state: NodeState;
  /** Its state in words, at the row's right: "working", "waiting on you", "waiting on fix-login", "blocked", "to do", "done", "dropped". */
  word: string;
  /** Its step id, when known (the model's, or dun's _meta.dun.step). */
  step?: string;
  /** Who works it, when not the chat itself: its name and how to open its chat. */
  worker?: { id: string; name: string; node?: Node };
}

export interface PlanRows {
  /** dund's id of the plan's owner, "" when only the entries are known. */
  plan: string;
  rows: PlanRow[];
}

/** A blocker that is the person (internal/planfile OnPerson). */
const onPerson = (by: string) => ["you", "person", "the person", "user", "the user", "me"].includes(by.toLowerCase());

const closedStates: ReadonlySet<NodeState> = new Set(["done", "dropped"]);
export const isClosed = (r: Pick<PlanRow, "state">) => closedStates.has(r.state);

/** A worker's name: "sub-agent 2", or its folder when it runs in another. */
function workerName(id: string, parent: string, title: string, cwd?: string, parentCwd?: string): string {
  if (cwd && parentCwd && cwd !== parentCwd) return folderName(cwd);
  const sub = subOf(id);
  if (sub && sub.parent === parent) return "sub-agent " + sub.sub;
  return threeWords(title) || id;
}

/** The chat's node in the host's model: the ask whose tree has it (asks: askrows.ts asksByChat). */
export function nodeOfChat(asks: ReadonlyMap<string, Ask>, host: string, id: string): { me: Node; tree: Node[] } | undefined {
  for (const a of new Set(asks.values())) {
    if (a.host !== host) continue;
    const me = a.tree.find((n) => n.id === id || n.open.sessionId === id) ?? (a.root.id === id || a.root.open.sessionId === id ? a.root : undefined);
    if (me) return { me, tree: a.tree };
  }
  return undefined;
}

/** The rows of the plan of node me (the host's model), its workers' states read from their own asks (asks) and lights. Undefined when it has no plan. */
export function rowsOfModel(me: Node, tree: Node[], asks: ReadonlyMap<string, Ask>): PlanRows | undefined {
  const p = me.plan;
  if (!p || p.steps.length === 0) return undefined;
  const rows = p.steps
    .filter((st) => !(st.body ?? "").includes("[fold-ask]")) // the fold's ask node is bookkeeping, not a step (proto.AskTag)
    .map((st): PlanRow => {
      const row: PlanRow = { key: "step:" + st.id, title: st.title, state: "todo", word: "to do", step: st.id };
      const wid = stepWorker(p, st);
      const w = wid !== p.session ? tree.find((n) => n.id === wid) : undefined;
      if (wid !== p.session) row.worker = { id: wid, name: workerName(wid, p.session, w?.row?.title ?? st.title, w?.cwd, me.cwd), ...(w ? { node: w } : {}) };
      if (st.status === "done") return { ...row, state: "done", word: "done" };
      if (st.status === "dropped") return { ...row, state: "dropped", word: "dropped" };
      if (w) {
        const cs = chatState(w, asks.get(me.host + "\n" + w.id), me, st);
        if (cs.state === "waiting") return { ...row, state: "you", word: "waiting on you" };
        if (cs.state === "working") return { ...row, state: "working", word: "working" };
        if (cs.state === "waiting-on") return { ...row, state: "on", word: agentWord(cs) };
      }
      if (st.status === "blocked") {
        const by = (st.blockedBy ?? "").trim();
        if (!by || onPerson(by) || st.ask) return { ...row, state: "you", word: "waiting on you" };
        return { ...row, state: "on", word: "waiting on " + by };
      }
      if (st.status === "doing") return { ...row, state: "working", word: "working" };
      return row;
    });
  return { plan: p.session, rows };
}

/** The rows of a session's plan entries (ACP plan; dun's _meta.dun names a child's session and a step on the person). owner: the session's id. */
export function rowsOfEntries(entries: PlanEntry[], owner: string): PlanRows {
  return {
    plan: "",
    rows: entries.map((e, i): PlanRow => {
      const a = planAgent(e, owner);
      const m = e._meta?.dun;
      const you = planWaitStep(e);
      const title = (a?.title ?? e.content).replace(/^Waiting on you: /, "").replace(/^Blocked(?: on [^:]+)?: /, "");
      const row: PlanRow = { key: "entry:" + i, title, state: "todo", word: "to do", ...(you ? { step: you } : {}) };
      if (a) row.worker = { id: a.id, name: workerName(a.id, owner, a.title) };
      if (e.status === "completed") return { ...row, state: "done", word: "done" };
      if (you) return { ...row, state: "you", word: "waiting on you" };
      if (m?.status === "blocked") {
        const on = m.waitingOn ?? "";
        if (on.startsWith("child ")) return { ...row, state: "working", word: "working" };
        return on ? { ...row, state: "on", word: "waiting on " + on } : { ...row, state: "blocked", word: "blocked" };
      }
      if (e.status === "in_progress") return { ...row, state: "working", word: "working" };
      return row;
    }),
  };
}

/** Whether ask line l belongs under row r of plan rows pr: on its step, handed from it, or asked by its worker. */
export function lineOnRow(l: Pick<ChatAskLine, "on">, r: PlanRow, pr: Pick<PlanRows, "plan">): boolean {
  const on = l.on;
  if (!on) return false;
  if (r.worker && on.asker === r.worker.id) return true;
  if (!r.step) return false;
  if (pr.plan) return (on.plan === pr.plan && on.step === r.step) || (on.from?.plan === pr.plan && on.from.step === r.step);
  return on.step === r.step && !on.from; // the entries: a step id on this chat's own plan
}

/** The card's head: "Plan: 2 of 5", and its open nodes' states in words, "1 waiting on you, 2 working". Dropped nodes are not counted in "of". */
export function planHead(rows: PlanRow[]): { count: string; open: string; closed: string } {
  const live = rows.filter((r) => r.state !== "dropped");
  const done = rows.filter((r) => r.state === "done").length;
  const by = new Map<string, number>();
  const order = (r: PlanRow) => ["you", "working", "on", "blocked", "todo"].indexOf(r.state);
  for (const r of [...rows].filter((r) => !isClosed(r)).sort((a, b) => order(a) - order(b))) {
    const w = r.state === "on" ? "waiting on others" : r.word;
    by.set(w, (by.get(w) ?? 0) + 1);
  }
  const dropped = rows.length - live.length;
  const closed = [done ? `${done} done` : "", dropped ? `${dropped} dropped` : ""].filter(Boolean).join(", ");
  return { count: `Plan: ${done} of ${live.length}`, open: [...by].map(([w, n]) => `${n} ${w}`).join(", "), closed };
}
