// A session's folder that is not there (folders.ts): the picker asks before
// the start, the session window when a start failed on it. Missing: "<dir>
// doesn't exist on <host>."; a host without the route says it needs an
// update and gives the mkdir line with Copy; a file there: "<dir> is a
// file, not a folder.". The line has no buttons of its own in the picker:
// its footer's Cancel and primary ("Create directories and start session
// here") stay the only ones. The session window's: "Create directories
// and retry".

import { useEffect, useState, type ReactNode } from "react";
import { folderState, makeFolder, mkdirLine, type FolderState } from "./folders";
import { CommandBlock } from "./relay/hoststatus";

/** The create: makeFolder, then onMade; old, a host without the route; err, the host's refusal. */
export function useMakeFolder(host: string, cwd: string, onMade: () => void) {
  const [old, setOld] = useState(false);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setOld(false);
    setErr("");
  }, [host, cwd]);
  const create = async () => {
    setBusy(true);
    setErr("");
    const m = await makeFolder(host, cwd);
    setBusy(false);
    if ("made" in m) onMade();
    else if ("old" in m) setOld(true);
    else setErr(m.error);
  };
  return { old, err, busy, create };
}

/**
 * The line: missing or a file; an older host's update and mkdir line with
 * Copy; the host's refusal. Its buttons are the caller's: the picker's
 * footer, the session window's children.
 */
export function MissingFolder({ host, cwd, state, old, err, children }: { host: string; cwd: string; state: "missing" | "file"; old: boolean; err: string; children?: ReactNode }) {
  return (
    <div className="approve" role="alert" aria-label="The folder is not there">
      <p>{state === "file" ? `${cwd} is a file, not a folder.` : `${cwd} doesn't exist on ${host}.`}</p>
      {old && (
        <>
          <p>This host's dun-acp can't create folders; it needs an update.</p>
          <CommandBlock c={{ label: "Or run:", line: mkdirLine(cwd) }} />
        </>
      )}
      {err && <p className="hostErr small">{err}</p>}
      {children}
    </div>
  );
}

/**
 * A start that failed on its folder (folders.ts noFolder): what is at cwd,
 * asked once; missing or a file, MissingFolder with "Create directories and retry";
 * else children, the start's own error line.
 */
export function FailedOnFolder({ host, cwd, onRetry, children }: { host: string; cwd: string; onRetry: () => void; children: ReactNode }) {
  const [st, setSt] = useState<FolderState | null>(null);
  useEffect(() => {
    let live = true;
    void folderState(host, cwd).then((v) => live && setSt(v));
    return () => {
      live = false;
    };
  }, [host, cwd]);
  const mk = useMakeFolder(host, cwd, onRetry);
  if (st !== "missing" && st !== "file") return <>{children}</>;
  return (
    <MissingFolder host={host} cwd={cwd} state={st} old={mk.old} err={mk.err}>
      {st === "missing" && (
        <div className="sysButtons">
          <button type="button" className="primary" disabled={mk.busy} onClick={() => void (mk.old ? onRetry() : mk.create())}>
            {mk.old ? "Retry" : "Create directories and retry"}
          </button>
        </div>
      )}
    </MissingFolder>
  );
}
