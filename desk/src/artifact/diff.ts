// What changed in a working copy from its original (artifact/DocumentPane.tsx):
// a line diff for a text, and for an image set which names are new and
// which are gone. Pure, so tested.

export type DiffLine = { op: "same" | "add" | "del"; text: string };

/** The most lines compared (a longest common subsequence costs their product). */
export const DIFF_MAX_LINES = 3000;

/** a's lines to b's: kept, added and removed, in order; null when either is too long to compare. */
export function lineDiff(a: string, b: string): DiffLine[] | null {
  const x = a.split("\n");
  const y = b.split("\n");
  if (x.length > DIFF_MAX_LINES || y.length > DIFF_MAX_LINES) return null;
  // The common head and tail first: most revisions touch a few lines.
  let h = 0;
  while (h < x.length && h < y.length && x[h] === y[h]) h++;
  let t = 0;
  while (t < x.length - h && t < y.length - h && x[x.length - 1 - t] === y[y.length - 1 - t]) t++;
  const xs = x.slice(h, x.length - t);
  const ys = y.slice(h, y.length - t);
  const n = xs.length;
  const m = ys.length;
  const L: Uint32Array[] = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = xs[i] === ys[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const out: DiffLine[] = x.slice(0, h).map((text) => ({ op: "same", text }));
  let i = 0;
  let j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && xs[i] === ys[j]) {
      out.push({ op: "same", text: xs[i] });
      i++;
      j++;
    } else if (j < m && (i === n || L[i][j + 1] >= L[i + 1][j])) out.push({ op: "add", text: ys[j++] });
    else out.push({ op: "del", text: xs[i++] });
  }
  for (const text of x.slice(x.length - t)) out.push({ op: "same", text });
  return out;
}

/** How many lines a diff adds and removes. */
export function diffCounts(d: DiffLine[]): { add: number; del: number } {
  let add = 0;
  let del = 0;
  for (const l of d) if (l.op === "add") add++;
  else if (l.op === "del") del++;
  return { add, del };
}

export const baseName = (p: string) => p.slice(p.lastIndexOf("/") + 1);

/** An image set against its original names: the current ones not in it are new, the originals not current are removed. */
export function setDiff(current: string[], original: string[]): { added: string[]; removed: string[] } {
  const cur = current.map(baseName);
  const orig = original.map(baseName);
  return { added: cur.filter((n) => !orig.includes(n)), removed: orig.filter((n) => !cur.includes(n)) };
}
