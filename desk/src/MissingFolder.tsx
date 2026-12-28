// A session's folder that is not there (folders.ts): the picker asks before
// the start, the session window when a start failed on it. Missing: "<dir>
// doesn't exist on <host>." with the create (primary, right) and Cancel; a
// host without the route says it needs an update and gives the mkdir line
// with Copy. A file there: "<dir> is a file, not a folder.", no create.

import { useEffect, useState, type ReactNode } from "react";
import { folderState, makeFolder, mkdirLine, type FolderState } from "./folders";
import { CommandBlock } from "./relay/hoststatus";

export function MissingFolder({ host, cwd, state, action, again, onMade, onCancel }: {
  host: string;
  cwd: string;
  state: "missing" | "file";
  /** The create's words: "Create it and start", "Create it and retry". */
  action: string;
  /** The primary once the person made it themselves: "Start session here", "Retry". */
  again: string;
  /** The folder was made (or the person says they made it): start there. */
  onMade: () => void;
  onCancel?: () => void;
}) {
  const [old, setOld] = useState(false);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const create = async () => {
    setBusy(true);
    setErr("");
    const m = await makeFolder(host, cwd);
    setBusy(false);
    if ("made" in m) onMade();
    else if ("old" in m) setOld(true);
    else setErr(m.error);
  };
  return (
    <div className="approve" role="alertdialog" aria-label="The folder is not there">
      <p>{state === "file" ? `${cwd} is a file, not a folder.` : `${cwd} doesn't exist on ${host}.`}</p>
      {old && (
        <>
          <p>This host's dun-acp can't create folders; it needs an update.</p>
          <CommandBlock c={{ label: "Or run:", line: mkdirLine(cwd) }} />
        </>
      )}
      {err && <p className="hostErr small">{err}</p>}
      <div className="sysButtons">
        {onCancel && (
          <button type="button" onClick={onCancel}>
            Cancel
          </button>
        )}
        {state === "missing" &&
          (old ? (
            <button type="button" className="primary" onClick={onMade}>
              {again}
            </button>
          ) : (
            <button type="button" className="primary" autoFocus disabled={busy} onClick={() => void create()}>
              {action}
            </button>
          ))}
      </div>
    </div>
  );
}

/**
 * A start that failed on its folder (folders.ts noFolder): what is at cwd,
 * asked once; missing or a file, MissingFolder with "Create it and retry";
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
  if (st === "missing" || st === "file") return <MissingFolder host={host} cwd={cwd} state={st} action="Create it and retry" again="Retry" onMade={onRetry} />;
  return <>{children}</>;
}
