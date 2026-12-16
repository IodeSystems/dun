// The hosts window: every host the desk's gateway knows (/hosts: this one
// first, then hosts.json's), each with its agents (found on it: agents.json's,
// the managed dun, those on PATH; agents/Agents.tsx), the default New
// session starts with, what was found but did not answer, Refresh, and a
// New session per agent; or why it cannot be reached.

import { useEffect, useState } from "react";
import { openBrowser } from "../browser/open";
import { agentLabel, agentsOf, connKey, modelSetupAction, shortBuild, splitLabel, type AgentInfo, type HostInfo } from "../hosts";
import { AgentSetupNote, Failures, InstallDun, NoAgents } from "../agents/Agents";
import * as store from "../store";
import { pickFolder } from "../FolderPicker";
import { openMCP } from "../mcp/MCPPanel";
import { openTerminal } from "../term/open";
import * as relayApp from "../relay/app";
import { betaOf, releaseLabel, releaseTitle } from "../version";
import { PathBadge } from "../relay/path";
import { HostStatusNote, openHost } from "../relay/hoststatus";
import { InstallLine, SelfLine, UpdatesFoot, useUpdates, type Updates } from "./Updates";
import { originWords, stateWords, type InstallUpdate } from "../updates";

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
  const agents = agentsOf(h);
  const broken = h.agents.filter((a) => a.error); // agents.json's that did not answer
  const detects = h.agentSetup !== undefined;
  const [busy, setBusy] = useState(false);
  const u = useUpdates(h);
  const redetect = () => {
    setBusy(true);
    store
      .refreshAgents(h.name)
      .catch((e) => store.toast(`${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  const hasManaged = h.agents.some((a) => a.source === "managed");
  const names = Object.fromEntries(agents.map((a) => [a.name, splitLabel(a)[0]]));
  const ver = hostBuild(h.version, h.release);
  return (
    <section className={"host" + (h.reachable ? "" : " down")} aria-label={"Host " + h.name}>
      {/* One line: the host, what it runs, and its tools; the rest is in
          the version's tooltip (Carl 2026-12-15: "The hosts window is
          horrid"; docs/dun-acp.md "The hosts window"). */}
      <div className="hostHead">
        <span className={"dot " + (h.reachable ? "idle" : "disconnected")} aria-hidden />
        <h3>{h.name}</h3>
        {h.reachable && ver && (
          <span className={"muted small" + (h.release || betaOf(h.version) ? "" : " devBuild")} title={`${releaseLabel(h.version, h.release)}: ${releaseTitle(h.version, h.release)}${h.self ? " · this gateway" : " · " + h.url} · transport RFD ${h.rfdRevision}`}>
            {ver}
          </span>
        )}
        {relayApp.active() && h.reachable && <PathBadge label={h.name} />}
        <span className="grow" />
        <span className="hostTools">
          <button className="linkish" disabled={!h.reachable || !h.home} title={`A shell on ${h.name}, in ${h.home ?? "its home"}`} onClick={() => openTerminal(h.name, h.home ?? "")}>
            Terminal
          </button>
          <button className="linkish hostBrowser" disabled={!h.reachable} onClick={() => void openBrowser(h.name, "new")} title={`A browser on ${h.name}: its localhost is ${h.name}'s`}>
            Browser
          </button>
          <button className="linkish" disabled={!h.reachable} onClick={() => openMCP({ host: h.name })} title={`MCP servers and rules for every agent on ${h.name}`}>
            MCP &amp; rules
          </button>
          {!h.self && (
            <button className="linkish" onClick={() => openHost(h.name)} title={`${h.name}: its status, when it was last seen, and its fixes (restart, pair again, remove)`}>
              Details
            </button>
          )}
        </span>
      </div>
      {!h.self && <HostStatusNote name={h.name} className="hostErr small" />}
      {!h.reachable && h.self && <p className="hostErr small">Unreachable: {h.error || "no answer"}</p>}
      <SelfLine u={u} />
      {h.reachable && agents.length === 0 && <NoAgents h={h} />}
      {agents.length > 0 && (
        <ul className="agList">
          {agents.map((a) => (
            <AgentRow
              key={a.name}
              host={h.name}
              a={a}
              state={conns[connKey(h.name, a.name)] ?? (a.running ? "running" : "not started")}
              home={h.home ?? ""}
              disabled={!h.reachable}
              many={agents.length > 1}
              upd={u.ans?.installs.find((x) => x.id === a.name)}
              u={u}
            />
          ))}
        </ul>
      )}
      {broken.map((a) => (
        <p key={a.name} className="hostErr small">
          {a.name} (agents.json): {a.error}
        </p>
      ))}
      {agents.length > 0 && <Failures h={h} />}
      {h.reachable && (
        <div className="hostFootRow">
          <UpdatesFoot u={u} names={names} />
          <span className="grow" />
          {detects && agents.length > 0 && !hasManaged && <InstallDun h={h} quiet />}
          {detects && (
            <button className="linkish small" onClick={redetect} disabled={busy} title={`Look for ACP agents on ${h.name} again`}>
              {busy ? "Looking…" : "Look for agents again"}
            </button>
          )}
        </div>
      )}
    </section>
  );
}

function AgentRow({ host, a, state, home, disabled, many, upd, u }: { host: string; a: AgentInfo; state: string; home: string; disabled: boolean; many: boolean; upd?: InstallUpdate; u: Updates }) {
  const name = a.name;
  const [what, where] = splitLabel(a);
  // The desk's cue for "Set up a model": a dun agent whose host has no
  // model (hosts.ts modelSetupAction) — never for a configured one, never
  // for another agent.
  const setup = modelSetupAction(a);
  const [setupOpen, setSetupOpen] = useState(false);
  const [url, setUrl] = useState("");
  const [key, setKey] = useState("");
  const [model, setModel] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  // The form is component state only: the key never enters the store or
  // localStorage, and every field — the key included — is dropped on save,
  // cancel, or failure.
  const closeSetup = () => {
    setSetupOpen(false);
    setUrl("");
    setKey("");
    setModel("");
    setErr(null);
  };
  const saveSetup = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    const problem = await store.setupModel(host, url.trim(), key.trim(), model.trim());
    setBusy(false);
    if (problem) {
      setKey("");
      setErr(problem);
      return;
    }
    closeSetup();
  };
  const source = a.source === "managed" ? "installed by dun-acp" : a.source === "PATH" ? "found on PATH" : a.source ? "agents.json" : "";
  const tip = [agentLabel(a), source, a.path, upd ? originWords(upd.origin) + " · " + stateWords(upd.state, upd.current, upd.latest) : ""].filter(Boolean).join("\n");
  return (
    <li className="agRow">
      <div className="agLine">
        <span className="agWhat" title={tip}>
          {what}
          {where && <span className="muted"> · {where}</span>}
        </span>
        {a.default && many && <span className="muted small">default</span>}
        <span className={"small " + (state === "running" || state === "open" ? "agOn" : "muted")}>{state}</span>
        {upd && <InstallLine x={upd} u={u} />}
        <span className="grow" />
        {!a.default && many && (
          <button className="linkish small agMake" onClick={() => void store.setDefaultAgent(host, name).catch((err) => store.toast(`Default agent: ${(err as Error).message}`))} title={`New sessions on ${host} start with ${what}`}>
            Make default
          </button>
        )}
        <button className="tbtn" disabled={disabled} onClick={() => pickFolder({ host, agent: name, cwd: store.lastCwd(host, name) || home })} title={`A new session with ${what}: pick its folder (recent ones first)`}>
          New session…
        </button>
      </div>
      {!setup && <AgentSetupNote a={a} />}
      {setup && (
        <div className="agentSetup">
          {!setupOpen ? (
            <button type="button" className="tbtn" disabled={disabled} onClick={() => setSetupOpen(true)} title={`Set up ${name}'s model from the desk — provider, key, model — no terminal on ${host} needed`}>
              Set up a model
            </button>
          ) : (
            <form className="agentNew setupForm" onSubmit={saveSetup}>
              <label className="sr" htmlFor={`setup-url-${host}-${name}`}>
                Provider URL for {name} on {host}
              </label>
              <input id={`setup-url-${host}-${name}`} className="mono" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://provider endpoint" required />
              <label className="sr" htmlFor={`setup-key-${host}-${name}`}>
                Key for {name} on {host} (optional)
              </label>
              <input id={`setup-key-${host}-${name}`} className="mono" type="password" value={key} onChange={(e) => setKey(e.target.value)} placeholder="key (optional)" autoComplete="off" />
              <label className="sr" htmlFor={`setup-model-${host}-${name}`}>
                Model for {name} on {host}
              </label>
              <input id={`setup-model-${host}-${name}`} className="mono" value={model} onChange={(e) => setModel(e.target.value)} placeholder="model" required />
              <button type="button" onClick={closeSetup}>
                Cancel
              </button>
              <button type="submit" disabled={busy || !url.trim() || !model.trim()}>
                {busy ? "Saving…" : "Save"}
              </button>
              {err && <span className="hostErr small">{err}</span>}
            </form>
          )}
        </div>
      )}
    </li>
  );
}

/** A host's dun-acp said short: "dun-acp v0.24.2", "dun-acp v0.24.2 beta", "dun-acp v0.24.0-3-gabc dev" (the full one is its tooltip). */
export function hostBuild(version: string | undefined, release: boolean | undefined): string {
  if (!version) return "";
  if (release) return `dun-acp ${version}`;
  const b = betaOf(version);
  if (b) return `dun-acp ${shortBuild(b.version)}`;
  return `dun-acp ${version} dev`;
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
