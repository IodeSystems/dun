// A new chat's id, made on this device as the person asks for it (Carl
// 2026-12-23; docs/product.md tenet 9 "Instant"): its screen opens at once
// under it, and the session starts behind it under the same id
// (proto/sessionid.go has the shape: the engine's own "YYYYMMDD-HHMMSS",
// so a listing by id is by creation time, then eight of [0-9a-z], never all
// digits, so two devices asking in the same second never collide). The
// time is this device's clock, local, as the host names its own.

const ALPHABET = "0123456789abcdefghijklmnopqrstuvwxyz";
const SHAPE = /^[0-9]{8}-[0-9]{6}-[0-9a-z]{8}$/;

const two = (n: number) => String(n).padStart(2, "0");

/** A new session id for a session asked for at now. */
export function newSessionId(now = new Date()): string {
  const stamp = `${now.getFullYear()}${two(now.getMonth() + 1)}${two(now.getDate())}-${two(now.getHours())}${two(now.getMinutes())}${two(now.getSeconds())}`;
  for (;;) {
    const b = new Uint8Array(8);
    crypto.getRandomValues(b);
    const id = stamp + "-" + Array.from(b, (x) => ALPHABET[x % ALPHABET.length]).join("");
    if (isDeviceSessionId(id)) return id;
  }
}

/** Whether id has a device-made id's shape (proto.ValidDeviceSessionID). */
export function isDeviceSessionId(id: string): boolean {
  return SHAPE.test(id) && /[a-z]/.test(id.slice(16));
}
