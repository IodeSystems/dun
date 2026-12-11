// Where a link in an agent's message goes: the web (a new tab), a file in
// the session's directory (an editor), or nowhere (a scheme we do not
// follow, such as javascript:).

export type LinkTarget = { kind: "web"; href: string } | { kind: "file"; path: string; line?: number } | null;

const web = /^(https?:|mailto:)/i;
const scheme = /^[a-z][a-z0-9+.-]*:/i;

export function linkTarget(href: string | undefined, cwd: string): LinkTarget {
  const h = (href ?? "").trim();
  if (!h || h.startsWith("#")) return null;
  if (web.test(h)) return { kind: "web", href: h };
  let p = h;
  if (/^file:\/\//i.test(p)) p = p.slice("file://".length);
  else if (scheme.test(p) || p.startsWith("//")) return null;
  try {
    p = decodeURIComponent(p);
  } catch {
    /* kept as written */
  }
  // path:12, path#L12 or path:12:3 go to a line.
  let line: number | undefined;
  const m = /^(.*?)(?::(\d+)(?::\d+)?|#L(\d+)(?:-L?\d+)?)$/.exec(p);
  if (m && m[1]) {
    p = m[1];
    line = Number(m[2] ?? m[3]);
  }
  p = p.replace(/[?#].*$/, "");
  if (!p) return null;
  const abs = p.startsWith("/") ? p : cwd.replace(/\/+$/, "") + "/" + p.replace(/^\.\//, "");
  return { kind: "file", path: normalize(abs), line };
}

/** Resolves . and .. in an absolute path. */
export function normalize(p: string): string {
  const out: string[] = [];
  for (const part of p.split("/")) {
    if (!part || part === ".") continue;
    if (part === "..") out.pop();
    else out.push(part);
  }
  return "/" + out.join("/");
}
