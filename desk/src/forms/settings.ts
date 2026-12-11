// Session config options and usage as the desk shows them: which option
// goes where, the Run until line, the context meter and the cost. Pure,
// so it is unit-tested (docs/dun-acp.md "Forms and session settings").

import type { ConfigOption, Usage } from "../session";

/** Where an option is shown: the pickers by the message bar (model and
 *  thinking, as IntelliJ shows them), the Run until line (mode and dun's
 *  turn cap), or the rest, each as its own picker. */
export interface ConfigLayout {
  pickers: ConfigOption[];
  mode?: ConfigOption;
  cap?: ConfigOption;
  rest: ConfigOption[];
}

export function layoutConfig(opts: ConfigOption[]): ConfigLayout {
  const out: ConfigLayout = { pickers: [], rest: [] };
  for (const o of opts) {
    if (o.category === "model" || o.category === "thought_level") out.pickers.push(o);
    else if (o.category === "mode" && !out.mode) out.mode = o;
    else if (o.category === "_turn_cap" && !out.cap) out.cap = o;
    else out.rest.push(o);
  }
  return out;
}

/** Whether a Run until goal waits for the next message to be its text
 *  (dun's _meta.dun.goalPending on the mode option). */
export function goalPending(o?: ConfigOption): boolean {
  return o?.meta?.dun?.goalPending === true;
}

/** A select's choices in their groups, in order: [group name, choices]. */
export function grouped<T extends { group?: string }>(choices: T[]): [string, T[]][] {
  const out: [string, T[]][] = [];
  for (const c of choices) {
    const g = c.group ?? "";
    const last = out[out.length - 1];
    if (last && last[0] === g) last[1].push(c);
    else out.push([g, [c]]);
  }
  return out;
}

/** The current choice's name (a value the list lacks shows as itself). */
export function currentName(o: ConfigOption): string {
  if (o.type === "boolean") return o.current ? "on" : "off";
  return o.choices.find((c) => c.value === o.current)?.name ?? o.current;
}

/** The context meter: how full, as a fraction and a level. */
export function meter(u: Usage): { frac: number; pct: string; level: "ok" | "warn" | "full"; text: string } {
  const frac = u.size > 0 ? Math.min(1, Math.max(0, u.used / u.size)) : 0;
  const level = frac >= 0.9 ? "full" : frac >= 0.7 ? "warn" : "ok";
  return { frac, pct: `${Math.round(frac * 100)}%`, level, text: `${tokens(u.used)} / ${tokens(u.size)} tokens` };
}

/** 1234 as "1.2k", 1_200_000 as "1.2M". */
export function tokens(n: number): string {
  if (n >= 1e6) return `${trim(n / 1e6)}M`;
  if (n >= 1e3) return `${trim(n / 1e3)}k`;
  return String(Math.round(n));
}

const trim = (x: number) => (x >= 100 ? x.toFixed(0) : x.toFixed(1).replace(/\.0$/, ""));

/** The session's cost: "$0.42", "≈ $0.42" for an estimate, "12.5 XYZ" for
 *  a currency the browser does not know. */
export function costText(c: NonNullable<Usage["cost"]>): string {
  let s: string;
  try {
    s = new Intl.NumberFormat("en-US", { style: "currency", currency: c.currency || "USD", minimumFractionDigits: 2, maximumFractionDigits: c.amount < 1 ? 4 : 2 }).format(c.amount);
  } catch {
    s = `${c.amount} ${c.currency}`;
  }
  return (c.estimate ? "≈ " : "") + s;
}
