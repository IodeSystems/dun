// A background job in the tool window (docs/desk-sections.md "Background:
// viewable and terminable"; opened from the Background section): its
// command, formatted as a call's is (argfmt.ts), its state and time, its
// output so far, read again every OUTPUT_MS while it runs (_dun/job/output:
// its log's end), and Kill: the job and everything it started (/jobs kill,
// the process group; _dun/job/kill), when the agent offers it and the job
// is the session's own. Its state is the session's job list, live
// (session_info_update _meta.dun.jobs): the session is held while the
// window is open.

import { useEffect, useState } from "react";
import { sessionKey } from "../hosts";
import * as store from "../store";
import { CopyText } from "./ToolWin";
import { MakerLink } from "./maker";
import { durText } from "./groups";
import { useTick } from "./Think";
import { commandShown } from "./argfmt";
import "./toolwin.css";

type ToolWinProps = Extract<store.Win, { kind: "tool" }>;

export const OUTPUT_MS = 2000;

const stateWord: Record<string, string> = { running: "running", done: "done", failed: "✕ failed", stopped: "stopped" };

const clock = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

export function JobView({ win, job }: { win: ToolWinProps; job: { id: number; owner: string } }) {
  const skey = sessionKey(win.host, win.agent, win.sessionId);
  const s = store.useStore((x) => x.sessions[skey]);
  const j = s?.jobs?.find((x) => x.id === job.id && x.owner === job.owner);
  const [out, setOut] = useState<{ text: string; truncated: boolean; state?: string; cmd?: string } | null>(null);
  const [killing, setKilling] = useState(false);
  const running = j ? j.state === "running" : out?.state === "running" || out === null;
  useTick(running);
  const connOpen = store.useStore((x) => x.conns[`${win.host}/${win.agent}`] === "open");

  // The output: read now, then every OUTPUT_MS while it runs, and once more when it ends.
  useEffect(() => {
    let live = true;
    const read = async () => {
      const o = await store.jobOutput(win.host, win.agent, win.sessionId, job);
      if (live && o) setOut(o);
    };
    void read();
    if (!running) return () => void (live = false);
    const t = setInterval(() => void read(), OUTPUT_MS);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [win.host, win.agent, win.sessionId, job.id, job.owner, running, connOpen]);

  const cmd = j?.cmd ?? "";
  const state = j?.state ?? out?.state;
  const started = j ? Date.parse(j.started) : NaN;
  const ended = j?.ended ? Date.parse(j.ended) : running ? Date.now() : NaN;
  const took = Number.isFinite(started) && Number.isFinite(ended) ? durText(ended - started) : "";
  const canKill = running && job.owner === "main" && !!store.jobMethodOf(win.host, win.agent, "dun/jobKill");
  const kill = async () => {
    setKilling(true);
    await store.killJob(win.host, win.agent, win.sessionId, job);
    setKilling(false);
  };
  if (!s && !out) return <div className="pane toolWin muted">Loading the session…</div>;
  const bad = state === "failed";
  return (
    <div className="pane toolWin">
      <div className="twHead">
        <span className="tkind run">run</span>
        <span className="twName mono">
          job #{job.id}
          {job.owner !== "main" ? " · " + job.owner : ""}
        </span>
        <span className="twTitle">{cmd}</span>
        <MakerLink win={win} owner={job.owner} />
      </div>
      <div className="twMeta">
        {state && <span className={"tstat " + (bad ? "failed" : state === "running" ? "in_progress" : "completed")}>{stateWord[state] ?? state}</span>}
        {Number.isFinite(started) && <span>started {clock(started)}</span>}
        {took && <span>{running ? "for " + took : took}</span>}
        {j?.step && <span>step {j.step}</span>}
      </div>

      {canKill && (
        <div className="twEnd">
          <span className="twReason muted">Ends the job and everything it started.</span>
          <button type="button" className="primary" disabled={killing} title="Kill the job's process group, as /jobs kill does" onClick={() => void kill()}>
            {killing ? "Killing…" : "Kill"}
          </button>
        </div>
      )}

      <div className="twSec">
        <span>Command</span>
        {cmd && <CopyText text={cmd} what="command" />}
      </div>
      {cmd ? <pre className="twPre mono">$ {commandShown(cmd)}</pre> : <div className="muted">Not known yet.</div>}

      <div className="twSec">
        <span>Output{out?.truncated ? " (the end)" : ""}</span>
        {out?.text && <CopyText text={out.text} what="output" />}
      </div>
      {out?.text ? <pre className="twPre twOut mono">{out.text.replace(/\n+$/, "")}</pre> : <div className="muted">{out === null && !store.jobMethodOf(win.host, win.agent, "dun/jobOutput") ? "This agent does not show a job's output." : running ? "None yet." : "None."}</div>}
      {j?.exit !== undefined && <div className={"twExit" + (j.exit === 0 ? "" : " bad")}>exit {j.exit}</div>}
    </div>
  );
}
