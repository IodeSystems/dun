// The file finder's matching: a subsequence match scored so that matches
// in the file's name, at the start of a path segment or word, and in runs
// rank first, as in editors' Ctrl+P.

const boundary = new Set(["/", "_", "-", ".", " "]);

/** The score of query in path, or null when it does not match. */
export function score(query: string, path: string): number | null {
  const q = query.toLowerCase().replace(/\s+/g, "");
  if (!q) return 0;
  const p = path.toLowerCase();
  const nameAt = path.lastIndexOf("/") + 1;
  let s = 0;
  let qi = 0;
  let last = -2;
  for (let i = 0; i < p.length && qi < q.length; i++) {
    if (p[i] !== q[qi]) continue;
    let c = 1;
    if (i === last + 1) c += 5; // a run
    if (i === 0 || boundary.has(path[i - 1]) || (path[i] !== p[i] && path[i - 1] === p[i - 1])) c += 4; // a segment's or word's start
    if (i >= nameAt) c += 2; // in the file's name
    s += c;
    last = i;
    qi++;
  }
  if (qi < q.length) return null;
  return s - path.length * 0.01; // shorter paths first among equals
}

/** The best limit paths for query, best first. */
export function rank(query: string, paths: string[], limit = 100): string[] {
  const scored: [number, string][] = [];
  for (const p of paths) {
    const s = score(query, p);
    if (s !== null) scored.push([s, p]);
  }
  scored.sort((a, b) => b[0] - a[0] || a[1].localeCompare(b[1]));
  return scored.slice(0, limit).map((x) => x[1]);
}

/** "src/a.ts:12" is the path and line 12. */
export function splitLine(q: string): { query: string; line?: number } {
  const m = q.match(/^(.*?):(\d+)$/);
  return m ? { query: m[1], line: Number(m[2]) } : { query: q };
}
