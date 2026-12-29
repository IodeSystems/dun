// The composer's row by icon (docs/dun-acp.md, "The composer's bar";
// the mockups docs/mockups/composer.html and composer-mobile.html): which
// icons a session draws, what each says, the jobs' lines, the context and
// cost's numbers, the model's type-ahead and whether Stop stands in for
// Send. Pure: Composer.tsx and SessionTile.tsx draw it.

import type { ConfigChoice, ConfigOption, Job, Mode, PlanEntry, Usage } from "../session";
import { currentName, layoutConfig, type ConfigLayout } from "../forms/settings";
import { planSummary } from "../tools/plan";

/** n to three significant digits: 812, 47.2k, 263k, 1.05M (a trailing
 *  zero dropped: 12k, 1M). */
export function sig3(n: number): string {
  if (!Number.isFinite(n)) return "0";
  const a = Math.abs(n);
  if (a < 1000) return String(Math.round(n));
  const units: [number, string][] = [
    [1e3, "k"],
    [1e6, "M"],
    [1e9, "G"],
  ];
  let i = 0;
  while (i < units.length - 1 && Math.abs(Number((n / units[i][0]).toPrecision(3))) >= 1000) i++;
  const [d, u] = units[i];
  return String(Number((n / d).toPrecision(3))) + u;
}

/** A cost as the row shows it: short — the currency's own unit, one or two
 *  decimals ($0.31, $12.40, 4.7 credits), "≈" for an estimate. Never a
 *  long string of decimals: a cent is enough precision to act on (Carl
 *  2026-12-17). */
export function shortCost(c: NonNullable<Usage["cost"]>): string {
  const digits = Math.abs(c.amount) < 1 ? 2 : 0;
  return (c.estimate ? "≈ " : "") + usd(c.amount, c.currency, digits);
}

/** An amount in its currency, at most two decimals, no thousands
 *  separators: "$0.31", "$12", "4.7 credits". */
export function usd(n: number, currency: string, digits: number): string {
  const code = currency || "USD";
  const sign = n < 0 ? "-" : "";
  const v = Math.abs(n).toFixed(digits);
  return code === "USD" ? `${sign}$${v}` : `${sign}${v} ${code}`;
}

/** The context and cost's numbers: the tokens used to three digits and the
 *  cost; and the tooltip that says it all. No percentage (Carl 2026-12-17:
 *  the context % is noise; the tokens say it, and the bar still shows how
 *  full it is). */
export function usageNums(u: Usage): { used: string; cost?: string; level: "ok" | "warn" | "full"; title: string } {
  const frac = u.size > 0 ? Math.min(1, Math.max(0, u.used / u.size)) : 0;
  const level = frac >= 0.9 ? "full" : frac >= 0.7 ? "warn" : "ok";
  const cost = u.cost ? shortCost(u.cost) : undefined;
  const title = `Context ${sig3(u.used)} of ${sig3(u.size)}${cost ? ` · ${cost} this session${u.cost?.estimate ? " (estimated by the agent)" : ""}` : ""}`;
  return { used: sig3(u.used), cost, level, title };
}

/** The context in words: "Context 47.2k of 262k". The spend is the
 *  window's (usage/spend.ts), not the session's lifetime. */
export const contextTitle = (u: Usage) => `Context ${sig3(u.used)} of ${sig3(u.size)}`;

/** A span of time, short: 41s, 4m, 1h 5m. */
export function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  return m % 60 ? `${h}h ${m % 60}m` : `${h}h`;
}

/** How long a job ran (to now while it runs). */
export function jobTime(j: Job, now: number): string {
  const a = Date.parse(j.started);
  const b = j.ended ? Date.parse(j.ended) : now;
  return Number.isFinite(a) && Number.isFinite(b) ? elapsed(b - a) : "";
}

/** The jobs the middle of the row names: the running ones. */
export const running = (jobs: Job[] | undefined): Job[] => (jobs ?? []).filter((j) => j.state === "running");

/** A running job's quiet line: "make e2e · 4m". */
export function jobLine(j: Job, now: number): string {
  const t = jobTime(j, now);
  return t ? `${j.cmd} · ${t}` : j.cmd;
}

/** A job's mark: ◐ running, ✓ done, ✗ failed, ■ stopped. */
export const jobMark = (j: Job): string => ({ running: "◐", done: "✓", failed: "✗", stopped: "■" })[j.state];

/** A job's detail line in the list: its time, who runs it, its step, its
 *  exit when it failed. */
export function jobDetail(j: Job, now: number): string {
  const parts = [jobTime(j, now), j.owner];
  if (j.step) parts.push(j.step);
  if (j.state !== "running" && j.exit !== undefined && j.exit !== 0) parts.push(`exit ${j.exit}`);
  return parts.filter(Boolean).join(" · ");
}

/** The model's choices whose name or group holds q (any case, any part),
 *  in their order; all of them for an empty q. */
export function filterChoices(choices: ConfigChoice[], q: string): ConfigChoice[] {
  const t = q.trim().toLowerCase();
  if (!t) return choices;
  return choices.filter((c) => c.name.toLowerCase().includes(t) || (c.group ?? "").toLowerCase().includes(t));
}

/** What stands at the row's right end: Stop while a turn runs and
 *  nothing is typed, else Send (it queues while a turn runs). */
export const endKind = (working: boolean, canSend: boolean): "stop" | "send" => (working && !canSend ? "stop" : "send");

/** The done-when check: its options (Run until, the turn cap), whether
 *  it is on, its count (the cap's turns), whether a goal waits for the
 *  next message, and the value its tooltip says. */
export interface DoneWhen {
  mode?: ConfigOption;
  cap?: ConfigOption;
  on: boolean;
  count?: string;
  pending: boolean;
  label: string;
}

export function doneWhen(l: ConfigLayout): DoneWhen | null {
  if (!l.mode && !l.cap) return null;
  const off = (o?: ConfigOption) => !o || (o.type === "select" ? o.current === "off" || o.current === "" : !o.current);
  const cap = l.cap?.type === "select" && /^\d+$/.test(l.cap.current) ? l.cap.current : undefined;
  const pending = l.mode?.meta?.dun?.goalPending === true;
  const parts: string[] = [];
  if (l.mode) parts.push(`${l.mode.name} ${currentName(l.mode)}`);
  if (l.cap) parts.push(cap ? `${cap} turns` : `${l.cap.name} ${currentName(l.cap)}`);
  if (pending) parts.push("the goal is the next message");
  return { mode: l.mode, cap: l.cap, on: !off(l.mode) || !!cap, count: cap, pending, label: "Done when: " + parts.join(" · ") };
}

/** The agent's session mode (ACP session modes; dun's task-driver:
 *  research, thesis, grilling, execute): its name, shown as the bar's
 *  text, and its tooltip. null when the agent lists none. A hint of what
 *  the agent is doing: nothing else on the desk depends on it. */
export function modeOf(modes: Mode[], mode: string | undefined): { name: string; label: string } | null {
  if (modes.length === 0) return null;
  const m = modes.find((x) => x.id === mode);
  const name = m?.name ?? mode ?? "";
  return { name, label: `Mode: ${name}${m?.description ? " — " + m.description : ""}` };
}

/** A model choice's "no ZDR" mark and the question asked before it is
 *  used (dun's _meta.dun on the choice; docs/dun-acp.md "The data
 *  policy"), or null when it honours zero data retention. blessed: the
 *  person blessed it ("no ZDR · blessed"): still marked, used unasked. */
export function noZdr(c: ConfigChoice): { mark: string; warn: string; blessed: boolean } | null {
  const d = c.meta?.dun;
  if (typeof d?.noZdr !== "string" || !d.noZdr) return null;
  return { mark: d.noZdr, warn: typeof d.warn === "string" && d.warn ? d.warn : `${c.name} can't honour zero data retention`, blessed: d.blessed === true };
}

/** A pick that is asked about first: a model marked no ZDR that the person did not bless. */
export function asksFirst(c: ConfigChoice | undefined): { mark: string; warn: string; blessed: boolean } | null {
  const nz = c ? noZdr(c) : null;
  return nz && !nz.blessed ? nz : null;
}

/** The session runs off ZDR because the person blessed the model in use (_meta.dun.blessed on the model option). */
export function blessedOf(models: ConfigOption[]): boolean {
  return models.some((o) => o.meta?.dun?.blessed === true);
}

/** The session's data state, from the model option's _meta.dun.data:
 *  "zdr" (every request asks for zero retention), "off" (the person
 *  picked a model without it), or undefined (an agent that says nothing). */
export function dataOf(models: ConfigOption[]): "zdr" | "off" | undefined {
  for (const o of models) {
    const d = o.meta?.dun?.data;
    if (d === "zdr" || d === "off") return d;
  }
  return undefined;
}

/** The Data row's words. */
export function dataLine(data: "zdr" | "off", model: string, blessed = false): string {
  return data === "zdr" ? "Data: zero retention" : `Data: not zero retention, on ${model} (${blessed ? "blessed" : "your choice"})`;
}

/** The weight: the model and thinking pickers, and any other option of
 *  the agent's; its tooltip names their values. data is the session's
 *  data state: off marks the icon. */
export interface Weight {
  models: ConfigOption[];
  levels: ConfigOption[];
  rest: ConfigOption[];
  label: string;
  data?: "zdr" | "off";
  /** Off because the person blessed the model in use. */
  blessed?: boolean;
  /** The session's sandbox (dun's option, category _sandbox, _profile before 2026-12-17; sandbox.ts). */
  sandbox?: ConfigOption;
}

export function weightOf(l: ConfigLayout): Weight | null {
  const models = l.pickers.filter((o) => o.category === "model");
  const levels = l.pickers.filter((o) => o.category !== "model");
  const sandbox = l.rest.find((o) => (o.category === "_sandbox" || o.category === "_profile") && o.type === "select");
  const rest = l.rest.filter((o) => o !== sandbox);
  if (models.length + levels.length + l.rest.length === 0) return null;
  const vals = [...models, ...levels].map(currentName);
  if (sandbox && sandbox.type === "select") vals.push(`sandbox ${sandbox.current || "none"}`);
  const data = dataOf(models);
  const blessed = data === "off" && blessedOf(models);
  if (data === "off") vals.push(blessed ? "no ZDR · blessed" : "no ZDR");
  const label = (models.length ? "Model and thinking" : levels.length ? "Thinking" : "Settings") + (vals.length ? ": " + vals.join(" · ") : "");
  return { models, levels, rest, label, data, blessed, sandbox };
}

/** The weight's label, and what answered the last turn when the gateway
 *  said it is not the model asked for: said there, quietly, once. */
export function weightLabel(w: Weight, u?: Usage): string {
  return u?.answeredBy ? `${w.label} · answered by ${u.answeredBy}` : w.label;
}

/** The plan icon's count and what it says; null for an empty plan. */
export function planIcon(plan: PlanEntry[], asks: boolean): { count: string; label: string } | null {
  if (plan.length === 0) return null;
  const { done, total } = planSummary(plan);
  return { count: `${done}/${total}`, label: `Plan: ${done} of ${total} done${asks ? ", the agent asks you" : ""}` };
}

/**
 * The child session a plan entry's step is worked by, as an address
 * openAgent opens, and the step's own title. dun's _meta names a spawned
 * child's session (dun.session, 6f; the text ends "(a child session works
 * it)"). An older dun acp names an in-process child N (dun.child, or the
 * text "<title> (child N: <state>)"): its own session "<owner>.<N>". Null
 * for a step no child works.
 */
export function planAgent(e: PlanEntry, owner: string): { id: string; title: string } | null {
  const m = e._meta?.dun;
  if (m && typeof m.session === "string" && m.session) return { id: m.session, title: e.content.replace(/ \(a child session works it\)$/, "") };
  if (m && typeof m.child === "number" && m.child > 0) return { id: `${owner}.${m.child}`, title: typeof m.title === "string" && m.title ? m.title : e.content };
  const t = /^(.*) \(child ([1-9]\d*): [^()]*\)$/.exec(e.content);
  return t ? { id: `${owner}.${t[2]}`, title: t[1] } : null;
}

/** The step a plan entry waits on you for (dun's _meta: waitingOn "you", its step id), as its item in Waiting on you is found; null for any other. */
export function planWaitStep(e: PlanEntry): string | null {
  const m = e._meta?.dun;
  return m?.waitingOn === "you" && typeof m.step === "string" && m.step ? m.step : null;
}

/** Which icons the row draws, left to right. The computer always; tool
 *  calls and MCP on their own on the desktop (on the phone they are in
 *  the computer's menu); the jobs while one runs; the rest when there is
 *  something behind them. */
export function composerIcons(
  s: { config: ConfigOption[]; modes: Mode[]; mode?: string; plan: PlanEntry[]; jobs?: Job[]; usage?: Usage; ask?: unknown },
  phone: boolean,
): string[] {
  const l = layoutConfig(s.config);
  const out = ["pc"];
  if (!phone) out.push("tools", "mcp");
  if (running(s.jobs).length) out.push("jobs");
  if (modeOf(s.modes, s.mode)) out.push("mode");
  if (doneWhen(l)) out.push("check");
  if (weightOf(l)) out.push("weight");
  if (planIcon(s.plan, !!s.ask)) out.push("plan");
  if (s.usage) out.push("usage");
  return out;
}
