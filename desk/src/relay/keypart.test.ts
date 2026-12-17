// The ceremony client against agentkit trust/keypart's client vectors
// (testdata/client_vectors.json, copied from agentkit dev 5ea0fbc): the
// challenge (with the ref term), the FROST round's share, the PRF salt,
// and the assertion Unlock takes.

import { describe, expect, it, vi } from "vitest";
import { ed25519, ed25519_FROST as F } from "@noble/curves/ed25519.js";
import V from "./testdata/keypart_vectors.json";
import { b64, fromB64, fromHex, hex } from "./bytes";
import { IDS, challengeOf, challengePreimage, checkPart, deal, forUnlock, prfSalt, publicOf, signRound, type BeginOut, type Part } from "./keypart";

const pub = V.public as any;

function outOf(c: (typeof V.challenges)[number]): BeginOut {
  return {
    ceremony: c.ceremony,
    kind: c.kind as BeginOut["kind"],
    key_id: "",
    minisign_id: pub.minisign_id,
    public: pub,
    message: b64(fromHex(c.message_hex)),
    comment: c.comment,
    ref: c.ref,
    rounds: 1,
    commitment: { id: 1, hiding: b64(fromHex(c.host_hiding)), binding: b64(fromHex(c.host_binding)) },
    assertion: { publicKey: {} },
    challenge_nonce: b64(fromHex(c.challenge_nonce)),
    expires: "",
  };
}

describe("keypart's ceremony client", () => {
  it("recomputes every vector's challenge, the ref after the comment", async () => {
    expect(V.challenges.some((c) => c.ref !== "")).toBe(true);
    for (const c of V.challenges) {
      expect(hex(await challengePreimage(outOf(c)))).toBe(c.preimage_hex);
      expect(hex(await challengeOf(outOf(c)))).toBe(c.challenge_hex);
    }
  });

  it("an empty ref and comment hash as SHA-256(\"\")", () => {
    const c = V.challenges[0];
    expect(c.ref).toBe("");
    expect(c.ref_sha256).toBe("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855");
    expect(c.comment_sha256).toBe(c.ref_sha256);
  });

  it("signs part 2's share of the round as the vectors do", () => {
    const r = V.round;
    const host = r.commitments.find((c) => c.id === 1)!;
    const dev = r.commitments.find((c) => c.id === 2)!;
    const part: Part = { n: 2, share: fromHex((V.shares as any)["2"]) };
    checkPart(part, pub);
    const out = signRound(part, pub, { id: 1, hiding: b64(fromHex(host.hiding)), binding: b64(fromHex(host.binding)) }, fromHex(r.message_hex), {
      hiding: fromHex(dev.hiding_nonce),
      binding: fromHex(dev.binding_nonce),
    });
    expect(hex(out.share)).toBe((r.signature_shares as any)["2"]);
    expect(out.commitment).toEqual({ id: 2, hiding: b64(fromHex(dev.hiding)), binding: b64(fromHex(dev.binding)) });
  });

  it("refuses a part that is not the key's", () => {
    expect(() => checkPart({ n: 2, share: fromHex((V.shares as any)["3"]) }, pub)).toThrow();
  });

  it("the PRF salt is SHA-256(\"trust part 2 v1\")", async () => {
    expect(hex(await prfSalt())).toBe(V.seal.prf_salt_hex);
  });

  it("deals 2-of-3: part 1 and part 2 sign under the group key", () => {
    const d = deal();
    expect(d.public.minisign_id).toMatch(/^[0-9A-F]{16}$/);
    expect(Object.keys(d.public.verifying)).toEqual(["1", "2", "3"]);
    for (const p of d.parts) checkPart(p, d.public);
    const P = publicOf(d.public);
    const msg = new TextEncoder().encode("a grant");
    const host = { identifier: IDS[0], signingShare: d.part1 };
    const hc = F.commit(host);
    const r = signRound(d.parts[0], d.public, { id: 1, hiding: b64(hc.commitments.hiding), binding: b64(hc.commitments.binding) }, msg);
    const dc = { identifier: IDS[1], hiding: fromB64(r.commitment.hiding), binding: fromB64(r.commitment.binding) };
    const list = [hc.commitments, dc];
    const hs = F.signShare(host, P, hc.nonces, list, msg);
    const sig = F.aggregate(P, list, msg, { [IDS[0]]: hs, [IDS[1]]: r.share });
    expect(ed25519.verify(sig, msg, fromB64(d.public.commitments[0]))).toBe(true);
  });

  it("Unlock's assertion carries no PRF results, and the userHandle as the passkey gave it", () => {
    const a = forUnlock({
      id: "abc",
      rawId: "abc",
      type: "public-key",
      response: { clientDataJSON: "cd", authenticatorData: "ad", signature: "sig", userHandle: "dev" },
    });
    expect(a).toEqual({ id: "abc", rawId: "abc", type: "public-key", response: { clientDataJSON: "cd", authenticatorData: "ad", signature: "sig", userHandle: "dev" }, clientExtensionResults: {} });
  });
});

describe("a new passkey", () => {
  it("asks for PRF at creation (a security key gives it only then)", async () => {
    const { makePasskey } = await import("./passkey");
    let asked: any;
    const raw = new Uint8Array([1]).buffer;
    vi.stubGlobal("location", { hostname: "abc.localhost" });
    vi.stubGlobal("navigator", {
      credentials: {
        create: async (o: any) => {
          asked = o;
          return { rawId: raw, response: { clientDataJSON: raw, attestationObject: raw } };
        },
      },
    });
    try {
      await makePasskey(b64(new Uint8Array(32)), ["abc.localhost"], { key: new Uint8Array(32), name: "phone" }, "Personal");
    } finally {
      vi.unstubAllGlobals();
    }
    expect(asked.publicKey.extensions).toEqual({ prf: {} });
  });
});
