// A localhost link opened where it lives (Carl 2026-12-15: "urls that
// resolve to the current host that the desk app is running on? couldn't we
// open links that way?"). A port on the machine this browser runs on opens
// in a tab of its own, at its own origin (cookies, OAuth redirects, service
// workers and devtools as the app expects), not in the sandboxed preview;
// a port elsewhere is the preview window's (open.ts), or a forward to this
// machine (forward.ts).

import * as hostless from "../relay/app";
import * as store from "../store";

const loopbackPage = () => /^(localhost|127\.\d+\.\d+\.\d+|\[::1\])$/.test(location.hostname);

/**
 * Whether host is the machine this browser runs on: the desk is served by
 * that host's own gateway on loopback, or (the app) the host's loopback
 * path is connected, which its handshake proves (docs/relay.md "As built
 * (direct: loopback)").
 */
export function thisMachine(host: string): boolean {
  if (hostless.active()) return hostless.hostByLabel(host)?.direct.state === "connected";
  return loopbackPage() && host === store.get().host;
}

/** The URL of port and path on this machine. */
export function localURL(port: number, urlPath = "/"): string {
  return `http://localhost:${port}${urlPath.startsWith("/") ? urlPath : "/" + urlPath}`;
}

/** Opens port on this machine in a new tab. */
export function openLocal(port: number, urlPath?: string) {
  window.open(localURL(port, urlPath), "_blank", "noopener,noreferrer");
}
