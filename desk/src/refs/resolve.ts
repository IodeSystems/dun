// Asking a session's host what the candidates scan.ts found are (docs/
// dun-acp.md "Links resolve to previews"): one POST /h/<host>/resolve per
// batch (the candidates seen within a few milliseconds, for one host and
// folder), answered per candidate: can the host serve it, what it is
// (image, html, text, dir, other; app for a loopback port), its size and
// mtime, and whether a preview of it is open or kept there already. The
// answers are kept per host and folder: a yes for a while, a no briefly
// (the agent may write the file next). No stat per thumbnail.

import { useEffect, useSyncExternalStore } from "react";
import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import { gql, orOld, routeError, routeShape } from "../gql/client";
import { readFailed, readWorked } from "../readfail";
import { ResolveRefsDocument } from "../gql/graphql";
import { candKey, type Cand } from "./scan";

export type Kind = "image" | "html" | "text" | "dir" | "other" | "app";

export interface Answer {
  ok: boolean;
  kind?: Kind;
  path?: string;
  size?: number;
  mtime?: number;
  port?: number;
  urlPath?: string;
  proxied?: boolean;
  cached?: boolean;
  why?: string;
}

const YES_TTL = 5 * 60_000;
const NO_TTL = 15_000;
const BATCH_MS = 25;
const MAX_BATCH = 64; // the gateway's resolveMaxItems

interface Kept {
  a: Answer;
  at: number;
}

const kept = new Map<string, Kept>();
const asking = new Set<string>();
const queues = new Map<string, { host: string; cwd: string; cands: Cand[]; timer: ReturnType<typeof setTimeout> | null }>();
const subs = new Set<() => void>();
let version = 0;

const keyOf = (host: string, cwd: string, c: Cand) => host + "\0" + cwd + "\0" + candKey(c);

function changed() {
  version++;
  for (const f of subs) f();
}

/** The answer kept for a candidate, if fresh. */
export function answerOf(host: string, cwd: string, c: Cand, now = Date.now()): Answer | undefined {
  const k = kept.get(keyOf(host, cwd, c));
  if (!k) return undefined;
  if (now - k.at > (k.a.ok ? YES_TTL : NO_TTL)) return undefined;
  return k.a;
}

/** Asks for the candidates not answered or being asked. */
export function want(host: string, cwd: string, cands: Cand[]) {
  if (!host) return;
  const qk = host + "\0" + cwd;
  for (const c of cands) {
    const k = keyOf(host, cwd, c);
    if (asking.has(k) || answerOf(host, cwd, c)) continue;
    asking.add(k);
    let q = queues.get(qk);
    if (!q) queues.set(qk, (q = { host, cwd, cands: [], timer: null }));
    q.cands.push(c);
    if (!q.timer) q.timer = setTimeout(() => flush(qk), BATCH_MS);
  }
}

async function flush(qk: string) {
  const q = queues.get(qk);
  if (!q) return;
  queues.delete(qk);
  for (let i = 0; i < q.cands.length; i += MAX_BATCH) void ask(q.host, q.cwd, q.cands.slice(i, i + MAX_BATCH));
}

async function ask(host: string, cwd: string, cands: Cand[]) {
  const items = cands.map((c) => (c.kind === "url" ? { url: c.url } : { path: c.path }));
  let answers: Answer[] = [];
  try {
    // The mutation resolveRefs where the path serves /api/ (it opens previews), else POST /resolve.
    answers = await orOld(
      host,
      () => gql(host, ResolveRefsDocument, { body: { cwd, items } }).then((d) => routeShape<Answer[]>(d.dun.v1.resolveRefs?.items ?? [], ["mtime", "port", "size"])),
      async () => {
        const r = await gwFetch(hostPath(host, "resolve"), {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ cwd, items }),
        });
        if (!r.ok) throw await routeError(r);
        return ((await r.json()).items ?? []) as Answer[];
      },
    );
    readWorked(host, "files");
  } catch (e) {
    readFailed(host, "files", e); // the host window's line; each candidate is "not answered", for now
  }
  const now = Date.now();
  cands.forEach((c, i) => {
    const k = keyOf(host, cwd, c);
    asking.delete(k);
    kept.set(k, { a: answers[i] ?? { ok: false, why: "not answered" }, at: now });
  });
  changed();
}

/** Forgets every answer (for tests, and when a host changes). */
export function resetAnswers() {
  kept.clear();
  asking.clear();
  for (const q of queues.values()) if (q.timer) clearTimeout(q.timer);
  queues.clear();
  changed();
}

/** For tests: an answer as if the host had given it. */
export function putAnswer(host: string, cwd: string, c: Cand, a: Answer) {
  kept.set(keyOf(host, cwd, c), { a, at: Date.now() });
  changed();
}

function useVersion(): number {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => version,
    () => version,
  );
}

/** The host's answers for cands, asked once they are not kept; undefined while asked. */
export function useAnswers(host: string, cwd: string, cands: Cand[]): (Answer | undefined)[] {
  useVersion();
  const got = cands.map((c) => answerOf(host, cwd, c));
  // What is not kept (never asked, or its answer grew stale): asked again
  // on the next change of any answer, as new output in a session brings.
  const missing = cands.filter((_, i) => !got[i]);
  const sig = missing.map(candKey).join("\n");
  useEffect(() => {
    if (missing.length) want(host, cwd, missing);
  }, [host, cwd, sig]);
  return got;
}

export function useAnswer(host: string, cwd: string, c: Cand | null): Answer | undefined {
  return useAnswers(host, cwd, c ? [c] : [])[0];
}
