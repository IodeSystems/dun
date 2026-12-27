// Tests': GET /model's answer as the gat query model sends it (a Long as a
// decimal string, an absent field as null).

import type { Answer, Principal, Rec } from "../model/store";

const p = (x: Principal) => ({ kind: x.kind, id: x.id, host: x.host ?? null, name: x.name ?? null });

const rec = (r: Rec) => ({
  id: r.id,
  host: r.host ?? null,
  type: r.type,
  kind: r.kind ?? null,
  version: String(r.version),
  owner: p(r.owner),
  by: p(r.by),
  at: r.at,
  source: r.source ?? null,
  body: r.body ?? null,
  access: r.access ? r.access.map(p) : null,
  state: r.state ?? null,
  pending: r.pending
    ? { kind: r.pending.kind, what: r.pending.what ?? null, by: p(r.pending.by ?? { kind: "person", id: "" }), at: r.pending.at ?? "", op: r.pending.op ?? null, error: r.pending.error ?? null }
    : null,
});

export function gatModel(a: Answer) {
  return {
    host: a.host ?? "",
    schema: a.schema === undefined ? null : String(a.schema),
    epoch: a.epoch,
    seq: String(a.seq),
    snapshot: a.snapshot ?? null,
    records: a.records ? a.records.map(rec) : null,
    deltas: a.deltas ? a.deltas.map((d) => ({ seq: String(d.seq), gone: d.gone ?? null, put: d.put ? rec(d.put) : null })) : null,
  };
}
