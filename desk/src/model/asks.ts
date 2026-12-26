// The Asks view's asks from the hosts' models (docs/model.md "The desk's
// store"): the shapes the view draws today (model.ts Ask, Node, PlanAsk),
// mapped from the records, nothing derived. An ask is a chat record with an
// AskView; its state, signal, need and needs are the host's; its tree is
// the AskView's. Mapped, not decided: a plan step's items (asks/model.ts
// stepsOf) are laid out from the records here, pure layout (who runs the
// step, what it made, its asks), until phase 1 draws tasks and artifacts
// themselves.

import { folderName } from "../hosts";
import type { Logged } from "../recent";
import { answerAsk, toAsk, toPlan, withdrawAsk, type Plan, type PlanAsk, type PlanSession, type PlanStep } from "../plans/plans";
import { toYourAsk } from "../yourasks/yourasks";
import { askKeyOf, childrenOf, contextOf, sortAsks, stepsOf, type Ask, type AskState, type Context, type Item, type Need, type Node } from "../asks/model";
import type { HostModel, Rec } from "./store";

const STATES: AskState[] = ["needs", "working", "planning", "done"];

/** A chat record's body (proto.Chat). */
interface ChatBody {
  title?: string;
  words?: string;
  last?: string;
  cwd: string;
  agent?: string;
  open_id?: string;
  parent?: { id: string };
  spawned?: boolean;
  plan?: string;
  light: { run: string; subs?: string; outcome?: string };
  ask?: { state: string; signal?: string; need?: string; needs?: string[]; tree: string[]; waits?: string[] };
  updated?: string;
  archived?: { reason?: string; note?: string; at?: string };
}

const camelStep = (s: any) => ({
  id: s.id,
  title: s.title,
  status: s.status,
  blockedBy: s.blocked_by,
  readyWhen: s.ready_when,
  reason: s.reason,
  needs: s.needs,
  owner: s.owner,
  ask: s.ask,
  doneWhen: s.done_when,
  body: s.body,
  files: s.files,
  result: s.result,
  xneeds: (s.xneeds ?? []).map((x: any) => ({ plan: x.plan, step: x.step, title: x.title, stepTitle: x.step_title, state: x.state })),
  started: s.started,
  boxAt: s.box_at,
});

/** How the desk opens chat id: its agent and its session id on the gateway. */
function openOf(recs: Map<string, Rec>, id: string, fallbackCwd = ""): PlanSession {
  const c = recs.get(id)?.body as ChatBody | undefined;
  const s: PlanSession = { agent: c?.agent ?? "", sessionId: c?.open_id || id, cwd: c?.cwd ?? fallbackCwd };
  if (c?.title) s.name = c.title;
  return s;
}

/** A plan artifact's source (proto.OpenPlan) as the desk's Plan. */
function planOf(host: string, recs: Map<string, Rec>, r: Rec | undefined): Plan | undefined {
  const b = r?.body;
  const p = b?.source;
  if (!p) return undefined;
  const open = openOf(recs, b.chat, p.workspace);
  return toPlan(host, {
    ...open,
    session: p.session,
    goal: p.goal,
    closed: p.closed,
    total: p.total,
    asks: p.asks,
    spawnedBy: p.spawned_by,
    queued: p.queued,
    paused: p.paused,
    waitingOn: p.waiting_on,
    finished: b.finished === true,
    steps: (p.steps ?? []).map(camelStep),
    tracked: (p.tracked ?? []).map((t: any) => ({ ...t, workerSession: t.worker ? openOf(recs, t.worker) : undefined })),
  });
}

/** A question record as the desk's PlanAsk: its step ask, or its live request's row. */
function askOf(host: string, recs: Map<string, Rec>, r: Rec | undefined): PlanAsk | undefined {
  const q = r?.body;
  if (!q) return undefined;
  if (q.live_row) return toAsk(host, q.live_row);
  const a = q.ask;
  if (!a) return undefined;
  const open = openOf(recs, a.session);
  return toAsk(host, {
    ...open,
    id: a.id,
    session: a.session,
    step: a.step,
    stepTitle: a.step_title,
    goal: a.goal,
    kind: a.kind,
    question: a.question,
    options: a.options,
    recommend: a.recommend,
    doc: a.doc,
    docText: a.doc_text,
    docFormat: a.doc_format,
    picks: a.picks,
    at: a.at,
    why: a.why,
    budget: a.budget,
    decides: a.decides,
    decidesWhy: a.decides_why,
    inReplyTo: a.in_reply_to,
    brief: a.brief,
    owner: a.owner ? { session: a.owner.session, plan: a.owner.plan, step: a.owner.step, parent: a.owner.parent, parentStep: a.owner.parent_step } : undefined,
    version: a.version,
    edits: a.edits,
    status: a.status,
    account: a.account,
    use: a.use,
    artifacts: (a.artifacts ?? []).map((x: any, i: number) => ({ ...x, label: x.name || x.link || "text " + (i + 1) })),
  });
}

/** A record pending or failed on its host (proto.Record.State) as the ask's mark: what was asked; failed, why, and a Retry that asks the host again. */
function pendOf(host: string, r: Rec): Ask["pending"] {
  if (r.state !== "pending" && r.state !== "failed") return undefined;
  const p = r.pending ?? { kind: "" };
  const what = p.what || p.kind || "change";
  if (r.state === "pending") return { what };
  const op = p.op;
  const retry =
    op && p.kind === "answer" ? () => void answerAsk(host, op).catch(() => {}) : op && p.kind === "withdraw" ? () => void withdrawAsk(host, op.id, op.reason ?? "").catch(() => {}) : undefined;
  return { what, error: p.error || "not done", retry };
}

/** A chat record as the row the view reads (recent.ts Logged). */
function rowOf(host: string, id: string, c: ChatBody): Logged {
  const l: Logged = { host, agent: c.agent ?? "", sessionId: c.open_id || id, cwd: c.cwd, updated: c.updated ?? "", size: 1, live: true };
  if (c.open_id) l.agentSessionId = id;
  if (c.title) l.title = c.title;
  if (c.words) l.prompt = c.words;
  if (c.last) l.last = c.last;
  if (c.light.run === "working" || c.light.run === "asking") l.state = "busy";
  if (c.parent && !c.spawned) l.parent = c.parent.id;
  if (c.parent && c.spawned) l.spawnedBy = c.parent.id;
  if (c.archived) l.archived = { reason: c.archived.reason ?? "", at: c.archived.at ?? "", ...(c.archived.note ? { note: c.archived.note } : {}) };
  return l;
}

/** Every ask of the hosts' models, as the view draws them, sorted as the view lists them. */
export function asksFromModels(contexts: Context[], models: Record<string, HostModel>): Ask[] {
  const out: Ask[] = [];
  for (const [host, m] of Object.entries(models)) {
    const recs = m.recs;
    const nodes = new Map<string, Node>();
    const nodeOf = (id: string): Node | undefined => {
      let n = nodes.get(id);
      if (n) return n;
      const r = recs.get(id);
      if (r?.type !== "chat") return undefined;
      const c = r.body as ChatBody;
      n = { host, id, open: openOf(recs, id), cwd: c.cwd, row: rowOf(host, id, c) };
      if (c.parent) n.parent = c.parent.id;
      if (c.plan) n.plan = planOf(host, recs, recs.get(c.plan));
      nodes.set(id, n);
      return n;
    };
    const asksAll: PlanAsk[] = [];
    for (const r of recs.values()) if (r.type === "artifact" && r.kind === "question") {
      const a = askOf(host, recs, r);
      if (a) asksAll.push(a);
    }
    for (const r of recs.values()) {
      if (r.type !== "chat" || !(r.body as ChatBody)?.ask) continue;
      const c = r.body as ChatBody;
      const v = c.ask!;
      const root = nodeOf(r.id)!;
      // A record from another build may lack a field: what is missing is drawn as none, never a throw (principle 12, "Two layers").
      const tree = (Array.isArray(v.tree) ? v.tree : []).map(nodeOf).filter((n): n is Node => !!n);
      if (tree[0] !== root) tree.unshift(root);
      const needs: Need[] = [];
      let pending = pendOf(host, r);
      for (const id of Array.isArray(v.needs) ? v.needs : []) {
        const x = recs.get(id);
        if (!x) continue; // in a later change: the state is the host's all the same
        pending ??= pendOf(host, x);
        if (x.type === "artifact" && x.kind === "question") {
          const a = askOf(host, recs, x);
          if (a) needs.push({ kind: "ask", ask: a });
        } else if (x.type === "task") {
          const t = x.body;
          const n = typeof t?.plan === "string" ? nodeOf(t.plan.replace(/^plan:/, "")) : undefined;
          const step = n?.plan?.steps.find((s: PlanStep) => s.id === t.step);
          if (n && step) needs.push({ kind: "step", node: n, step });
        } else if (x.type === "artifact" && x.kind === "request") {
          const y = toYourAsk(host, x.body?.source);
          if (y) needs.push({ kind: "yours", it: y });
        }
      }
      const ids = new Set(tree.flatMap((n) => [n.id, n.open.sessionId]));
      const mine = asksAll.filter((a) => ids.has(a.session) || ids.has(a.sessionId));
      const steps = stepsOf(root, tree, mine, nodeOf);
      const onStep = new Set(steps.flatMap((s) => s.items.map((i) => i.key)));
      const items: Item[] = [];
      for (const a of mine) if (a.status && !onStep.has("ask:" + a.id)) items.push({ key: "ask:" + a.id, kind: "ask", title: a.question || a.stepTitle, status: "", ask: a, owner: root, step: a.step, route: "own" });
      // Loading: drawn in its shape, never as done.
      const loading = r.state === "loading";
      const state: AskState = STATES.includes(v.state as AskState) ? (v.state as AskState) : "done";
      out.push({
        key: askKeyOf(host, r.id),
        host,
        root,
        context: contextOf(contexts, host, root.cwd),
        tree,
        state: loading && state === "done" ? "working" : state,
        title: c.title || root.cwd,
        words: c.words ?? "",
        signal: loading ? "loading…" : v.signal ?? "",
        need: v.need ?? "",
        needs,
        steps,
        items,
        children: childrenOf(root, tree, steps),
        waits: (Array.isArray(v.waits) ? v.waits : []).map((id) => tree.find((n) => n.id === id)).filter((n): n is Node => !!n),
        linkedFrom: [],
        updated: Date.parse(c.updated ?? "") || 0,
        ...(pending ? { pending } : {}),
        ...(loading ? { loading } : {}),
      });
    }
  }
  // The reverse links (a step that needs another plan's step shows on that plan's ask): drawn from the tasks' xneeds, as the view did.
  const askOfNode = new Map<string, Ask>();
  for (const a of out) for (const n of a.tree) askOfNode.set(a.host + "\n" + n.id, a);
  for (const a of out)
    for (const s of a.steps)
      for (const x of s.step.xneeds ?? []) {
        const b = askOfNode.get(a.host + "\n" + x.plan);
        if (b && b !== a && !b.linkedFrom.some((l) => l.ask === a.key && l.step === s.step.id)) b.linkedFrom.push({ ask: a.key, title: a.title, step: s.step.id });
      }
  return sortAsks(out);
}

/**
 * A new ask whose first message is sent and that no host lists yet (a row
 * of the desk's own, data.ts pendingRows), as the view draws it until its
 * chat is in the model: one chat, its turn under way, titled by its first
 * words, at the time it was started.
 */
export function freshAskOf(contexts: Context[], l: Logged): Ask {
  const root: Node = { host: l.host, id: l.sessionId, open: { agent: l.agent, sessionId: l.sessionId, cwd: l.cwd }, cwd: l.cwd, row: l };
  const words = (l.prompt ?? "").trim();
  return {
    key: askKeyOf(l.host, l.sessionId),
    host: l.host,
    root,
    context: contextOf(contexts, l.host, l.cwd),
    tree: [root],
    state: "planning",
    title: words.split(/\s+/).slice(0, 8).join(" ") || folderName(l.cwd),
    words,
    signal: "Planning",
    need: "",
    needs: [],
    steps: [],
    items: [],
    linkedFrom: [],
    updated: Date.parse(l.updated) || 0,
  };
}
