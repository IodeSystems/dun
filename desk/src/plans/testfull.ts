// For tests: the asks open in full, "host\nid" each: a Full Ask View (a
// resource tab beside the chat that asked, docs/asks.md increment b) or
// the one column in the item pane (a chat the desk does not hold).
import type { State } from "../store";

export const fullAsks = (st: Pick<State, "wins">): string[] =>
  Object.values(st.wins).flatMap((w: any) => (w.kind === "artifact" && w.ask ? [w.host + "\n" + w.ask] : w.kind === "plans" && w.view?.ask ? [w.view.host + "\n" + w.view.ask] : []));
