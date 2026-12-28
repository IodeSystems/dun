// The desk's store of the hosts' models (docs/model.md "The desk's
// store"): each host's records by id, with the host's epoch and seq,
// applied from /model's snapshot and the _dun/model pushes' deltas. The
// desk draws from it and derives nothing: an ask's state is its chat
// record's (AskView), as the host decided it.
//
// A snapshot replaces a host's records. A push's deltas apply only in
// order: a stale one (a seq applied already) is skipped, a gap or another
// epoch reads a snapshot. One push is one change on the host, applied
// whole before anyone is told, so nothing is drawn half-changed. Nothing
// polls (Carl 2026-12-23: "Polling is a waste of resources"): the pushes
// carry every change, and when the connection that carries them opens
// again the desk reads what it missed, the changes after its seq (a
// snapshot on a gap), then follows the pushes (modelReconnected).
//
// The read is the gat query model (model.graphql, gql/client.ts) on a
// host whose path serves /api/, else GET /model: the same answer.

import { useEffect, useSyncExternalStore } from "react";
import { apiAbsent, gql, NoAPI, toLong } from "../gql/client";
import { ModelDocument, type ModelQuery, type ModelRecordFragment } from "../gql/graphql";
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
  /** Who may see and change it (proto.Record.Access): none yet. */
  access?: Principal[];
  /** How far it holds (proto.Record.State): "" confirmed, "pending", "failed", "loading"; another word reads as confirmed. */
  state?: string;
  /** The change asked for while pending or failed (proto.Pending). */
  pending?: { kind: string; what?: string; by?: Principal; at?: string; op?: any; error?: string };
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
  /** The host's gateway puts the side bar's facts in its chats (internal/acpgw/model.go ModelAnswer.Sidebar); an older one's answer has none. */
  sidebar?: boolean;
}

/** One host's model as the desk holds it. */
export interface HostModel {
  epoch: string;
  seq: number;
  recs: Map<string, Rec>;
  /**
   * The host's last applied answer said sidebar: its chats carry the side
   * bar's facts, and the desk reads them there, not from _dunacp/sessions
   * (recent.ts).
   */
  sidebar: boolean;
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
    return { model: { epoch: a.epoch, seq: a.seq, recs, sidebar: a.sidebar === true }, snapshot: false };
  }
  if (a.reset || !m || a.epoch !== m.epoch || (a.schema !== undefined && a.schema !== SCHEMA)) return { model: m, snapshot: true };
  let recs: Map<string, Rec> | undefined;
  let seq = m.seq;
  const sidebar = a.sidebar === true;
  const next = () => (recs || sidebar !== m.sidebar ? { epoch: m.epoch, seq, recs: recs ?? m.recs, sidebar } : m);
  for (const d of a.deltas ?? []) {
    if (d.seq <= seq) continue; // stale: applied already
    if (d.seq !== seq + 1) return { model: next(), snapshot: true };
    recs ??= new Map(m.recs);
    if (d.put) recs.set(d.put.id, d.put);
    else if (d.gone) recs.delete(d.gone);
    seq = d.seq;
  }
  return { model: next(), snapshot: false };
}

// ---- the hosts' models, kept current

let models: Record<string, HostModel> = {};
const subs = new Set<() => void>();
const reading: Record<string, Promise<void> | undefined> = {};

const changed = new Set<(host: string) => void>();

function emit(host: string) {
  for (const f of subs) f();
  for (const f of changed) f(host);
}

/**
 * Calls f(host) after every change of host's model (a snapshot read, a
 * push applied); returns the unsubscribe. The lists the other views still
 * read (plans.ts, recent.ts, yourasks.ts) are read again on it: an event,
 * not a clock (docs/product.md phase 0: "nothing polls").
 */
export function onModelChange(f: (host: string) => void): () => void {
  changed.add(f);
  return () => changed.delete(f);
}

/** Follows host's model: read once, then kept by its pushes (a host whose lists a view reads, so they are read again when it changes). */
export function followModel(host: string) {
  if (!models[host]) void readModel(host);
}

export const modelOf = (host: string): HostModel | undefined => models[host];

/** Applies a to host's model; reads a snapshot when it must. */
export function applyTo(host: string, a: Answer) {
  const { model, snapshot } = applyAnswer(models[host], a);
  if (model !== models[host]) {
    models = { ...models, [host]: model! };
    emit(host);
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
      const a = await fetchModel(host, m, q);
      if (typeof a?.epoch !== "string") return; // no answer, or not a model's
      const { model, snapshot } = applyAnswer(models[host], a);
      if (model && model !== models[host]) {
        models = { ...models, [host]: model };
        emit(host);
      }
      if (snapshot && !a.snapshot && !fresh) {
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

/**
 * host's model after m: the query model when the path to host serves
 * /api/, else GET /model (q: its query). Undefined when the host does not
 * answer with one: an older gateway, or no dund (setup mode: docs/product.md
 * phase 0 step 9).
 */
async function fetchModel(host: string, m: HostModel | undefined, q: string): Promise<Answer | undefined> {
  if (!apiAbsent(host)) {
    try {
      const d = await gql(host, ModelDocument, m ? { since: toLong(m.seq), epoch: m.epoch } : {});
      return d.dun.v1.model ? answerOfQuery(d.dun.v1.model) : undefined;
    } catch (e) {
      if (!(e instanceof NoAPI)) return undefined; // the host answered with an error, or was not reached
    }
  }
  const r = await gwFetch(hostPath(host, "model") + q, { credentials: "same-origin" });
  if (!r.ok) return undefined;
  return (await r.json()) as Answer;
}

type QueryModel = NonNullable<ModelQuery["dun"]["v1"]["model"]>;

/** The query's answer as GET /model's: a Long (a decimal string) as a number, a null as absent. */
export function answerOfQuery(a: QueryModel): Answer {
  const out: Answer = { epoch: a.epoch, seq: Number(a.seq) };
  out.host = a.host;
  if (a.schema != null) out.schema = Number(a.schema);
  if (a.snapshot != null) out.snapshot = a.snapshot;
  if (a.sidebar != null) out.sidebar = a.sidebar;
  if (a.records) out.records = a.records.map(recOf);
  if (a.deltas)
    out.deltas = a.deltas.map((d) => {
      const x: Delta = { seq: Number(d.seq) };
      if (d.put) x.put = recOf(d.put);
      if (d.gone != null) x.gone = d.gone;
      return x;
    });
  return out;
}

function principalOf(p: ModelRecordFragment["owner"]): Principal {
  const out: Principal = { kind: p.kind, id: p.id };
  if (p.host != null) out.host = p.host;
  if (p.name != null) out.name = p.name;
  return out;
}

function recOf(r: ModelRecordFragment): Rec {
  const out: Rec = { id: r.id, type: r.type, version: Number(r.version), owner: principalOf(r.owner), by: principalOf(r.by), at: r.at };
  if (r.host != null) out.host = r.host;
  if (r.kind != null) out.kind = r.kind;
  if (r.source != null) out.source = r.source;
  if (r.body != null) out.body = r.body;
  if (r.access) out.access = r.access.map(principalOf);
  if (r.state != null) out.state = r.state;
  if (r.pending) {
    const p = r.pending;
    out.pending = { kind: p.kind, by: principalOf(p.by), at: p.at };
    if (p.what != null) out.pending.what = p.what;
    if (p.op != null) out.pending.op = p.op;
    if (p.error != null) out.pending.error = p.error;
  }
  return out;
}

/**
 * The connection that carries host's pushes opened again (store.ts
 * onConnState): what was missed meanwhile, read once, the changes after
 * the desk's seq (a snapshot on a gap or another epoch). Nothing for a
 * host whose model the desk has not read.
 */
export function modelReconnected(host: string): Promise<void> {
  return models[host] ? readModel(host) : Promise.resolve();
}

/** The hosts' models, read on first use and kept current by their pushes (and a read after a reconnect). */
export function useModels(hosts: string[]): Record<string, HostModel> {
  const key = hosts.join("\n");
  useEffect(() => {
    for (const h of hosts) followModel(h);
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
  for (const f of subs) f();
}
