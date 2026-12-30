// A sub-agent's light card in its parent's chat (docs/asks.md "Where an
// ask renders", increment d): one per chat the parent started, from the
// host's model (the ask's tree), its state the side bar's (nav/asktree.ts
// chatState, nav/tree.ts AgentState and agentWord). Its asks are never
// copied up: they are in its own chat, which the card opens. Pure.

import { subOf } from "../address";
import { folderName } from "../hosts";
import type { Ask, Node } from "../asks/model";
import { chatState } from "../nav/asktree";
import { agentWord, threeWords, type AgentState } from "../nav/tree";
import { stepWorker } from "./plans";

export interface SubCard {
  /** Its line's key among the chat's lines. */
  key: string;
  /** As waitqueue.ts whoIn says it: "sub 2", or "spawned <folder>". */
  who: string;
  /** "Sub-agent 2: Write the tests", "site: Mock up the page". */
  text: string;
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
      const title = threeWords(c.row?.title ?? "");
      return { key: "sub:" + c.id, who, text: title ? `${name}: ${title}` : name, state: st.state!, word: agentWord(st), node: c };
    });
}
