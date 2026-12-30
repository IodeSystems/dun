// A `dunctl ask` in a session's log, and dund's notice of its answer
// (plansvc.Resolution), as the chat draws them (ChatAsks.tsx,
// SessionTile.tsx) and the side bar names them (nav/model.ts). No imports
// of the desk's own: sessions.ts and nav read it too.

import type { ToolCall } from "../session";

/** A call's command, as the tool card reads it (tools/ToolCard.tsx commandOf). */
function commandOf(t: Pick<ToolCall, "rawInput">): string | null {
  const r = t.rawInput;
  if (!r || typeof r !== "object") return null;
  const c = r.command ?? r.cmd;
  if (typeof c === "string" && c.trim()) return c;
  if (Array.isArray(c) && c.every((x) => typeof x === "string")) return c.join(" ");
  return null;
}

/**
 * The question a `dunctl ask` call asked the person, from its command
 * (`dunctl ask "Which greeting…?" --tldr …`); undefined for any other call,
 * one still running, or one that failed (dunctl refused it: the card shows
 * why). Carl's first desk round (2026-12-19): the chat showed only the raw
 * `RUN bash: dunctl ask …` line when main asked, and "Asked you · open"
 * appeared only once the plan was read again, after the answer; the call
 * itself is the moment of the ask, so its line is drawn there.
 */
export function askOfCall(t: Pick<ToolCall, "kind" | "rawInput" | "status" | "exit"> | undefined): string | undefined {
  if (!t || t.status !== "completed" || (t.exit !== undefined && t.exit !== 0)) return undefined;
  const c = commandOf(t);
  if (!c) return undefined;
  const m = /(?:^|[;&|(]\s*|\s)dunctl\s+ask\s+/.exec(c);
  if (!m) return undefined;
  const q = shellWord(c.slice(m.index + m[0].length));
  return q && !q.startsWith("-") ? q.trim() : undefined;
}

/**
 * What a `dunctl propose` call put to the person: its use (`--use "…"`,
 * the proposal's question, plansvc ProposeAsk), from its command;
 * undefined for any other call, one still running, or one dunctl refused.
 * Like an ask, the call is the moment of the proposal, so its line is
 * drawn there (desk-proposals' first round: the chat showed only
 * `RUN bash: dunctl propose --n…`).
 */
export function proposeOfCall(t: Pick<ToolCall, "kind" | "rawInput" | "status" | "exit"> | undefined): string | undefined {
  if (!t || t.status !== "completed" || (t.exit !== undefined && t.exit !== 0)) return undefined;
  const c = commandOf(t);
  if (!c || !/(?:^|[;&|(]\s*|\s)dunctl\s+propose\s/.test(c)) return undefined;
  const m = /\s--use(?:=|\s+)/.exec(c);
  if (!m) return undefined;
  const u = shellWord(c.slice(m.index + m[0].length));
  return u && !u.startsWith("-") ? u.trim() : undefined;
}

/** A call that put something to the person: an ask (its question) or a proposal (its use). */
export function callToPerson(t: Pick<ToolCall, "kind" | "rawInput" | "status" | "exit"> | undefined): { kind: "ask" | "propose"; question: string } | undefined {
  const q = askOfCall(t);
  if (q) return { kind: "ask", question: q };
  const u = proposeOfCall(t);
  return u ? { kind: "propose", question: u } : undefined;
}

/**
 * How an answer reads on its call's line, from its notice: what the
 * person decided ("you chose \"Keep it\""); a proposal sent back says so,
 * with their words ("you sent it back: say it is quiet"), an approved one
 * "you approved it", not the notice's "you rejected proposal pa1 (…): …".
 */
export function outcomeOf(r: { event: string; what: string }): string {
  const what = r.what.replace(/\.$/, "");
  const back = /^you rejected (?:proposal \S+ \((?:.*)\)|it|.*?)(?:: (.*)|, with no reason)$/.exec(what);
  if (r.event === "rejected") return back?.[1] ? "you sent it back: " + back[1] : "you sent it back";
  if (r.event === "approved" && /^you approved proposal /.test(what)) return "you approved it";
  return what || r.event;
}

/**
 * A completed call that may have changed what the host's plans hold: an
 * ask or proposal, any other `dunctl` (a plan imported, a sub-agent
 * started), a write to the plan file. The desk reads the plans again at
 * once rather than at its next poll (desk-plans' first round: an imported
 * plan's question reached Waiting on you half a minute late).
 */
export function changesPlans(t: Pick<ToolCall, "kind" | "rawInput" | "status" | "exit"> | undefined): boolean {
  if (!t || t.status !== "completed" || (t.exit !== undefined && t.exit !== 0)) return false;
  const c = commandOf(t);
  if (c && /(?:^|[;&|(]\s*|\s)dunctl\s/.test(c)) return true;
  const path = t.rawInput && typeof t.rawInput === "object" ? t.rawInput.path ?? t.rawInput.file_path : undefined;
  return typeof path === "string" && (path.includes("DUN_PLAN") || /(^|\/)plan\.md$/.test(path));
}

/**
 * The sub-agent a `dunctl agent run` call started: its session id, from
 * dun's answer ("Started child <name> (<id>) on step 2…"); undefined for
 * any other call, or one that started none. The line is a contract:
 * internal/harness stepchild.go `startedChild` makes it, and
 * startedchild_test.go pins it against this pattern (the same line as
 * subcards.test.tsx). The id as data on the call: aw4 i_1mb4an9vkfyg0mar59f3bs. Its card in the parent's chat is drawn under it
 * (docs/asks.md increment d).
 */
export function spawnOfCall(t: Pick<ToolCall, "rawInput" | "status" | "content"> | undefined): string | undefined {
  if (!t || t.status !== "completed") return undefined;
  const c = commandOf(t);
  if (!c || !/(?:^|[;&|(]\s*|\s)dunctl\s+agent\s+run\b/.test(c)) return undefined;
  for (const p of t.content) if (p.type === "text") {
    const m = /Started child \S+ \(([^)\s]+)\)/.exec(p.text);
    if (m) return m[1];
  }
  return undefined;
}

/** The first shell word of s: quoted ("…", '…') or bare, its quotes taken off. */
function shellWord(s: string): string {
  let out = "";
  let i = 0;
  for (; i < s.length; i++) {
    const ch = s[i];
    if (/\s/.test(ch)) break;
    if (ch === "'") {
      const j = s.indexOf("'", i + 1);
      out += s.slice(i + 1, j < 0 ? s.length : j);
      i = j < 0 ? s.length : j;
    } else if (ch === '"') {
      for (i++; i < s.length && s[i] !== '"'; i++) out += s[i] === "\\" && i + 1 < s.length ? s[++i] : s[i];
    } else if (ch === "\\" && i + 1 < s.length) out += s[++i];
    else out += ch;
  }
  return out;
}

/** dund's notice of the person's answer (plansvc.Resolution): `[dun] step 1 ("Q") answered by you`, then what they decided. */
const resolutionHead = /^\[dun\] (?:.* )?step \S+ \("((?:[^"\\]|\\.)*)"\) (answered|approved|rejected) by you[ \t]*(?:\n([^\n]*))?/;

/** A [dun] notice of the person's answer: the question, how it ended, and what they decided ("you chose \"Keep it\"."). */
export function resolutionOf(text: string): { question: string; event: string; what: string } | undefined {
  const m = resolutionHead.exec(text);
  if (!m) return undefined;
  let question = m[1];
  try {
    question = JSON.parse('"' + m[1] + '"'); // Go's %q
  } catch {
    /* as it is */
  }
  return { question, event: m[2], what: (m[3] ?? "").trim() };
}

/**
 * The one quiet line a message dun or dund sent in the person's place
 * shows as (an auto item, session.ts): the model's notice is for the
 * model, so the chat says only what happened (Carl's first desk round,
 * 2026-12-19: the whole "[dun] step 1 … decide what follows from it" wake
 * showed as a message). The person's answer reads as what they decided;
 * any other notice as its first line, without its tag.
 */
export function autoTrace(text: string): string {
  const r = resolutionOf(text);
  if (r) {
    const what = r.what.replace(/\.$/, "");
    if (what) return what[0].toUpperCase() + what.slice(1) + ".";
    return r.event === "rejected" ? "You rejected it." : r.event === "approved" ? "You approved it." : "You answered it.";
  }
  const first = text.trim().split("\n")[0].replace(/^\[[^\]]*\]\s*/, "");
  return first.length > 120 ? first.slice(0, 119) + "…" : first;
}

/** Whether a notice in the log says only what a question's line says already (its answer): not drawn again. */
export const answerNotice = (text: string) => !!resolutionOf(text);
