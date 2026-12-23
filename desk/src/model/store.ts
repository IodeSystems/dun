// The desk's store of the hosts' models (docs/model.md "The desk's
// store"): each host's records by id, with the host's epoch and seq,
// applied from /model's snapshot and the _dun/model pushes' deltas. The
// desk draws from it and derives nothing: an ask's state is its chat
// record's (AskView), as the host decided it.
//
// A snapshot replaces a host's records. A push's deltas apply only in
// order: a stale one (a seq applied already) is skipped, a gap or another
// epoch reads a snapshot. One push is one change on the host, applied
// whole before anyone is told, so nothing is drawn half-changed. A slow
// poll (FALLBACK_MS) reads deltas only in case a push was lost.

import { useEffect, useSyncExternalStore } from "react";
import { hostPath } from "../hosts";
import { gwFetch } from "../net";

/** A principal (proto.Principal): a person or an agent. */
export interface Principal {
  kind: "person" | "agent" | string;
  id: string;
  host?: string;
  name?: string;
}

/** One record (proto.Record): its body raw, drawn by its type and kind. */
export interface Rec {
  id: string;
  host?: string;
  type: string;
  kind?: string;
  version: number;
  owner: Principal;
  by: Principal;
  at: string;
  source?: string;
  body?: any;
}

export interface Delta {
  seq: number;
  put?: Rec;
  gone?: string;
}

/** /model's answer and the push's body (internal/acpgw/model.go). */
export interface Answer {
  host?: string;
  schema?: number;
  epoch: string;
  seq: number;
  snapshot?: boolean;
  reset?: boolean;
  records?: Rec[];
  deltas?: Delta[];
}

/** One host's model as the desk holds it. */
export interface HostModel {
  epoch: string;
  seq: number;
  recs: Map<string, Rec>;
}

/** The schema this desk reads (proto.ModelSchema): another one reads a snapshot. */
export const SCHEMA = 1;

/**
 * Applies a to m (pure): the next model, and whether a snapshot must be
 * read (a gap, another epoch, a reset, another schema). m is not changed;
 * an answer that changes nothing gives m back.
 */
export function applyAnswer(m: HostModel | undefined, a: Answer): { model: HostModel | undefined; snapshot: boolean } {
  if (a.snapshot) {
    const recs = new Map<string, Rec>();
    for (const r of a.records ?? []) recs.set(r.id, r);
    return { model: { epoch: a.epoch, seq: a.seq, recs }, snapshot: false };
  }
  if (a.reset || !m || a.epoch !== m.epoch || (a.schema !== undefined && a.schema !== SCHEMA)) return { model: m, snapshot: true };
  let recs: Map<string, Rec> | undefined;
  let seq = m.seq;
  for (const d of a.deltas ?? []) {
    if (d.seq <= seq) continue; // stale: applied already
    if (d.seq !== seq + 1) return { model: recs ? { epoch: m.epoch, seq, recs } : m, snapshot: true };
    recs ??= new Map(m.recs);
    if (d.put) recs.set(d.put.id, d.put);
    else if (d.gone) recs.delete(d.gone);
    seq = d.seq;
  }
  return { model: recs ? { epoch: m.epoch, seq, recs } : m, snapshot: false };
}

// ---- the hosts' models, kept current

let models: Record<string, HostModel> = {};
const subs = new Set<() => void>();
const reading: Record<string, Promise<void> | undefined> = {};
/** When a host's model was last read or pushed: the fallback reads only a quiet host's. */
const heard: Record<string, number> = {};

/** How often a host whose pushes went quiet is read again (the fallback; pushes carry the changes). */
export const FALLBACK_MS = 60_000;

function emit() {
  for (const f of subs) f();
}

export const modelOf = (host: string): HostModel | undefined => models[host];

/** Applies a to host's model; reads a snapshot when it must. */
export function applyTo(host: string, a: Answer) {
  heard[host] = Date.now();
  const { model, snapshot } = applyAnswer(models[host], a);
  if (model !== models[host]) {
    models = { ...models, [host]: model! };
    emit();
  }
  if (snapshot) void readModel(host, true);
}

/** A host's _dun/model push (store.ts onNotify). */
export function onModelNote(host: string, p: any) {
  if (!p || typeof p !== "object" || typeof p.epoch !== "string") return;
  applyTo(host, p as Answer); // the desk's name for the host, not the host's own (p.host)
}

/** Reads host's model: the deltas after what the desk has, or (fresh, or on a gap) a snapshot. */
export function readModel(host: string, fresh = false): Promise<void> {
  const busy = reading[host];
  if (busy) return busy;
  const m = fresh ? undefined : models[host];
  const q = m ? `?since=${m.seq}&epoch=${encodeURIComponent(m.epoch)}` : "";
  let p: Promise<void> | undefined = undefined;
  p = (async () => {
    try {
      const r = await gwFetch(hostPath(host, "model") + q, { credentials: "same-origin" });
      if (!r.ok) return; // an older gateway, or no dund: the old path serves (switch.ts)
      const a = (await r.json()) as Answer;
      heard[host] = Date.now();
      const { model, snapshot } = applyAnswer(models[host], a);
      if (model && model !== models[host]) {
        models = { ...models, [host]: model };
        emit();
      }
      if (snapshot && !a.snapshot) {
        delete reading[host];
        return readModel(host, true);
      }
    } catch {
      /* unreachable: as it was (a host out of reach keeps its records, stale) */
    } finally {
      if (reading[host] === p) delete reading[host];
    }
  })();
  reading[host] = p;
  return p;
}

/** The hosts' models, read on first use and kept current (pushes; a slow fallback read). */
export function useModels(hosts: string[]): Record<string, HostModel> {
  const key = hosts.join("\n");
  useEffect(() => {
    for (const h of hosts) if (!models[h]) void readModel(h);
    const t = setInterval(() => {
      for (const h of hosts) if (Date.now() - (heard[h] ?? 0) >= FALLBACK_MS) void readModel(h);
    }, FALLBACK_MS);
    return () => clearInterval(t);
  }, [key]);
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => models,
  );
}

/** A test's: forgets every model. */
export function resetModels() {
  models = {};
  for (const k of Object.keys(heard)) delete heard[k];
  emit();
}
