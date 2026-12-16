// The app's system flows (docs/relay.md "The app, hostless, and adding
// hosts"), without React: creating a system, adding a host or a device by
// a code it shows, joining one by a code it is given. The pairing
// messages are internal/pairing's (Hello, Join, Done).
//
// The TOTP secret: made here with the system and shown once (as a QR); the
// app keeps it only until the first host has it, then forgets it. Adding
// a later host, the device asks an existing host to apply the change (with
// the person's code); that host answers with the secret, which the device
// hands to the new host inside the pairing channel and does not keep.

import { b64, equal, fromB64, type Bytes } from "./bytes";
import type { DeviceKeys } from "./devkey";
import type { PairChannel } from "./pair";
import { base32, fromBase32, genesis, mailboxID, newTOTPSecret, nextEntry, verifyList, type Entry, type SystemState } from "./system";

/** The app's copy of its system. */
export interface LocalSystem {
  name: string;
  relay: string;
  deviceName: string;
  entries: Entry[];
  /** base32; only until the first host has it. */
  totpPending?: string;
  /**
   * Hosts removed while they were off, on a relay that keeps no systems
   * (an open one): the app gives each the list that removes it when the
   * relay next sees it on, so it closes and stops (app.ts deliverNotices).
   */
  notices?: { name: string; key: string; dh: string; mailbox: string }[];
}

export interface HostRef {
  name: string;
  key: Bytes;
  dh: Bytes;
  mailbox: string;
}

export async function hostsOf(s: SystemState): Promise<HostRef[]> {
  const out: HostRef[] = [];
  for (const m of s.members) if (m.kind === "host") out.push({ name: m.name, key: m.key, dh: m.dh, mailbox: await mailboxID(m.key) });
  return out;
}

export async function createSystem(name: string, deviceName: string, keys: DeviceKeys, relay: string): Promise<{ sys: LocalSystem; secret: Bytes }> {
  const g = await genesis(name, deviceName, keys.sign, keys.dh.pub);
  const secret = newTOTPSecret();
  return { sys: { name, relay, deviceName, entries: [g], totpPending: base32(secret) }, secret };
}

/** internal/pairing.Hello */
export interface Hello {
  t: "hello";
  kind: "device" | "host";
  name: string;
  sign: string;
  dh: string;
}

/** A host's /_sys/ calls, through its tunnel. */
export type SysCall = (host: HostRef, path: string, body?: unknown) => Promise<any>;

export interface Pending {
  hello: Hello;
  /** Confirms with the authenticator code; resolves with the system after. name renames the newcomer first (its hostname, as it said, else). */
  confirm(code: string, name?: string): Promise<LocalSystem>;
  refuse(why?: string): Promise<void>;
}

async function applyEverywhere(sys: LocalSystem, entry: Entry, code: string, call: SysCall): Promise<{ entries: Entry[]; secret?: Bytes }> {
  const st = await verifyList(sys.entries);
  const hosts = await hostsOf(st);
  let got: { entries: Entry[]; secret?: Bytes } | null = null;
  const errors: string[] = [];
  for (const h of hosts) {
    try {
      const r = await call(h, "/_sys/change", { entry, totp: code });
      if (r.error) throw new Error(r.error);
      if (!got) got = { entries: r.entries, secret: r.totp_secret ? fromB64(r.totp_secret) : undefined };
    } catch (e) {
      errors.push(`${h.name}: ${e instanceof Error ? e.message : String(e)}`);
    }
  }
  if (!got) throw new Error(errors.join("; ") || "no host of the system answered");
  return got;
}

/**
 * The side that showed the code: reads who arrived and waits for the person's confirmation.
 * vouch admits the newcomer's key on an invite-only relay (admit.ts) before it is told it joined, so a new host's first dial is not refused.
 */
export async function issuerPending(ch: PairChannel, sys: LocalSystem, keys: DeviceKeys, call: SysCall, save: (s: LocalSystem) => Promise<void>, vouch?: (members: Bytes[]) => Promise<void>): Promise<Pending> {
  const hello = await ch.recv<Hello>();
  if (hello.t !== "hello" || (hello.kind !== "host" && hello.kind !== "device")) throw new Error("the other side said something else");
  const m = { kind: hello.kind, key: fromB64(hello.sign), dh: fromB64(hello.dh), name: hello.name };
  return {
    hello,
    async refuse(why = "the person refused it in the app") {
      await ch.send({ t: "refuse", error: why });
      ch.close();
    },
    async confirm(code: string, name?: string) {
      if (name?.trim()) m.name = name.trim();
      try {
        const entry = await nextEntry(sys.entries, "add", m, keys.sign);
        await verifyList([...sys.entries, entry], 1);
        // Admitted on the relay first: if the relay refuses, nothing has changed.
        if (vouch) await vouch([m.key]);
        let entries: Entry[];
        let secret: Bytes | undefined;
        const st = await verifyList(sys.entries);
        if (st.members.some((x) => x.kind === "host")) {
          const r = await applyEverywhere(sys, entry, code, call);
          entries = r.entries;
          secret = r.secret;
        } else {
          if (hello.kind === "device") throw new Error("add a host first: a host checks the authenticator code for every change");
          if (!sys.totpPending) throw new Error("this app has no authenticator secret to give the host");
          entries = [...sys.entries, entry];
          secret = fromBase32(sys.totpPending);
        }
        if (hello.kind === "host") {
          if (!secret) throw new Error("no authenticator secret for the new host");
          await ch.send({ t: "join", entries, totp_secret: b64(secret), totp: code, relay: sys.relay });
          secret.fill(0);
        } else await ch.send({ t: "join", entries, relay: sys.relay });
        const done = await ch.recv<{ t: string; entries?: Entry[]; error?: string }>();
        if (done.t !== "done") throw new Error(done.error || "the other side could not join");
        // A host answers with its attestation; a device with the list it took.
        const final = hello.kind === "host" && done.entries ? done.entries : entries;
        await verifyList(final);
        const next: LocalSystem = { ...sys, entries: final };
        if (hello.kind === "host") delete next.totpPending; // a host has it now
        await save(next);
        // Hosts that have not seen the new entry (the first host joining
        // attested its own addition) take it by sync; in the background: a
        // host that is offline takes it when it next serves the list.
        const hosts = (await hostsOf(await verifyList(final))).filter((h) => !equal(h.key, m.key));
        void Promise.allSettled(hosts.map((h) => call(h, "/_sys/sync", { entries: final })));
        return next;
      } finally {
        ch.close();
      }
    },
  };
}

/** No host of the system is on to check the authenticator code. */
export class NoHostError extends Error {}

/** A member to remove, as the list names it. */
export interface MemberRef {
  kind: "device" | "host";
  key: Uint8Array;
  dh: Uint8Array;
  name: string;
}

/**
 * Removes a host or a device (docs/relay.md "Removing a host or a
 * device"): this device signs the remove entry; one host that is on
 * checks the authenticator code, applies and attests it (another host
 * than the one removed when one is on, so a dead host can be removed);
 * the other hosts that are on take the attested list by sync, the
 * removed host too, which then closes its tunnels and stops. A host that
 * is off takes it when it next serves the list. up: whether a host's
 * tunnel is open now. A wrong code is the host's answer, and is not tried
 * on another.
 */
export async function removeFromSystem(sys: LocalSystem, m: MemberRef, code: string, keys: DeviceKeys, call: SysCall, up: (h: HostRef) => boolean): Promise<{ sys: LocalSystem; by: HostRef; told: HostRef[] }> {
  const st = await verifyList(sys.entries);
  const entry = await nextEntry(sys.entries, "remove", m, keys.sign);
  await verifyList([...sys.entries, entry], 1); // no such member, or the last device: refused here
  const hosts = await hostsOf(st);
  const others = hosts.filter((h) => !equal(h.key, m.key) && up(h));
  const self = hosts.filter((h) => equal(h.key, m.key) && up(h));
  const order = [...others, ...self];
  if (!order.length)
    throw new NoHostError(
      hosts.length <= 1 && m.kind === "host"
        ? `${m.name} is this system's only host, and it is not on: a host checks the authenticator code for every change. Bring it back (restart dun-acp on it) to remove it, or add another host first.`
        : "No host of this system is on to check the authenticator code: bring one back (restart dun-acp on it), then try again.",
    );
  let got: { entries: Entry[]; by: HostRef } | null = null;
  const errors: string[] = [];
  for (const h of order) {
    let r: any;
    try {
      r = await call(h, "/_sys/change", { entry, totp: code });
    } catch (e) {
      errors.push(`${h.name}: ${e instanceof Error ? e.message : String(e)}`);
      continue; // the tunnel broke: another host
    }
    if (r?.error) throw new Error(`${h.name}: ${r.error}`);
    got = { entries: r.entries, by: h };
    break;
  }
  if (!got) throw new Error(errors.join("; ") || "no host of the system answered");
  const after = await verifyList(got.entries);
  if (after.members.some((x) => equal(x.key, m.key))) throw new Error(`${got.by.name} answered with a list that still has ${m.name}`);
  const next: LocalSystem = { ...sys, entries: got.entries };
  const rest = hosts.filter((h) => h !== got!.by && up(h));
  const told: HostRef[] = [got.by];
  await Promise.allSettled(
    rest.map(async (h) => {
      const r = await call(h, "/_sys/sync", { entries: got!.entries });
      if (!r?.error) told.push(h);
    }),
  );
  return { sys: next, by: got.by, told };
}

/** The side that typed the code: a new device joining. */
export async function joinAsDevice(ch: PairChannel, keys: DeviceKeys, deviceName: string): Promise<LocalSystem> {
  try {
    await ch.send({ t: "hello", kind: "device", name: deviceName, sign: b64(keys.sign.pub), dh: b64(keys.dh.pub) });
    const j = await ch.recv<{ t: string; entries?: Entry[]; relay?: string; error?: string }>();
    if (j.t !== "join" || !j.entries || !j.relay) throw new Error(j.error || "the other device refused");
    const st = await verifyList(j.entries);
    const me = st.members.find((m) => m.kind === "device" && b64(m.key) === b64(keys.sign.pub));
    if (!me) throw new Error("the list does not include this device");
    await ch.send({ t: "done", entries: j.entries });
    return { name: st.name, relay: j.relay, deviceName, entries: j.entries };
  } catch (e) {
    try {
      await ch.send({ t: "error", error: String(e) });
    } catch {
      /* gone */
    }
    throw e;
  } finally {
    ch.close();
  }
}
