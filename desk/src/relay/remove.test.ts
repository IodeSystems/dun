// Removing a host or a device (flows.removeFromSystem, docs/relay.md
// "Removing a host or a device"): the device signs the remove entry; a host
// that is on checks the authenticator code and attests it, another than the
// one removed first, so a dead host can be removed; the rest take it by
// sync. Hosts here are stand-ins that check the code and attest as
// internal/acpsys does.

import { describe, expect, it } from "vitest";
import { b64, concat, equal, utf8 } from "./bytes";
import { generate, type DeviceKeys } from "./devkey";
import { NoHostError, hostsOf, removeFromSystem, type HostRef, type LocalSystem, type SysCall } from "./flows";
import { entryHash, genesis, nextEntry, verifyList, type Entry } from "./system";

const CODE = "123456";

async function attest(e: Entry, host: DeviceKeys): Promise<Entry> {
  const sig = await host.sign.sign(concat(utf8("dun-system-attest-v1\n"), await entryHash(e)));
  return { ...e, att: [...(e.att ?? []), { host: b64(host.sign.pub), sig: b64(sig) }] };
}

/** A system of this device and two hosts (a, b), each entry attested. */
async function world() {
  const me = (await generate()).keys;
  const a = (await generate()).keys;
  const b = (await generate()).keys;
  let entries: Entry[] = [await genesis("Personal", "Chrome on Mac", me.sign, me.dh.pub)];
  for (const [h, name] of [[a, "desktop"], [b, "laptop"]] as const) {
    const e = await nextEntry(entries, "add", { kind: "host", key: h.sign.pub, dh: h.dh.pub, name }, me.sign);
    entries = [...entries, await attest(e, h)];
  }
  const sys: LocalSystem = { name: "Personal", relay: "https://relay.example", deviceName: "Chrome on Mac", entries };
  const keysOf = new Map([
    ["desktop", a],
    ["laptop", b],
  ]);
  const calls: { host: string; path: string; body: any }[] = [];
  // Each host checks the code (CODE), applies and attests, or takes a list by sync.
  const call: SysCall = async (h, path, b) => {
    const body = b as any;
    calls.push({ host: h.name, path, body });
    if (path === "/_sys/change") {
      if (body.totp !== CODE) return { error: "the authenticator code is not right" };
      await verifyList([...entries, body.entry], 1);
      return { entries: [...entries, await attest(body.entry, keysOf.get(h.name)!)] };
    }
    if (path === "/_sys/sync") {
      await verifyList(body.entries);
      return { entries: body.entries };
    }
    throw new Error("no such call");
  };
  const hosts = await hostsOf(await verifyList(entries));
  const ref = (name: string) => hosts.find((h) => h.name === name)!;
  return { me, a, b, sys, call, calls, ref };
}

const member = (h: HostRef) => ({ kind: "host" as const, key: h.key, dh: h.dh, name: h.name });

describe("removing a member", () => {
  it("removes a dead host: signed by this device, checked and attested by another host, with the code", async () => {
    const w = await world();
    const dead = w.ref("laptop");
    const up = (h: HostRef) => h.name !== "laptop";
    const r = await removeFromSystem(w.sys, member(dead), CODE, w.me, w.call, up);
    expect(r.by.name).toBe("desktop");
    expect(w.calls.map((c) => `${c.host} ${c.path}`)).toEqual(["desktop /_sys/change"]); // the dead host is not called
    const sent = w.calls[0].body;
    expect(sent.totp).toBe(CODE);
    expect(sent.entry).toMatchObject({ op: "remove", kind: "host", key: b64(dead.key), dh: b64(dead.dh), name: "laptop", by: b64(w.me.sign.pub), seq: 3 });
    expect(sent.entry.att).toBeUndefined(); // the host attests, not the device
    const after = await verifyList(r.sys.entries); // every entry attested, the removal included
    expect(after.members.map((m) => m.name)).toEqual(["Chrome on Mac", "desktop"]);
    expect(r.told.map((h) => h.name)).toEqual(["desktop"]);
  });

  it("asks another host than the one removed, then syncs the list to the rest (the removed one too, so it leaves)", async () => {
    const w = await world();
    const r = await removeFromSystem(w.sys, member(w.ref("desktop")), CODE, w.me, w.call, () => true);
    expect(r.by.name).toBe("laptop");
    expect(w.calls.map((c) => `${c.host} ${c.path}`)).toEqual(["laptop /_sys/change", "desktop /_sys/sync"]);
    expect(r.told.map((h) => h.name).sort()).toEqual(["desktop", "laptop"]);
  });

  it("asks the host itself when it is the only one on", async () => {
    const w = await world();
    const r = await removeFromSystem(w.sys, member(w.ref("desktop")), CODE, w.me, w.call, (h) => h.name === "desktop");
    expect(r.by.name).toBe("desktop");
  });

  it("needs the authenticator's code: a wrong one is the host's refusal, not tried on another", async () => {
    const w = await world();
    await expect(removeFromSystem(w.sys, member(w.ref("laptop")), "000000", w.me, w.call, () => true)).rejects.toThrow("desktop: the authenticator code is not right");
    expect(w.calls.length).toBe(1);
  });

  it("says so when no host is on to check the code, and when it is the only host", async () => {
    const w = await world();
    await expect(removeFromSystem(w.sys, member(w.ref("laptop")), CODE, w.me, w.call, () => false)).rejects.toBeInstanceOf(NoHostError);
    // A system whose only host is dead.
    const one: LocalSystem = { ...w.sys, entries: w.sys.entries.slice(0, 2) };
    await expect(removeFromSystem(one, member(w.ref("desktop")), CODE, w.me, w.call, () => false)).rejects.toThrow(/only host, and it is not on/);
    expect(w.calls.length).toBe(0);
  });

  it("refuses to remove the system's last device before asking any host", async () => {
    const w = await world();
    const me = { kind: "device" as const, key: w.me.sign.pub, dh: w.me.dh.pub, name: "Chrome on Mac" };
    await expect(removeFromSystem(w.sys, me, CODE, w.me, w.call, () => true)).rejects.toThrow(/at least one device/);
    expect(w.calls.length).toBe(0);
    // Not a member any more: refused too.
    const r = await removeFromSystem(w.sys, member(w.ref("laptop")), CODE, w.me, w.call, () => true);
    const gone = w.ref("laptop");
    await expect(removeFromSystem(r.sys, member(gone), CODE, w.me, w.call, () => true)).rejects.toThrow(/no such member/);
    expect(equal(gone.key, w.b.sign.pub)).toBe(true);
  });
});
