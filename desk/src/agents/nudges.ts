// A host's dun knobs the settings set (docs/dun-acp.md "Sub-agents at
// once"): GET and POST /nudges, the ops nudges and setNudge where the path
// serves /api/. The gateway writes dun's config.json through `dun nudges
// set|reset`'s code; running sessions read a value within a second.

import { gwFetch } from "../net";
import { hostPath } from "../hosts";
import { gql, orOld, routeShape, toLong } from "../gql/client";
import { NudgesDocument, SetNudgeDocument } from "../gql/graphql";

/** One knob as a session on the host reads it now. */
export interface NudgeSetting {
  key: string;
  value: number;
  default: number;
  /** default, file (set here or by dun nudges set) or env. */
  source: "default" | "file" | "env" | string;
  /** The env var that sets it; set, it wins over the file. */
  env: string;
  min: number;
  max: number;
}

export interface NudgesAnswer {
  settings: NudgeSetting[];
  message?: string;
}

const LONGS = ["value", "default", "min", "max"] as const;

async function route(host: string, method: string, body?: unknown): Promise<NudgesAnswer | null> {
  const init: RequestInit = { method, credentials: "same-origin" };
  if (body !== undefined) {
    init.headers = { "Content-Type": "application/json" };
    init.body = JSON.stringify(body);
  }
  const r = await gwFetch(hostPath(host, "nudges"), init);
  if (r.status === 404 && method === "GET") return null;
  if (!r.ok) throw new Error((await r.text()).trim() || `nudges: ${r.status}`);
  return r.json();
}

/** host's knobs; null from a gateway older than /nudges. */
export function getNudges(host: string): Promise<NudgesAnswer | null> {
  return orOld(
    host,
    () => gql(host, NudgesDocument, {}).then((d) => routeShape<NudgesAnswer>(d.dun.v1.nudges, LONGS)),
    () => route(host, "GET"),
  );
}

/** Saves key = value on host (reset: removes it, the default again). */
export async function setNudge(host: string, key: string, v: number | "reset"): Promise<NudgesAnswer> {
  const body = v === "reset" ? { key, reset: true } : { key, value: v };
  const vars = v === "reset" ? { key, reset: true } : { key, value: toLong(v) };
  const a = await orOld(
    host,
    () => gql(host, SetNudgeDocument, { body: vars }).then((d) => routeShape<NudgesAnswer>(d.dun.v1.setNudge, LONGS)),
    () => route(host, "POST", body),
  );
  return a as NudgesAnswer;
}
