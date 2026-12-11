// The hosts window: every host the desk's gateway knows (/hosts: this one
// first, then hosts.json's), each with its agents and a New session per
// agent, or why it cannot be reached.

import { useEffect, useState } from "react";
import { openBrowser } from "../browser/open";
import { connKey, type HostInfo } from "../hosts";
import * as store from "../store";
import { pickFolder } from "../FolderPicker";
import { openMCP } from "../mcp/MCPPanel";
import { openTerminal } from "../term/open";
import * as relayApp from "../relay/app";
import { releaseLabel } from "../version";
import { PathBadge } from "../relay/path";

const REFRESH_MS = 15_000;

/**
 * Hosts come and go: asked again every 15 seconds while the caller shows
 * (this window, the side navigation) and the page is visible. Returns a
 * refresh now, and whether one is on the way.
 */
export function useHostsRefresh(): [() => void, boolean] {
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const t = setInterval(() => document.visibilityState === "visible" && void store.refreshHosts().catch(() => {}), REFRESH_MS);
    return () => clearInterval(t);
  }, []);
  const refresh = () => {
    setBusy(true);
    store
      .refreshHosts()
      .catch((e) => store.toast(`Hosts: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  return [refresh, busy];
}

export function HostsTile() {
  const hosts = store.useStore((s) => s.hosts);
  const conns = store.useStore((s) => s.conns);
  const [refresh, busy] = useHostsRefresh();
  const sys = relayApp.useHostless((s) => s.sys); // the hostless app: hosts join by pairing
  const addHost = () => relayApp.openDialog({ kind: "addHost" });
  return (
    <div className="pane hosts">
      <div className="hostsBar">
        <span className="muted small">
          {hosts.length} host{hosts.length === 1 ? "" : "s"}
        </span>
        <span className="grow" />
        {sys && (
          <button className="tbtn" onClick={addHost}>
            Add a host
          </button>
        )}
        <button className="tbtn" onClick={refresh} disabled={busy} aria-label="Check the hosts again" title="Check the hosts again">
          ↻
        </button>
      </div>
      {hosts.map((h) => (
        <HostSection key={h.name} h={h} conns={conns} />
      ))}
      {sys && hosts.length === 0 && <AddFirstHost />}
      {!sys && hosts.length <= 1 && (
        <p className="muted small">
          Other hosts: add their gateways to <span className="mono">hosts.json</span> beside this gateway's agents.json (<span className="mono">dun-acp hosts</span> shows where).
        </p>
      )}
    </div>
  );
}

function HostSection({ h, conns }: { h: HostInfo; conns: Record<string, string> }) {
  return (
    <section className={"host" + (h.reachable ? "" : " down")} aria-label={"Host " + h.name}>
      <h3>
        <span className={"dot " + (h.reachable ? "idle" : "disconnected")} /> {h.name} <span className="muted">· {h.self ? "this gateway" : h.url}</span>
        {relayApp.active() && h.reachable && <PathBadge label={h.name} />}
        <span className="grow" />
        <button className="tbtn" disabled={!h.reachable || !h.home} title={`A shell on ${h.name}, in ${h.home ?? "its home"}`} onClick={() => openTerminal(h.name, h.home ?? "")}>
          Terminal
        </button>
        <button className="tbtn hostBrowser" disabled={!h.reachable} onClick={() => void openBrowser(h.name, "right")} title={`A browser on ${h.name}: its localhost is ${h.name}'s`}>
          Browser
        </button>
        <button className="tbtn" disabled={!h.reachable} onClick={() => openMCP({ host: h.name })} title={`MCP servers and rules for every agent on ${h.name}`}>
          MCP &amp; rules
        </button>
      </h3>
      {h.reachable ? (
        <div className="muted mono small">
          {releaseLabel(h.version, h.release) && (
            <span className={h.release ? "" : "devBuild"} title={h.release ? "A signed dun release" : "Not a signed release: built from source"}>
              {releaseLabel(h.version, h.release)} ·{" "}
            </span>
          )}
          transport RFD {h.rfdRevision}
        </div>
      ) : (
        <p className="hostErr small">Unreachable: {h.error || "no answer"}</p>
      )}
      {h.reachable && h.agents.length === 0 && <p className="muted">No agents. Add them to agents.json on {h.name} (dun-acp agents shows where).</p>}
      {h.agents.map((a) => (
        <AgentRow key={a.name} host={h.name} name={a.name} state={conns[connKey(h.name, a.name)] ?? (a.running ? "running" : "not started")} home={h.home ?? ""} disabled={!h.reachable} />
      ))}
    </section>
  );
}

function AgentRow({ host, name, state, home, disabled }: { host: string; name: string; state: string; home: string; disabled: boolean }) {
  const [cwd, setCwd] = useState(store.lastCwd(host, name) || home);
  const start = () => {
    const dir = cwd.trim();
    if (!dir) return;
    store.rememberCwd(host, name, dir);
    void store.startSession(host, name, dir, "right");
  };
  const id = `cwd-${host}-${name}`;
  return (
    <form
      className="agent"
      onSubmit={(e) => {
        e.preventDefault();
        start();
      }}
    >
      <div className="agentHead">
        <strong>{name}</strong>
        <span className="muted small">{state}</span>
      </div>
      <div className="agentNew">
        <label className="sr" htmlFor={id}>
          Working directory for {name} on {host}
        </label>
        <input id={id} className="mono" value={cwd} onChange={(e) => setCwd(e.target.value)} placeholder="/path/to/project" />
        <button type="button" disabled={disabled} onClick={() => pickFolder({ host, agent: name, cwd: cwd.trim() || home })} title="Pick the folder, from recent locations or by browsing (Enter in the field starts at the typed path)">
          New session…
        </button>
      </div>
    </form>
  );
}

/** No host yet in the hostless app: the one thing to do, with its button. */
export function AddFirstHost() {
  return (
    <div className="addFirstHost">
      <p>No hosts yet. A host is a machine of yours that runs your agents: add one with a line to run on it, and confirm with your authenticator.</p>
      <button className="primary" onClick={() => relayApp.openDialog({ kind: "addHost" })}>
        Add a host
      </button>
    </div>
  );
}
