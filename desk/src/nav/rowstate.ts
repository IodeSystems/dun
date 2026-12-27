// A session row's second line in the side bar (docs/product.md principle
// 12, "Grouped by responsibility, the folder as context"; Carl 2026-12-26):
// its state first, in a few plain words ("running 4m", "asks you to
// approve", "waiting on fix-login", "done 2h"), then what it last did, and
// its folder last, at the right, muted, cut first. The state is read from
// the row (its activity), the ask layer's parts (askrows.ts, when there
// are any) and what it waits on; nothing is guessed. Pure, so it is tested.

import { folderName } from "../hosts";
import type { NavSession } from "./model";
import type { RowAsk } from "./askrows";

/** How long ago, in the row's few characters: "4m", "2h", "3d"; "" unknown or under a minute. */
export function agoText(at: number | undefined, now: number): string {
  if (!at || !Number.isFinite(at)) return "";
  const m = Math.max(0, Math.round((now - at) / 60000));
  if (m < 1) return ""; // just now: "done", not "done 0m"
  if (m < 60) return `${m}m`;
  if (m < 1440) return `${Math.round(m / 60)}h`;
  return `${Math.round(m / 1440)}d`;
}

/**
 * Row n's state in words: what needs the person (a proposal, a question,
 * a permission), what it waits on (waitOn, a name: "fix-login"), else its
 * own activity; a, the ask layer's parts for it, when there are any.
 */
export function stateWords(n: Pick<NavSession, "activity" | "status" | "at">, a: Pick<RowAsk, "mark" | "needs" | "act" | "meta" | "at"> | undefined, waitOn: string | undefined, needs: boolean, now: number): string {
  if (n.status === "disconnected") return "reconnecting";
  if (needs || n.activity === "waiting") {
    if (a?.act) return a.act.ask.kind === "approve" ? "asks you to approve" : "question";
    return "needs you";
  }
  if (waitOn) return "waiting on " + waitOn;
  const act = a?.mark ?? n.activity;
  switch (act) {
    case "working":
    case "plan-working": {
      const age = a?.meta && a.meta !== "needs you" ? a.meta : "";
      return age ? "running " + age : "running";
    }
    case "scheduled":
      return "scheduled";
    case "done": {
      const ago = agoText(a?.at ?? n.at, now);
      return ago ? "done " + ago : "done";
    }
    case "stopped":
      return "stopped";
    default:
      return "idle";
  }
}

/** A row's folder at the right of its second line: its name ("~" for the host's home), the host after it where two hosts have a folder of that name; the whole path and host for its hover title. */
export interface RowCtx {
  name: string;
  host?: string;
  title: string;
}

/**
 * Each row's folder, by key: ns are every row on the bar (the hosts that
 * share a folder's name are found among them); home, each host's home.
 */
export function rowCtxs(ns: Pick<NavSession, "key" | "s">[], home: (host: string) => string | undefined = () => undefined): Map<string, RowCtx> {
  const nameOf = (n: Pick<NavSession, "s">) => {
    const h = home(n.s.host);
    const cwd = n.s.cwd.replace(/\/+$/, "");
    return h && cwd === h.replace(/\/+$/, "") ? "~" : folderName(n.s.cwd);
  };
  const hosts = new Map<string, Set<string>>();
  for (const n of ns) {
    const k = nameOf(n);
    if (!k) continue;
    (hosts.get(k) ?? hosts.set(k, new Set()).get(k)!).add(n.s.host);
  }
  const out = new Map<string, RowCtx>();
  for (const n of ns) {
    const name = nameOf(n);
    if (!name) continue;
    const c: RowCtx = { name, title: `${n.s.cwd} @ ${n.s.host}` };
    if (hosts.get(name)!.size > 1) c.host = n.s.host;
    out.set(n.key, c);
  }
  return out;
}
