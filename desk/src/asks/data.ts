// What the desk reads of asks beyond the hosts' models (model/asks.ts):
// a session's words and the files it wrote (artifact/res.ts), and the
// desk's own changes laid over the asks (model/changes.ts). The Asks
// view's route, new asks and lists went with it (docs/notes/desk-asks.md
// phase g).

import type { Session } from "../session";
import type { Ask, SessionText } from "./model";
import type { Change } from "../model/changes";

/** A session's words: its agent's messages, and the files its tools wrote (a discussion's new version of its file). */
export function textOf(s: Session): SessionText {
  const said: string[] = [];
  for (const it of s.items) if (it.kind === "agent" && it.text) said.push(it.text);
  const wrote: string[] = [];
  for (const t of Object.values(s.tools)) {
    if (t.kind !== "edit" && !/^(write|edit)\b/i.test(t.title) && !t.content.some((c) => c.type === "diff")) continue;
    for (const l of t.locations) if (l.path && !wrote.includes(l.path)) wrote.push(l.path);
    for (const c of t.content) if (c.type === "diff" && c.path.startsWith("/") && !c.path.includes("/.dun/") && !wrote.includes(c.path)) wrote.push(c.path);
    const p = t.rawInput?.path ?? t.rawInput?.file_path;
    if (typeof p === "string" && p.startsWith("/") && !wrote.includes(p)) wrote.push(p);
  }
  return { said, wrote };
}

/**
 * asks with the desk's own changes laid over them (model/changes.ts): an
 * ask whose chat, or one of whose questions, a change of this desk names
 * is pending on it (what was asked; failed, why, and its Retry), over
 * whatever its host's record says. The side bar's rows draw it
 * (nav/askrows.ts pending).
 */
export function overlayChanges(asks: Ask[], changes: Change[]): Ask[] {
  const mine = changes;
  if (!mine.length) return asks;
  return asks.map((a) => {
    const ids = new Set<string>([a.root.id, a.root.open.sessionId]);
    for (const n of a.needs) if (n.kind === "ask") ids.add("q:" + n.ask.id);
    const c = [...mine].reverse().find((x) => x.host === a.host && ids.has(x.id));
    return c ? { ...a, pending: { what: c.what, error: c.error, retry: c.retry } } : a;
  });
}
