// Every change, a removal among them, as the desk makes it (docs/relay.md
// "Every change is approved", "The desk's calls"): the host drafts, the
// desk checks the draft says what was asked and signs its bytes, the host
// holds the proposal, and the approval goes to that host. The hosts here
// are stand-ins that draft and check as internal/acpsys does; the bytes
// are the Go ones (log.test.ts pins them).

import { describe, expect, it } from "vitest";
import { b64, fromB64 } from "./bytes";
import { generate } from "./devkey";
import { changeHash, changeSignedBytes, type Ask, type Change } from "./log";
import { approve, propose, SysError, type Answer, type HostLink } from "./syscalls";
import { scope, withSystem, own } from "./sysscope";

const SYSTEM = b64(Uint8Array.from({ length: 16 }, (_, i) => i));
const CODE = "123456";

/** A stand-in host: drafts the change asked for (tamper changes it first), holds the proposal, approves with CODE. */
function host(name: string, mailbox: string, tamper?: (c: Change) => Change, proposal?: (hash: Uint8Array) => Record<string, unknown>) {
  const calls: { path: string; body: any }[] = [];
  const held = new Map<string, Change>();
  let me = "";
  const link: HostLink = {
    name,
    mailbox,
    async call(path: string, body?: unknown): Promise<Answer> {
      const b = body as any;
      calls.push({ path, body: b });
      if (path === "/_sys/revoke" || path === "/_sys/rename" || path === "/_sys/draft") {
        const ask = path === "/_sys/revoke" ? { op: "remove", key: b.key } : path === "/_sys/rename" ? { op: "rename", ...b } : b;
        let c: Change = { system: SYSTEM, parents: [b64(new Uint8Array(32).fill(7))], op: ask.op, at: Date.now(), by: me, sig: "" };
        for (const k of ["kind", "key", "dh", "name", "subject", "value"] as const) if (ask[k]) c[k] = ask[k];
        if (tamper) c = tamper(c);
        return { status: 200, body: { change: c, signed_bytes: b64(changeSignedBytes(c)), summary: `${c.op} ${c.key ?? c.name ?? ""}` } };
      }
      if (path === "/_sys/propose") {
        const sum = await changeHash(b.change);
        const hash = b64(sum);
        held.set(hash, b.change);
        return { status: 200, body: { hash, summary: "the change", fate: { status: "waiting" }, needs: ["totp"], ...proposal?.(sum) } };
      }
      if (path === "/_sys/approve") {
        if (!held.has(b.hash)) return { status: 410, body: { error: "no such proposal (expired?)" } };
        if (b.totp !== CODE) return { status: 401, body: { error: "the authenticator code is not right" } };
        return { status: 200, body: { hash: b.hash, summary: "the change", method: "totp", fate: { status: "applied" } } };
      }
      return { status: 404, body: { error: "no such call" } };
    },
  };
  return { link, calls, held, setMe: (k: string) => (me = k) };
}

describe("a change, drafted at a host and approved there", () => {
  it("revokes a member: the host's draft, checked and signed here, approved with the code", async () => {
    const { keys } = await generate();
    const h = host("desktop", "mb-desktop");
    h.setMe(b64(keys.sign.pub));
    const gone = b64(new Uint8Array(32).fill(3));
    const got = await withSystem("aaaa", async (sys) => {
      const link = scope(sys, h.link);
      const p = await propose(sys, link, { op: "remove", key: gone }, SYSTEM, keys.sign);
      expect(own(sys, p).at).toBe("mb-desktop");
      return approve(sys, link, p, { totp: CODE });
    });
    expect(got.fate.status).toBe("applied");
    expect(h.calls.map((c) => c.path)).toEqual(["/_sys/revoke", "/_sys/propose", "/_sys/approve"]);
    const signed: Change = h.calls[1].body.change;
    expect(signed.key).toBe(gone);
    // The signature is this device's over the bytes the host showed.
    const ok = await crypto.subtle.verify("Ed25519", await crypto.subtle.importKey("raw", keys.sign.pub as BufferSource, "Ed25519", false, ["verify"]), fromB64(signed.sig) as BufferSource, changeSignedBytes(signed) as BufferSource);
    expect(ok).toBe(true);
  });

  it("signs nothing a host changed: another member, another system, another signer", async () => {
    const { keys } = await generate();
    const other = b64(new Uint8Array(32).fill(9));
    const cases: [string, (c: Change) => Change, RegExp][] = [
      ["another member", (c) => ({ ...c, key: other }), /its key is not the one asked for/],
      ["another system", (c) => ({ ...c, system: b64(new Uint8Array(16)) }), /another system/],
      ["another signer", (c) => ({ ...c, by: other }), /not signed by this device/],
      ["another op", (c) => ({ ...c, op: "add" }), /it is a add, not a remove/],
      ["an extra subject", (c) => ({ ...c, subject: "lock.enforce" }), /names a subject/],
    ];
    for (const [what, tamper, want] of cases) {
      const h = host("desktop", "mb", tamper);
      h.setMe(b64(keys.sign.pub));
      const err: Error | null = await withSystem("aaaa", (sys) => propose(sys, scope(sys, h.link), { op: "remove", key: b64(new Uint8Array(32).fill(3)) }, SYSTEM, keys.sign).then(() => null, (e: Error) => e));
      expect(err?.message, what).toMatch(want);
      expect(h.calls.map((c) => c.path), what).toEqual(["/_sys/revoke"]); // nothing proposed
    }
  });

  it("gives the host's refusal as it is: a wrong code is a 401, an expired proposal a 410", async () => {
    const { keys } = await generate();
    const h = host("desktop", "mb");
    h.setMe(b64(keys.sign.pub));
    await withSystem("aaaa", async (sys) => {
      const link = scope(sys, h.link);
      const ask: Ask = { op: "set", subject: "lock.enforce", value: b64(new TextEncoder().encode("1")) };
      const p = await propose(sys, link, ask, SYSTEM, keys.sign);
      const wrong = await approve(sys, link, p, { totp: "000000" }).catch((e) => e);
      expect(wrong).toBeInstanceOf(SysError);
      expect(wrong.status).toBe(401);
      h.held.clear();
      const gone = await approve(sys, link, p, { totp: CODE }).catch((e) => e);
      expect(gone.status).toBe(410);
    });
  });

  it("approves only at the host the change waits at", async () => {
    const { keys } = await generate();
    const a = host("desktop", "mb-a");
    const b = host("laptop", "mb-b");
    a.setMe(b64(keys.sign.pub));
    await withSystem("aaaa", async (sys) => {
      const p = await propose(sys, scope(sys, a.link), { op: "rename", name: "Home" }, SYSTEM, keys.sign);
      await expect(approve(sys, scope(sys, b.link), p, { totp: CODE })).rejects.toThrow(/waits at another host/);
    });
    expect(b.calls).toEqual([]);
  });

  it("refuses at run time one system's proposal given to another's call (the compile-time check's backstop)", async () => {
    const { keys } = await generate();
    const h = host("desktop", "mb");
    h.setMe(b64(keys.sign.pub));
    // withSystem lets no Scoped value out (its type names S); a cast does, as a bug might.
    const p: unknown = await withSystem("aaaa", async (sys): Promise<unknown> => propose(sys, scope(sys, h.link), { op: "rename", name: "Home" }, SYSTEM, keys.sign));
    await withSystem("bbbb", async (sys) => {
      // A cast past the type check, as a bug might: own() still refuses it.
      await expect(approve(sys, scope(sys, h.link), p as never, { totp: CODE })).rejects.toThrow(/another system/);
    });
  });
});

describe("a passkey tap approves exactly the change signed here", () => {
  const rnd = (n: number, v: number) => new Uint8Array(n).fill(v);
  const cat = (a: Uint8Array, b: Uint8Array) => Uint8Array.from([...a, ...b]);
  const cases: [string, (hash: Uint8Array) => Record<string, unknown>, RegExp | null][] = [
    ["the hash, then 16 random bytes", (h) => ({ needs: ["totp", "passkey"], challenge: b64(cat(h, rnd(16, 5))) }), null],
    ["an older host's 32 random bytes", () => ({ needs: ["totp", "passkey"], challenge: b64(rnd(32, 5)) }), null],
    ["another change's hash in the challenge", () => ({ needs: ["totp", "passkey"], challenge: b64(cat(rnd(32, 1), rnd(16, 5))) }), /passkey challenge is not for this change/],
    ["a challenge of another length", (h) => ({ needs: ["totp", "passkey"], challenge: b64(cat(h, rnd(8, 5))) }), /passkey challenge is not for this change/],
    ["another change's hash", () => ({ hash: b64(rnd(32, 1)) }), /names another change/],
  ];
  for (const [what, answer, refused] of cases)
    it(`${refused ? "refuses" : "takes"} ${what}`, async () => {
      const { keys } = await generate();
      const h = host("desktop", "mb", undefined, answer);
      h.setMe(b64(keys.sign.pub));
      const got = await withSystem("aaaa", (sys) => propose(sys, scope(sys, h.link), { op: "add", kind: "device", key: b64(rnd(32, 3)), dh: b64(rnd(32, 4)), name: "phone" }, SYSTEM, keys.sign).then(() => null, (e: Error) => e));
      if (refused) expect(got?.message).toMatch(refused);
      else expect(got).toBeNull();
    });
});
