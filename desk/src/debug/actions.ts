// The debug panel's actions by id, for whatever binds keys or lists
// commands: Ctrl K's rows, the side bar's foot, and window mode's `d`
// (keys.ts). A keymap change binds an id here and moves nothing else.

import * as store from "../store";
import { openBug } from "./BugDialog";

export const actions = {
  /** Opens the debug panel's window, or closes it. */
  "debug.toggle": () => store.toggleDebug(),
  /** Opens the debug panel (Ctrl K's row: it never closes it). */
  "debug.open": () => store.toggleDebug(true),
  /** Opens "Report a bug". */
  "debug.report": () => openBug(),
} as const;

export type ActionId = keyof typeof actions;

export function runAction(id: ActionId) {
  actions[id]();
}
