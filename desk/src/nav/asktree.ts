// An ask's tree under its row (docs/product.md principle 12; docs/notes/
// desk-asks.md phase c): the ask's tree from the host's model (model/asks.ts
// asksFromModels: its AskView's nodes, their plans), drawn by TreeRows.tsx
// as today's tree is. Under a node: its plan's steps, each with the
// owner that runs it (a step run in another folder named by that folder,
// opening its owner's chat), the owner's own steps under the step; then
// the chats it started that no step names (its streams, named by their
// folder, and its sub-agents), each with its own signal and its own tree,
// at any depth. A step's signal is its status; a chat's is its state
// (chatState: one of tree.ts AgentState, from its own ask, its light, the
// parent's step it works and its parent), its word at the row's right. A
// child that reported, or whose step ended it, has the light outcome done
// (proto.ModelSession.Done). Each item's at
// is its last update as far as the desk knows (its record's, its runner's,
// else its start): TreeRows.tsx orders a fold by it. Pure, so it is
// tested; SideNav calls it through askSafe, and with nothing here (an old
// host, a throw) the row has today's tree from /plans.

import { folderName } from "../hosts";
import type { Activity } from "../recent";
import { stepsOf, type Ask, type Node, type StepView } from "../asks/model";
import { closedLine } from "../plans/ProposalEdits";
import { stepWorker } from "../plans/plans";
import { reportLead } from "../plans/reportlead";
import { distinctTitles, threeWords, type TreeItem } from "./tree";

const markOf: Record<Ask["state"], Activity> = { needs: "waiting", working: "working", planning: "plan-working", done: "done" };

/** A chat's signal: its own ask's state when it is one, else its record's light. */
export function nodeActivity(n: Node, own: Ask | undefined): Activity {
  if (own) return markOf[own.state];
  const run = n.light?.run;
  if (run === "working") return "working";
  if (run === "asking" || n.light?.outcome === "blocked-you") return "waiting";
  if (n.light?.outcome === "done") return "done";
  if (run === "stopped" || n.light?.outcome === "failed") return "stopped";
  if (n.row?.state === "busy") return "working";
  return "your-turn";
}

/** A session's name in a word or three: its folder's when it runs in another than parentCwd, else its title. */
const nameOf = (n: Node, parentCwd: string) => (n.cwd && n.cwd !== parentCwd ? folderName(n.cwd) : threeWords(n.row?.title ?? "") || "a sub-agent");

/**
 * A sub-agent row's state (tree.ts AgentState), from its own ask, its
 * record's light, its step in its parent's plan (stepOf: the step it works,
 * if one names it) and its parent, in this order: waiting on you, working,
 * waiting on a session, done, dropped, stopped; its turn over with its
 * step open, waiting on its parent; else idle ("finished its turn").
 */
export function chatState(c: Node, own: Ask | undefined, parent: Node | undefined, stepOf?: StepView["step"]): Pick<TreeItem, "state" | "on" | "why"> {
  const l = c.light;
  if (own?.state === "needs" || l?.run === "asking" || l?.outcome === "blocked-you") return { state: "waiting" };
  const runs = l?.run === "working" || (!l && c.row?.state === "busy");
  const waitsOn = own?.waits?.[own.waits.length - 1];
  if (waitsOn && !runs) return { state: "waiting-on", on: nameOf(waitsOn, c.cwd) };
  if (runs || own?.state === "working" || own?.state === "planning") return { state: "working" };
  if (stepOf?.status === "dropped") return { state: "dropped", why: "its step was dropped" + (stepOf.reason ? ": " + stepOf.reason : "") };
  if (l?.outcome === "done" || stepOf?.status === "done" || own?.state === "done") return { state: "done" };
  if (c.row?.archived) return { state: "dropped", why: "closed" + (c.row.archived.reason ? ": " + c.row.archived.reason : "") };
  if (parent && (parent.light?.outcome === "done" || parent.row?.archived)) return { state: "dropped", why: "its parent finished before it did" };
  if (l?.run === "stopped" || l?.outcome === "failed") return { state: "stopped", why: c.row?.last ? "its last words: " + c.row.last : "its last turn ended short" };
  // Its turn ended with no report that closed anything (Carl's beta,
  // 2026-12-30: 28 rows "idle"): its step still open, its parent owes the
  // next move (check it, close the step); else it finished its turn.
  if (parent && stepOf && stepOf.status !== "todo") return { state: "waiting-on", on: parent.cwd && parent.cwd !== c.cwd ? folderName(parent.cwd) : threeWords(parent.row?.title ?? "") || "its parent", why: "its turn ended; its step " + stepOf.id + " is " + stepOf.status + ", its parent's to check and close" };
  return { state: "idle" };
}

/** An RFC 3339 time in ms; 0 for none or a bad one. */
const timeOf = (t: string | undefined) => (t && Date.parse(t)) || 0;

/** A chat's signal in a word, as its tree row and the title bar say it. */
export const activityWords: Record<Activity, string> = {
  waiting: "needs you",
  working: "working",
  "plan-working": "working",
  scheduled: "scheduled",
  done: "done",
  "your-turn": "idle",
  stopped: "stopped",
};

/** A step's words beyond its title and status: how a dropped one ended, why, what it wrote. */
function aboutStep(s: StepView): string[] {
  const out: string[] = [];
  const closed = s.mark === "dropped" ? s.items.find((i) => i.kind === "ask" && i.ask?.status)?.ask : undefined;
  if (closed) out.push(closedLine(closed)); // "Withdrawn by its discussion: drop this"
  if (s.step.reason && !out.some((w) => w.includes(s.step.reason!))) out.push(s.step.reason);
  const wrote = s.items.filter((i) => i.made === "wrote" && i.kind === "file").map((i) => i.title);
  if (wrote.length) out.push("wrote " + wrote.join(", "));
  if (s.step.summary || s.step.check) out.push(reportLead(s.step)); // "Done: <summary>. Check `<cmd>` passed."
  else if (s.items.some((i) => i.kind === "report")) out.push("wrote its report");
  return out;
}

/**
 * Ask a's tree, as the side bar draws it under its row; asks: every ask by
 * host and chat id (askrows.ts asksByChat), for a started chat that is an
 * ask of its own. Empty when the ask has no steps and started nothing.
 */
export function askTree(a: Ask, asks: ReadonlyMap<string, Ask> = new Map()): TreeItem[] {
  const byId = new Map(a.tree.map((n) => [n.id, n]));
  const seen = new Set<string>();
  const host = a.host;

  const under = (n: Node): TreeItem[] => {
    seen.add(n.id);
    const steps = n === a.root ? a.steps : stepsOf(n, a.tree, [], (id) => byId.get(id));
    const out: TreeItem[] = [];
    const named = new Set<string>();
    for (const s of steps) {
      const st = s.step;
      const it: TreeItem = { key: "ask:" + n.id + "#" + st.id, kind: "step", host, title: threeWords(st.title), full: st.title, status: st.status, children: [] };
      if (n.plan) {
        it.plan = n.plan.session;
        it.step = st.id;
      }
      if (s.mark === "you") it.move = "you";
      else if (s.mark === "other") it.move = "someone";
      if (st.status === "doing" && st.boxAt) it.box = { started: st.started, boxAt: st.boxAt };
      if (st.critic) it.critic = "critic: " + st.critic;
      const about = aboutStep(s);
      if (about.length) it.about = about;
      // Who runs it: its runner, else the sub-agent named for it (stepsOf finds one by its title).
      const r = s.runner.node ?? s.items.find((i) => (i.kind === "agent" || i.kind === "owner") && i.node)?.node;
      if (r && r.id !== n.id) {
        named.add(r.id);
        it.worker = r.id;
        if (r.cwd && r.cwd !== n.cwd) it.folder = folderName(r.cwd);
        if (!seen.has(r.id)) it.children = under(r);
      } else if (n.plan && !r) {
        // No chat of it in the tree (not listed yet, or gone): its address all the same (plans.ts stepWorker), so its click opens its own tab.
        const w = stepWorker(n.plan, st);
        if (w !== n.plan.session) it.worker = w;
      }
      const at = Math.max(r && r.id !== n.id ? timeOf(r.row?.updated) : 0, timeOf(st.started)); // its own session's update is every step's: not this one's
      if (at > 0) it.at = at;
      out.push(it);
    }
    for (const c of a.tree) if (c.parent === n.id && !named.has(c.id) && !seen.has(c.id)) out.push(chatItem(c, n));
    return distinctTitles(out);
  };

  const chatItem = (c: Node, parent: Node): TreeItem => {
    const own = asks.get(host + "\n" + c.id);
    const activity = nodeActivity(c, own);
    const stepOf = parent.plan?.steps?.find((st) => stepWorker(parent.plan!, st) === c.id);
    const st = chatState(c, own, parent, stepOf);
    const folder = c.cwd && c.cwd !== parent.cwd ? folderName(c.cwd) : "";
    let t = (c.row?.title ?? "").trim();
    if (folder && t.startsWith(folder)) t = t.slice(folder.length).replace(/^[\s:·-]+/, "");
    const it: TreeItem = {
      key: "ask:node:" + c.id,
      kind: "agent",
      host,
      title: threeWords(t),
      full: [folder, t].filter(Boolean).join(": ") || folderName(c.cwd) || "session",
      worker: c.id,
      activity,
      ...st,
      children: [],
    };
    if (folder) it.folder = folder;
    const at = timeOf(c.row?.updated);
    if (at > 0) it.at = at;
    it.children = under(c);
    return it;
  };

  return under(a.root);
}
