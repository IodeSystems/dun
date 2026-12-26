// A chat's resources (docs/product.md "Every resource is a node with its
// own chat, opened as a tab"; Carl 2026-12-24, the resource-tabs mockup):
// a file, a proposal or question, a background job, each opened as a tab
// of its chat (store.openResource; ResourceWin.tsx). The chat's details
// list only those the person opened from it (opened.ts, ChatDetails.tsx;
// Carl 2026-12-26: nothing is listed from the chat's prose or its tools'
// writes). Pure, so it is tested.

import type { PlanAsk } from "../plans/plans";
import type { Job, Session, ToolCall } from "../session";

export type ResKind = "file" | "proposal" | "question" | "job";

export interface Res {
  /** Its identity in the chat: "file:<path>", "ask:<id>", "job:<owner>:<id>". */
  key: string;
  kind: ResKind;
  name: string;
  /** A file's absolute path. */
  path?: string;
  /** A file: the chat (or its plan) wrote it, or only names it. */
  made?: "wrote" | "refers to";
  /** A plan file's step. */
  step?: string;
  ask?: PlanAsk;
  job?: Job;
}

export const baseName = (p: string) => p.slice(p.replace(/\/+$/, "").lastIndexOf("/") + 1) || p;

/** A job's name on its line: its command's first words. */
export function jobName(j: Pick<Job, "cmd" | "id">): string {
  const c = j.cmd.trim().replace(/\s+/g, " ");
  if (!c) return "job " + j.id;
  return c.length > 28 ? c.slice(0, 27) + "…" : c;
}

/** An ask's name: its one artifact's, else its step's title, else its question. */
export function askName(a: PlanAsk): string {
  const x = a.artifacts?.length === 1 ? a.artifacts[0] : undefined;
  return (x && (x.name || x.label)) || a.stepTitle || a.question || "a question";
}

/** How many messages session s's agent has said (a tab's "N new" counts them). */
export const saidCount = (s: Pick<Session, "items"> | undefined) => (s ? s.items.filter((i) => i.kind === "agent" && !i.nudge && i.text.trim()).length : 0);

/** "1 new", "3 new" ("" none): what a resource's chat said since its tab was last shown. */
export function newText(said: number, seen: number | undefined): string {
  const n = said - (seen ?? said);
  return n > 0 ? n + " new" : "";
}

/** Whether tool call t wrote path. */
function wrote(t: ToolCall, path: string): boolean {
  if (t.kind !== "edit" && !/^(write|edit)\b/i.test(t.title) && !t.content.some((c) => c.type === "diff")) return false;
  if (t.locations.some((l) => l.path === path)) return true;
  if (t.content.some((c) => c.type === "diff" && c.path === path)) return true;
  const p = t.rawInput?.path ?? t.rawInput?.file_path;
  return p === path;
}

/** A file's versions as the desk saw them made: how many writes, and the last one's chat and time (ms, a live one's). */
export function fileVersion(path: string, chats: { who: string; s: Pick<Session, "tools"> | undefined }[]): { n: number; who?: string; at?: number } {
  let n = 0;
  let last: { who: string; at?: number } | undefined;
  for (const { who, s } of chats) {
    for (const t of Object.values(s?.tools ?? {})) {
      if (t.status === "failed" || !wrote(t, path)) continue;
      n++;
      const at = t.ended ?? t.started;
      if (!last || (at ?? 0) >= (last.at ?? 0)) last = { who, at };
    }
  }
  return { n, ...(last ? { who: last.who, ...(last.at ? { at: last.at } : {}) } : {}) };
}
