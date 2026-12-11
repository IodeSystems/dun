// How a file's new text (an agent's write, another desk's save, a change
// on disk) reaches an open buffer: pure, so it is unit-tested.
//
// base is the text the buffer was loaded or last saved from, mine is the
// buffer, theirs the new text. A buffer without unsaved changes takes the
// new text as an undoable change; one with unsaved changes takes it too
// when the two touch different lines, and otherwise clashes, which the
// editor shows as a merge view, never overwriting the person's edits.

import { ChangeSet, Text } from "@codemirror/state";
import { diff } from "@codemirror/merge";

export type Incoming =
  | { kind: "same" } // the buffer already holds theirs
  | { kind: "apply"; changes: ChangeSet; dirtyAfter: boolean } // in the buffer's coordinates
  | { kind: "clash" };

export const textOf = (s: string) => Text.of(s.split("\n"));

/** The changes that turn a into b. */
export function changeSet(a: string, b: string): ChangeSet {
  return ChangeSet.of(
    diff(a, b, { scanLimit: 2000 }).map((c) => ({ from: c.fromA, to: c.toA, insert: b.slice(c.fromB, c.toB) })),
    a.length,
  );
}

/** The base's line ranges a change set touches: first and last line numbers. */
function lineRanges(base: Text, cs: ChangeSet): [number, number][] {
  const out: [number, number][] = [];
  cs.iterChangedRanges((fromA, toA) => out.push([base.lineAt(fromA).number, base.lineAt(toA).number]));
  return out;
}

export function incoming(base: string, mine: string, theirs: string): Incoming {
  if (mine === theirs) return { kind: "same" };
  if (mine === base) return { kind: "apply", changes: changeSet(mine, theirs), dirtyAfter: false };
  const a = changeSet(base, mine);
  const b = changeSet(base, theirs);
  const baseDoc = textOf(base);
  const ra = lineRanges(baseDoc, a);
  const rb = lineRanges(baseDoc, b);
  for (const [f1, t1] of ra) for (const [f2, t2] of rb) if (f1 <= t2 && f2 <= t1) return { kind: "clash" };
  const changes = b.map(a);
  const merged = changes.apply(textOf(mine)).toString();
  return { kind: "apply", changes, dirtyAfter: merged !== theirs };
}

/** The ranges of the new document a change set inserted, to show them. */
export function insertedRanges(cs: ChangeSet): { from: number; to: number }[] {
  const out: { from: number; to: number }[] = [];
  cs.iterChangedRanges((_fA, _tA, fromB, toB) => out.push({ from: fromB, to: toB }));
  return out;
}
