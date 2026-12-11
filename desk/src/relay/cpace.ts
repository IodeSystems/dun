// CPace over ristretto255, the same construction as filippo.io/cpace (the
// host's side; "loosely based on draft-haase-cpace-01"), with
// @noble/curves' ristretto255 for the group and WebCrypto for HKDF and HMAC:
//
//   generator = ristretto255 one-way map of HKDF-SHA256(password, salt,
//               info = [label, idA, idB, ad], each with a 2-byte length)
//   A: salt (16 random bytes), a random; msgA = salt || a·G
//   B: b random; msgB = b·G; key = HMAC-SHA256(key = msgA || msgB, b·A)
//   A: key = HMAC-SHA256(key = msgA || msgB, a·B)
//
// vectors.json fixes every step; interop.test.ts runs it live against Go.

import { ristretto255, ristretto255_hasher } from "@noble/curves/ed25519.js";
import { bytesToNumberLE } from "@noble/curves/utils.js";
import { concat, hkdf, hmac, random, utf8, type Bytes } from "./bytes";

const Point = ristretto255.Point;
type P = InstanceType<typeof Point>;
const LABEL = "cpace-r255";

/** filippo.io/cpace's ContextInfo serialization. */
export function contextInfo(idA: string, idB: string, ad: Uint8Array): Bytes {
  const parts = [utf8(LABEL), utf8(idA), utf8(idB), ad];
  return concat(
    ...parts.flatMap((p) => {
      if (p.length >= 1 << 16) throw new Error("cpace: context too long");
      return [Uint8Array.of(p.length >> 8, p.length & 0xff), p];
    }),
  );
}

export async function generator(password: string, salt: Uint8Array, ctx: Uint8Array): Promise<P> {
  return ristretto255_hasher.deriveToCurve!(await hkdf(utf8(password), salt, ctx, 64)) as P;
}

/** A scalar from 64 uniform bytes (mod the group order), never zero. */
export function scalar(uniform: Uint8Array): bigint {
  const s = Point.Fn.create(bytesToNumberLE(uniform));
  if (s === 0n) throw new Error("cpace: a zero scalar");
  return s;
}

async function finishKey(peer: Uint8Array, transcript: Uint8Array, s: bigint): Promise<Bytes> {
  let P: P;
  try {
    P = Point.fromBytes(peer);
  } catch {
    throw new Error("cpace: invalid peer message");
  }
  const K = P.multiply(s);
  if (K.is0()) throw new Error("cpace: invalid peer message");
  return hmac(transcript, K.toBytes());
}

export interface Started {
  msgA: Bytes;
  finish(msgB: Uint8Array): Promise<Bytes>;
}

/** A's side: msgA to send, and finish(msgB) for the key. */
export async function start(password: string, ctx: Uint8Array, fixed?: { salt: Uint8Array; scalar: Uint8Array }): Promise<Started> {
  const salt = fixed?.salt ?? random(16);
  const a = scalar(fixed?.scalar ?? random(64));
  const G = await generator(password, salt, ctx);
  const msgA = concat(salt, G.multiply(a).toBytes());
  return {
    msgA,
    finish: async (msgB) => {
      if (msgB.length !== 32) throw new Error("cpace: invalid peer message");
      return finishKey(msgB, concat(msgA, msgB), a);
    },
  };
}

/** B's side: from msgA, msgB to send and the key. */
export async function exchange(password: string, ctx: Uint8Array, msgA: Uint8Array, fixedScalar?: Uint8Array): Promise<{ msgB: Bytes; key: Bytes }> {
  if (msgA.length !== 48) throw new Error("cpace: invalid peer message");
  const salt = msgA.subarray(0, 16);
  const b = scalar(fixedScalar ?? random(64));
  const G = await generator(password, salt, ctx);
  const msgB = new Uint8Array(G.multiply(b).toBytes()) as Bytes;
  const key = await finishKey(msgA.subarray(16), concat(msgA, msgB), b);
  return { msgB, key };
}


