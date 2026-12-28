// Usage & Cost figures (usage/UsageWin.tsx): what the host's /usage route
// answers from the stats ledger (internal/acpgw/usage.go, harness.UsageTotals).
// A figure is a session, a run (one turn of a session) or a period, each
// with its tokens and cost as the ledger reported them. This model draws
// no figure the route did not send: an absent optional field stays absent
// (no cost becomes "not reported", never 0), and no total is computed
// from the token counts. Read by the host's gat queries where the path
// serves /api/ (usageRead), the same answers.

import { hostPath, sessionName } from "../hosts";
import { gwFetch } from "../net";
import { gql, orOld, routeShape, toLong } from "../gql/client";
import { UsageChatDocument, UsagePeriodDocument, UsageRunDocument, UsageSessionDocument, UsageSpendDocument } from "../gql/graphql";

/** One figure of the stats ledger, as /usage answers it. Optional fields
 * are present only when the route sent them: a figure with no costed
 * round carries no cost, no currency and no costed count. */
export interface UsageTotals {
  session?: string;
  turn?: number;
  since?: string; // RFC 3339
  until?: string; // RFC 3339
  rounds: number;
  prompt: number;
  cached: number;
  cacheWrite?: number;
  completion: number;
  cost?: number;
  currency?: string;
  costed?: number; // rounds whose cost was reported
  mixed?: boolean; // costed rounds in more than one currency: cost is one currency only
  costs?: Record<string, number>; // when mixed: each currency's own sum, none added to another
}

/** What the person chooses to look at: a session, one of its runs, or a period. */
export type UsageChoice =
  | { kind: "session"; session: string }
  | { kind: "run"; session: string; turn: number }
  | { kind: "period"; since: string; until?: string };

const isNum = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v);
const isStr = (v: unknown): v is string => typeof v === "string" && v !== "";

/** A /usage answer, checked: undefined when it is not a figure. Optional
 * fields are copied only when present with the right type, so a figure
 * the ledger did not report stays unreported. */
export function toUsageTotals(raw: unknown): UsageTotals | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const r = raw as Record<string, unknown>;
  if (!isNum(r.rounds) || !isNum(r.prompt) || !isNum(r.cached) || !isNum(r.completion)) return undefined;
  const t: UsageTotals = { rounds: r.rounds, prompt: r.prompt, cached: r.cached, completion: r.completion };
  if (isStr(r.session)) t.session = r.session;
  if (isNum(r.turn)) t.turn = r.turn;
  if (isStr(r.since)) t.since = r.since;
  if (isStr(r.until)) t.until = r.until;
  if (isNum(r.cache_write)) t.cacheWrite = r.cache_write;
  if (isNum(r.cost)) t.cost = r.cost;
  if (isStr(r.currency)) t.currency = r.currency;
  if (isNum(r.costed)) t.costed = r.costed;
  if (r.mixed === true) t.mixed = true;
  if (t.mixed && r.costs && typeof r.costs === "object") {
    const costs: Record<string, number> = {};
    for (const [k, v] of Object.entries(r.costs as Record<string, unknown>)) if (isNum(v)) costs[k] = v;
    if (Object.keys(costs).length) t.costs = costs;
  }
  return t;
}

/** The query a choice asks /usage for. */
export function usageQuery(choice: UsageChoice): string {
  const q = new URLSearchParams({ kind: choice.kind });
  if (choice.kind === "session") q.set("session", choice.session);
  if (choice.kind === "run") {
    q.set("session", choice.session);
    q.set("turn", String(choice.turn));
  }
  if (choice.kind === "period") {
    q.set("since", choice.since);
    if (choice.until) q.set("until", choice.until);
  }
  return q.toString();
}

/** A figure's Long fields, at any depth (gat's decimal strings). */
const usageLongs = ["turn", "rounds", "prompt", "cached", "cache_write", "completion", "costed"] as const;

/** The op of a /usage query: its kind's query and variables (undefined: an unknown kind, the route's to refuse). */
function usageOp(q: URLSearchParams): (host: string) => Promise<unknown> {
  const v = (k: string) => q.get(k) ?? undefined;
  const one = <T>(p: Promise<{ dun: { v1: T } }>) => p.then((d) => routeShape<unknown>(Object.values(d.dun.v1 as object)[0], usageLongs));
  switch (q.get("kind")) {
    case "session":
      return (h) => one(gql(h, UsageSessionDocument, { session: v("session") ?? "" }));
    case "run":
      return (h) => one(gql(h, UsageRunDocument, { session: v("session") ?? "", turn: toLong(Number(v("turn")) || 0) }));
    case "period":
      return (h) => one(gql(h, UsagePeriodDocument, { since: v("since") ?? "", until: v("until") }));
    case "chat":
      return (h) => one(gql(h, UsageChatDocument, { session: v("session") ?? "", since: v("since"), until: v("until") }));
    case "spend":
      return (h) => one(gql(h, UsageSpendDocument, { since: v("since"), until: v("until") }));
  }
  return () => Promise.reject(new Error("kind must be session, run, period, chat or spend"));
}

/**
 * host's answer to a /usage query, in the route's JSON: its kind's query
 * where the path serves /api/ (gql/client.ts orOld), else GET /usage.
 * Throws the host's words on a refusal.
 */
export async function usageRead(host: string, query: string): Promise<unknown> {
  return orOld(host, () => usageOp(new URLSearchParams(query))(host), async () => {
    const r = await gwFetch(hostPath(host, `usage?${query}`), { credentials: "same-origin" });
    if (!r.ok) throw new Error((await r.text().catch(() => "")).trim() || `the host answered ${r.status}`);
    return r.json();
  });
}

/** Fetch a figure from the host. Throws on a non-OK answer or one that
 * is not a figure, so the window shows the failure instead of a figure. */
export async function fetchUsage(host: string, choice: UsageChoice): Promise<UsageTotals> {
  const t = toUsageTotals(await usageRead(host, usageQuery(choice)));
  if (!t) throw new Error("the host answered no usage figure");
  return t;
}

/** The cost as the window shows it: "not reported" when the ledger
 * reported no cost, else the number in the currency the route sent. */
export function costText(t: UsageTotals): string {
  if (t.cost === undefined) return "not reported";
  const n = t.cost.toFixed(4).replace(/(\.\d*?)0+$/, "$1").replace(/\.$/, "");
  return t.currency ? `${n} ${t.currency}` : n;
}

/** A figure's rows, in order: only the figures the route sent, plus the
 * cost row, which reads "not reported" where there is none. */
export function figureRows(t: UsageTotals): { label: string; value: string }[] {
  const rows: { label: string; value: string }[] = [
    { label: "Rounds", value: String(t.rounds) },
    { label: "Prompt tokens", value: String(t.prompt) },
    { label: "Cached tokens", value: String(t.cached) },
  ];
  if (t.cacheWrite !== undefined) rows.push({ label: "Cache write tokens", value: String(t.cacheWrite) });
  rows.push({ label: "Completion tokens", value: String(t.completion) });
  rows.push({ label: "Cost", value: costText(t) });
  if (t.costed !== undefined) rows.push({ label: "Costed rounds", value: String(t.costed) });
  return rows;
}

/** The note for a mixed-currency figure: its cost covers one currency
 * only; the route folded no other currency into it. */
export const mixedNote = (t: UsageTotals): string | undefined =>
  t.mixed ? "Cost is in one currency only; rounds in other currencies are not included." : undefined;

/** A choice named for the window's heading. */
export function figureTitle(choice: UsageChoice): string {
  if (choice.kind === "session") return `Session ${choice.session}`;
  if (choice.kind === "run") return `Run ${choice.turn} of session ${choice.session}`;
  return choice.until ? `Period ${choice.since} to ${choice.until}` : `Period since ${choice.since}`;
}

/** The sessions on a host, by id, named as the desk names them. */
export function sessionsOnHost(host: string, sessions: Record<string, { host: string; id: string; title?: string; cwd: string }>): { id: string; name: string }[] {
  const byId = new Map<string, { id: string; name: string }>();
  for (const s of Object.values(sessions ?? {})) {
    if (s.host !== host || !s.id || byId.has(s.id)) continue;
    byId.set(s.id, { id: s.id, name: sessionName(s) });
  }
  return [...byId.values()].sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
}
