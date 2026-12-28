// The desk's subscriptions to a host (docs/dun-acp.md "The subscriptions";
// docs/notes/api-stack.md increment d): modelDeltas and trustEvents on one
// graphql-transport-ws socket (gql/ws.ts), and the choice of ACP's pushes.
//
// A host is subscribed once the desk has read its model through the query
// (the path serves /api/: gql/client.ts apiAbsent). A stream is live from
// its first message. The desk asks for ACP's pushes
// (_meta["dunacp/sessions"]) on every connection to the host unless both
// streams are live and the host's model says sidebar: the same flag
// brings _dunacp/sessions, which a host without sidebar still needs.
// Asking or not is set by an initialize on each open connection
// (store.ts), which replaces what that connection asked before.
//
// A stream that ends (an error, a complete, the socket closed or silent):
// the pushes are asked for again, then the model is read from the desk's
// seq, as on a gap, and the trust listeners are told. One resubscribe at
// once; after that only on an event: an ACP connection to the host opens,
// setup mode ends, the tab or network wakes. Nothing polls.
//
// Once each: a delta by its seq (store.ts applyAnswer skips a stale one),
// a trust event by its fields (trustNote), whichever path brought it.

import { apiAbsent, toLong } from "../gql/client";
import { ModelDeltasDocument, TrustEventsDocument, type ModelDeltasSubscription } from "../gql/graphql";
import { GqlSocket, hostSocketURL } from "../gql/ws";
import type { DundStatus } from "../hosts";
import { answerOfQuery, applyTo, modelOf, onModelChange, readModel, type Answer } from "./store";

interface HostLive {
  sock?: GqlSocket;
  model: boolean;
  trust: boolean;
  /** The resubscribe at once was used since the streams were last live. */
  retried: boolean;
  /** What the host's connections were last told: ask for the pushes. */
  pushes: boolean;
  /** The trust snapshot came before: the next one is news to the listeners. */
  hadTrust: boolean;
  /** The newest trust events' keys, newest last (trustNote). */
  seen: string[];
}

/** How many trust events' keys a host keeps, to apply each once. */
export const TRUST_SEEN = 64;

const hosts = new Map<string, HostLive>();
const trustSubs = new Map<string, Set<() => void>>();

/** What store.ts gives: initialize the host's open connections again, and a setup note's handler. */
export interface LiveHooks {
  /** Each open ACP connection to host initializes again with the flag set to pushes; resolves when they are answered. */
  pushes(host: string, pushes: boolean): Promise<void>;
  setup(host: string, d: DundStatus): void;
}

let hooks: LiveHooks = { pushes: async () => {}, setup: () => {} };

export function liveHooks(h: LiveHooks) {
  hooks = h;
}

function live(host: string): HostLive {
  let h = hosts.get(host);
  if (!h) hosts.set(host, (h = { model: false, trust: false, retried: false, pushes: true, hadTrust: false, seen: [] }));
  return h;
}

/** Whether the desk's connections to host ask for ACP's host-wide pushes. */
export function wantsPushes(host: string): boolean {
  const h = hosts.get(host);
  return !(h?.model && h.trust && modelOf(host)?.sidebar);
}

/** Calls f when host's trust may have changed (an event, or the state read again); the unsubscribe. */
export function onTrust(host: string, f: () => void): () => void {
  let s = trustSubs.get(host);
  if (!s) trustSubs.set(host, (s = new Set()));
  s.add(f);
  return () => s!.delete(f);
}

function trustChanged(host: string) {
  for (const f of trustSubs.get(host) ?? []) f();
}

/** The key that names one trust event, whichever path brought it (key_id on ACP, keyId on gat; at to the ms). */
function trustKey(e: any): string {
  const at = Date.parse(String(e?.at ?? ""));
  return JSON.stringify([e?.kind, Number.isNaN(at) ? e?.at : at, e?.ceremony, e?.sub, e?.name, e?.keyId ?? e?.key_id, e?.request, e?.detail]);
}

/** One trust event, from trustEvents or ACP's _dunacp/trust: the listeners are told once per event. */
export function trustNote(host: string, e: unknown) {
  if (!e || typeof e !== "object") return;
  const h = live(host);
  const k = trustKey(e);
  if (h.seen.includes(k)) return;
  h.seen.push(k);
  if (h.seen.length > TRUST_SEEN) h.seen.shift();
  trustChanged(host);
}

/** Sets the connections' flag to what the streams say now; resolves when they are answered. */
function settle(host: string): Promise<void> {
  const h = live(host);
  const want = wantsPushes(host);
  if (want === h.pushes) return Promise.resolve();
  h.pushes = want;
  return hooks.pushes(host, want).catch(() => {});
}

type Push = ModelDeltasSubscription["dun_v1_modelDeltas"];

/** A modelDeltas message as the _dun/model push's body. */
function pushOf(p: Push): Answer {
  const a = answerOfQuery(p);
  if (p.reset) a.reset = true;
  return a;
}

function setupOf(s: NonNullable<Push["setup"]>): DundStatus {
  const out: any = {};
  for (const [k, v] of Object.entries(s)) if (v != null) out[k] = v;
  if (s.install) {
    const i: any = {};
    for (const [k, v] of Object.entries(s.install)) if (v != null) i[k] = k === "done" || k === "total" ? Number(v) : v;
    out.install = i;
  }
  return out as DundStatus;
}

/** Subscribes host when it can be and is not: its model read, the path serving /api/. */
function start(host: string) {
  const h = live(host);
  const m = modelOf(host);
  if (h.sock || !m || apiAbsent(host)) return;
  const sock = new GqlSocket(hostSocketURL(host), () => down(host, sock));
  h.sock = sock;
  sock.subscribe(ModelDeltasDocument, { since: toLong(m.seq), epoch: m.epoch }, {
    next: (d) => {
      const p = d.dun_v1_modelDeltas;
      if (p.setup) hooks.setup(host, setupOf(p.setup));
      else applyTo(host, pushOf(p));
      if (!h.model && h.sock === sock) {
        h.model = true;
        up(host);
      }
    },
    end: () => sock.close("modelDeltas ended"),
  });
  sock.subscribe(TrustEventsDocument, {}, {
    next: (d) => {
      const t = d.dun_v1_trustEvents;
      if (t.event) trustNote(host, t.event);
      else {
        if (h.hadTrust) trustChanged(host); // the state read again after a loss
        h.hadTrust = true;
      }
      if (!h.trust && h.sock === sock) {
        h.trust = true;
        up(host);
      }
    },
    end: () => sock.close("trustEvents ended"),
  });
}

function up(host: string) {
  const h = live(host);
  if (h.model && h.trust) h.retried = false;
  void settle(host);
}

/** The socket closed: the pushes again, then the model from its seq and trust told; one resubscribe at once. */
function down(host: string, sock: GqlSocket) {
  const h = live(host);
  if (h.sock !== sock) return;
  h.sock = undefined;
  h.model = h.trust = false;
  void settle(host).then(() => {
    void readModel(host);
    trustChanged(host);
    if (!h.retried) {
      h.retried = true;
      start(host);
    }
  });
}

/** An event that may bring host's streams back (an ACP connection to it opened, setup mode ended): subscribe when it is not. */
export function liveRetry(host: string) {
  start(host);
}

/** The tab or the network woke: every host that is not subscribed tries again. */
export function liveWake() {
  for (const host of hosts.keys()) start(host);
}

// A host is first subscribed when its model is first read; a change of
// its sidebar sets the flag again.
onModelChange((host) => {
  if (!hosts.has(host)) start(host);
  void settle(host);
});

/** A test's: forgets every host's streams (closing their sockets) and listeners. */
export function resetLive() {
  for (const h of hosts.values()) {
    const s = h.sock;
    h.sock = undefined;
    s?.close();
  }
  hosts.clear();
  trustSubs.clear();
  hooks = { pushes: async () => {}, setup: () => {} };
}
