// An invite-only relay from the app's side (docs/relay.md "Invite-only
// relays"): the bytes a device signs, pinned to Go's
// (internal/relay/authvec_test.go), and the live flow against the Go relay
// in invite mode (internal/hostlink/interop -invite): no code without an
// invite; an invite checked, then redeemed for a new system; a code opened
// as a member; a host added (vouched, so it gets on with no invite of its
// own) and reached through its tunnel; the invite then used up.

import { afterAll, describe, expect, it } from "vitest";
import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { existsSync, mkdtempSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { admission, admittedBytes, checkInvite, dropBytes, normalizeInvite, pairAuthBytes, redeem, redeemBytes, redeemUserBytes, RelayRefused, seenBytes, verifyBytes, vouch, vouchBytes } from "./admit";
import { hex, sha256 } from "./bytes";
import { generate } from "./devkey";
import { createSystem, hostsOf, issuerPending, type SysOps } from "./flows";
import { issue } from "./pair";
import { hotp, mailboxID, relaySystemID, totpCounter } from "./system";
import { HostTunnel, tunnelFetch } from "./tunnel";
import { b64 } from "./bytes";

const fill = (n: number, base: number) => Uint8Array.from({ length: n }, (_, i) => base + i);

describe("the bytes a device signs to the relay", () => {
  it("match Go's", async () => {
    const sys = await relaySystemID(b64(fill(16, 0)));
    expect(sys).toBe("8d69f274fbd881fa6e81809919718729");
    const key = fill(32, 0x40);
    const m = fill(32, 0x80);
    expect(hex(await sha256(redeemBytes("abcd-EFGH 2345", sys, key, 1765400000123, [m])))).toBe("2390672d04f557a3d74591c3e23490c6ef0416fa21319e77c048ded44978bde2");
    expect(hex(await sha256(vouchBytes(sys, key, 1765400000123, [m, key])))).toBe("1d7843a0d501d46d594b19c1d727163024e394c343b13e22e9640285f06dc492");
    expect(hex(await sha256(pairAuthBytes(m, key)))).toBe("85bf2f177779df805069932b9d701668fe8418efe62c4f89909729d59a7c1090");
    expect(normalizeInvite("ab-cd ef\n27")).toBe("ABCDEF27");
    // A user's: redeeming with an email and name, asking for the user, the email's code.
    expect(hex(await sha256(redeemUserBytes("abcd-EFGH 2345", sys, key, 1765400000123, "pat@example.com", "Pat Ö", [m])))).toBe("44363ad3d42ff6e6684cdd023af177643a5cc77538b41cb85f4e0a1aed9006d9");
    expect(hex(await sha256(admittedBytes(sys, key, 1765400000123)))).toBe("10d282d1559385008e1e71ab9ff12c177289943074d5569980f1d25de04bc63f");
    expect(hex(await sha256(verifyBytes(sys, key, 1765400000123, "send", "pat@example.com", "Pat Ö", "")))).toBe("a77c74f8a6e394d971833d9886c15e7a1d72cf59e242c9eec9a8340c277babf9");
    expect(hex(await sha256(verifyBytes(sys, key, 1765400000123, "confirm", "", "", "012345")))).toBe("3b3600cf0629e45865a773d73b150cc15dc43acc2c373dc629f0e83187bcd535");
    // Removing a member, and asking when hosts were last seen (remove.go).
    expect(hex(await sha256(dropBytes(sys, key, 1765400000123, [m])))).toBe("a9f2f2fc60510a575d1187011351279d19249ded5f10b0d61baafa5072b0708a");
    expect(hex(await sha256(seenBytes(sys, key, 1765400000123, [await mailboxID(m), await mailboxID(key)])))).toBe("ca28fc915688c9510cf1b6dbc1a2555e38f3fa7c859743bcc0f083ef01443bd2");
  });
});

const repo = resolve(__dirname, "../../..");
const goBin = [process.env.GO, join(homedir(), ".local/go/bin/go"), "/usr/local/go/bin/go", "go"].find((g) => g && (g === "go" ? spawnSync("go", ["version"]).status === 0 : existsSync(g)));

let proc: ChildProcess | null = null;
afterAll(() => {
  proc?.stdin?.end();
  proc?.kill();
});

describe.skipIf(!goBin)("live against an invite-only Go relay", () => {
  it("admits a system by its invite, and its new host by the device's vouch", { timeout: 180_000 }, async () => {
    const out = join(mkdtempSync(join(tmpdir(), "dun-interop-")), "interop");
    const b = spawnSync(goBin!, ["build", "-o", out, "./internal/hostlink/interop"], { cwd: repo, encoding: "utf8", env: { ...process.env, GOWORK: "off" } }); // the repo's own go.mod: a go.work above the checkout is not this build's
    expect(b.status, b.stderr).toBe(0);
    proc = spawn(out, ["-invite"], { stdio: ["pipe", "pipe", "inherit"] });
    const lines = createInterface({ input: proc.stdout! })[Symbol.asyncIterator]();
    const nextLine = async () => JSON.parse((await lines.next()).value as string);
    const { relay, invite } = await nextLine();
    expect(invite).toMatch(/^[a-z2-7]{127}$/);
    expect((await (await fetch(relay + "/relay/info")).json()).invite).toBe(true);

    const { keys } = await generate();
    let { sys, secret } = await createSystem("Invited", "vitest", keys, relay);
    const rsid = await relaySystemID(sys.id);

    // Not admitted: no code, as a member or not.
    await expect(issue(relay)).rejects.toThrow(/invite-only/);
    await expect(issue(relay, undefined, keys.sign)).rejects.toThrow(/invite-only/);
    expect(await admission(relay, rsid)).toMatchObject({ invite: true, admitted: false });
    // A mangled invite is refused; the real one checks, then redeems. The
    // substitute is picked from the invite's own alphabet and guaranteed to
    // differ from the character it replaces: a hard-coded "a" is a no-op on
    // the ~1/32 of invites that already have "a" there, and the test then
    // checks a real invite and expects acceptance.
    const substitute = invite[60] === "a" ? "b" : "a";
    const mangled = invite.slice(0, 60) + substitute + invite.slice(61);
    expect(mangled).not.toBe(invite);
    await expect(checkInvite(relay, mangled)).rejects.toThrow(/not an invite for this relay/);
    // The invite names no user: the person gives an email and a name (a
    // typo'd one is refused at the check, before anything is spent).
    expect(await checkInvite(relay, invite.toUpperCase())).toEqual({ user: false, mail: false });
    await expect(checkInvite(relay, invite, { email: "pat@", name: "Pat" })).rejects.toThrow(/not an email/);
    await expect(redeem(relay, invite, rsid, keys.sign)).rejects.toThrow(/give your email and name/);
    const { user } = await redeem(relay, invite, rsid, keys.sign, [], { email: "pat@example.com", name: " Pat " });
    expect(user).toMatchObject({ email: "pat@example.com", name: "Pat", emailVerified: false });
    expect(user!.id).toMatch(/^u_[a-z2-7]{16}$/);
    // Unsigned, the relay tells no user; signed by a member, it does.
    const bare = await admission(relay, rsid);
    expect(bare).toMatchObject({ invite: true, admitted: true });
    expect(bare.user).toBeUndefined();
    expect(await admission(relay, rsid, keys.sign)).toMatchObject({ admitted: true, member: true, mail: false, user: { id: user!.id, email: "pat@example.com", emailVerified: false } });

    // A code, as a member; the host joins, vouched by this device.
    const iss = await issue(relay, undefined, keys.sign);
    proc.stdin!.write(JSON.stringify({ code: iss.code }) + "\n");
    const ch = await iss.accept();
    const call: SysOps = {
      change: async () => {
        throw new Error("no hosts yet");
      },
      logAt: async () => {
        throw new Error("no hosts yet");
      },
      carry: async () => {},
    };
    const vouched: string[] = [];
    const pending = await issuerPending(
      ch,
      sys,
      keys,
      call,
      async (s) => {
        sys = s;
      },
      async (members) => {
        vouched.push(...members.map(b64));
        await vouch(relay, rsid, keys.sign, members);
      },
    );
    sys = await pending.confirm({ totp: await hotp(secret, totpCounter(Date.now() / 1000)) });
    const [host] = await hostsOf(sys);
    expect(vouched).toEqual([b64(host.key)]);
    const ready = await nextLine();
    expect(ready.error).toBeUndefined();
    expect(ready.mailbox).toBe(host.mailbox);

    const t = new HostTunnel({ url: relay.replace(/^http/, "ws") + "/relay/dev/" + host.mailbox, hostDH: host.dh, device: keys.dh });
    expect((await (await tunnelFetch(t, "/agents")).json()).host).toBe("gohost");
    t.stop();

    // The invite admitted one system: another is refused, with the reason.
    const other = (await generate()).keys;
    const err = await redeem(relay, invite, await relaySystemID(b64(fill(16, 9))), other.sign).catch((e) => e);
    expect(err).toBeInstanceOf(RelayRefused);
    expect(err.reason).toBe("used_up");
    expect(err.message).toMatch(/used up/);
    // And an outsider cannot vouch itself into the admitted system.
    const err2 = await vouch(relay, rsid, other.sign, [other.sign.pub]).catch((e) => e);
    expect(err2.reason).toBe("not_admitted");
  });
});
