// Stop's two layers (Carl 2026-12-17: "when you stop a session or a
// subagent in desk, offer to just stop the agent, or all downstream tasks
// (count them, subagents, and background tasks)"; docs/dun-acp.md "Stop
// all"). Stop, with something running under the session, asks inline:
// Stop agent (the turn alone: a running command is handed off as a
// background job, sub-agents go on) on the left, Stop all · N on the
// right, with what it ends. With nothing under it, Stop just stops.

import { useState } from "react";
import * as store from "../store";
import type { Downstream } from "../store";

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** "a, b and c". */
function and(parts: string[]): string {
  return parts.length < 2 ? parts.join("") : parts.slice(0, -1).join(", ") + " and " + parts[parts.length - 1];
}

/** The breakdown: "2 sub-agents, 3 commands and 1 tool call". */
export function stopWords(d: Downstream): string {
  const p: string[] = [];
  if (d.agents) p.push(plural(d.agents, "sub-agent", "sub-agents"));
  if (d.commands) p.push(plural(d.commands, "command", "commands"));
  if (d.calls) p.push(plural(d.calls, "tool call", "tool calls"));
  if (d.tasks) p.push(plural(d.tasks, "task", "tasks"));
  return and(p);
}

/** What Stop all does to each kind: "stops the sub-agents, kills the commands". */
export function stopEnds(d: Downstream): string {
  const the = (n: number, one: string, many: string) => (n === 1 ? "the " + one : "the " + many);
  const p: string[] = [];
  if (d.agents) p.push("stops " + the(d.agents, "sub-agent", "sub-agents"));
  if (d.commands) p.push("kills " + the(d.commands, "command", "commands"));
  if (d.calls) p.push("ends " + the(d.calls, "tool call", "tool calls"));
  if (d.tasks) p.push("stops " + the(d.tasks, "task", "tasks"));
  return and(p);
}

/** The press: asks the gateway what runs under the session; nothing, and
 *  plain() stops it at once; something, and the ask shows. */
export function useStopPress(host: string, agent: string, sessionId: string, plain: () => void) {
  const [ask, setAsk] = useState<Downstream | null>(null);
  const [asking, setAsking] = useState(false);
  const press = async () => {
    if (asking || ask) return;
    setAsking(true);
    const d = await store.downstreamOf(host, agent, sessionId);
    setAsking(false);
    if (!d || d.count === 0) plain();
    else setAsk(d);
  };
  return { ask, asking, press, close: () => setAsk(null) };
}

/** The ask: what runs under it, Stop agent, Stop all · N. */
export function StopAsk({ d, what, onAgent, onAll, onClose, busy, err }: { d: Downstream; what: string; onAgent: () => void; onAll: () => void; onClose: () => void; busy?: boolean; err?: string }) {
  return (
    <div
      className="navAsk stopAsk"
      role="group"
      aria-label="Stop"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          onClose();
        }
      }}
    >
      <p className="navAskQ">
        Running under {what}: {stopWords(d)}. Stop all also {stopEnds(d)}.
      </p>
      {err && <p className="navAskErr">{err}</p>}
      <div className="navAskBtns">
        <button type="button" disabled={busy} onClick={onAgent} title="The turn stops; running commands go on as background jobs" autoFocus>
          Stop agent
        </button>
        <button type="button" className="primary" disabled={busy} onClick={onAll}>
          {busy ? "Stopping…" : `Stop all · ${d.count}`}
        </button>
      </div>
    </div>
  );
}
