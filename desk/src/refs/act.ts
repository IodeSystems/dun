// What opening a resolved candidate does (docs/dun-acp.md "Links resolve to
// previews"): an HTML file or a loopback port in a preview window, a text
// file in the editor (at its line), a folder or another file in the files
// window. An image opens the viewer, which is the caller's (a React state).

import { openFile, openFiles } from "../editor/open";
import { portAllowed } from "../preview/allow";
import { canForward, openForwarded } from "../preview/forward";
import { openLocal, thisMachine } from "../preview/local";
import { openPreview } from "../preview/open";
import type { Answer } from "./resolve";
import type { Cand } from "./scan";

const dirOf = (p: string) => p.slice(0, Math.max(1, p.lastIndexOf("/")));

/** The files window's root for path: the session's folder when it holds it, else the path's own folder. */
export function rootFor(cwd: string, dir: string): string {
  const c = cwd.replace(/\/+$/, "");
  return c && (dir === c || dir.startsWith(c + "/")) ? c : dir;
}

/** Opens what a answers for c; false for an image (the caller shows it) or nothing to open. */
export function act(host: string, cwd: string, c: Cand, a: Answer): boolean {
  if (!a.ok) return false;
  switch (a.kind) {
    case "html":
      openPreview(host, { path: a.path! });
      return true;
    case "app":
      // On this machine: the port itself, in a tab (preview/local.ts).
      // Elsewhere, a port the person let the desk show: forwarded to
      // this machine's dun-acp and opened there (preview/forward.ts);
      // else the preview, which asks first.
      if (thisMachine(host)) openLocal(a.port!, a.urlPath);
      else if (canForward(host) && portAllowed(host, a.port!)) openForwarded(host, a.port!, a.urlPath).catch(() => openPreview(host, { port: a.port!, urlPath: a.urlPath }));
      else openPreview(host, { port: a.port!, urlPath: a.urlPath });
      return true;
    case "text":
      openFile(host, a.path!, { line: c.kind === "path" ? c.line : undefined });
      return true;
    case "dir":
      openFiles(host, rootFor(cwd, a.path!), a.path!);
      return true;
    case "other": {
      const d = dirOf(a.path!);
      openFiles(host, rootFor(cwd, d), d);
      return true;
    }
  }
  return false;
}

/**
 * Why the host will not open a path (an answer's why, internal/acpgw/
 * preview.go resolvePath), in plain words: "Not found on box", "Outside
 * this chat's folders".
 */
export function whyWords(why: string | undefined, host: string): string {
  switch (why) {
    case "not found":
      return `Not found on ${host}`;
    case "outside the session's folders":
    case "outside the session's folders and dun's output":
      return "Outside this chat's folders";
    case "a relative path and no session folder":
      return "This chat has no folder to look in";
    case "not answered":
      return `${host} did not answer`;
  }
  return why ? `${host} can't open it: ${why}` : `${host} can't open it`;
}

/** A short description of an answer: "HTML · 2.1 KB", "localhost:5173 · open on box". */
export function describe(a: Answer, host: string): string {
  const parts: string[] = [];
  if (a.kind === "app") parts.push(`a page on ${host}'s localhost:${a.port}`);
  else if (a.size !== undefined) parts.push(size(a.size));
  if (a.proxied) parts.push(`open on ${host}`);
  else if (a.cached) parts.push(`kept on ${host}`);
  return parts.join(" · ");
}

export function size(n: number): string {
  if (n < 1024) return n + " B";
  if (n < 1 << 20) return (n / 1024).toFixed(1) + " KB";
  return (n / (1 << 20)).toFixed(1) + " MB";
}
