// An address (proto/address.go ParseAddress, this file its mirror;
// docs/notes/coordinators-and-asks.md "The address"):
//
//   [<kind>:]<id>[#<step>][@<host>][?depth=N&depsDepth=N]
//
// kind: none (or dun) a dun session, ask an ask, another agent's name its
// session; an id shaped as an ask's (ya3, pa67, pag2) is an ask. # is a
// step of the session's plan, its one meaning. The old dun# prefix is read
// and dropped. Both parsers are tested against proto/testdata/address.json.
// Pure.

export const KIND_ASK = "ask";

export type Address = { kind: string; id: string; step: string; host: string; depth: number; depsDepth: number };

const ASK_ID = /^(?:ya|pa|pag)[1-9][0-9]*$/;
const MAX_DEPTH = 16;

/** id is shaped as an ask's. */
export const isAskId = (id: string) => ASK_ID.test(id);

/** One part of an address: not empty, none of the marks between parts, no space or comma. */
const part = (s: string) => s !== "" && !/[#@?:&=, \t\r\n]/.test(s);

/** Reads an address; throws an Error saying what is wrong with it. */
export function parseAddress(s: string): Address {
  const a: Address = { kind: "", id: "", step: "", host: "", depth: 0, depsDepth: 0 };
  const input = s.trim();
  let rest = input;
  if (!rest) throw new Error("an empty address");
  const q = rest.indexOf("?");
  if (q >= 0) {
    const seen = new Set<string>();
    for (const kv of rest.slice(q + 1).split("&")) {
      const eq = kv.indexOf("=");
      const k = eq >= 0 ? kv.slice(0, eq) : kv;
      const v = eq >= 0 ? kv.slice(eq + 1) : "";
      if (k !== "depth" && k !== "depsDepth") throw new Error(`"${input}": query param "${k}": only depth and depsDepth`);
      if (seen.has(k)) throw new Error(`"${input}": query param ${k} twice`);
      seen.add(k);
      if (v !== "all" && (!/^\d+$/.test(v) || Number(v) > MAX_DEPTH)) throw new Error(`"${input}": ${k}=${v}: a number from 0 to ${MAX_DEPTH}, or all`);
      const n = v === "all" ? MAX_DEPTH : Number(v); // all: every level there is, to the bound
      if (k === "depth") a.depth = n;
      else a.depsDepth = n;
    }
    rest = rest.slice(0, q);
  }
  const at = rest.lastIndexOf("@");
  if (at >= 0) {
    a.host = rest.slice(at + 1);
    rest = rest.slice(0, at);
    if (!part(a.host)) throw new Error(`"${input}": a host after @`);
  }
  const colon = rest.indexOf(":");
  if (colon >= 0) {
    a.kind = rest.slice(0, colon);
    rest = rest.slice(colon + 1);
    if (!part(a.kind)) throw new Error(`"${input}": a kind before :`);
  } else if (rest.startsWith("dun#")) rest = rest.slice(4); // the old agent prefix
  if (a.kind === "dun") a.kind = "";
  const hash = rest.indexOf("#");
  if (hash >= 0) {
    a.step = rest.slice(hash + 1);
    rest = rest.slice(0, hash);
    if (!part(a.step)) throw new Error(`"${input}": a step after #`);
  }
  a.id = rest;
  if (!part(a.id)) throw new Error(`"${input}": no session or ask named`);
  if (!a.kind && isAskId(a.id)) a.kind = KIND_ASK;
  if (a.kind === KIND_ASK) {
    if (!isAskId(a.id)) throw new Error(`"${input}": an ask's id is ya<N>, pa<N> or pag<N>`);
    if (a.step) throw new Error(`"${input}": an ask has no steps of its own: a step is <session>#<step>`);
  }
  return a;
}

/** The address, or undefined when it does not read. */
export function readAddress(s: string): Address | undefined {
  try {
    return parseAddress(s);
  } catch {
    return undefined;
  }
}

/** The address written out, its defaults left out; an ask's kind is written (ask:ya3). */
export function formatAddress(a: Address): string {
  let s = a.id;
  if (a.kind && a.kind !== "dun") s = a.kind + ":" + s;
  if (a.step) s += "#" + a.step;
  if (a.host) s += "@" + a.host;
  const q: string[] = [];
  const level = (n: number) => (n === MAX_DEPTH ? "all" : String(n));
  if (a.depth > 0) q.push("depth=" + level(a.depth));
  if (a.depsDepth > 0) q.push("depsDepth=" + level(a.depsDepth));
  if (q.length) s += "?" + q.join("&");
  return s;
}

/**
 * The desk's one read of a session id's shape (increment 6a; Go's
 * proto.ParseChildSession): an in-process sub-agent's id, <parent>.<n>,
 * as its parent's id and its number. A row's parent is its SpawnedBy;
 * this is for what only the id names, and for a record from an older host
 * that names no parent for a sub-agent (model/asks.ts parentOf).
 */
export function subOf(id: string): { parent: string; sub: number } | undefined {
  const m = /^([^.#]+)\.([1-9]\d*)$/.exec(id);
  return m ? { parent: m[1], sub: Number(m[2]) } : undefined;
}

/** A dund session id as dund and the desk make them (proto/sessionid.go), a sub-agent's too. */
const SESSION_ID = /^\d{8}-\d{6}(?:-[0-9a-z]+)?(?:\.[1-9]\d*)?$/;

/**
 * A word of prose that names an ask or a step, as the chat links it: an
 * ask (ya3, ask:pa67) or a step of a dund session's plan
 * (20261217-150405#3), with or without @host. Not a bare session id, nor
 * a word whose id is not a dund session's ("issue#3"): prose is full of
 * those.
 */
export function proseAddress(word: string): Address | undefined {
  if (!word.includes("#") && !/^(?:ask:)?[py]a/.test(word)) return undefined; // most words: no parse
  const a = readAddress(word);
  if (!a || a.depth || a.depsDepth) return undefined;
  if (a.kind === KIND_ASK) return a;
  if (!a.kind && a.step && SESSION_ID.test(a.id)) return a;
  return undefined;
}
