// Spend partitioned by chat (docs/product.md "Spend is partitioned by
// chat"): a chat's spend in the person's window, its own and with its
// sub-chats rolled up, and the host's, by context, then ask, then chat,
// as the host's /usage route answers them (kind chat and spend,
// internal/acpgw/usage.go). Nothing is derived here: a figure with no
// costed round says so, and currencies are never added together.
//
// Push, not poll: a chat's figure is read when it is drawn and again on
// each usage_update its chat or a chat in its tree sends (one per model
// round), never on a timer. Reads of one figure in flight coalesce: one
// at a time, and one more after it when an update came meanwhile.

import { useEffect, useSyncExternalStore } from "react";
import { folderName, hostPath, sessionName } from "../hosts";
import { chainOf } from "../model/chain";
import { modelOf, useModels, type Rec } from "../model/store";
import { gwFetch } from "../net";
import type { Session } from "../session";
import * as store from "../store";
import { usd } from "../tiles/composer";
import { toUsageTotals, type UsageTotals } from "./usage";
import { windowName, type SpendWindow } from "./spendwindow";

/** One chat's spend: its own, and with its sub-chats (all). */
export interface SpendChat {
  chat: string;
  parent?: string;
  own: UsageTotals;
  all: UsageTotals;
}

/** /usage?kind=chat: the chat, and its breakdown, the chat first. */
export interface ChatSpend extends SpendChat {
  chats: SpendChat[];
}

export interface SpendAsk {
  root: string;
  agent?: string;
  title?: string;
  total: UsageTotals;
  chats: SpendChat[];
}

export interface SpendContext {
  context: string; // the folder; "" when the host's logs do not name it
  total: UsageTotals;
  asks: SpendAsk[];
}

/** /usage?kind=spend: the host's window, by context, ask and chat. */
export interface HostSpend {
  total: UsageTotals;
  contexts: SpendContext[];
}

const EMPTY: UsageTotals = { rounds: 0, prompt: 0, cached: 0, completion: 0 };
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const str = (v: unknown): string => (typeof v === "string" ? v : "");

function toSpendChat(raw: unknown): SpendChat | undefined {
  const r = raw as Record<string, unknown> | undefined;
  if (!r || typeof r.chat !== "string") return undefined;
  const c: SpendChat = { chat: r.chat, own: toUsageTotals(r.own) ?? EMPTY, all: toUsageTotals(r.all) ?? EMPTY };
  if (str(r.parent)) c.parent = str(r.parent);
  return c;
}

/** A kind=chat answer, checked. */
export function toChatSpend(raw: unknown): ChatSpend | undefined {
  const c = toSpendChat(raw);
  if (!c) return undefined;
  return { ...c, chats: arr((raw as any).chats).map(toSpendChat).filter((x): x is SpendChat => !!x) };
}

/** A kind=spend answer, checked. */
export function toHostSpend(raw: unknown): HostSpend | undefined {
  const r = raw as Record<string, unknown> | undefined;
  const total = r && toUsageTotals(r.total);
  if (!total) return undefined;
  const contexts = arr(r!.contexts).map((c: any) => ({
    context: str(c?.context),
    total: toUsageTotals(c?.total) ?? EMPTY,
    asks: arr(c?.asks)
      .map((a: any) => {
        if (!str(a?.root) && a?.root !== "") return undefined;
        const ask: SpendAsk = { root: str(a.root), total: toUsageTotals(a.total) ?? EMPTY, chats: arr(a.chats).map(toSpendChat).filter((x): x is SpendChat => !!x) };
        if (str(a.agent)) ask.agent = str(a.agent);
        if (str(a.title)) ask.title = str(a.title);
        return ask;
      })
      .filter((x): x is SpendAsk => !!x),
  }));
  return { total, contexts };
}

/** An amount, short: cents under $10, whole above. */
const amount = (n: number, cur: string) => usd(n, cur, Math.abs(n) < 10 ? 2 : 0);

/** A figure's cost: "$1.20"; each currency apart when mixed ("$1.20 · 3.00
 *  EUR"); "none" for a window with no round; "not reported" when no
 *  round in it reported a cost. */
export function spendCost(t: UsageTotals): string {
  if (t.rounds === 0) return "none";
  if (t.cost === undefined || !t.costed) return "not reported";
  if (t.mixed && t.costs) {
    const curs = Object.keys(t.costs).sort((a, b) => (a === t.currency ? -1 : b === t.currency ? 1 : a.localeCompare(b)));
    return curs.map((c) => amount(t.costs![c], c)).join(" · ");
  }
  return amount(t.cost, t.currency ?? "");
}

/** A figure named for its window: "today $1.20". */
export const spendText = (w: SpendWindow, t: UsageTotals) => `${windowName(w)} ${spendCost(t)}`;

/** What a figure leaves out, in words, or "": rounds with no cost. */
export function spendNote(t: UsageTotals): string {
  const unc = t.rounds - (t.costed ?? 0);
  if (!t.rounds || !unc || !t.costed) return "";
  return `${unc} of ${t.rounds} rounds reported no cost`;
}

/** The query for a chat's window, or the host's. */
export function spendQuery(b: { since?: string; until?: string }, chat?: string): string {
  const q = new URLSearchParams({ kind: chat === undefined ? "spend" : "chat" });
  if (chat !== undefined) q.set("session", chat);
  if (b.since) q.set("since", b.since);
  if (b.until) q.set("until", b.until);
  return q.toString();
}

// One read per URL, shared by every component that draws it.
interface Entry {
  data?: unknown;
  error?: string;
  busy: boolean;
  again: boolean;
  signal?: string; // the push the last read answers: one read per push, however many draw it
  subs: Set<() => void>;
  snap: { data?: unknown; error?: string };
}
const reads = new Map<string, Entry>();

function entry(url: string): Entry {
  let e = reads.get(url);
  if (!e) {
    e = { busy: false, again: false, subs: new Set(), snap: {} };
    reads.set(url, e);
  }
  return e;
}

/** Reads url now, or once more after the read in flight; a signal
 *  already read (another component drawing the same figure) reads
 *  nothing. */
export function refresh(url: string, signal?: string) {
  const e = entry(url);
  if (signal !== undefined) {
    if (e.signal === signal) return;
    e.signal = signal;
  }
  if (e.busy) {
    e.again = true;
    return;
  }
  e.busy = true;
  void (async () => {
    try {
      const r = await gwFetch(url, { credentials: "same-origin" });
      if (!r.ok) throw new Error((await r.text().catch(() => "")).trim() || `the host answered ${r.status}`);
      e.snap = { data: await r.json() };
    } catch (err) {
      e.snap = { data: e.snap.data, error: err instanceof Error ? err.message : "spend could not be read" };
    }
    e.busy = false;
    for (const f of e.subs) f();
    if (e.again) {
      e.again = false;
      refresh(url);
    }
  })();
}

/** Forgets every read (tests). */
export function resetSpendReads() {
  reads.clear();
}

/** url's last answer, read when url or signal changes. */
function useRead(url: string, signal: string): { data?: unknown; error?: string } {
  const snap = useSyncExternalStore(
    (f) => {
      const e = entry(url);
      e.subs.add(f);
      return () => {
        e.subs.delete(f);
        if (e.subs.size === 0) e.signal = undefined; // drawn again later: read again then
      };
    },
    () => entry(url).snap,
    () => entry(url).snap,
  );
  useEffect(() => refresh(url, signal), [url, signal]);
  return snap;
}

/** The root session chat c is under. */
export const rootOf = (c: string) => c.split(".")[0];

/** What moves when a chat in c's tree spends: the usage_update of c, of
 *  its sub-chats and of its root (a sub-agent's rounds reach its root's
 *  spend too), and of each chat the host's model puts under c (a stream
 *  it started in another folder: its spend rolls into c's, phase c of
 *  docs/notes/stream-children.md). One string, so an equal one draws
 *  nothing. */
export function treeSignal(sessions: Record<string, Session>, host: string, c: string, recs?: Map<string, Rec>): string {
  const root = rootOf(c);
  const out: string[] = [];
  const below = (s: Session) => !!recs && chainOf(recs, s.agent, s.id).some((u) => u.id === c);
  for (const s of Object.values(sessions)) {
    if (s.host !== host || !(s.id === c || s.id.startsWith(c + ".") || s.id === root || below(s))) continue;
    const u = s.usage;
    out.push(`${s.id}:${u?.used ?? ""}:${u?.cost?.amount ?? ""}:${Object.keys(u?.turns ?? {}).join(",")}`);
  }
  return out.sort().join(" ");
}

/** Chat c's spend on host in bounds, read on open and on each usage
 *  update in its tree. */
export function useChatSpend(host: string, c: string, b: { since?: string; until?: string }): { spend?: ChatSpend; error?: string } {
  const recs = useModels(host ? [host] : [])[host]?.recs;
  const signal = store.useStore((st) => treeSignal(st.sessions, host, c, recs));
  const { data, error } = useRead(hostPath(host, `usage?${spendQuery(b, c)}`), signal);
  return { spend: data === undefined ? undefined : toChatSpend(data), error };
}

/** The host's spend in bounds, read on open, on refresh (n) and on each
 *  usage update of a chat the desk holds there. */
export function useHostSpend(host: string, b: { since?: string; until?: string }, n = 0): { spend?: HostSpend; error?: string } {
  const signal = store.useStore((st) =>
    Object.values(st.sessions)
      .filter((s) => s.host === host)
      .map((s) => `${s.id}:${s.usage?.used ?? ""}:${s.usage?.cost?.amount ?? ""}`)
      .sort()
      .join(" "),
  );
  const { data, error } = useRead(hostPath(host, `usage?${spendQuery(b)}`), `${signal} ${n}`);
  return { spend: data === undefined ? undefined : toHostSpend(data), error };
}

/** A chat's record in host's model, by its id: its agent, its session, its folder and its title. */
function chatRec(host: string, c: string): { agent?: string; open_id?: string; cwd?: string; title?: string } | undefined {
  const r = modelOf(host)?.recs.get(c);
  return r?.type === "chat" ? r.body : undefined;
}

/** A chat's name as the desk knows it: its held session's, its model
 *  record's (a stream it started: its folder's name, then its title), a
 *  sub-agent's number, else its id. */
export function chatName(sessions: Record<string, Session>, host: string, c: string, title?: string): string {
  const s = Object.values(sessions).find((x) => x.host === host && x.id === c);
  if (s?.title?.trim()) return s.title.trim();
  if (title?.trim()) return title.trim();
  const m = chatRec(host, c);
  if (m && !s) {
    const name = folderName(m.cwd ?? "");
    const t = m.title?.trim() ?? "";
    if (name && t && !t.startsWith(name)) return `${name}: ${t}`;
    if (t || name) return t || name;
  }
  const n = c.slice(c.lastIndexOf(".") + 1);
  if (c.includes(".") && /^\d+$/.test(n)) return `sub-agent ${n}`;
  if (s) return sessionName(s);
  return c || "no session";
}

/** Opens chat c: its window when the desk holds it, else as its session
 *  (a sub-agent from its parent's agent and folder; a root from the
 *  host's word on its agent and folder). */
export function openChat(host: string, c: string, hint?: { agent?: string; cwd?: string }) {
  const st = store.get();
  const held = Object.values(st.sessions).find((x) => x.host === host && x.id === c);
  if (held) return store.reopenSession(held.key, st.phone ? "tab" : "new");
  const m = chatRec(host, c); // the model's word on its agent and folder: a stream in another folder than its ask's
  if (m?.agent) return store.resumeSession(host, m.agent, m.open_id || c, m.cwd ?? "", st.phone ? "tab" : "new");
  if (hint?.agent) return store.resumeSession(host, hint.agent, c, hint.cwd ?? "", st.phone ? "tab" : "new");
  store.openAgent(host, c);
}
