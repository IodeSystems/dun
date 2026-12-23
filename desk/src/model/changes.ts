// The desk's own changes, pending from the click until the host
// acknowledges them (docs/model.md "Pending and loading"; docs/product.md
// phase 0 step 8). One list for every kind: a new ask under the id the
// device made (p0-instant: kept until the host lists it), an answer, a
// withdrawal, a rename (kept until the host's answer: acknowledged, gone;
// refused, failed in place with its reason and a Retry that asks again).
// The views lay them over what the hosts' models say (overlayChanges).

import { useSyncExternalStore } from "react";

/** A new ask's session, made on the device: its row until the host lists it (asks/data.ts). */
export interface Fresh {
  host: string;
  agent: string;
  sessionId: string;
  cwd: string;
  /** When it was started: its pending row's time, fixed (a new Date() at each read reordered the rows). */
  at: string;
}

/** One change the desk asked for. */
export interface Change {
  /** Its own key, to settle it by. */
  n: number;
  host: string;
  /** The record it changes, as the host names it: "q:<ask id>" a question, a chat's session id. */
  id: string;
  /** "new" (a new ask: fresh), "answer", "withdraw", "rename". */
  kind: string;
  /** What was asked, in a word or two: "approve", "B", "Login fix". */
  what: string;
  at: string;
  /** Refused: why (failed in place). */
  error?: string;
  /** Asks again (a failed change's Retry). */
  retry?: () => void;
  fresh?: Fresh;
}

let changes: Change[] = [];
let next = 0;
const subs = new Set<() => void>();

function emit() {
  for (const f of subs) f();
}

export const changesNow = () => changes;

/** The desk's changes, kept current. */
export function useChanges(): Change[] {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => changes,
  );
}

/** Adds a change (pending); its key, to settle it by. */
export function begin(c: Omit<Change, "n" | "at"> & { at?: string }): number {
  const n = ++next;
  changes = [...changes.filter((x) => !(x.host === c.host && x.id === c.id && x.kind === c.kind)), { ...c, n, at: c.at ?? new Date().toISOString() }];
  emit();
  return n;
}

/** Updates change n. */
export function update(n: number, f: (c: Change) => Change) {
  if (!changes.some((c) => c.n === n)) return;
  changes = changes.map((c) => (c.n === n ? f(c) : c));
  emit();
}

/** The host acknowledged change n (or it no longer applies): gone. */
export function settle(n: number) {
  if (!changes.some((c) => c.n === n)) return;
  changes = changes.filter((c) => c.n !== n);
  emit();
}

/** The host refused change n: failed in place, why, and a Retry. */
export function fail(n: number, error: string, retry?: () => void) {
  update(n, (c) => ({ ...c, error, retry }));
}

/**
 * Runs send as change c: pending from now until it answers; acknowledged,
 * gone; refused, failed in place with the reason, its Retry running it
 * again as the same change. gone(e) says a refusal means the change no
 * longer applies (answered elsewhere): dropped, not failed. Its answer, or
 * its error thrown on.
 */
export async function track<T>(c: Omit<Change, "n" | "at" | "error" | "retry">, send: () => Promise<T>, gone?: (e: unknown) => boolean): Promise<T> {
  const n = begin(c);
  try {
    const v = await send();
    settle(n);
    return v;
  } catch (e) {
    if (gone?.(e)) settle(n);
    else
      fail(n, String((e as Error)?.message || e), () => {
        void track(c, send, gone).catch(() => {});
      });
    throw e;
  }
}

/** The new asks the device made (kind "new"). */
export const freshNow = (): Fresh[] => changes.flatMap((c) => (c.kind === "new" && c.fresh ? [c.fresh] : []));

/** A test's: forgets every change. */
export function resetChanges() {
  changes = [];
  emit();
}
