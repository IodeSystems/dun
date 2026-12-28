// Watches and living artifacts of a plan (docs/dun-acp.md "Watches and
// artifacts in the desk"; docs/sessions.md "Watches and artifacts"). The
// host keeps them (plansvc.Live in dund and the gateway); the desk lists a
// plan's (GET /h/<host>/plans/living?session=…), reads an artifact's file
// when its version moves, and sends the person's pokes, pauses and edits.
// Read while the plan view shows: every POLL_MS, and every RUN_POLL_MS
// while one runs, so a render shows when it lands.

import { useEffect, useState } from "react";
import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import { GqlError, gql, orOld, routeShape } from "../gql/client";
import { EditLivingScriptDocument, PauseLivingDocument, PokeLivingDocument, WriteLivingRawDocument } from "../gql/graphql";

export type LiveMode = "watch" | "scripted" | "raw" | "derived";
export type LiveFormat = "markdown" | "mermaid" | "image" | "text";

/** One entry of an item's history: a run, an edit of its script, or of its file. */
export interface LiveRun {
  n: number;
  kind: "run" | "script" | "edit";
  /** "dun" (a trigger), "you" (the person), "owner" (the plan's agent). */
  by: string;
  trigger?: string;
  at: string;
  ms: number;
  exit?: number;
  error?: string;
  stderr?: string;
  changed?: boolean;
  truncated?: boolean;
  bytes: number;
}

export interface LiveItem {
  key: string;
  kind: "watch" | "artifact";
  mode: LiveMode;
  step?: string;
  file?: string;
  format?: LiveFormat;
  command?: string;
  /** The script's file, relative to the plan's folder ("" written inline). */
  script?: string;
  every?: string;
  onChange?: string;
  on?: string;
  fields: string[];
  paused?: boolean;
  running?: boolean;
  fails: number;
  checked?: string;
  changed?: string;
  next?: string;
  version?: string;
  handEdited?: boolean;
  last?: LiveRun;
}

/** An item's script as it is edited: the file's text, or the inline command. */
export interface LiveScript {
  key: string;
  field: string;
  command: string;
  file?: string;
  path?: string;
  text: string;
}

const MODES: readonly LiveMode[] = ["watch", "scripted", "raw", "derived"];
const FORMATS: readonly LiveFormat[] = ["markdown", "mermaid", "image", "text"];
const str = (v: unknown): string | undefined => (typeof v === "string" && v ? v : undefined);
const num = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) ? v : 0);

export function toRun(r: any): LiveRun | undefined {
  if (!r || typeof r !== "object" || typeof r.n !== "number") return undefined;
  const kind = r.kind === "script" || r.kind === "edit" ? r.kind : "run";
  const out: LiveRun = { n: r.n, kind, by: str(r.by) ?? "dun", at: str(r.at) ?? "", ms: num(r.ms), bytes: num(r.bytes) };
  if (typeof r.exit === "number") out.exit = r.exit;
  for (const k of ["trigger", "error", "stderr"] as const) if (str(r[k])) out[k] = r[k];
  if (r.changed === true) out.changed = true;
  if (r.truncated === true) out.truncated = true;
  return out;
}

/** A /plans/living item, checked; undefined when it lacks a key. */
export function toItem(r: any): LiveItem | undefined {
  if (!r || typeof r !== "object" || !str(r.key)) return undefined;
  const mode: LiveMode = MODES.includes(r.mode) ? r.mode : r.kind === "watch" ? "watch" : "raw";
  const it: LiveItem = { key: r.key, kind: r.kind === "watch" ? "watch" : "artifact", mode, fields: Array.isArray(r.fields) ? r.fields.filter((x: unknown) => typeof x === "string") : [], fails: num(r.fails) };
  for (const k of ["step", "file", "command", "script", "every", "onChange", "on", "checked", "changed", "next", "version"] as const) if (str(r[k])) it[k] = r[k];
  if (FORMATS.includes(r.format)) it.format = r.format;
  if (r.paused === true) it.paused = true;
  if (r.running === true) it.running = true;
  if (r.handEdited === true) it.handEdited = true;
  const last = toRun(r.last);
  if (last) it.last = last;
  return it;
}

/** A run's outcome in words: "ok", "changed", "exited 2", the error. */
export function runWord(r: LiveRun): string {
  if (r.kind === "script") return `script edited by ${byWord(r.by)}`;
  if (r.kind === "edit") return `edited by ${byWord(r.by)}`;
  if (r.error) return r.error;
  return r.changed ? "changed" : "same";
}

export const byWord = (by: string) => (by === "owner" ? "the owner" : by === "dun" ? "dun" : by);

/** A run is a failure. */
export const failed = (r: LiveRun) => r.kind === "run" && (!!r.error || (r.exit ?? 0) !== 0);

/** "3 min ago" of an RFC 3339 time; "" none. */
export function agoOf(at: string | undefined, now = Date.now()): string {
  const t = at ? Date.parse(at) : NaN;
  if (!Number.isFinite(t)) return "";
  const s = Math.max(0, (now - t) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} d ago`;
}

/** An item's state in a few words, as its line shows it: "running", "paused", "failing 3×", "checked 2 min ago". */
export function stateWords(it: LiveItem, now = Date.now()): string {
  if (it.running) return "running…";
  const w: string[] = [];
  if (it.paused) w.push("paused");
  if (it.fails > 0 && it.last && failed(it.last)) w.push(it.fails > 1 ? `failing ${it.fails}×` : "failed");
  if (it.mode === "watch") {
    if (it.checked) w.push("checked " + agoOf(it.checked, now));
    if (it.changed) w.push("changed " + agoOf(it.changed, now));
  } else if (it.mode !== "raw" && it.last) {
    w.push("rendered " + agoOf(it.last.at, now));
  } else if (it.mode === "raw" && it.changed) {
    w.push("edited " + agoOf(it.changed, now));
  }
  return w.join(" · ");
}

/** What kind of thing it is, in a word. */
export function modeWord(it: LiveItem): string {
  switch (it.mode) {
    case "watch":
      return "watch";
    case "scripted":
      return "kept by its script";
    case "derived":
      return "kept by dun";
    case "raw":
      return "edited by hand";
  }
}

/** The plan's own items (no step), pinned first; plan.mmd last. */
export function artifactsOf(items: LiveItem[], pinned: (key: string) => boolean): LiveItem[] {
  const rank = (it: LiveItem) => (pinned(it.key) ? 0 : it.mode === "derived" ? 2 : 1);
  return items.filter((it) => it.kind === "artifact" || !it.step).sort((a, b) => rank(a) - rank(b));
}

/** The watch on step id. */
export const watchOf = (items: LiveItem[], step: string) => items.find((it) => it.kind === "watch" && it.step === step);

// ---- the routes

const q = (session: string, key?: string, more = "") =>
  `session=${encodeURIComponent(session)}` + (key !== undefined ? `&key=${encodeURIComponent(key)}` : "") + more;

async function asJSON(r: Response): Promise<any> {
  if (!r.ok) throw new Error((await r.text().catch(() => "")).trim() || `the host answered ${r.status}`);
  return r.json();
}

export async function listLiving(host: string, session: string): Promise<LiveItem[] | null> {
  const r = await gwFetch(hostPath(host, `plans/living?${q(session)}`), { credentials: "same-origin" });
  if (r.status === 404) return null; // an older host, or a plan gone
  const j = await asJSON(r);
  return (Array.isArray(j?.items) ? j.items : []).map(toItem).filter((x: LiveItem | undefined): x is LiveItem => !!x);
}

/** The URL of an artifact's file (v: its version, so a new one is read). */
export const fileURL = (host: string, session: string, key: string, v = "") => hostPath(host, `plans/living/file?${q(session, key, v ? "&v=" + encodeURIComponent(v) : "")}`);

/** The URL of history entry n's output. */
export const runURL = (host: string, session: string, key: string, n: number) => hostPath(host, `plans/living/run?${q(session, key, "&n=" + n)}`);

export async function readText(url: string): Promise<string> {
  const r = await gwFetch(url, { credentials: "same-origin" });
  if (!r.ok) throw new Error((await r.text().catch(() => "")).trim() || `the host answered ${r.status}`);
  return r.text();
}

/** The Longs in a living item (plansvc.LiveItem), as numbers (gql/client.ts routeShape). */
const ITEM_LONGS = ["bytes", "exit", "fails", "ms", "n"] as const;

type LiveBody = { session: string; key: string; text?: string; version?: string; paused?: boolean };
type LiveAct = "poke" | "pause" | "script" | "raw";

/** POST /plans/living/<act>'s mutation (apiops.go registerConfigOps). */
async function liveOp(host: string, act: LiveAct, body: LiveBody): Promise<unknown> {
  const v = { body };
  switch (act) {
    case "poke":
      return (await gql(host, PokeLivingDocument, v)).dun.v1.pokeLiving;
    case "pause":
      return (await gql(host, PauseLivingDocument, v)).dun.v1.pauseLiving;
    case "script":
      return (await gql(host, EditLivingScriptDocument, v)).dun.v1.editLivingScript;
    default:
      return (await gql(host, WriteLivingRawDocument, v)).dun.v1.writeLivingRaw;
  }
}

/** POST /plans/living/<act>: the mutation where the path serves /api/, else the route. A 409 either way is a ConflictError. */
async function post(host: string, act: LiveAct, body: LiveBody): Promise<LiveItem | undefined> {
  return orOld(
    host,
    async () => {
      try {
        return toItem(routeShape(await liveOp(host, act, body), ITEM_LONGS));
      } catch (e) {
        if (e instanceof GqlError && e.status === 409) throw new ConflictError(e.message);
        throw e;
      }
    },
    async () => {
      const r = await gwFetch(hostPath(host, "plans/living/" + act), { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      if (r.status === 409) throw new ConflictError((await r.text().catch(() => "")).trim());
      return toItem(await asJSON(r));
    },
  );
}

/** An edit made from a version the file has moved on from. */
export class ConflictError extends Error {}

export const poke = (host: string, session: string, key: string) => post(host, "poke", { session, key });
export const pause = (host: string, session: string, key: string, paused: boolean) => post(host, "pause", { session, key, paused });
export const editScript = (host: string, session: string, key: string, text: string) => post(host, "script", { session, key, text });
export const writeRaw = (host: string, session: string, key: string, text: string, version?: string) => post(host, "raw", { session, key, text, version: version ?? "" });

export async function getScript(host: string, session: string, key: string): Promise<LiveScript> {
  const j = await asJSON(await gwFetch(hostPath(host, `plans/living/script?${q(session, key)}`), { credentials: "same-origin" }));
  return { key: j.key, field: str(j.field) ?? "", command: str(j.command) ?? "", file: str(j.file), path: str(j.path), text: typeof j.text === "string" ? j.text : "" };
}

export async function getRuns(host: string, session: string, key: string): Promise<LiveRun[]> {
  const j = await asJSON(await gwFetch(hostPath(host, `plans/living/runs?${q(session, key)}`), { credentials: "same-origin" }));
  return (Array.isArray(j?.runs) ? j.runs : []).map(toRun).filter((x: LiveRun | undefined): x is LiveRun => !!x);
}

// ---- pins: an artifact pinned shows open in its task's view

const PINS = "dun.livingPins";

function readPins(): Set<string> {
  try {
    const v = JSON.parse(localStorage.getItem(PINS) ?? "[]");
    return new Set(Array.isArray(v) ? v.filter((x) => typeof x === "string") : []);
  } catch {
    return new Set();
  }
}

const pinKey = (host: string, session: string, key: string) => [host, session, key].join("\n");

export function isPinned(host: string, session: string, key: string): boolean {
  return readPins().has(pinKey(host, session, key));
}

export function setPinned(host: string, session: string, key: string, on: boolean) {
  const p = readPins();
  if (on) p.add(pinKey(host, session, key));
  else p.delete(pinKey(host, session, key));
  try {
    localStorage.setItem(PINS, JSON.stringify([...p]));
  } catch {
    /* private mode: for this page only */
  }
}

// ---- the plan view's read

export const POLL_MS = 5_000;
export const RUN_POLL_MS = 1_000;

/** Plan session's items on host, read while mounted; again(): read now. null: the host keeps none. */
export function useLiving(host: string, session: string): { items: LiveItem[] | null; again: () => void } {
  const [items, setItems] = useState<LiveItem[] | null>(null);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    let t: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      let got: LiveItem[] | null = null;
      try {
        got = await listLiving(host, session);
      } catch {
        got = null;
      }
      if (!live) return;
      setItems(got);
      const wait = got?.some((it) => it.running) ? RUN_POLL_MS : POLL_MS;
      const later = () => {
        t = setTimeout(() => (document.visibilityState === "visible" ? void read() : later()), wait);
      };
      later();
    };
    void read();
    return () => {
      live = false;
      if (t) clearTimeout(t);
    };
  }, [host, session, tick]);
  return { items, again: () => setTick((n) => n + 1) };
}
