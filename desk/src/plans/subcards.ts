// A sub-agent's light card in its parent's chat (docs/asks.md "Where an
// ask renders", increment d): one per chat the parent started, from the
// host's model (the ask's tree), its state the side bar's (nav/asktree.ts
// chatState, nav/tree.ts AgentState and agentWord). Its asks are never
// copied up: they are in its own chat, which the card opens. Pure.

import { subOf } from "../address";
import { folderName } from "../hosts";
import type { Ask, Node } from "../asks/model";
import { chatState } from "../nav/asktree";
import { agentWord, type AgentState } from "../nav/tree";
import { stepWorker } from "./plans";

export interface SubCard {
  /** Its line's key among the chat's lines. */
  key: string;
  /** As waitqueue.ts whoIn says it: "sub 2", or "spawned <folder>". */
  who: string;
  /** "Sub-agent 2: Write the tests", "site: Mock up the page": its step's or brief's whole title (the row cuts it by its width). */
  text: string;
  /** Its number among its parent's sub-agents, for their order; Infinity for a session it spawned in a folder. */
  n: number;
  state: AgentState;
  /** Its state in the side bar's words: "working", "waiting on you", "waiting on fix-login". */
  word: string;
  node: Node;
}

/** The cards of chat id (a gateway session id, or dund's) on host, from its hosts' asks (nav/askrows.ts asksByChat). */
export function subCards(asks: ReadonlyMap<string, Ask>, host: string, id: string): SubCard[] {
  let tree: Node[] = [];
  let me: Node | undefined;
  for (const a of new Set(asks.values())) {
    if (a.host !== host) continue;
    me = a.tree.find((n) => n.id === id || n.open.sessionId === id) ?? (a.root.id === id || a.root.open.sessionId === id ? a.root : undefined);
    if (me) {
      tree = a.tree;
      break;
    }
  }
  if (!me) return [];
  const parent = me;
  return tree
    .filter((c) => c.parent === parent.id)
    .map((c) => {
      const stepOf = parent.plan?.steps?.find((st) => stepWorker(parent.plan!, st) === c.id);
      const st = chatState(c, asks.get(host + "\n" + c.id), parent, stepOf);
      const sub = subOf(c.id);
      const folder = c.cwd && c.cwd !== parent.cwd ? folderName(c.cwd) : "";
      const who = sub && sub.parent === parent.id ? "sub " + sub.sub : "spawned " + (folder || c.id);
      const name = sub ? "Sub-agent " + sub.sub : folder || "A session";
      const title = (stepOf?.title || c.row?.title || "").trim();
      return { key: "sub:" + c.id, who, text: title ? `${name}: ${title}` : name, n: sub && sub.parent === parent.id ? sub.sub : Infinity, state: st.state!, word: agentWord(st), node: c };
    })
    .sort((x, y) => x.n - y.n || x.key.localeCompare(y.key));
}

/** Open work, a row of its own: working, or waiting on you. The rest fold into the count line (subsCount). */
export const subOpen = (c: Pick<SubCard, "state">) => c.state === "working" || c.state === "waiting";

const wordOrder = ["waiting on you", "working", "waiting on", "done", "dropped", "stopped", "finished its turn"];
const rank = (w: string) => {
  const i = wordOrder.findIndex((o) => w === o || (o === "waiting on" && w.startsWith("waiting on ")));
  return i < 0 ? wordOrder.length : i;
};

/** The count line's words: "28 sub-agents: 1 waiting on you, 25 done, 2 working", each state once, open work first. */
export function subsCount(cs: Pick<SubCard, "word">[]): string {
  const by = new Map<string, number>();
  for (const c of cs) by.set(c.word, (by.get(c.word) ?? 0) + 1);
  const parts = [...by].sort((a, b) => rank(a[0]) - rank(b[0]) || a[0].localeCompare(b[0])).map(([w, n]) => `${n} ${w}`);
  return `${cs.length} sub-agent${cs.length === 1 ? "" : "s"}: ${parts.join(", ")}`;
}
