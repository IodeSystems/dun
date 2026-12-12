// Closing an empty session (Carl 2026-12-11: "When we close AN EMPTY
// session, it should go away - if we enter text in it, it should stay,
// but if has NO text, and NO history, it should be auto deleted";
// docs/dun-acp.md "Closing an empty session").
//
// When the last window showing a session closes (its tab, a pop-out's ×,
// on the phone too: store.closeWin, phone/actions.ts closeOnPhone), the
// desk asks this rule. Empty, it asks the session's gateway
// (_dunacp/session/close_empty), which checks what it knows, that no other
// desk has it, and asks the agent (dun: dund decides, under the lock a
// prompt takes): deleted or closed, the session leaves the desk's lists.
// Not empty, or refused anywhere, it stays as before. A reload or a crash
// closes no window, so it deletes nothing.

import type { Session } from "./session";

export interface View {
  /** Unsent text or an attachment in its message box, in any window of this browser (drafts.ts). */
  draft: boolean;
  /** Another window on this desk (a tab, a pop-out) still shows it. */
  otherWindow: boolean;
}

/** Why session s is not empty as the desk sees it; "" when it is. */
export function notEmpty(s: Session, v: View): string {
  if (s.ended) return "it ended";
  if (v.otherWindow) return "another window shows it";
  if (v.draft) return "it has a draft";
  if (s.working || s.stopping) return "a turn is running";
  if (s.ask) return "a question is open";
  if (s.queued.length > 0) return "messages wait to be sent";
  // A message sent from here or another client, or replayed by
  // session/load (a session resumed with history).
  if (s.items.some((i) => i.kind === "user" || i.kind === "tool" || i.kind === "form")) return "it has messages";
  if (Object.keys(s.tools).length > 0) return "it ran tools";
  if (!s.connected) return "its host is not reachable";
  return "";
}

/** The gateway's answer to _dunacp/session/close_empty (internal/acpgw/closeempty.go). */
export interface CloseAnswer {
  closed: boolean;
  deleted?: boolean;
  removed?: string[];
  elsewhere?: boolean;
  kept?: string;
}

/** Whether the desk lets the session go after the gateway's answer: closed, or another desk has it. */
export function letGo(a: CloseAnswer | null | undefined): boolean {
  return !!a && (a.closed || !!a.elsewhere);
}

/** The line the desk logs (and says) for a closed empty session. */
export function closedLine(id: string, a: CloseAnswer): string {
  if (!a.closed) return `closed the window of empty session ${id}; another desk still has it`;
  if (a.deleted) return `closed empty session ${id}; removed${a.removed?.length ? " " + a.removed.join(", ") : ""}`;
  return `closed empty session ${id}; its agent keeps its own files`;
}
