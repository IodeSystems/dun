// @vitest-environment happy-dom
// The split key's flows (keypartflow.ts) against a keypart host played
// here with the same primitives keypart uses (FROST over Ed25519,
// @noble/curves; the bound challenge): setting the split up, and
// approving a run with it. keypart's own Go host and its software
// authenticator run against dun's hooks in internal/trustkp's tests; the
// sealed record and the part text are checked against keypart's vectors.

import { beforeEach, describe, expect, it } from "vitest";
import { ed25519, ed25519_FROST as F } from "@noble/curves/ed25519.js";
import V from "./testdata/keypart_vectors.json";
import { b64, b64url, concat, fromB64, fromHex, hex, utf8 } from "./bytes";
import { IDS, challengeOf, forgetPart, keepPart, keptPart, keyIdOf, openPart, parsePart, partText, publicOf, sealPart, type BeginOut, type Commitment, type PublicJSON } from "./keypart";
import { SETTING_SPLIT, approveWithSplit, setUpSplit, type FlowDeps } from "./keypartflow";

const PRF = new Uint8Array(32).fill(0x11);
const WRAP = new Uint8Array(32).fill(0x22);

/** A keypart host: part 1, its ceremonies, the proposals it was shown. */
function fakeHost() {
  const h: any = { proposed: [] as any[], cers: new Map<string, any>(), signed: [] as Uint8Array[], wrapMade: false };
  let n = 0;
  const begin = async (kind: BeginOut["kind"], message: Uint8Array, ref: string, extra: Partial<BeginOut> = {}): Promise<BeginOut> => {
    const secret = { identifier: IDS[0], signingShare: h.part1 };
    const c = F.commit(secret);
    const commitment: Commitment = { id: 1, hiding: b64(c.commitments.hiding), binding: b64(c.commitments.binding) };
    const out: BeginOut = { ceremony: `cer-${++n}`, kind, key_id: h.keyId, minisign_id: h.pub.minisign_id, public: h.pub, message: b64(message), ref, rounds: 1, commitment, assertion: { publicKey: {} }, challenge_nonce: b64(new Uint8Array(32).fill(n)), expires: "", ...extra };
    out.assertion = { publicKey: { challenge: b64url(await challengeOf(out)), rpId: "x.localhost", allowCredentials: [{ id: "Y3JlZA" }] } };
    h.cers.set(out.ceremony, { out, nonces: c.nonces, mine: c.commitments, message });
    return out;
  };
  const refOK = (ref: string) => {
    if (!h.proposed.some((p: any) => hex(fromB64(p.hash)) === ref)) throw new Error("no such change waits here");
  };
  h.call = async (route: string, body: any) => {
    switch (route) {
      case "/split":
        refOK(body.ref);
        h.pub = body.public as PublicJSON;
        h.part1 = fromB64(body.part1);
        h.keyId = await keyIdOf(h.pub);
        return begin("proof", concat(utf8("agentkit keypart proof v1\x00"), utf8("p")), body.ref);
      case "/draft/begin":
        refOK(body.ref);
        if (body.key_id !== h.keyId) throw new Error("not a key held here");
        return begin("draft", concat(utf8(body.domain), fromB64(body.canon)), body.ref, { domain: body.domain, canon: body.canon });
      case "/unlock": {
        const c = h.cers.get(body.ceremony);
        if (body.assertion.clientExtensionResults?.prf) throw new Error("strip the prf results");
        if (body.assertion.response.userHandle !== "ZGV2aWNl") throw new Error("User handle and User ID do not match");
        c.unlocked = true;
        const made = !h.wrapMade;
        h.wrapMade = true;
        return { ceremony: body.ceremony, passkey: "passkey", wrap: b64(WRAP), wrap_new: made };
      }
      case "/round": {
        const c = h.cers.get(body.ceremony);
        if (!c?.unlocked) throw new Error("no tap");
        const P = publicOf(h.pub);
        const dev = { identifier: IDS[body.commitment.id - 1], hiding: fromB64(body.commitment.hiding), binding: fromB64(body.commitment.binding) };
        const list = [c.mine, dev];
        const hs = F.signShare({ identifier: IDS[0], signingShare: h.part1 }, P, c.nonces, list, c.message);
        const sig = F.aggregate(P, list, c.message, { [IDS[0]]: hs, [dev.identifier]: fromB64(body.share) });
        if (!ed25519.verify(sig, c.message, fromB64(h.pub.commitments[0]))) throw new Error("the signature does not verify");
        h.signed.push(sig);
        return { state: c.out.kind === "proof" ? "tested" : "drafted", signature: b64(sig) };
      }
    }
    throw new Error("no route " + route);
  };
  return h;
}

/** A software passkey's tap: checks the challenge binds what was begun, answers the PRF when asked. */
const softTap = (prf: boolean) => async (out: BeginOut, ask?: boolean) => {
  expect(out.assertion.publicKey.challenge).toBe(b64url(await challengeOf(out)));
  return { assertion: { id: "Y3JlZA", rawId: "Y3JlZA", type: "public-key", response: { clientDataJSON: "", authenticatorData: "", signature: "", userHandle: "ZGV2aWNl" }, clientExtensionResults: {} }, prf: prf && ask ? PRF : undefined };
};

function deps(h: any, prf = true): FlowDeps {
  return {
    call: (r, b) => h.call(r, b),
    propose: async (ask) => {
      const p = { ask, hash: b64(new Uint8Array(32).fill(h.proposed.length + 1)) };
      h.proposed.push(p);
      return p;
    },
    tap: softTap(prf) as any,
  };
}

beforeEach(() => localStorage.clear());

describe("setting up the split", () => {
  it("deals here, names the key in a proposed setting, and seals part 2 under the PRF in the proof's one tap", async () => {
    const h = fakeHost();
    const made = await setUpSplit(deps(h), "primary-id");
    expect(made.keyId).toBe(h.keyId);
    const set = h.proposed[0].ask;
    expect(set.subject).toBe(SETTING_SPLIT);
    expect(JSON.parse(atob(set.value))).toEqual({ host: "primary-id", key_id: h.keyId, group: h.pub.commitments[0] });
    expect(h.signed.length).toBe(1);
    const rec = keptPart(made.minisign)!;
    expect(rec.mode).toBe("prf");
    expect(rec.cred).toBe("Y3JlZA");
    expect(made.part2).toBeUndefined(); // sealed here, not shown
    const p3 = parsePart(made.part3);
    expect(p3.key).toBe(made.minisign);
    expect(p3.part.n).toBe(3);
    const p2 = await openPart(rec, PRF, WRAP);
    expect(p2.n).toBe(2);
    expect(Array.from(p2.share)).not.toEqual(Array.from(p3.part.share));
  });

  it("without PRF, keeps nothing here and gives part 2 to keep as well", async () => {
    const h = fakeHost();
    const made = await setUpSplit(deps(h, false), "primary-id");
    expect(keptPart(made.minisign)).toBeNull();
    expect(parsePart(made.part2!).part.n).toBe(2);
  });
});

describe("approving a run with the split key", () => {
  it("proposes the approval, begins the draft with its ref, opens part 2 with the same tap and delivers the signature", async () => {
    const h = fakeHost();
    await setUpSplit(deps(h), "primary-id");
    const canon = b64(utf8(`{"key":"${h.keyId}","request":"r1"}`));
    const ask = { op: "set" as const, subject: "trust.0123456789abcdef", value: b64(utf8("{}")) };
    let delivered = "";
    const got = await approveWithSplit(deps(h), "r1", { key: h.keyId, domain: "trust-grant-v1\n", canon }, ask, async (sig) => {
      delivered = sig;
      return "ok";
    });
    expect(got).toBe("ok");
    expect(h.proposed[1].ask).toEqual(ask);
    expect(ed25519.verify(fromB64(delivered), concat(utf8("trust-grant-v1\n"), fromB64(canon)), fromB64(h.pub.commitments[0]))).toBe(true);
  });

  it("refuses a ceremony for another draft before any tap", async () => {
    const h = fakeHost();
    await setUpSplit(deps(h), "primary-id");
    const call = h.call;
    h.call = async (r: string, b: any) => (r === "/draft/begin" ? { ...(await call(r, b)), canon: b64(utf8("{}")) } : call(r, b));
    await expect(approveWithSplit(deps(h), "r1", { key: h.keyId, domain: "trust-grant-v1\n", canon: b64(utf8('{"a":1}')) }, { op: "set", subject: "s", value: "" }, async () => "x")).rejects.toThrow("not this run's draft");
  });

  it("with no copy here, takes the part from the backup and seals it for next time", async () => {
    const h = fakeHost();
    const made = await setUpSplit(deps(h), "primary-id");
    forgetPart(made.minisign);
    const canon = b64(utf8(`{"key":"${h.keyId}"}`));
    await expect(approveWithSplit(deps(h), "r1", { key: h.keyId, domain: "trust-grant-v1\n", canon }, { op: "set", subject: "s", value: "" }, async () => "x")).rejects.toThrow("keeps no part");
    const sig = await approveWithSplit(deps(h), "r1", { key: h.keyId, domain: "trust-grant-v1\n", canon }, { op: "set", subject: "s", value: "" }, async (s) => s, async () => made.part3);
    expect(sig).toBeTruthy();
    expect(keptPart(made.minisign)!.part).toBe(3);
  });
});

describe("the part's forms, against keypart's vectors", () => {
  it("opens and reproduces the sealed record (mode prf)", async () => {
    const s = V.seal;
    const rec = s.prf_record as any;
    const p = await openPart(rec, fromHex(s.prf_hex), fromHex(s.wrap_hex));
    expect(hex(p.share)).toBe(s.share_hex);
    const again = await sealPart(p, rec.key, rec.cred, fromHex(s.prf_hex), fromHex(s.wrap_hex), rec.product, new Date(rec.created), fromB64(rec.iv));
    expect(again).toEqual(rec);
    await expect(openPart(rec, fromHex(s.prf_hex), new Uint8Array(32))).rejects.toThrow("does not open");
    await expect(openPart({ ...rec, part: 3 }, fromHex(s.prf_hex), fromHex(s.wrap_hex))).rejects.toThrow("does not open");
  });

  it("reads and writes a part's text", () => {
    for (const n of ["2", "3"] as const) {
      const t = (V.part_texts as any)[n];
      const p = parsePart(t);
      expect(p.key).toBe(V.public.minisign_id);
      expect(hex(p.part.share)).toBe((V.shares as any)[n]);
      expect(partText(p.key, p.part)).toBe(t.trimEnd()); // WritePart ends the text with a newline
    }
    expect(() => parsePart("not a part")).toThrow("not a part");
  });

  it("keeps one copy per key on this device", () => {
    keepPart({ v: 1, mode: "prf", key: "AA", part: 2, cred: "c", product: "", created: "", iv: "", ct: "" });
    expect(keptPart("AA")!.part).toBe(2);
    forgetPart("AA");
    expect(keptPart("AA")).toBeNull();
  });
});
