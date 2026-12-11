// Where a form in a message sends its answer, and what was said after it.
// The session's log provides it (tiles/SessionTile.tsx); a message drawn
// without one (a test, a preview) shows its forms and sends nothing.

import { createContext } from "react";
import type { Queued } from "../queue";
import type { Item } from "../session";

export interface FormHost {
  /** The session's key: where a widget's sent answer is recorded. */
  skey: string;
  /** The agent's name, for "Send to …". */
  agent: string;
  /** Sends text as the person's next prompt: at once, or queued while a turn runs. None once the session ended. */
  send?: (text: string) => void;
  /**
   * What the person said after the message at `at`, oldest first: the
   * messages in the log, then those queued. `until` stops the list at a
   * later agent message holding that text (the same form asked again).
   */
  after: (at: number, until?: string) => string[];
}

export const FormHostContext = createContext<FormHost | null>(null);

/** The message's place in the session's log, set by the row that draws it. */
export const ItemAt = createContext<number>(-1);

/**
 * What the person said after item `at`: their messages in the log, then
 * those queued. A later agent message that asks a form again (an ```ask or
 * ```quiz fence holding `until`) ends the list: what follows answers that one.
 */
export function saidAfter(items: readonly Item[], queued: readonly Queued[], at: number, until?: string): string[] {
  const out: string[] = [];
  for (let i = at + 1; i < items.length; i++) {
    const it = items[i];
    if (it.kind === "user") out.push(it.text);
    else if (until && it.kind === "agent" && /(`{3,}|~{3,})\s*(ask|quiz)\b/.test(it.text) && it.text.includes(until)) return out;
  }
  for (const q of queued) out.push(q.text);
  return out;
}
