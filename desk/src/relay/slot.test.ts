// @vitest-environment happy-dom
// @vitest-environment-options {"url": "https://dun.example/"}
// The reverse join's first leg (docs/relay.md "Either side shows the
// code"): the slot id and the sealed frame pinned to Go's
// (internal/pairing/slot_test.go TestSlotDeskVector), the link both ways,
// #pair= out of the address at once, and the wait and the drop through a
// relay (testdata/fakerelay.ts): only after waiting is there a link; one
// frame; a dead slot refuses a second member.

import { afterEach, describe, expect, it } from "vitest";
import { FakeRelay } from "./testdata/fakerelay";
import { sendSlot } from "./pair";
import { openSlot, parseSlotLink, sealSlot, slotID, slotLink, takePair, waitSlot } from "../shell/slot";

const S = Uint8Array.from({ length: 16 }, (_, i) => i);
const IV = Uint8Array.from({ length: 12 }, (_, i) => 0xa0 + i);
const MSG = '{"name":"Personal","origin":"https://8d69f274fbd881fa6e81809919718729.dun.example","link":"#join=7-guitar-orbit-velvet"}';
const FRAME =
  "a0a1a2a3a4a5a6a7a8a9aaab1e0d173876f65a040204fcfd75a8bebf39ad04fb080a04a32ec5716acdef0269733bdbaef36a32ea5f0acedcacef4bab7f6b58f1a147533af9189640f90ea6c65187cb89bcde72f1aa0fe21b83df97d492894ce8b44f510a5fb124f09cdb37b9d1bafbd049a555b90573e31ed55973b728cfa5c02820858ca1eaaba344e7bf805681979f6634f38a";
const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
const fromHex = (s: string) => Uint8Array.from(s.match(/../g)!, (h) => parseInt(h, 16));

describe("the slot's bytes", () => {
  it("match Go's", async () => {
    expect(await slotID(S)).toBe("a87353c5e0130b2ba8679c2fc4031ee2");
    expect(hex(await sealSlot(S, new TextEncoder().encode(MSG), IV))).toBe(FRAME);
    expect(new TextDecoder().decode(await openSlot(S, fromHex(FRAME)))).toBe(MSG);
  });
  it("a frame for another code, or changed, does not open", async () => {
    const other = S.slice();
    other[0] ^= 1;
    await expect(openSlot(other, fromHex(FRAME))).rejects.toThrow("does not open");
    const f = fromHex(FRAME);
    f[20] ^= 1;
    await expect(openSlot(S, f)).rejects.toThrow("does not open");
    await expect(sealSlot(S, new Uint8Array(1024))).rejects.toThrow("over 1024");
  });
});

describe("the link", () => {
  it("names its relay, S in the fragment only", () => {
    const l = slotLink("https://dun.example/some/path?x=1", S);
    expect(l).toBe("https://dun.example/#pair=AAECAwQFBgcICQoLDA0ODw");
    expect(parseSlotLink(l)).toEqual({ relay: "https://dun.example", host: "dun.example", secret: S });
    expect(parseSlotLink("http://localhost:27800/#pair=AAECAwQFBgcICQoLDA0ODw")?.host).toBe("localhost:27800");
  });
  it("not one: null", () => {
    for (const l of ["", "dun.example/#pair=AAECAwQFBgcICQoLDA0ODw", "https://dun.example/#join=7-guitar-orbit-velvet", "https://dun.example/#pair=AAEC", "https://dun.example/#pair=AAECAwQFBgcICQoLDA0ODw&x=1", "ftp://dun.example/#pair=AAECAwQFBgcICQoLDA0ODw"])
      expect(parseSlotLink(l), l).toBeNull();
  });
  it("takePair takes #pair= out of the address", () => {
    history.replaceState(null, "", "/#pair=AAECAwQFBgcICQoLDA0ODw");
    expect(takePair()).toBe(true);
    expect(location.hash).toBe("");
    expect(takePair("#join=7-a-b-c")).toBe(false);
  });
});

describe("the wait and the drop", () => {
  let r: FakeRelay;
  afterEach(() => r?.slots.clear());
  const drop = { name: "Work", origin: "https://8d69f274fbd881fa6e81809919718729.dun.example", link: "#join=7-guitar-orbit-velvet" };

  it("D2 waits, then shows its link; D1's frame reaches it; the slot is then dead", async () => {
    r = new FakeRelay();
    const w = await waitSlot("https://dun.example", r.WS);
    const [slot] = [...r.slots.keys()];
    expect(r.said).toEqual([{ t: "wait", slot }]);
    const p = parseSlotLink(w.link)!;
    expect(p.host).toBe("dun.example");
    expect(await slotID(p.secret)).toBe(slot);
    const got = w.recv();
    await sendSlot("https://dun.example", p.secret, drop, undefined, r.WS);
    expect(await got).toEqual(drop);
    expect(r.said[1]).toEqual({ t: "allocate", for: slot });
    // A second member, or a second wait, on the dead slot: refused.
    await expect(sendSlot("https://dun.example", p.secret, drop, undefined, r.WS)).rejects.toThrow("this code expired");
  });

  it("the slot expires or its waiter is lost: recv throws", async () => {
    r = new FakeRelay();
    const w = await waitSlot("https://dun.example", r.WS);
    const got = w.recv();
    r.expire([...r.slots.keys()][0]);
    await expect(got).rejects.toThrow("expired");
    const w2 = await waitSlot("https://dun.example", r.WS);
    const got2 = w2.recv();
    r.drop([...r.slots.keys()][1]);
    await expect(got2).rejects.toThrow();
  });
});
