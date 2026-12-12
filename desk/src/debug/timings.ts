// A session's ACP timings for the debug panel's Timings tab (store.ts
// calls these): session/new's round trip, its first update, dun's startup
// and turn phases (session_info_update's _meta["dun/phases"], docs/acp.md
// "Startup phases"; absent from an older dun), and each turn's prompt to
// first chunk. A few assignments each; nothing renders.

import { rec, ROOT, type SessionTiming } from "./recorder";

/** How a session is named in a report: its agent, host and the id's start. */
export const sessionLabel = (host: string, agent: string, id: string) => `${agent} @ ${host} · ${String(id).slice(0, 8)}`;

const started = new Map<string, number>(); // label → session/new's start
const turnAt = new Map<string, number>(); // label → the open turn's start

export function newStart(): number {
  return rec.now();
}

export function newDone(host: string, agent: string, id: string, t0: number) {
  const label = sessionLabel(host, agent, id);
  const s = rec.session(label);
  s.newMs = rec.now() - t0;
  if (s.firstUpdateMs === undefined) started.set(label, t0);
}

function phases(m: any): SessionTiming["startup"] | undefined {
  if (!m || typeof m !== "object" || typeof m.scope !== "string") return undefined;
  return { running: typeof m.running === "string" ? m.running : undefined, elapsedMs: Number(m.elapsedMs) || 0, done: !!m.done, summary: typeof m.summary === "string" ? m.summary.slice(0, 300) : undefined };
}

/** A notification for a session (store.ts onNotify). */
export function note(host: string, agent: string, method: string, p: any) {
  if (method !== "session/update" || !p?.sessionId) return;
  const label = sessionLabel(host, agent, p.sessionId);
  const t0 = started.get(label);
  if (t0 !== undefined) {
    started.delete(label);
    rec.session(label).firstUpdateMs = rec.now() - t0;
  }
  const u = p.update;
  if (u?.sessionUpdate === "session_info_update") {
    const ph = phases(u?._meta?.["dun/phases"]);
    if (ph) {
      const s = rec.session(label);
      if (u._meta["dun/phases"].scope === "startup") s.startup = ph;
      else s.turn = ph;
    }
  } else if (u?.sessionUpdate === "agent_message_chunk" || u?.sessionUpdate === "agent_thought_chunk" || u?.sessionUpdate === "tool_call") {
    const at = turnAt.get(label);
    if (at !== undefined) {
      turnAt.delete(label);
      const s = rec.session(label);
      const t = s.turns[s.turns.length - 1];
      if (t && t.firstChunkMs === undefined) t.firstChunkMs = rec.now() - at;
    }
  }
}

export function promptStart(host: string, agent: string, id: string): () => void {
  const label = sessionLabel(host, agent, id);
  const at = rec.now();
  turnAt.set(label, at);
  const s = rec.session(label);
  const turn: SessionTiming["turns"][number] = { at };
  s.turns.push(turn);
  if (s.turns.length > 50) s.turns.shift();
  return () => {
    turn.totalMs = rec.now() - at;
    turnAt.delete(label);
    rec.gen++;
  };
}

/** The first commit of a session's transcript (prof.tsx). */
export function transcriptCommitted() {
  if (rec.firstSessionRenderMs === undefined) rec.firstSessionRenderMs = rec.now();
}

export { ROOT };
