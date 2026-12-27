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
// The path decides: a 404 to a host's /api/graphql (an older host, or an
// older gateway on the path, which relays only the routes it knows) means
// the old routes. The desk remembers it until that host's version
// changes (hostVersions, from /hosts), and gql throws NoAPI for that host
// without asking.

import { hostPath } from "../hosts";
import { gwFetch } from "../net";
import type { TypedDocumentString } from "./graphql";

/** The path to the host has no /api/: use the old routes. */
export class NoAPI extends Error {
  constructor(host: string) {
    super(`${host} has no /api/ (an older host or gateway on the path)`);
  }
}

/** A GraphQL error from the host: its message, and its HTTP status (extensions.status) when it has one. */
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
}

/** host → the host's version when its /api/graphql answered 404 ("" not known). */
const absent = new Map<string, string>();
/** host → its version as /hosts last said. */
const versions = new Map<string, string>();
const queued = new Map<string, Call[]>();

/** Whether the desk knows the path to host has no /api/ (a 404, at the host's version now). */
export function apiAbsent(host: string): boolean {
  return absent.has(host);
}

/** The hosts' versions from /hosts (store.ts refreshHosts): a host whose version changed is asked again. */
export function hostVersions(rows: { name: string; version?: string }[]) {
  for (const { name, version } of rows) {
    if (!version) continue;
    versions.set(name, version);
    if (absent.has(name) && absent.get(name) !== version) absent.delete(name);
  }
}

/**
 * Sends doc with vars to host; resolves with its data. Throws NoAPI when
 * the path to host has no /api/, GqlError for the host's error, and the
 * fetch's error when it is not reached.
 */
export function gql<R, V>(host: string, doc: TypedDocumentString<R, V>, vars: V, opts: { alone?: boolean } = {}): Promise<R> {
  if (absent.has(host)) return Promise.reject(new NoAPI(host));
  return new Promise<R>((ok, fail) => {
    const c: Call = { query: doc.toString(), variables: vars ?? {}, ok, fail };
    if (opts.alone) {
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
    });
    if (r.status === 404) {
      absent.set(host, versions.get(host) ?? "");
      throw new NoAPI(host);
    }
    if (!r.ok) throw new GqlError((await r.text()).trim() || `the gateway answered ${r.status}`, r.status);
    const j = await r.json();
    answers = batch ? j : [j];
    if (!Array.isArray(answers) || answers.length !== calls.length) throw new GqlError("the answer is not one per call");
  } catch (e) {
    for (const c of calls) c.fail(e);
    return;
  }
  calls.forEach((c, i) => {
    const a = answers[i];
    const err = a?.errors?.[0];
    if (err) c.fail(new GqlError(String(err.message ?? "error"), typeof err.extensions?.status === "number" ? err.extensions.status : undefined));
    else if (a?.data == null) c.fail(new GqlError("the answer has no data"));
    else c.ok(a.data);
  });
}

/** A test's: forgets what the desk learned of the hosts' paths. */
export function resetGql() {
  absent.clear();
  versions.clear();
  queued.clear();
}
