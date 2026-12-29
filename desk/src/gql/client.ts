// The desk's calls to a host's gat API (docs/dun-acp.md "The typed API";
// docs/notes/api-stack.md increment b): typed documents generated from
// the gateway's committed schema (graphql.ts, gen.test.ts), sent to
// /h/<host>/api/graphql on gwFetch.
//
// Coalescing: the calls made in one tick to one host go in one POST, as
// gat's JSON-array batch; each gets its own answer. A call marked alone
// (a slow read: a subprocess, a remote) goes in a POST of its own, so no
// other call waits for it.
//
// Mutations coalesce too: gat runs a batch's documents in order, each with
// its own answer (docs/decisions.md "The mutations and the reads"). A slow
// one goes alone, as a slow read does.
//
// The path decides: a 404 to a host's /api/graphql (an older host, or an
// older gateway on the path, which relays only the routes it knows) means
// the old routes. The desk remembers it until that host's version
// changes (hostVersions, from /hosts), and gql throws NoAPI for that host
// without asking.
//
// An older /api/ (docs/dun-acp.md "The desk against an older host"): an
// answer whose every error says the host's schema lacks what the document
// asks ("Cannot query field "check" on type "dun_SelfStatus"") is sent
// again, once, as the op's older document (older.ts: the document without
// gql/skew.ts OPTIONAL's fields). With none, or refused again, the call
// throws Lacks, a NoAPI, so orOld takes the op's old route. The desk
// remembers which it took per host until the host's version changes.

import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import type { TypedDocumentString } from "./graphql";
import { OLDER } from "./older";

/** The path to the host has no /api/: use the old routes. */
export class NoAPI extends Error {
  constructor(host: string) {
    super(`${host} has no /api/ (an older host or gateway on the path)`);
  }
}

/** The host's /api/ lacks what the op asks, and its older document too: use the op's old route. */
export class Lacks extends NoAPI {
  constructor(host: string, op: string, why: string) {
    super(host);
    this.message = `${host}'s /api/ lacks what ${op} asks (an older host): ${why}`;
  }
}

/**
 * An error from the host: a GraphQL error's message and its HTTP status
 * (extensions.status) when it has one, or an old route's answer that is
 * not ok (routeError).
 */
export class GqlError extends Error {
  status?: number;
  constructor(message: string, status?: number) {
    super(message);
    this.status = status;
  }
}

interface Call {
  query: string;
  variables: unknown;
  ok: (data: any) => void;
  fail: (e: unknown) => void;
  signal?: AbortSignal;
}

/** host → the host's version when its /api/graphql answered 404 ("" not known). */
const absent = new Map<string, string>();
/** host → its version as /hosts last said. */
const versions = new Map<string, string>();
const queued = new Map<string, Call[]>();
/** host → the version it was at and, per op name, what its /api/ took: the older document, or neither (Lacks). */
const lacking = new Map<string, { version: string; ops: Map<string, "older" | "none"> }>();

/** graphql-go's words when the schema lacks what a document asks: a field, a type, an argument, an op type. */
const OLDER_SCHEMA = [/^Cannot query field "/, /^Unknown type "/, /^Unknown argument "/, /^Schema is not configured for /];

/** An answer refused because the host's schema is older: errors, no data, and each error one of OLDER_SCHEMA. */
class OlderSchema extends Error {}

/** The op's name: what follows query, mutation or subscription. */
const opName = (query: string) => /^\s*(?:query|mutation|subscription)\s+(\w+)/.exec(query)?.[1] ?? "";

/** Whether the desk knows the path to host has no /api/ (a 404, at the host's version now). */
export function apiAbsent(host: string): boolean {
  return absent.has(host);
}

/** host's version as /hosts last said, "" not known. */
export function hostVersion(host: string): string {
  return versions.get(host) ?? "";
}

/** An old route's answer that is not ok as a GqlError: its body (else fallback) and its status. */
export async function routeError(r: Response, fallback = `the gateway answered ${r.status}`): Promise<GqlError> {
  return new GqlError((await r.text()).trim() || fallback, r.status);
}

/** The hosts' versions from /hosts (store.ts refreshHosts): a host whose version changed is asked again. */
export function hostVersions(rows: { name: string; version?: string }[]) {
  for (const { name, version } of rows) {
    if (!version) continue;
    versions.set(name, version);
    if (absent.has(name) && absent.get(name) !== version) absent.delete(name);
    if (lacking.get(name)?.version !== version) lacking.delete(name);
  }
}

/**
 * Sends doc with vars to host; resolves with its data. Throws NoAPI when
 * the path to host has no /api/, Lacks (a NoAPI) when the host's /api/
 * lacks what the op asks and what its older document asks, GqlError for
 * the host's error, and the fetch's error when it is not reached.
 */
export async function gql<R, V>(host: string, doc: TypedDocumentString<R, V>, vars: V, opts: { alone?: boolean; signal?: AbortSignal } = {}): Promise<R> {
  if (absent.has(host)) throw new NoAPI(host);
  const query = doc.toString();
  const op = opName(query);
  const older = OLDER[op];
  const took = lacking.get(host)?.ops.get(op);
  const remember = (t: "older" | "none") => {
    let l = lacking.get(host);
    if (!l) lacking.set(host, (l = { version: versions.get(host) ?? "", ops: new Map() }));
    l.ops.set(op, t);
  };
  if (took === "none") throw new Lacks(host, op, "remembered");
  const first = took === "older" ? older : query;
  try {
    return (await call(host, first, vars, opts)) as R;
  } catch (e) {
    if (!(e instanceof OlderSchema)) throw e;
    if (first === older || !older) {
      remember("none");
      throw new Lacks(host, op, e.message);
    }
  }
  try {
    const d = (await call(host, older, vars, opts)) as R;
    remember("older");
    return d;
  } catch (e) {
    if (!(e instanceof OlderSchema)) throw e;
    remember("none");
    throw new Lacks(host, op, e.message);
  }
}

/** One document to host, coalesced with the tick's others unless alone. */
function call(host: string, query: string, vars: unknown, opts: { alone?: boolean; signal?: AbortSignal }): Promise<unknown> {
  return new Promise((ok, fail) => {
    const c: Call = { query, variables: vars ?? {}, ok, fail, signal: opts.signal };
    if (opts.alone || opts.signal) {
      void send(host, [c], false);
      return;
    }
    const q = queued.get(host);
    if (q) {
      q.push(c);
      return;
    }
    queued.set(host, [c]);
    queueMicrotask(() => {
      const calls = queued.get(host) ?? [];
      queued.delete(host);
      void send(host, calls, calls.length > 1);
    });
  });
}

async function send(host: string, calls: Call[], batch: boolean) {
  const body = batch ? calls.map(({ query, variables }) => ({ query, variables })) : { query: calls[0].query, variables: calls[0].variables };
  let answers: any[];
  try {
    const r = await gwFetch(hostPath(host, "api/graphql"), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
      credentials: "same-origin",
      signal: batch ? undefined : calls[0].signal, // a call with a signal goes alone
    });
    // No /api/ on the path to host: a 404, or a 405 from an older gateway,
    // whose desk files answer a POST to a path it does not route with "GET"
    // (Carl 2026-12-28: Approve printed "GET"). The current gateway's /api/
    // takes POST, so a 405 here is never its.
    if (r.status === 404 || r.status === 405) {
      absent.set(host, versions.get(host) ?? "");
      throw new NoAPI(host);
    }
    if (!r.ok) throw await routeError(r);
    const j = await r.json();
    answers = batch ? j : [j];
    if (!Array.isArray(answers) || answers.length !== calls.length) throw new GqlError("the answer is not one per call");
  } catch (e) {
    for (const c of calls) c.fail(e);
    return;
  }
  calls.forEach((c, i) => {
    const a = answers[i];
    const errs: any[] = Array.isArray(a?.errors) ? a.errors : [];
    const err = errs[0];
    if (err && a?.data == null && errs.every((x) => OLDER_SCHEMA.some((re) => re.test(String(x?.message ?? ""))))) c.fail(new OlderSchema(errs.map((x) => String(x.message)).join("; ")));
    else if (err) c.fail(new GqlError(String(err.message ?? "error"), typeof err.extensions?.status === "number" ? err.extensions.status : undefined));
    else if (a?.data == null) c.fail(new GqlError("the answer has no data"));
    else c.ok(a.data);
  });
}

/**
 * typed() where the path to host serves /api/, else old(): an older host or
 * gateway on the path (NoAPI, now or remembered). Any other failure is
 * typed()'s. One caller, one answer, either path.
 */
export async function orOld<R>(host: string, typed: () => Promise<R>, old: () => Promise<R>): Promise<R> {
  if (absent.has(host)) return old();
  try {
    return await typed();
  } catch (e) {
    if (e instanceof NoAPI) return old();
    throw e;
  }
}

/**
 * A number as a Long to send: a decimal string, the one way the desk
 * sends a Long. Codegen types a Long input as a string, so tsc refuses a
 * number.
 */
export const toLong = (n: number): string => String(Math.trunc(n));

/** A Long (gat sends a Go int as a decimal string) as a number; null as undefined. */
export const long = (v: string | number | null | undefined): number | undefined => (v == null ? undefined : Number(v));

/**
 * An op's answer as its old route's JSON, so one reader takes either: a
 * null field left out (the route's omitempty), and each field named in
 * longs, at any depth, a number (gat sends a Go int as a Long string).
 */
export function routeShape<T>(v: unknown, longs: readonly string[]): T {
  const walk = (x: unknown): unknown => {
    if (Array.isArray(x)) return x.map(walk);
    if (!x || typeof x !== "object") return x;
    const out: Record<string, unknown> = {};
    for (const [k, val] of Object.entries(x)) {
      if (val === null || val === undefined) continue;
      out[k] = longs.includes(k) && typeof val === "string" ? Number(val) : walk(val);
    }
    return out;
  };
  return walk(v) as T;
}

/** A test's: forgets what the desk learned of the hosts' paths. */
export function resetGql() {
  absent.clear();
  lacking.clear();
  versions.clear();
  queued.clear();
}
