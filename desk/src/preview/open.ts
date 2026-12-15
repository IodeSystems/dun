// Preview windows (docs/dun-acp.md "Links resolve to previews"): an HTML
// file shown with its folder's CSS, scripts and images, or a port on the
// session host's loopback, in a sandboxed frame served by the host's
// /preview/ route. A port is shown only once the person said so for that
// host and port (allow.ts).

import * as store from "../store";
import * as wm from "../wm";

export type PreviewWin = Extract<store.Win, { kind: "preview" }>;

export type PreviewTarget = { path: string } | { port: number; urlPath?: string };

const same = (w: PreviewWin, t: PreviewTarget) => ("port" in t ? w.port === t.port && (w.urlPath ?? "/") === (t.urlPath ?? "/") : w.path === t.path);

/** Opens a preview of target on host: the one already open is shown; else a new window to the right (a tab on the phone). */
export function openPreview(host: string, t: PreviewTarget, how: "new" | "tab" | "right" | "down" = "new") {
  const st = store.get();
  const existing = Object.values(st.wins).find((w): w is PreviewWin => w.kind === "preview" && w.host === host && same(w, t));
  if (existing && wm.leafOf(st.layout, existing.id)) {
    store.focusWin(existing.id);
    return;
  }
  // A window the conversation creates is a peek: Back closes it
  // (phone/actions.ts goBack); one already open is only shown.
  const win: PreviewWin = existing ?? ("port" in t ? { id: wm.newId("p"), kind: "preview", host, port: t.port, urlPath: t.urlPath ?? "/", peek: true } : { id: wm.newId("p"), kind: "preview", host, path: t.path, peek: true });
  store.set({ wins: { ...st.wins, [win.id]: win }, layout: store.placed(st, win.id, how) });
}

/** The loopback URL a port preview shows, as the host sees it. */
export const portURL = (port: number, urlPath = "/") => `http://localhost:${port}${urlPath.startsWith("/") ? urlPath : "/" + urlPath}`;
