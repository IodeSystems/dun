// Whether a session's sub-agents work, or wait on the person (Carl
// 2026-12-18: "since all subagents are implemented via plan nodes ... show
// the working agents"; docs/decisions.md "The plan sheet shows its
// sub-agents; the side bar's dot says they work"). From what Background
// already reads (background.ts, GET /h/<host>/background): dund's
// sub-agent rows, listed while they work (state busy) or ask the person
// (asking), and the running sub-agent tool calls of a held session (Claude
// Code's Task). No read of its own: it follows Background's.

import { useSyncExternalStore } from "react";
import { hostItems, subscribeBackground, type BgItem } from "./background";
import { subOf } from "../address";

export interface Work {
  busy: boolean; // a sub-agent under it works
  asking: boolean; // one waits on the person
}

export const idle: Work = { busy: false, asking: false };

/** A sub-agent's session's parent by its id, "<parent>.<n>" (the one shape read, address.ts subOf). */
const up = (id: string) => subOf(id)?.parent;

/** What a row says of its sub-agent: a tool call runs; dund's row is busy or asking. */
function workOf(it: BgItem): Work {
  if (it.call) return { busy: true, asking: false };
  return { busy: it.state === "busy", asking: it.state === "asking" };
}

/**
 * The work under session id on a host's rows: its sub-agents', at any
 * depth (a sub-agent's own sub-agents are "<id>.<n>.<m>", whose parent is
 * "<id>.<n>": by each row's parent and by the id itself, as a middle one
 * that is idle is not listed). With self, the session's own row counts too
 * (a plan step's sub-agent: it and what it started).
 */
export function workUnder(items: BgItem[], id: string, self = false): Work {
  const subs = items.filter((it) => it.kind === "agent");
  const parentOf = new Map<string, string | undefined>();
  for (const it of subs) if (!it.call) parentOf.set(it.sessionId, it.parent);
  const under = (it: BgItem): boolean => {
    if (self && !it.call && it.sessionId === id) return true;
    const seen = new Set<string>();
    const next = [it.parent, it.call ? undefined : up(it.sessionId)];
    while (next.length) {
      const p = next.pop();
      if (!p || seen.has(p)) continue;
      if (p === id) return true;
      seen.add(p);
      next.push(parentOf.get(p), up(p));
    }
    return false;
  };
  const w = { busy: false, asking: false };
  for (const it of subs) {
    if (!under(it)) continue;
    const x = workOf(it);
    w.busy ||= x.busy;
    w.asking ||= x.asking;
  }
  return w;
}

/** The work under session id on host, as Background last read it (re-rendered when it reads again). */
export function useWork(host: string, id: string, self = false): Work {
  const items = useSyncExternalStore(subscribeBackground, () => hostItems(host));
  return workUnder(items, id, self);
}

/** The work's word: waiting on you outranks working; "" when neither. */
export const workWord = (w: Work) => (w.asking ? "waiting on you" : w.busy ? "working" : "");
