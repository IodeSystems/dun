// Runs of tool calls in a session's log (docs/dun-acp.md, "Tool call
// groups"): consecutive calls, with the agent's thoughts between and after
// them, are one block drawn as one line that grows ("32 tool calls · 12
// reads · 8 edits", the call running now). Prose, the person's messages,
// notes, forms and the last /clear end a run; dun's own messages to the
// model (auto) do not. Pure, so it can be tested.

import type { Item, ToolCall } from "../session";

/** One row of the log as drawn: an item alone, or a run of tool calls
 *  (items start..end-1: calls and thoughts). A run with one call is a run
 *  too: it is drawn as that call's own line. */
export type Block = { kind: "item"; at: number } | { kind: "run"; start: number; end: number; calls: number };

/** The blocks of a log, and what they were computed from (for the next
 *  call's incremental step). */
export interface Grouping {
  blocks: Block[];
  len: number;
  first: Item | undefined; // items[0]: another log (a reload) starts over
  clearedAt: number;
}

// dun's and dund's own messages to the model (session.ts auto: the rename
// nudge, a step's notice) are process, not conversation (Carl 2026-12-22):
// they go in the run they sit in, and are drawn only when the log is
// expanded (SessionTile).
const inRun = (it: Item) => it.kind === "tool" || it.kind === "thought" || (it.kind === "user" && !!it.auto);

/**
 * The log's blocks, from prev's where it can: items are only ever added at
 * the end (an item changed is replaced by one of the same kind), so only
 * the last run, which may still grow, is walked again. A log that is not
 * prev's continuation (shorter, another first item) or a new /clear (rare)
 * is walked whole.
 */
export function groupLog(prev: Grouping | null, items: Item[], clearedAt = 0): Grouping {
  const len = items.length;
  let blocks: Block[];
  let from: number;
  if (prev && len >= prev.len && (prev.len === 0 || items[0] === prev.first) && clearedAt === prev.clearedAt) {
    // Back up to where the log's last run began (a thought before a call
    // that is yet to come may belong to it), and walk again from there.
    from = prev.len;
    while (from > 0 && from !== clearedAt && inRun(items[from - 1])) from--;
    blocks = prev.blocks.slice();
    while (blocks.length && startOf(blocks[blocks.length - 1]) >= from) blocks.pop();
  } else {
    blocks = [];
    from = 0;
  }
  let i = from;
  while (i < len) {
    // A run: from its first call, the calls and thoughts after it, up to
    // what is neither or the /clear. Thoughts before the first call are
    // drawn as themselves.
    if (items[i].kind !== "tool") {
      blocks.push({ kind: "item", at: i });
      i++;
      continue;
    }
    let j = i;
    let calls = 0;
    while (j < len && inRun(items[j]) && (j === i || j !== clearedAt)) {
      if (items[j].kind === "tool") calls++;
      j++;
    }
    blocks.push({ kind: "run", start: i, end: j, calls });
    i = j;
  }
  return { blocks, len, first: items[0], clearedAt };
}

export const startOf = (b: Block) => (b.kind === "item" ? b.at : b.start);
export const endOf = (b: Block) => (b.kind === "item" ? b.at + 1 : b.end);

/** The index of the first block that shows item `at` or any after it. */
export function blockAt(blocks: Block[], at: number): number {
  let lo = 0;
  let hi = blocks.length;
  while (lo < hi) {
    const m = (lo + hi) >> 1;
    if (endOf(blocks[m]) <= at) lo = m + 1;
    else hi = m;
  }
  return lo;
}

// What a run says about itself.

const kindWord: Record<string, [string, string]> = {
  read: ["read", "reads"],
  edit: ["edit", "edits"],
  delete: ["delete", "deletes"],
  move: ["move", "moves"],
  search: ["search", "searches"],
  execute: ["run", "runs"],
  think: ["think", "thinks"],
  fetch: ["fetch", "fetches"],
  switch_mode: ["mode switch", "mode switches"],
  other: ["other", "others"],
};

/** A call's kind as one of the desk's few (an unknown one is "other"). */
export const kindOf = (t: Pick<ToolCall, "kind">) => (t.kind && kindWord[t.kind] ? t.kind : "other");

export const isRunning = (t: Pick<ToolCall, "status">) => t.status === "pending" || t.status === "in_progress";

/** A call that failed: its status says so, or its command exited non-zero. */
export const isFailed = (t: Pick<ToolCall, "status" | "exit">) => t.status === "failed" || (t.exit !== undefined && t.exit !== 0 && !isRunning(t));

/** How a failed call says it failed: "exit 2" for a command, else "failed". */
export const failText = (t: Pick<ToolCall, "status" | "exit">) => (t.exit !== undefined && t.exit !== 0 ? `exit ${t.exit}` : "failed");

/** The ids of a run's failed calls, in order: what its failure marker walks. */
export const failedIds = (calls: Pick<ToolCall, "id" | "status" | "exit">[]) => calls.filter(isFailed).map((t) => t.id);

/**
 * The failed call a step of the marker's ‹ › goes to: from the one shown
 * (cur), by d (-1 the earlier, 1 the later); with none shown yet, the last.
 * It stops at the ends (no wrap): undefined when there is no further one.
 */
export function failStep(ids: string[], cur: string | null, d: -1 | 1): string | undefined {
  if (!ids.length) return undefined;
  const i = cur === null ? -1 : ids.indexOf(cur);
  if (i < 0) return ids[ids.length - 1];
  return ids[i + d];
}

export interface RunSummary {
  calls: number;
  kinds: { kind: string; n: number }[]; // most first
  failed: number;
  running?: ToolCall; // the call in progress: the last one that is not finished
  ms?: number; // from the first start to the last end (or now), when every call was timed
  images: number;
}

/** A run's summary: what the line over it says. now: for a running run's time so far. */
export function summarize(calls: ToolCall[], images = 0, now = Date.now()): RunSummary {
  const by = new Map<string, number>();
  let failed = 0;
  let running: ToolCall | undefined;
  let first = Infinity;
  let last = -Infinity;
  let timed = calls.length > 0;
  for (const t of calls) {
    const k = kindOf(t);
    by.set(k, (by.get(k) ?? 0) + 1);
    if (isFailed(t)) failed++;
    if (isRunning(t)) running = t;
    if (t.started === undefined) timed = false;
    else {
      first = Math.min(first, t.started);
      last = Math.max(last, t.ended ?? (isRunning(t) ? now : t.started));
    }
  }
  const kinds = [...by].map(([kind, n]) => ({ kind, n })).sort((a, b) => b.n - a.n || a.kind.localeCompare(b.kind));
  return { calls: calls.length, kinds, failed, running, ms: timed ? Math.max(0, last - first) : undefined, images };
}

export const plural = (n: number, kind: string) => {
  const w = kindWord[kind] ?? kindWord.other;
  return `${n} ${n === 1 ? w[0] : w[1]}`;
};

/** "32 tool calls". */
export const countText = (n: number) => `${n} tool call${n === 1 ? "" : "s"}`;

/** "12 reads · 8 edits · 10 runs · 2 searches"; empty when the calls are all of one kind. */
export function breakdown(s: Pick<RunSummary, "kinds">): string {
  return s.kinds.length < 2 ? "" : s.kinds.map((k) => plural(k.n, k.kind)).join(" · ");
}

/** A duration as people say it: 850ms, 4.2s, 1m 12s, 1h 3m. */
export function durText(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const s = ms / 1000;
  if (s < 10) return `${s.toFixed(1)}s`;
  if (s < 60) return `${Math.round(s)}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${Math.round(s - m * 60)}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

/** The whole summary as one line of text (titles, tests). */
export function summaryText(s: RunSummary): string {
  const out = [countText(s.calls)];
  const b = breakdown(s);
  if (b) out.push(b);
  if (s.failed) out.push(`${s.failed} failed`);
  if (s.images) out.push(`${s.images} image${s.images === 1 ? "" : "s"}`);
  if (s.ms !== undefined && !s.running) out.push(durText(s.ms));
  return out.join(" · ");
}

/** An edit's +added −removed over its diffs, or null when it has none. */
export function editCount(t: ToolCall, rows: (oldText: string | null, newText: string) => { added: number; removed: number }): { added: number; removed: number } | null {
  let added = 0;
  let removed = 0;
  let any = false;
  for (const p of t.content) {
    if (p.type !== "diff") continue;
    any = true;
    const e = rows(p.oldText, p.newText);
    added += e.added;
    removed += e.removed;
  }
  return any ? { added, removed } : null;
}

/** The last n lines of a running call's text output (its live peek). */
export function peek(t: ToolCall, n = 3): string[] {
  for (let i = t.content.length - 1; i >= 0; i--) {
    const p = t.content[i];
    if (p.type !== "text") continue;
    const ls = p.text.replace(/\s+$/, "").split("\n").filter((l) => l.trim());
    if (ls.length) return ls.slice(-n);
  }
  return [];
}

/** A failed call's first lines of output: what went wrong. */
export function failLines(t: ToolCall, n = 2): string[] {
  for (const p of t.content) {
    if (p.type !== "text") continue;
    const ls = p.text.split("\n").filter((l) => l.trim());
    if (ls.length) return ls.slice(0, n);
  }
  return [];
}
