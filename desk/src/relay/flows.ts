// The app's system flows (docs/relay.md "The app, hostless, and adding
// hosts", "Several systems"), without React: creating a system, adding a
// host or a device by a code it shows, joining one by a code it is given.
// The pairing messages are internal/pairing's (Hello, Join, Done).
//
// A system is the hosts' membership log (log.ts). A new one starts here as
// the log's first entry (a create signed by this device); its first host
// takes the log with an entry adding it, checks the authenticator code
// against the secret this app made, and approves its own addition. Every
// later change is drafted, signed and approved at a host of the system
// (SysOps: app.ts, through syscalls.ts), and the host that approved a new
// host's addition gives back the TOTP secret, which this device hands to
// the new host inside the pairing channel and does not keep.
//
// A system made before the log (its list's entries) still loads: its
// hosts turned the list into the log's first checkpoint, and the first
// change made with the log's calls moves them to the log for good.

import { b64, equal, fromB64, random, type Bytes } from "./bytes";
import type { DeviceKeys } from "./devkey";
import type { PairChannel } from "./pair";
import { createChange, nextChange, type Ask, type LogCopy } from "./log";
import type { Approval, Approved } from "./syscalls";
import { base32, fromBase32, hotp, mailboxID, newTOTPSecret, relaySystemID, totpCounter, verifyList, type Entry } from "./system";

/** A member as the app keeps it: its kind, keys (base64) and name. */
export interface MemberRec {
  kind: "device" | "host";
  key: string;
  dh: string;
  name: string;
}

/** The app's copy of its system. */
export interface LocalSystem {
  v: 2;
  /** The system's id (16 bytes, base64): its origin label is relaySystemID(id). */
  id: string;
  name: string;
  relay: string;
  deviceName: string;
  /** Who is in it, as its hosts last said (GET /_sys/state). */
  members: MemberRec[];
  /** The log as this device last carried it: a new system's create, a pairing's copy. */
  log?: LogCopy;
  /** A system from before the log: its list, until its hosts say it moved. */
  entries?: Entry[];
  /** base32; only until the first host has it. */
  totpPending?: string;
  /** This device's passkey's credential id (base64), to ask for it by id. */
  passkey?: string;
  /**
   * Hosts removed while they were off, on a relay that keeps no systems
   * (an open one): the app gives each the log that removes it when the
   * relay next sees it on, so it closes and stops (app.ts deliverNotices).
   */
  notices?: { name: string; key: string; dh: string; mailbox: string }[];
}

/** A member with its keys as bytes. */
export interface Member {
  kind: "device" | "host";
  key: Bytes;
  dh: Bytes;
  name: string;
}

export interface HostRef {
  name: string;
  key: Bytes;
  dh: Bytes;
  mailbox: string;
}

export const membersOf = (sys: Pick<LocalSystem, "members">): Member[] => sys.members.map((m) => ({ kind: m.kind, key: fromB64(m.key), dh: fromB64(m.dh), name: m.name }));

export async function hostsOf(sys: Pick<LocalSystem, "members">): Promise<HostRef[]> {
  const out: HostRef[] = [];
  for (const m of membersOf(sys)) if (m.kind === "host") out.push({ name: m.name, key: m.key, dh: m.dh, mailbox: await mailboxID(m.key) });
  return out;
}

const rec = (m: { kind: "device" | "host"; key: Uint8Array; dh: Uint8Array; name: string }): MemberRec => ({ kind: m.kind, key: b64(m.key), dh: b64(m.dh), name: m.name });

/** The record as this app kept it before the log (v1: the list's entries), made a v2 one. */
export async function upgrade(old: any): Promise<LocalSystem> {
  if (old?.v === 2) return old as LocalSystem;
  const entries: Entry[] = old.entries ?? [];
  if (!entries.length) throw new Error("a system with no entries");
  let members: MemberRec[];
  try {
    members = (await verifyList(entries)).members.map(rec);
  } catch {
    // Before its first host the list has only this device's entry, unattested.
    const g = entries[0];
    members = [{ kind: "device", key: g.key, dh: g.dh, name: g.name }];
  }
  const out: LocalSystem = { v: 2, id: entries[0].system, name: old.name, relay: old.relay, deviceName: old.deviceName, members, entries };
  if (old.totpPending) out.totpPending = old.totpPending;
  if (old.notices) out.notices = old.notices;
  return out;
}

/** A new system: its id (given, from the address the landing page chose, or new), this device, and its authenticator's secret. */
export async function createSystem(name: string, deviceName: string, keys: DeviceKeys, relay: string, id: Bytes = random(16)): Promise<{ sys: LocalSystem; secret: Bytes }> {
  const create = await createChange(id, name, deviceName, keys.sign, keys.dh.pub);
  const secret = newTOTPSecret();
  return {
    sys: { v: 2, id: b64(id), name, relay, deviceName, members: [{ kind: "device", key: b64(keys.sign.pub), dh: b64(keys.dh.pub), name: deviceName }], log: { entries: [create] }, totpPending: base32(secret) },
    secret,
  };
}

/** internal/pairing.Hello */
export interface Hello {
  t: "hello";
  kind: "device" | "host";
  name: string;
  sign: string;
  dh: string;
  /** A device's: the origin label of the page it joins from ("" none), so a code typed at another system's address is refused before anything changes. */
  label?: string;
  /** A device's: it answers `approving` with `ready` while it has not cancelled (JoinState). An older desk's has none. */
  commit?: boolean;
  /**
   * It shows the join number (docs/relay.md "Either side shows the
   * code"), so the issuer answers `number` with its key and asks the person
   * to type it before the approval. Every desk's and host's sets it since
   * increment d; an older one's has none: it joins as before in the
   * forward join, and a reverse join refuses it.
   */
  number?: boolean;
}

/** What the issuer says when the typed number is not the new device's; the new device shows it. */
export const NUMBER_MISMATCH = "The number did not match.";

/** What the issuer says to a newcomer that claimed a reverse join's code without showing a number. */
export const NO_NUMBER = "This join needs the number shown on this device; start again from Show a code.";

/**
 * Just before an approval leaves for the host: resolves to let it go,
 * with what to call if the approval then fails (refused: the host said
 * no, nothing changed; else the outcome is unknown); throws to stop it
 * (a join the new device gave up: Pending.commit).
 */
export type ApprovalGate = () => Promise<(refused: boolean) => Promise<void>>;

/** A change made at a host of the system (app.ts): drafted, signed, proposed and approved there. */
export interface SysOps {
  /** Makes ask with approval a at a host that is on (after gate, when given); the host's answer and its mailbox. */
  change(ask: Ask, a: Approval, gate?: ApprovalGate): Promise<{ approved: Approved; at: string }>;
  /** The log of the host at mailbox. */
  logAt(mailbox: string): Promise<LogCopy>;
  /** Carries log to the system's hosts that are on. */
  carry(log: LogCopy): Promise<void>;
}

export interface Pending {
  hello: Hello;
  /** The system has no host yet: this is its first, approved by the code this app checks (confirmFirst). */
  first: boolean;
  /** The change that admits it, under name (its own, as it said, else). */
  ask(name?: string): Ask;
  /** The first host: the code (checked here first), and its name. */
  confirmFirst(code: string, name?: string): Promise<LocalSystem>;
  /** A later host or a device: the change approved (by the Approve window, at mailbox at), then the join. */
  join(done: { approved: Approved; at: string }, a: Approval, name?: string): Promise<LocalSystem>;
  /** Admits the newcomer's key on an invite-only relay first (before its change is drafted). */
  admit(): Promise<void>;
  /** Both steps: makes the change with approval a, then joins it. */
  confirm(a: Approval, name?: string): Promise<LocalSystem>;
  /**
   * The approval's gate (ApprovalGate): asks the new device whether it
   * still waits (`approving`); its `ready` lets the approval go, and from
   * then it refuses its own Cancel. Throws when it gave up or left first.
   * A host, or a device whose hello has no commit, is not asked.
   */
  commit: ApprovalGate;
  refuse(why?: string): Promise<void>;
  /** The hello asked for the number: the approval waits for checkNumber. */
  needsNumber: boolean;
  /** This device scanned the newcomer's code (issuerPending's reverse): the approval says so. */
  reverse: boolean;
  /**
   * The number the person typed against this pairing's (one try): true lets
   * the approval go; false refuses the newcomer (NUMBER_MISMATCH) and closes
   * the pairing.
   */
  checkNumber(typed: string): Promise<boolean>;
  /**
   * Resolves with the newcomer's reason when it leaves before it is told it
   * joined: it gave up (GAVE_UP), or its pairing closed. Never once it
   * answers done, nor when this side refused or closed it.
   */
  gone: Promise<string>;
}

/** What a new device says when the person cancels its join while it waits (ui.tsx MakeSystem); the issuer shows "<name> gave up the join." */
export const GAVE_UP = "the new device gave up the join";

/**
 * The side that showed the code: reads who arrived and waits for the person's approval.
 * vouch admits the newcomer's key on an invite-only relay (admit.ts) before it is told it joined, so a new host's first dial is not refused.
 * reverse: read when the hello arrives; true when this device scanned the
 * newcomer's code (Scan its code). A reverse join requires the number
 * (O3): a hello without `number: true`, of any kind, is refused before
 * anything is offered, so whoever claims N with the sealed code cannot
 * skip the typed number.
 */
export async function issuerPending(ch: PairChannel, sys: LocalSystem, keys: DeviceKeys, ops: SysOps, save: (s: LocalSystem) => Promise<void>, vouch?: (members: Bytes[]) => Promise<void>, reverse: () => boolean = () => false): Promise<Pending> {
  const hello = await ch.recv<Hello>();
  if (hello.t !== "hello" || (hello.kind !== "host" && hello.kind !== "device")) throw new Error("the other side said something else");
  const m = { kind: hello.kind, key: fromB64(hello.sign), dh: fromB64(hello.dh), name: hello.name };
  const isReverse = reverse();
  if (isReverse && hello.number !== true) {
    await ch.send({ t: "refuse", error: NO_NUMBER }).catch(() => {});
    ch.close();
    throw new Error(`${m.name || "The device"} didn't show a number; refused. Nothing was added.`);
  }
  const first = !sys.members.some((x) => x.kind === "host");
  const named = (name?: string) => (name?.trim() ? name.trim() : m.name);
  const ask = (name?: string): Ask => ({ op: "add", kind: m.kind, key: b64(m.key), dh: b64(m.dh), name: named(name) });
  if (hello.kind === "device" && hello.label && hello.label !== (await relaySystemID(sys.id))) {
    await ch.send({ t: "refuse", error: "this code is for another system: open the address this device shows, then type it there" });
    ch.close();
    throw new Error(`${m.name} typed the code at another system's address: nothing was added. It must open this system's address.`);
  }
  if (sys.members.some((x) => equal(fromB64(x.key), m.key) || equal(fromB64(x.dh), m.dh))) {
    await ch.send({ t: "refuse", error: "a member of the system already" });
    ch.close();
    throw new Error(`${m.name} is a member of the system already`);
  }
  // The join number: the newcomer needs this device's key to show it.
  const needsNumber = hello.number === true;
  const expected = needsNumber ? await ch.number(keys.sign.pub, m.key) : "";
  if (needsNumber) await ch.send({ t: "number", sign: b64(keys.sign.pub) });
  let numberOK = !needsNumber;
  let numberTried = false;
  let closedHere = false;
  const close = () => {
    closedHere = true;
    ch.close();
  };
  // The newcomer's messages, read from now on so a newcomer that gives up
  // while the person decides is seen at once: ready (to approving), then
  // done, or an error (or a closed pairing) when it leaves.
  type Said = { t: string; log?: LogCopy; error?: string };
  const inbox: Said[] = [];
  let woken = (): void => {};
  let left = "";
  let leftRes: (why: string) => void = () => {};
  const gone = new Promise<string>((res) => (leftRes = res));
  void (async () => {
    for (;;) {
      const x = await ch.recv<Said>().catch((e) => ({ t: "error", error: e instanceof Error ? e.message : String(e) }) as Said);
      if (x.t !== "ready" && x.t !== "done" && !left) {
        left = x.error || "it left";
        if (!closedHere) leftRes(left);
      }
      inbox.push(x);
      woken();
      if (x.t !== "ready") return;
    }
  })();
  const next = async (): Promise<Said> => {
    while (!inbox.length) await new Promise<void>((r) => (woken = r));
    woken = () => {};
    return inbox.shift()!;
  };
  const finish = async (log: LogCopy | undefined, name: string) => {
    const out: LocalSystem = { ...sys, members: [...sys.members, rec({ ...m, name })] };
    if (log) out.log = log;
    if (m.kind === "host") delete out.totpPending; // a host has it now
    delete out.entries;
    await save(out);
    return out;
  };
  const p: Pending = {
    hello,
    first,
    ask,
    gone,
    needsNumber,
    reverse: isReverse,
    async checkNumber(typed: string) {
      if (!needsNumber) return true;
      if (numberTried) return numberOK;
      numberTried = true;
      numberOK = typed.replace(/\s/g, "") === expected;
      if (!numberOK) await p.refuse(NUMBER_MISMATCH).catch(() => {});
      return numberOK;
    },
    async refuse(why = "the person refused it in the app") {
      closedHere = true;
      await ch.send({ t: "refuse", error: why });
      close();
    },
    async confirmFirst(code: string, name?: string) {
      try {
        if (!numberOK) throw new Error("Type the number the new device shows first.");
        if (!first) throw new Error("the system has hosts: approve it at one of them");
        if (hello.kind === "device") throw new Error("add a host first: a host checks the authenticator code for every change");
        if (!sys.totpPending) throw new Error("this app has no authenticator secret to give the host");
        const log: LogCopy = sys.log?.entries?.length ? sys.log : { entries: [await createChange(fromB64(sys.id), sys.name, sys.deviceName, keys.sign, keys.dh.pub)] };
        const add = await nextChange(log, { op: "add", kind: "host", key: b64(m.key), dh: b64(m.dh), name: named(name), at: Date.now() }, keys.sign);
        if (vouch) await vouch([m.key]); // admitted on the relay first: if the relay refuses, nothing has changed
        const secret = fromBase32(sys.totpPending);
        await ch.send({ t: "join", log: { checkpoint: log.checkpoint, entries: [...(log.entries ?? []), add] }, totp_secret: b64(secret), totp: code, relay: sys.relay });
        secret.fill(0);
        const done = await next();
        if (done.t !== "done") throw new Error(done.error || "the host could not join");
        return await finish(done.log, named(name));
      } finally {
        close();
      }
    },
    async join(made: { approved: Approved; at: string }, a: Approval, name?: string) {
      try {
        const log = await ops.logAt(made.at);
        if (hello.kind === "host") {
          const s = made.approved.totp_secret;
          if (!s) throw new Error("the host that approved it gave no authenticator secret for the new host (update dun-acp on it)");
          const secret = fromB64(s);
          // The new host checks the code against the secret: the person's, or (approved with a passkey) the one it shows now.
          const code = "totp" in a ? a.totp : await hotp(secret, totpCounter(Date.now() / 1000));
          await ch.send({ t: "join", log, totp_secret: b64(secret), totp: code, relay: sys.relay });
          secret.fill(0);
        } else {
          const members = [...sys.members, rec({ ...m, name: named(name) })];
          await ch.send({ t: "join", log, relay: sys.relay, system: { id: sys.id, name: sys.name, members } });
        }
        const done = await next();
        if (done.t !== "done") throw new Error(done.error || "the other side could not join");
        // The system's other hosts learn of a new host from the log it now holds (they refuse a tunnel from a key they do not know).
        if (hello.kind === "host" && done.log) void ops.carry(done.log).catch(() => {});
        return await finish(done.log ?? log, named(name));
      } finally {
        close();
      }
    },
    async admit() {
      if (!numberOK) throw new Error("Type the number the new device shows first.");
      if (vouch) await vouch([m.key]);
    },
    async commit() {
      const why = (w: string) => new Error(w === GAVE_UP ? `${m.name} gave up the join: nothing was added.` : `${m.name} left before it was approved: ${w}. Nothing was added.`);
      if (closedHere) throw new Error("This pairing is closed: start again with a new code."); // after an unknown outcome the host may have added it
      if (left) throw why(left);
      if (!numberOK) throw new Error("Type the number the new device shows first.");
      if (hello.kind !== "device" || !hello.commit) return async () => {};
      await ch.send({ t: "approving" });
      const r = await next();
      if (r.t !== "ready") throw why(left || "it left");
      // Refused at the host: the new device waits again, its Cancel back.
      // Unknown (the host may have added it): the pairing closes, so the
      // new device is offered no Cancel that might be false.
      return async (refused) => {
        if (refused) await ch.send({ t: "waiting" }).catch(() => {});
        else close();
      };
    },
    async confirm(a: Approval, name?: string) {
      if (first) {
        if (!("totp" in a)) throw new Error("the first host is approved with the authenticator's code");
        return p.confirmFirst(a.totp, name);
      }
      await p.admit();
      let made: { approved: Approved; at: string };
      try {
        made = await ops.change(ask(name), a, p.commit);
      } catch (e) {
        close();
        throw e;
      }
      return p.join(made, a, name);
    },
  };
  return p;
}

/** No host of the system is on to approve a change. */
export class NoHostError extends Error {}

/**
 * A new device's join, and the one owner of whether its Cancel still
 * works (docs/relay.md "Joining a device: who sends what", P8): waiting
 * (Cancel works), approving (the other device is sending the approval:
 * Cancel is refused), cancelled. Each change is one step of this page,
 * so a Cancel and an `approving` are decided in the order they arrive.
 */
export class JoinState {
  state: "waiting" | "approving" | "cancelled" = "waiting";
  /** Told each change to waiting or approving (the waiting view's words). */
  changed: (s: "waiting" | "approving") => void = () => {};
  /** Told the join number once the other device sent its key (a hello with number: true). */
  numbered: (n: string) => void = () => {};
  ch: PairChannel | null = null;
  /** Cancel: true when it took; false when the other device is approving it already. Tells the other device and closes the pairing. */
  cancel(): boolean {
    if (this.state === "approving") return false;
    if (this.state === "cancelled") return true;
    this.state = "cancelled";
    const ch = this.ch;
    if (ch)
      void ch
        .send({ t: "error", error: GAVE_UP })
        .catch(() => {})
        .finally(() => ch.close());
    return true;
  }
}

/**
 * The side that typed the code: a new device joining. label: this origin's
 * system label, when it has one (the system must be that one). js: its
 * Cancel (JoinState). Its hello sets number: it shows the join number
 * (js.numbered) once the other device sends its key; an older other
 * device sends none.
 */
export async function joinAsDevice(ch: PairChannel, keys: DeviceKeys, deviceName: string, label?: string, js: JoinState = new JoinState()): Promise<LocalSystem> {
  js.ch = ch;
  try {
    await ch.send({ t: "hello", kind: "device", name: deviceName, sign: b64(keys.sign.pub), dh: b64(keys.dh.pub), label: label ?? "", commit: true, number: true });
    type Said = { t: string; entries?: Entry[]; log?: LogCopy; system?: { id: string; name: string; members: MemberRec[] }; relay?: string; error?: string; sign?: string };
    let j: Said;
    for (;;) {
      j = await ch.recv<Said>();
      if (js.state === "cancelled") throw new Error(GAVE_UP);
      if (j.t === "approving") {
        js.state = "approving"; // before anything is awaited: a Cancel from now is refused
        js.changed("approving");
        await ch.send({ t: "ready" });
      } else if (j.t === "number") {
        if (typeof j.sign === "string") js.numbered(await ch.number(fromB64(j.sign), keys.sign.pub));
      } else if (j.t === "waiting") {
        js.state = "waiting";
        js.changed("waiting");
      } else break;
    }
    if (j.t !== "join" || !j.relay || (!j.entries && !j.system)) throw new Error(j.error || "the other device refused");
    let sys: LocalSystem;
    if (j.system) {
      const me = j.system.members.find((m) => m.kind === "device" && m.key === b64(keys.sign.pub) && m.dh === b64(keys.dh.pub));
      if (!me) throw new Error("the system's members do not include this device");
      sys = { v: 2, id: j.system.id, name: j.system.name, relay: j.relay, deviceName, members: j.system.members };
      if (j.log) sys.log = j.log;
    } else {
      const st = await verifyList(j.entries!);
      if (!st.members.some((m) => m.kind === "device" && b64(m.key) === b64(keys.sign.pub))) throw new Error("the list does not include this device");
      sys = { ...(await upgrade({ name: st.name, relay: j.relay, deviceName, entries: j.entries })), deviceName };
    }
    if (label && (await relaySystemID(sys.id)) !== label) throw new Error("that code is for another system: open it at that system's own address");
    await ch.send({ t: "done", entries: j.entries, log: j.log });
    return sys;
  } catch (e) {
    if (js.state !== "cancelled")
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
