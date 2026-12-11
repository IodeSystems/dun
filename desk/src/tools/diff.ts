// A line diff for tool calls' edits (ACP's diff content: path, oldText,
// newText), shown as unified hunks with a few lines of context.

export interface Row {
  kind: " " | "+" | "-" | "gap";
  text: string;
  oldNo?: number;
  newNo?: number;
}

const MAX_CELLS = 4_000_000; // the LCS table's size before giving up on it

/** The lines of a and b as kept, removed and added, in order. */
export function lineDiff(a: string[], b: string[]): Row[] {
  let pre = 0;
  while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre++;
  let suf = 0;
  while (suf < a.length - pre && suf < b.length - pre && a[a.length - 1 - suf] === b[b.length - 1 - suf]) suf++;
  const am = a.slice(pre, a.length - suf);
  const bm = b.slice(pre, b.length - suf);
  const rows: Row[] = [];
  for (let i = 0; i < pre; i++) rows.push({ kind: " ", text: a[i], oldNo: i + 1, newNo: i + 1 });
  let oi = pre;
  let ni = pre;
  const del = (t: string) => rows.push({ kind: "-", text: t, oldNo: ++oi });
  const add = (t: string) => rows.push({ kind: "+", text: t, newNo: ++ni });
  const keep = (t: string) => rows.push({ kind: " ", text: t, oldNo: ++oi, newNo: ++ni });
  if (am.length * bm.length > MAX_CELLS) {
    am.forEach(del);
    bm.forEach(add);
  } else {
    // LCS lengths from the end, then a walk from the start.
    const n = am.length;
    const m = bm.length;
    const w = m + 1;
    const L = new Uint32Array((n + 1) * w);
    for (let i = n - 1; i >= 0; i--) {
      for (let j = m - 1; j >= 0; j--) {
        L[i * w + j] = am[i] === bm[j] ? L[(i + 1) * w + j + 1] + 1 : Math.max(L[(i + 1) * w + j], L[i * w + j + 1]);
      }
    }
    let i = 0;
    let j = 0;
    while (i < n && j < m) {
      if (am[i] === bm[j]) {
        keep(am[i]);
        i++;
        j++;
      } else if (L[(i + 1) * w + j] >= L[i * w + j + 1]) del(am[i++]);
      else add(bm[j++]);
    }
    while (i < n) del(am[i++]);
    while (j < m) add(bm[j++]);
  }
  for (let k = a.length - suf; k < a.length; k++) keep(a[k]);
  return rows;
}

/** The changed rows with context lines around them; gaps mark the rest. */
export function hunks(rows: Row[], context = 3): Row[] {
  const near = new Uint8Array(rows.length);
  rows.forEach((r, i) => {
    if (r.kind === " ") return;
    for (let k = Math.max(0, i - context); k <= Math.min(rows.length - 1, i + context); k++) near[k] = 1;
  });
  const out: Row[] = [];
  let skipped = 0;
  rows.forEach((r, i) => {
    if (near[i]) {
      if (skipped) out.push({ kind: "gap", text: `${skipped} unchanged line${skipped === 1 ? "" : "s"}` });
      skipped = 0;
      out.push(r);
    } else skipped++;
  });
  if (skipped && out.length) out.push({ kind: "gap", text: `${skipped} unchanged line${skipped === 1 ? "" : "s"}` });
  return out;
}

/** Text as lines; a final newline ends the last line, it does not add one. */
export function lines(text: string | null | undefined): string[] {
  if (!text) return [];
  const l = text.split("\n");
  if (l[l.length - 1] === "") l.pop();
  return l;
}

/** An edit as rows to show, and its counts. */
export function editRows(oldText: string | null, newText: string): { rows: Row[]; added: number; removed: number; firstLine?: number } {
  const all = lineDiff(lines(oldText), lines(newText));
  let added = 0;
  let removed = 0;
  let firstLine: number | undefined;
  for (const r of all) {
    if (r.kind === "+") added++;
    if (r.kind === "-") removed++;
    if (firstLine === undefined && r.kind !== " ") firstLine = r.newNo ?? (r.oldNo !== undefined ? Math.max(1, r.oldNo) : undefined);
  }
  return { rows: oldText === null ? all : hunks(all), added, removed, firstLine };
}
