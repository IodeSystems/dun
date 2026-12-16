// The log's bytes against Go's (internal/pairing/vectors_test.go makeLog),
// and the draft check: the desk signs only what it asked for.

import { describe, expect, it } from "vitest";
import V from "./vectors.json";
import { b64, fromB64, fromHex, hex } from "./bytes";
import { signFromSeed } from "./devkey";
import { changeHash, changeSignedBytes, createChange, draftSays, headsOf, nextChange, type Change } from "./log";
import { relaySystemID } from "./system";

const S = V.system;
const L = V.log;

describe("the membership log's bytes", () => {
  it("a create and an add, as Go signs them", async () => {
    const k = await signFromSeed(fromHex(S.deviceSeed));
    const c = await createChange(fromHex(S.system), "Personal ✓", "Carl's phone", k, fromHex(S.deviceDH), S.at);
    expect(hex(changeSignedBytes(c))).toBe(L.createSigned);
    expect(hex(fromB64(c.sig))).toBe(L.createSig);
    expect(hex(await changeHash(c))).toBe(L.createHash);
    const goAdd = JSON.parse(L.addJSON) as Change;
    const add = await nextChange({ entries: [c] }, { op: "add", kind: "host", key: goAdd.key, dh: goAdd.dh, name: "box", at: S.at + 1 }, k);
    expect(add.parents).toEqual([b64(fromHex(L.createHash))]);
    expect(hex(changeSignedBytes(add))).toBe(L.addSigned);
    expect(hex(fromB64(add.sig))).toBe(L.addSig);
    expect(hex(await changeHash(goAdd))).toBe(L.addHash);
    expect(await headsOf({ entries: [c, add] })).toEqual([b64(fromHex(L.addHash))]);
  });
  it("a set with two parents, sorted", () => {
    const set = { system: b64(fromHex(S.system)), parents: [b64(fromHex(L.addHash)), b64(fromHex(L.createHash))], op: "set" as const, subject: "lock.enforce", value: b64(new TextEncoder().encode("1")), at: S.at + 2, by: b64(fromHex(S.devicePub)) };
    expect(hex(changeSignedBytes(set))).toBe(L.setSigned);
  });
  it("the origin label is the relay id", async () => {
    expect(await relaySystemID(b64(fromHex(S.system)))).toBe(L.label);
  });
});

describe("a draft says what was asked", () => {
  it("refuses one that changes what was asked, or is not this device's", async () => {
    const k = await signFromSeed(fromHex(S.deviceSeed));
    const system = b64(fromHex(S.system));
    const base: Change = { system, parents: [b64(fromHex(L.createHash))], op: "rename", name: "Work", at: Date.now(), by: b64(k.pub), sig: "" };
    const d = (c: Change) => ({ change: c, signed_bytes: b64(changeSignedBytes(c)) });
    expect(draftSays(d(base), { op: "rename", name: "Work" }, system, k.pub)).toBeNull();
    expect(draftSays(d({ ...base, name: "Evil" }), { op: "rename", name: "Work" }, system, k.pub)).toMatch(/name/);
    expect(draftSays(d({ ...base, op: "remove" }), { op: "rename", name: "Work" }, system, k.pub)).toMatch(/remove/);
    expect(draftSays(d({ ...base, key: base.by }), { op: "rename", name: "Work" }, system, k.pub)).toMatch(/member/);
    expect(draftSays(d(base), { op: "rename", name: "Work" }, b64(new Uint8Array(16)), k.pub)).toMatch(/another system/);
    expect(draftSays({ change: base, signed_bytes: b64(new Uint8Array(3)) }, { op: "rename", name: "Work" }, system, k.pub)).toMatch(/signed bytes/);
    expect(draftSays(d({ ...base, by: b64(new Uint8Array(32)) }), { op: "rename", name: "Work" }, system, k.pub)).toMatch(/this device/);
  });
});
