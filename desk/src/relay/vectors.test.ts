// The desk's relay crypto against the vectors Go makes
// (internal/pairing/vectors_test.go): the Noise handshake and transport,
// rekey, session and stream frames, CPace, the pairing keys, the system's
// signed entries and mailbox ids, TOTP, the word list, and the join number.

import { describe, expect, it } from "vitest";
import { ed25519 } from "@noble/curves/ed25519.js";
import V from "./vectors.json";
import { aesKey, b64, dec, fromHex, hex, hkdfExpand32, nonce, seal, sha256, utf8 } from "./bytes";
import { dhFromPrivate, signFromSeed, verify } from "./devkey";
import { CipherState, Initiator, PROLOGUE, Transport } from "./noise";
import { encodeFrame, encodeStreamFrame } from "./session";
import { contextInfo, exchange, generator, start } from "./cpace";
import { joinNumber, pairContext } from "./pair";
import { entryHash, fromBase32, hotp, mailboxID, otpauthURI, parseCode, signedBytes, totpCounter, verifyList, type Entry } from "./system";
import { WORDS } from "./words";

const N = V.noise;

describe("noise vectors", () => {
  for (const web of [true, false]) {
    it(`handshake and transport (${web ? "WebCrypto" : "@noble/curves"} keys)`, async () => {
      expect(PROLOGUE).toBe(N.prologue);
      const s = await dhFromPrivate(fromHex(N.devStatic), web);
      const e = await dhFromPrivate(fromHex(N.devEph), web);
      expect(hex(s.pub)).toBe(N.devStaticPub);
      expect(hex(e.pub)).toBe(N.devEphPub);
      const ini = new Initiator(s, fromHex(N.hostStaticPub), e);
      const m1 = await ini.writeMessage(utf8(N.payload1));
      expect(hex(m1)).toBe(N.msg1);
      const r = await ini.readMessage(fromHex(N.msg2));
      expect(dec.decode(r.payload)).toBe(N.payload2);
      const t = new Transport(r.send, r.recv);
      for (const tr of N.transport) {
        if (tr.fromDevice) expect(hex(await t.encrypt(utf8(tr.plain)))).toBe(tr.cipher);
        else expect(dec.decode(await t.decrypt(fromHex(tr.cipher)))).toBe(tr.plain);
      }
    });
  }

  it("refuses a tampered answer", async () => {
    const ini = new Initiator(await dhFromPrivate(fromHex(N.devStatic)), fromHex(N.hostStaticPub), await dhFromPrivate(fromHex(N.devEph)));
    await ini.writeMessage(utf8(N.payload1));
    const m2 = fromHex(N.msg2);
    m2[40] ^= 1;
    await expect(ini.readMessage(m2)).rejects.toThrow();
  });

  it("rekeys as flynn/noise does", async () => {
    const c = await CipherState.of(fromHex(N.rekey.key));
    await c.rekey();
    expect(hex(c.rawKey()!)).toBe(N.rekey.rekeyed);
  });

  it("encodes session and stream frames as Go does", () => {
    for (const f of N.frames) {
      const inner = f.type === 1 ? encodeStreamFrame(f.op, f.stream, f.flags, utf8(f.body)) : undefined;
      expect(hex(encodeFrame(f.type, f.seq, f.ack, inner))).toBe(f.encoded);
    }
  });
});

describe("cpace vectors", () => {
  const C = V.cpace;
  it("makes Go's generator, messages and key", async () => {
    const ctx = pairContext(C.nameplate);
    expect(hex(ctx)).toBe(C.context);
    expect(hex(contextInfo("dun-pair-issuer", "dun-pair-claimer", utf8("dun-pair-v1 nameplate 7")))).toBe(C.context);
    expect(hex((await generator(C.code, fromHex(C.salt), ctx)).toBytes())).toBe(C.generator);
    const a = await start(C.code, ctx, { salt: fromHex(C.salt), scalar: fromHex(C.scalarA) });
    expect(hex(a.msgA)).toBe(C.msgA);
    const b = await exchange(C.code, ctx, a.msgA, fromHex(C.scalarB));
    expect(hex(b.msgB)).toBe(C.msgB);
    expect(hex(b.key)).toBe(C.key);
    expect(hex(await a.finish(b.msgB))).toBe(C.key);
  });

  it("derives the pairing channel's keys and first message as Go does", async () => {
    const key = fromHex(V.cpace.key);
    expect(hex(await hkdfExpand32(key, "dun-pair-v1 issuer to claimer"))).toBe(V.cpace.toClaimer);
    expect(hex(await hkdfExpand32(key, "dun-pair-v1 claimer to issuer"))).toBe(V.cpace.toIssuer);
    const k = await aesKey(fromHex(V.cpace.toIssuer));
    expect(hex(await seal(k, nonce(0), utf8("dun-pair-v1"), utf8('{"t":"hello"}')))).toBe(V.cpace.helloCipher);
  });

  it("gives different keys for a wrong code", async () => {
    const ctx = pairContext(7);
    const a = await start("7-guitar-orbit-velvet", ctx);
    const b = await exchange("7-guitar-orbit-walrus", ctx, a.msgA);
    expect(hex(await a.finish(b.msgB))).not.toBe(hex(b.key));
  });

  it("refuses a peer message that is not a point", async () => {
    const ctx = pairContext(7);
    const a = await start("7-guitar-orbit-velvet", ctx);
    await expect(a.finish(new Uint8Array(32).fill(0xff))).rejects.toThrow();
    await expect(a.finish(new Uint8Array(32))).rejects.toThrow(); // the identity
  });
});

describe("system vectors", () => {
  const S = V.system;
  for (const web of [true, false]) {
    it(`signs and hashes an entry as Go does (${web ? "WebCrypto" : "@noble/curves"})`, async () => {
      const k = await signFromSeed(fromHex(S.deviceSeed), web);
      expect(hex(k.pub)).toBe(S.devicePub);
      const e: Entry = JSON.parse(S.entryJSON);
      expect(hex(signedBytes(e))).toBe(S.signed);
      expect(hex(await k.sign(signedBytes(e)))).toBe(S.sig); // Ed25519 is deterministic
      expect(e.sig).toBe(b64(fromHex(S.sig)));
      expect(hex(await entryHash(e))).toBe(S.hash);
      expect(await verify(fromHex(S.hostPub), new Uint8Array([...utf8("dun-system-attest-v1\n"), ...fromHex(S.hash)]), fromHex(S.attest))).toBe(true);
      const st = await verifyList([e]);
      expect(st.name).toBe("Personal ✓");
      expect(st.members[0].name).toBe("Carl's phone");
    });
  }

  it("computes a host's mailbox as Go does", async () => {
    expect(await mailboxID(fromHex(S.hostPub))).toBe(S.mailbox);
  });

  it("refuses a tampered entry", async () => {
    const e: Entry = JSON.parse(S.entryJSON);
    await expect(verifyList([{ ...e, name: "evil" }])).rejects.toThrow(/signature/);
  });

  it("checks noble against the vector too", () => {
    expect(ed25519.verify(fromHex(S.sig), fromHex(S.signed), fromHex(S.devicePub))).toBe(true);
  });
});

describe("totp and codes", () => {
  it("makes Go's code", async () => {
    const T = V.totp;
    expect(await hotp(fromBase32(T.secret), totpCounter(T.unix))).toBe(T.code);
    expect(otpauthURI("Personal", fromBase32(T.secret))).toBe(T.otpauth.replace("dun:Personal", encodeURIComponent("dun:Personal")));
  });

  it("matches RFC 6238's SHA-1 vector", async () => {
    const secret = utf8("12345678901234567890");
    expect(await hotp(secret, totpCounter(59))).toBe("287082");
  });

  it("uses Go's word list", async () => {
    expect(WORDS.length).toBe(256);
    expect(new Set(WORDS).size).toBe(256);
    expect(hex(await sha256(utf8(WORDS.join("\n"))))).toBe(V.wordsSHA256);
  });

  it("makes Go's join number", async () => {
    const J = V.joinNumber;
    expect(await joinNumber(fromHex(J.key), fromHex(J.d1), fromHex(J.d2), J.n)).toBe(J.number);
    expect(J.number).toBe("77"); // docs/relay.md "Either side shows the code"
  });

  it("parses typed codes", () => {
    expect(parseCode(" 7 Guitar orbit-VELVET ")?.code).toBe("7-guitar-orbit-velvet");
    expect(parseCode("7-guitar-orbit")).toBeNull();
    expect(parseCode("7-guitar-orbit-notaword")).toBeNull();
    expect(parseCode("0-guitar-orbit-velvet")).toBeNull();
  });
});
