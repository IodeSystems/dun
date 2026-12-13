// Closing a session with a reason (docs/dun-acp.md "Closing, archiving and
// deleting sessions"; internal/acpgw/archive.go). The reasons, the review
// toggle's default per reason and the person's last choice per reason,
// and the Close… dialog's state for where the session's row is not
// visible.

import { useSyncExternalStore } from "react";

export type Reason = "done" | "abandoned" | "superseded" | "duplicate" | "blocked";

export const REASONS: { id: Reason; label: string }[] = [
  { id: "done", label: "Done" },
  { id: "abandoned", label: "Abandoned" },
  { id: "superseded", label: "Superseded" },
  { id: "duplicate", label: "Duplicate" },
  { id: "blocked", label: "Blocked" },
];

/** A closed session's archive, as its gateway keeps it. */
export interface Archived {
  reason: string;
  note?: string;
  at: string; // RFC 3339
  review?: string; // the review session's id
}

/** "Done", for a reason id; the id itself when unknown. */
export function reasonLabel(r: string): string {
  return REASONS.find((x) => x.id === r)?.label ?? r;
}

/** Whether Close… reviews a session closed for reason, before the person says otherwise. */
export const REVIEW_DEFAULT: Record<Reason, boolean> = { done: true, abandoned: true, superseded: false, duplicate: false, blocked: false };

const KEY = "dun-acp.closeReview";

function remembered(): Partial<Record<Reason, boolean>> {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? "{}");
    return v && typeof v === "object" ? v : {};
  } catch {
    return {};
  }
}

/** The review toggle for reason: the person's last choice for it, else its default. */
export function reviewFor(r: Reason): boolean {
  const v = remembered()[r];
  return typeof v === "boolean" ? v : REVIEW_DEFAULT[r];
}

/** Keeps the person's choice of the review toggle for reason. */
export function rememberReview(r: Reason, on: boolean) {
  try {
    localStorage.setItem(KEY, JSON.stringify({ ...remembered(), [r]: on }));
  } catch {
    /* not kept */
  }
}

// ---- the dialog, for a session whose row is not on screen

let dialog: string | null = null; // the session's key
const subs = new Set<() => void>();

export function openCloseDialog(key: string) {
  dialog = key;
  for (const f of subs) f();
}

export function closeCloseDialog() {
  dialog = null;
  for (const f of subs) f();
}

export function useCloseDialog(): string | null {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => dialog,
    () => dialog,
  );
}
