// A new session's folder on its host (docs/dun-acp.md "Starting a session
// picks its folder"; Carl 2026-12-28: "creating a new session should offer
// to mkdir -p the directory if it doesn't exist"). Whether it is there is
// GET /fs/dirs (the picker's listing); making it is POST /fs/dirs (mkdir
// -p). A read that fails for another reason goes to the host window's
// failed-read line (readfail.ts) and lets the start go on: the agent then
// says what it found.

import { GqlError } from "./gql/client";
import { hostPath } from "./hosts";
import { gwFetch } from "./net";
import { readFailed, readWorked } from "./readfail";

/** dir: a folder; missing: nothing there; file: a file there; unknown: not read (outside the home, a failure). */
export type FolderState = "dir" | "missing" | "file" | "unknown";

const route = (host: string, path: string) => hostPath(host, "fs/dirs?path=" + encodeURIComponent(path));

/** The mux's own 404, a host with no /fs/ at all, against /fs/dirs's "no such file". */
const noRoute = (body: string) => body.trim() === "404 page not found";

/** What is at path on host. */
export async function folderState(host: string, path: string): Promise<FolderState> {
  let r: Response;
  try {
    r = await gwFetch(route(host, path), { credentials: "same-origin" });
  } catch (e) {
    readFailed(host, "folders", e);
    return "unknown";
  }
  if (r.ok) {
    readWorked(host, "folders");
    return "dir";
  }
  const body = await r.text().catch(() => "");
  // 409: this host's "is a file, not a folder"; 400 "not a directory": an older host's.
  if (r.status === 409 || (r.status === 400 && /not a directory/.test(body))) {
    readWorked(host, "folders");
    return "file";
  }
  if (r.status === 404 && !noRoute(body)) {
    readWorked(host, "folders");
    return "missing";
  }
  if (r.status === 403) return "unknown"; // outside the home: not this read's to judge
  readFailed(host, "folders", new GqlError(body.trim() || `${r.status}`, r.status));
  return "unknown";
}

/** made: the folder is there now; old: the host has no route to make it; error: why not, in the host's words. */
export type Made = { made: true } | { old: true } | { error: string };

/** Makes path and its parents on host (mkdir -p). */
export async function makeFolder(host: string, path: string): Promise<Made> {
  let r: Response;
  try {
    r = await gwFetch(route(host, path), { method: "POST", credentials: "same-origin" });
  } catch {
    return { error: "No answer from the host." };
  }
  if (r.ok) return { made: true };
  // An older host: no POST (405), or its GET's "no such file" (404).
  if (r.status === 404 || r.status === 405) return { old: true };
  return { error: (await r.text().catch(() => "")).trim() || `${r.status} from the host.` };
}

/** The line that makes path in a shell: mkdir -p, the path quoted when it needs it. */
export function mkdirLine(path: string): string {
  return "mkdir -p " + (/^[\w@%+=:,./-]+$/.test(path) ? path : "'" + path.replace(/'/g, `'\\''`) + "'");
}

/** A start's error that says its folder is not there (dun's "cwd is not a directory", another agent's ENOENT). */
export function noFolder(error: string): boolean {
  return /not a directory|no such file or directory|does not exist/i.test(error);
}
