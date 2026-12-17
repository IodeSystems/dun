// The split key's two flows in the desk (docs/dun-acp.md "Split-key
// signing"), over keypart.ts: setting the split up at the primary host,
// and approving a run the split key signs. Each is one passkey tap: the
// tap approves the system change the device proposed at the primary (the
// ceremony's ref is its hash) and opens the device's part for the round.

import { b64, fromB64, hex, utf8 } from "./bytes";
import type { Ask } from "./log";
import { deal, finish, keepPart, keptPart, keyIdOf, openPart, parsePart, partText, sealPart, type BeginOut, type KPCall, type Part, type tap } from "./keypart";

/** What a flow needs: keypart at the primary, and a change proposed there. */
export interface FlowDeps {
  call: KPCall;
  /** Proposes ask at the primary (signed by this device): the change's hash, base64. */
  propose(ask: Ask): Promise<{ hash: string }>;
  /** The tap (tests: a software passkey). */
  tap?: typeof tap;
}

/** The setting that names the split key and its primary (hosttrust.SettingSplit). */
export const SETTING_SPLIT = "trust.keypart";

/** A split just made. part3 is the backup's text, shown once; part2 too when this device could not seal it (no PRF). */
export interface Made {
  keyId: string;
  minisign: string;
  part3: string;
  part2?: string;
  notice?: string;
}

/**
 * Sets the split up at the primary (its host id: the mailbox): deals
 * 2-of-3 here, proposes the setting that names the key, hands part 1 to
 * the host (POST /split, ref the proposal), and runs the proof: one tap,
 * which approves the setting and seals part 2 on this device under the
 * passkey's PRF and the host's wrap. Part 3 is returned for the person to
 * keep off this device.
 */
export async function setUpSplit(d: FlowDeps, primary: string): Promise<Made> {
  const k = deal();
  const keyId = await keyIdOf(k.public);
  const minisign = k.public.minisign_id;
  try {
    const value = { host: primary, key_id: keyId, group: k.public.commitments[0] };
    const p = await d.propose({ op: "set", subject: SETTING_SPLIT, value: b64(utf8(JSON.stringify(value))) });
    const out = (await d.call("/split", { mode: "generate", public: k.public, part1: b64(k.part1), wrap: true, ref: hex(fromB64(p.hash)) })) as BeginOut;
    if (out.kind !== "proof" || out.key_id !== keyId) throw new Error("the host began another ceremony than this split's proof");
    let kept = false;
    const done = await finish(
      d.call,
      out,
      async (u) => {
        if (u.prf && u.wrap) {
          keepPart(await sealPart(k.parts[0], minisign, u.cred, u.prf, u.wrap, "root"));
          kept = true;
        }
        return { n: 2, share: Uint8Array.from(k.parts[0].share) };
      },
      { prf: true, tap: d.tap },
    );
    if (done.state !== "tested") throw new Error(`the proof answered ${done.state}`);
    return { keyId, minisign, part3: partText(minisign, k.parts[1]), part2: kept ? undefined : partText(minisign, k.parts[0]), notice: done.notice };
  } finally {
    k.part1.fill(0);
    for (const p of k.parts) p.share.fill(0);
  }
}

/** A run's draft that the split key signs (hosttrust.DraftView). */
export interface SplitDraft {
  key: string;
  domain: string;
  canon: string;
}

/**
 * Approves run id with the split key: proposes ask (the run's approval)
 * at the primary, begins the draft's ceremony there (ref the proposal),
 * checks it is this run's draft, taps, opens this device's sealed part
 * (or the part askPart gives: a fill from the backup, sealed here for
 * next time), signs the round, and hands the signature to deliver (the
 * owning host's /host/trust/approve).
 */
export async function approveWithSplit<T>(d: FlowDeps, id: string, draft: SplitDraft, ask: Ask, deliver: (sig: string) => Promise<T>, askPart?: (minisign: string) => Promise<string>): Promise<T> {
  const p = await d.propose(ask);
  const out = (await d.call("/draft/begin", { domain: draft.domain, canon: draft.canon, key_id: draft.key, request: id, ref: hex(fromB64(p.hash)), wrap: true })) as BeginOut;
  if (out.kind !== "draft" || out.domain !== draft.domain || out.canon !== draft.canon || out.key_id !== draft.key) throw new Error("the primary's ceremony is not this run's draft: nothing was tapped");
  const rec = keptPart(out.minisign_id);
  const done = await finish(
    d.call,
    out,
    async (u): Promise<Part> => {
      if (rec && u.prf && u.wrap && !u.wrapNew) return openPart(rec, u.prf, u.wrap);
      if (!askPart) throw new Error(`this device keeps no part of key ${out.minisign_id}: fill part 2 or 3 from your backup`);
      const got = parsePart(await askPart(out.minisign_id));
      if (got.key !== out.minisign_id) throw new Error(`that is a part of key ${got.key}, not of ${out.minisign_id}`);
      if (u.prf && u.wrap) keepPart(await sealPart(got.part, got.key, u.cred, u.prf, u.wrap, "root"));
      return got.part;
    },
    { prf: true, tap: d.tap },
  );
  if (done.state !== "drafted" || !done.signature) throw new Error(`the ceremony answered ${done.state}, with no signature`);
  return deliver(done.signature);
}
