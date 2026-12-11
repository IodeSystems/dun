// Which way a host's traffic goes (docs/relay.md "As built (direct:
// loopback)"): the "direct" / "relayed" label beside a host in the side
// bar, the Hosts window and the System dialog, and the dialog it opens:
// the current path in plain words, every path the app knows for the host
// with its state, the host's release, and "Try direct again" / "Always use
// the relay". Buttons: Close on the left, the primary action on the right.

import { useState } from "react";
import * as app from "./app";
import type { DirectView, HostView } from "./app";
import { releaseLabel } from "../version";

/** The label beside a host; a click opens the path dialog. Nothing while the host is not connected. */
export function PathBadge({ label, onOpen }: { label: string; onOpen?: (f: () => void) => () => void }) {
  const h = app.useHostless((s) => s.hosts.find((x) => x.label === label));
  if (!h || h.state !== "open") return null;
  const direct = h.path === "direct";
  const title = direct ? "Direct: straight to this host on this machine, no relay. Click for details." : `Relayed: end-to-end encrypted through the relay${relayedWhy(h) ? `; not direct: ${relayedWhy(h)}` : ""}. Click for details.`;
  const open = () => app.openDialog({ kind: "path", mailbox: h.ref.mailbox });
  return (
    <button
      type="button"
      className={"pathBadge " + (direct ? "direct" : "relayed")}
      title={title}
      aria-label={`${label}: ${direct ? "direct" : "relayed"}; connection details`}
      onClick={(e) => {
        e.stopPropagation();
        (onOpen ? onOpen(open) : open)();
      }}
    >
      {direct ? "direct" : "relayed"}
    </button>
  );
}

/** Why a relayed host is not direct, in a few words (the tooltip). */
function relayedWhy(h: HostView): string {
  switch (h.direct.state) {
    case "off":
      return "you chose the relay for this host";
    case "blocked":
      return app.BLOCKED_WHY;
    case "ask":
      return "the browser needs your permission to reach this machine";
    case "failed":
      return h.direct.why || "the host did not answer on this machine";
    case "none":
      return "the host offers no direct path";
    default:
      return "";
  }
}

function ago(at: number): string {
  if (!at) return "";
  const s = Math.max(0, Math.round((Date.now() - at) / 1000));
  return s < 60 ? `${s} s ago` : s < 3600 ? `${Math.round(s / 60)} min ago` : `${Math.round(s / 3600)} h ago`;
}

function loopbackAddr(d: DirectView): string {
  const m = /^ws:\/\/([^/]+)\//.exec(d.addr);
  return m ? m[1] : "";
}

function DirectState({ h }: { h: HostView }) {
  const d = h.direct;
  const when = ago(d.at);
  switch (d.state) {
    case "connected":
      return (
        <>
          <span className="pathOn">connected</span>
          {h.path === "direct" && h.handshakeMs.direct !== undefined && <span className="muted"> · handshake {h.handshakeMs.direct} ms</span>}
        </>
      );
    case "trying":
      return <span>trying…</span>;
    case "untried":
      return <span className="muted">not tried yet</span>;
    case "failed":
      return (
        <span>
          <span className="err">failed</span>: {d.why || "no answer"}
          {when && <span className="muted"> ({when})</span>}. A host on another machine never answers here; one on this machine may have restarted (the app learns its new address through the relay).
        </span>
      );
    case "blocked":
      return (
        <span>
          <span className="err">blocked</span>: Chrome blocked local network access for this app. To allow it, click the site controls left of the address bar, open <b>Site settings</b>, set <b>Local network access</b> (or <b>Loopback network</b>) to <b>Allow</b>, then <b>Try direct again</b>.
        </span>
      );
    case "ask":
      return <span>the browser asks first. <b>Try direct again</b> shows its prompt to let this app reach apps on this device; choose <b>Allow</b>. You are asked once.</span>;
    case "off":
      return <span className="muted">off: you chose the relay for this host</span>;
    default:
      return <span className="muted">none: the host has not offered one (an older dun-acp, or started with --direct-port -1)</span>;
  }
}

export function PathDialog({ mailbox, close }: { mailbox: string; close: () => void }) {
  const h = app.useHostless((s) => s.hosts.find((x) => x.ref.mailbox === mailbox));
  const relay = app.useHostless((s) => s.sys?.relay ?? "");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  if (!h) {
    return (
      <>
        <h2>No such host</h2>
        <div className="sysButtons">
          <button onClick={close}>Close</button>
        </div>
      </>
    );
  }
  const open = h.state === "open";
  const direct = open && h.path === "direct";
  const tryAgain = async () => {
    setBusy(true);
    setErr(null);
    try {
      const why = await app.tryDirectAgain(mailbox);
      // A refusal by the browser shows as "blocked" above, with what to do.
      if (why && why !== "busy" && app.get().loopback !== "denied") setErr("Direct did not connect: " + why);
    } finally {
      setBusy(false);
    }
  };
  const canTry = open && !direct && !h.preferRelay && !!h.direct.addr && h.direct.state !== "trying";
  return (
    <>
      <h2>
        {h.label}: {direct ? "direct" : open ? "relayed" : "not connected"}
      </h2>
      <p className="pathWhat">
        {direct ? (
          <>Straight to this host on this machine, no relay: the relay carries none of its traffic. End-to-end encrypted all the same.</>
        ) : open ? (
          <>
            End-to-end encrypted through <span className="mono">{relay}</span>; the relay sees only sizes and timing.
          </>
        ) : (
          <>Not connected: {h.why || h.state}.</>
        )}
      </p>
      <ul className="pathList" aria-label="The ways to this host">
        <li>
          <span className="pathName">This machine</span>
          <span className="pathAddr mono">{loopbackAddr(h.direct) ? `loopback ${loopbackAddr(h.direct)}` : "loopback"}</span>
          <span className="pathState">
            <DirectState h={h} />
          </span>
        </li>
        <li>
          <span className="pathName">Relay</span>
          <span className="pathAddr mono">{relay}</span>
          <span className="pathState">
            {open && h.path === "relay" ? (
              <>
                <span className="pathOn">connected</span>
                {h.handshakeMs.relay !== undefined && <span className="muted"> · handshake {h.handshakeMs.relay} ms</span>}
              </>
            ) : direct ? (
              <span className="muted">standing by: used at once if the direct path drops</span>
            ) : (
              <span>{h.why || h.state}</span>
            )}
          </span>
        </li>
        <li>
          <span className="pathName">Same network</span>
          <span className="pathAddr muted">LAN, VPN (WebRTC)</span>
          <span className="pathState muted">not available yet</span>
        </li>
      </ul>
      <p className="small muted">
        Host: {releaseLabel(h.version, h.release) || "version not known"}
      </p>
      <label className="pathPrefer">
        <input type="checkbox" checked={h.preferRelay} onChange={(e) => void app.setPreferRelay(mailbox, e.target.checked)} /> Always use the relay for this host
      </label>
      {err && (
        <p className="err" role="alert">
          {err}
        </p>
      )}
      <div className="sysButtons">
        <button onClick={close}>Close</button>
        {!direct && (
          <button className="primary" disabled={!canTry || busy} onClick={() => void tryAgain()} title={canTry ? "Connect straight to the host on this machine" : h.preferRelay ? "You chose the relay for this host" : "No direct address to try"}>
            {busy || h.direct.state === "trying" ? "Trying…" : "Try direct again"}
          </button>
        )}
      </div>
    </>
  );
}
