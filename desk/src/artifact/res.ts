// A chat's resources (docs/product.md "Every resource is a node with its
// own chat, opened as a tab"; Carl 2026-12-24, the resource-tabs mockup):
// what a chat made, names or waits on, from what the desk already holds:
// the files its tools wrote and its plan's files, its proposals and
// questions (the plans' asks), its background jobs (the session's), and
// the files its messages name that its host resolved. Each is listed once
// in the chat's "In this chat" row and opens as a tab (store.openResource;
// ResourceWin.tsx). Pure, so it is tested.

import { textOf } from "../asks/data";
import { abs } from "../asks/model";
import { sessionKey } from "../hosts";
import { isProposal, type Plan, type PlanAsk } from "../plans/plans";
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

const own = (p: string) => p.startsWith("/") && !p.includes("/.dun/") && !/[*?[\]{}]/.test(p) && !/(^|\/)\$\w/.test(p);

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

/**
 * Session s's resources: what it made (the files its tools wrote, its
 * plan's files and report), then its proposals and questions, then its
 * background jobs, then the files its messages named (named: absolute
 * paths its host said are files). Each once, a file by its path.
 */
export function resourcesOf(s: Pick<Session, "key" | "host" | "id" | "items" | "tools" | "jobs">, asks: PlanAsk[], plans: Plan[], named: string[] = []): Res[] {
  const out: Res[] = [];
  const seen = new Set<string>();
  const add = (r: Res) => {
    if (seen.has(r.key)) return;
    seen.add(r.key);
    out.push(r);
  };
  const file = (path: string, made: Res["made"], step?: string) => own(path) && add({ key: "file:" + path, kind: "file", name: baseName(path), path, made, ...(step ? { step } : {}) });
  for (const p of textOf(s as Session).wrote) file(p, "wrote");
  for (const p of plans) {
    if (p.host !== s.host || (p.sessionId !== s.id && p.session !== s.id)) continue;
    for (const st of p.steps) {
      for (const f of st.files) file(abs(f, p.cwd), "wrote", st.id);
      if (st.result) file(abs(st.result, p.cwd), "wrote", st.id);
    }
  }
  for (const a of asks) {
    if (a.live || sessionKey(a.host, a.agent, a.sessionId) !== s.key) continue;
    add({ key: "ask:" + a.id, kind: isProposal(a) || a.kind === "approve" ? "proposal" : "question", name: askName(a), ask: a });
  }
  for (const j of s.jobs ?? []) add({ key: `job:${j.owner}:${j.id}`, kind: "job", name: jobName(j), job: j });
  for (const p of named) file(p, "refers to");
  return out;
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
