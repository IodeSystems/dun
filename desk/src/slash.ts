// The slash-command menu's logic: ACP commands are typed as "/name args"
// at the start of a prompt (the agent publishes them with
// available_commands_update; the desk sends the text as it is).

import type { Command } from "./session";

/** The command name being typed, or null when the menu should not show. */
export function slashQuery(text: string, caret: number): string | null {
  if (!text.startsWith("/")) return null;
  const head = text.slice(0, caret);
  if (/\s/.test(head)) return null; // past the name: typing its input
  return head.slice(1);
}

/** Commands matching q: name prefix first, then a word in the name, then
 *  (from two letters on, so one letter does not match nearly everything)
 *  the name or description containing it; alphabetical within each. */
export function matchCommands(cmds: Command[], q: string, max = 50): Command[] {
  const n = q.toLowerCase();
  const rank = (c: Command) => {
    const name = c.name.toLowerCase();
    if (name.startsWith(n)) return 0;
    if (name.split(/[-_:.]/).some((w) => w.startsWith(n))) return 1;
    if (n.length < 2) return -1;
    if (name.includes(n)) return 2;
    if ((c.description ?? "").toLowerCase().includes(n)) return 3;
    return -1;
  };
  return cmds
    .map((c) => ({ c, r: rank(c) }))
    .filter((x) => x.r >= 0)
    .sort((a, b) => a.r - b.r || a.c.name.localeCompare(b.c.name))
    .slice(0, max)
    .map((x) => x.c);
}

/** The command named at the start of text ("/name args"), if any. */
export function commandIn(text: string, cmds: Command[]): Command | undefined {
  const m = /^\/(\S+)/.exec(text);
  return m ? cmds.find((c) => c.name === m[1]) : undefined;
}
