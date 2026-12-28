// A host's failed reads (docs/dun-acp.md "A window per host (as built)",
// "Failed reads"): the desk's reads of a host (its updates, its details,
// its shares, what its files are, whether a folder is there) report here when they fail and when
// they work. The host's window shows one line per kind that failed, with
// the host's version when known, until the next read of that kind works.
// The one place a read's error goes; the readers keep no error of their own.

import { useSyncExternalStore } from "react";
import { GqlError, hostVersion, NoAPI } from "./gql/client";
import { NO_ANSWER } from "./updates";
import { unstableOf } from "./version";

/** What was read: updates (/updates), details (/host), shares (/shares), files (/resolve), folders (/fs/dirs). */
export type ReadKind = "updates" | "details" | "shares" | "files" | "folders";

/** The kinds in the order their lines show, and what each line names. */
const WHAT: [ReadKind, string][] = [
  ["updates", "updates"],
  ["details", "this host's details"],
  ["shares", "shares"],
  ["files", "files"],
  ["folders", "folders"],
];

/** host → kind → its line. */
const fails = new Map<string, Map<ReadKind, string>>();
const subs = new Set<() => void>();
let version = 0;

function changed() {
  version++;
  for (const f of subs) f();
}

/**
 * Why a read failed, in plain words: an older host (no route: a 404, a
 * 405, no /api/) "is on <version> and needs an update", another status
 * "<status> from the host", no answer, else the host's message.
 */
export function failWords(e: unknown, ver = ""): string {
  const status = e instanceof NoAPI ? 404 : e instanceof GqlError ? e.status : undefined;
  if (status === 404 || status === 405) return ver ? `this host is on ${unstableOf(ver)?.version ?? ver} and needs an update` : "this host's dun-acp is older and needs an update";
  if (status) return `${status} from the host`;
  if (e instanceof TypeError || (e instanceof Error && e.message === NO_ANSWER)) return "no answer from the host";
  return (e instanceof Error && e.message) || "no reason given";
}

/** A read of kind from host failed with e: its line is "Couldn't read <what>: <why>". */
export function readFailed(host: string, kind: ReadKind, e: unknown) {
  const line = `Couldn't read ${WHAT.find(([k]) => k === kind)![1]}: ${failWords(e, hostVersion(host))}`;
  let m = fails.get(host);
  if (!m) fails.set(host, (m = new Map()));
  if (m.get(kind) === line) return;
  m.set(kind, line);
  changed();
}

/** A read of kind from host worked: its line goes. */
export function readWorked(host: string, kind: ReadKind) {
  if (!fails.get(host)?.delete(kind)) return;
  changed();
}

/** host's lines, one per kind that failed, in WHAT's order. */
export function readFails(host: string): string[] {
  const m = fails.get(host);
  return m ? WHAT.flatMap(([k]) => (m.has(k) ? [m.get(k)!] : [])) : [];
}

/** readFails(host), drawn again when it changes. */
export function useReadFails(host: string): string[] {
  useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => version,
    () => version,
  );
  return readFails(host);
}

/** A test's: forgets every failure. */
export function resetReadFails() {
  fails.clear();
  changed();
}
