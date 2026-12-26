// A tool call's input and output as the tool window shows them
// (ToolWin.tsx; docs/dun-acp.md "Tool calls"): a command split into its
// program and arguments, one per line, each word as it was written; any
// other tool's arguments as pretty JSON; a command's exit line read off
// its output.

import type { ToolCall } from "../session";

/** The command an execute call ran, from its raw input, if it says one. */
export function commandOf(t: Pick<ToolCall, "kind" | "rawInput">): string | null {
  const r = t.rawInput;
  if (!r || typeof r !== "object") return null;
  const c = r.command ?? r.cmd;
  if (typeof c === "string" && c.trim()) return c;
  if (Array.isArray(c) && c.every((x) => typeof x === "string")) return c.join(" ");
  return null;
}

/**
 * The words of a plain command, each as written (its quotes kept): null
 * when the shell would do more than run one program (a pipe, a list, a
 * redirect, a second line, a substitution) or a quote is left open.
 */
export function shellWords(cmd: string): string[] | null {
  const words: string[] = [];
  let cur = "";
  let i = 0;
  const s = cmd.trim();
  while (i < s.length) {
    const c = s[i];
    if (c === " " || c === "\t") {
      if (cur) {
        words.push(cur);
        cur = "";
      }
      i++;
      continue;
    }
    if (c === "'") {
      const j = s.indexOf("'", i + 1);
      if (j < 0) return null;
      cur += s.slice(i, j + 1);
      i = j + 1;
      continue;
    }
    if (c === '"') {
      let j = i + 1;
      while (j < s.length && s[j] !== '"') {
        if (s[j] === "\\") j++;
        else if (s[j] === "`" || (s[j] === "$" && s[j + 1] === "(")) return null;
        j++;
      }
      if (j >= s.length) return null;
      cur += s.slice(i, j + 1);
      i = j + 1;
      continue;
    }
    if (c === "\\") {
      if (i + 1 >= s.length || s[i + 1] === "\n") return null;
      cur += s.slice(i, i + 2);
      i += 2;
      continue;
    }
    if (";&|<>()`\n\r".includes(c) || (c === "$" && s[i + 1] === "(")) return null;
    cur += c;
    i++;
  }
  if (cur) words.push(cur);
  return words.length ? words : null;
}

const isFlag = (w: string) => /^--?[A-Za-z]/.test(w);
const bare = (w: string) => /^[A-Za-z0-9_./:@+-]+$/.test(w);

/**
 * A command as lines: the program and the bare words that name what it
 * does (`dunctl ask`), then each other argument on its own line, a flag
 * with its value (`--option "a, b"`). null: not a plain command (shown as
 * written).
 */
export function commandLines(cmd: string): string[] | null {
  const w = shellWords(cmd);
  if (!w) return null;
  let head = 1;
  while (head < w.length && bare(w[head]) && !isFlag(w[head])) head++;
  const lines = [w.slice(0, head).join(" ")];
  for (let i = head; i < w.length; i++) {
    if (isFlag(w[i]) && !w[i].includes("=") && i + 1 < w.length && !isFlag(w[i + 1])) {
      lines.push(w[i] + " " + w[i + 1]);
      i++;
    } else lines.push(w[i]);
  }
  return lines;
}

/** The command as the window shows it: one argument a line, joined as the shell would read them again. */
export function commandShown(cmd: string): string {
  const ls = commandLines(cmd);
  if (!ls || ls.length < 2) return cmd;
  return ls.join(" \\\n    ");
}

/** The input's other fields a command's window names: its directory and its timeout. */
export function commandExtras(raw: any): [string, string][] {
  if (!raw || typeof raw !== "object") return [];
  const out: [string, string][] = [];
  for (const k of ["cwd", "workdir", "timeout"]) {
    const v = raw[k];
    if (typeof v === "string" ? v.trim() : typeof v === "number") out.push([k === "workdir" ? "cwd" : k, String(v)]);
  }
  return out;
}

/** An exit line dun's bash puts last ("[exit: status 1]", "[exit: killed …]"): the text without it, and what it says. */
export function exitTrailer(text: string): { text: string; exit: string } | null {
  const m = /\n?\[exit: ([^\]\n]+)\]\s*$/.exec(text);
  if (!m) return null;
  return { text: text.slice(0, m.index), exit: m[1].replace(/^status /, "") };
}

/** A command's output as its two streams, when the agent's rawOutput keeps them apart. */
export function streamsOf(raw: any[] | undefined): { stdout: string; stderr: string } | null {
  for (let i = (raw ?? []).length - 1; i >= 0; i--) {
    const o = raw![i]?.rawOutput;
    if (o && typeof o === "object" && (typeof o.stdout === "string" || typeof o.stderr === "string")) {
      return { stdout: typeof o.stdout === "string" ? o.stdout : "", stderr: typeof o.stderr === "string" ? o.stderr : "" };
    }
  }
  return null;
}
