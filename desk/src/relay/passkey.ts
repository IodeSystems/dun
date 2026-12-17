// Passkeys in the browser (docs/relay.md "Locked until unlocked", "Every
// change is approved"): WebAuthn's create and get, with the person
// verified; the hosts check what they make (internal/webauthn). The
// relying party is this page's hostname, whole (<label>.localhost,
// <label>.<apex>), so a passkey is one system's by construction.

import { b64, fromB64, own } from "./bytes";
import type { Assertion } from "./syscalls";

/** Whether this browser can make and use passkeys at all. */
export function passkeysHere(): boolean {
  return typeof window !== "undefined" && typeof window.PublicKeyCredential === "function" && !!navigator.credentials;
}

/** The relying party id for this page among the host's (the one that is its hostname). */
export function rpFor(rps: string[]): string {
  const h = location.hostname;
  if (!rps.includes(h)) throw new Error(`this page (${h}) is not this system's origin: passkeys work at ${rps[0] ?? "its own address"}`);
  return h;
}

/** A new passkey for this device in system sysName, over a register challenge. */
export async function makePasskey(challenge: string, rps: string[], device: { key: Uint8Array; name: string }, sysName: string): Promise<{ client_data_json: string; attestation_object: string; id: string }> {
  const rp = rpFor(rps);
  const c = (await navigator.credentials.create({
    publicKey: {
      challenge: own(fromB64(challenge)),
      rp: { id: rp, name: `dun: ${sysName}` },
      user: { id: own(device.key), name: `${device.name} (${sysName})`, displayName: device.name },
      pubKeyCredParams: [
        { type: "public-key", alg: -8 }, // EdDSA
        { type: "public-key", alg: -7 }, // ES256
      ],
      authenticatorSelection: { userVerification: "required", residentKey: "preferred" },
      attestation: "none",
      timeout: 120_000,
      // PRF, asked for at creation: a security key gives it only to a
      // credential made with it, and the split key's part 2 is sealed
      // under its output (keypart.ts).
      extensions: { prf: {} } as AuthenticationExtensionsClientInputs,
    },
  })) as PublicKeyCredential | null;
  if (!c) throw new Error("no passkey was made");
  const r = c.response as AuthenticatorAttestationResponse;
  return { client_data_json: b64(new Uint8Array(r.clientDataJSON)), attestation_object: b64(new Uint8Array(r.attestationObject)), id: b64(new Uint8Array(c.rawId)) };
}

/** The passkey's assertion over challenge (credential: its id, when known). */
export async function usePasskey(challenge: string, credential?: string): Promise<Assertion> {
  const c = (await navigator.credentials.get({
    publicKey: {
      challenge: own(fromB64(challenge)),
      rpId: location.hostname,
      allowCredentials: credential ? [{ type: "public-key", id: own(fromB64(credential)) }] : [],
      userVerification: "required",
      timeout: 120_000,
    },
  })) as PublicKeyCredential | null;
  if (!c) throw new Error("no passkey answered");
  const r = c.response as AuthenticatorAssertionResponse;
  return {
    credential_id: b64(new Uint8Array(c.rawId)),
    client_data_json: b64(new Uint8Array(r.clientDataJSON)),
    authenticator_data: b64(new Uint8Array(r.authenticatorData)),
    signature: b64(new Uint8Array(r.signature)),
  };
}

/** A passkey's failure in the person's words: cancelled, or why. */
export function passkeyWords(e: unknown): string {
  const n = (e as { name?: string })?.name;
  if (n === "NotAllowedError" || n === "AbortError") return "The passkey was cancelled, or it timed out.";
  if (n === "InvalidStateError") return "This authenticator has a passkey for this system already.";
  if (n === "SecurityError") return "The browser refused a passkey for this page's address.";
  return e instanceof Error ? e.message : String(e);
}

