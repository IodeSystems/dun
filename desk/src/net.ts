// The desk's calls to its gateway. On a host's own desk they go straight
// to the gateway that served it; in the hostless app (relay/app.ts) they go
// through the relay's tunnels to the system's hosts. Every fetch and
// WebSocket the desk makes to a gateway goes through these two.

import * as hostless from "./relay/app";

export function gwFetch(path: string, init?: RequestInit): Promise<Response> {
  return hostless.active() ? hostless.hfetch(path, init) : fetch(path, init);
}

export function gwSocket(url: string, protocols?: string | string[]): WebSocket {
  return hostless.active() ? hostless.hsocket(url, protocols) : new WebSocket(url, protocols);
}
