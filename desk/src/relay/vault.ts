// What this device keeps of its system, sealed under the unlock's wrap
// (docs/relay.md "Locked until unlocked"): a host releases the wrap (the
// same 32 bytes from every host of the system) to a device that unlocks
// with a passkey or the authenticator's code. The desk holds it in memory
// only while unlocked; the system's record (its members' names, the log
// it carries) and the desk's layouts and pins are kept AES-256-GCM sealed
// under a key derived from it, so a locked browser profile holds nothing
// of them that is readable. A TOTP reset changes the wrap: what was sealed
// under the old one is dropped and fetched again from the hosts.

import { b64, concat, fromB64, own, random, subtle, utf8, dec, type Bytes } from "./bytes";

const INFO = "dun-desk-vault-v1\n";
const PREFIX = "sealed:v1:";

/** The vault's key from a host's wrap. */
export async function vaultKey(wrap: Uint8Array): Promise<CryptoKey> {
  const base = await subtle.importKey("raw", own(wrap), "HKDF", false, ["deriveKey"]);
  return subtle.deriveKey({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(32), info: utf8(INFO) }, base, { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
}

/** text sealed under k, bound to what it is (aad: its key's name). */
export async function seal(k: CryptoKey, text: string, aad: string): Promise<string> {
  const iv = random(12);
  const ct = new Uint8Array(await subtle.encrypt({ name: "AES-GCM", iv, additionalData: utf8(aad) }, k, utf8(text)));
  return PREFIX + b64(concat(iv, ct));
}

/** Whether v is sealed. */
export const isSealed = (v: string | null | undefined): v is string => !!v && v.startsWith(PREFIX);

/** The text sealed in v, or null when k cannot open it (another wrap, or tampered). */
export async function open(k: CryptoKey, v: string, aad: string): Promise<string | null> {
  if (!isSealed(v)) return null;
  try {
    const raw: Bytes = fromB64(v.slice(PREFIX.length));
    const pt = await subtle.decrypt({ name: "AES-GCM", iv: raw.subarray(0, 12), additionalData: utf8(aad) }, k, raw.subarray(12));
    return dec.decode(pt);
  } catch {
    return null;
  }
}
