// The hosts window: every host the desk's gateway knows (/hosts: this one
// first, then hosts.json's), each with its agents (found on it: agents.json's,
// the managed dun, those on PATH; agents/Agents.tsx), the default New
// session starts with, what was found but did not answer, Refresh, and a
// New session per agent; or why it cannot be reached.

import { useEffect, useState } from "react";
import { openBrowser } from "../browser/open";
import { agentsOf, connKey, modelSetupAction, type AgentInfo, type HostInfo } from "../hosts";
import { AgentName, AgentSetupNote, Failures, InstallDun, NoAgents } from "../agents/Agents";
import * as store from "../store";
import { pickFolder } from "../FolderPicker";
import { openMCP } from "../mcp/MCPPanel";
import { openTerminal } from "../term/open";
import * as relayApp from "../relay/app";
import { releaseLabel } from "../version";
import { PathBadge } from "../relay/path";
import { HostStatusNote, openHost } from "../relay/hoststatus";
import { UpdatesSection } from "./Updates";
import { gwFetch } from "../net";
import { hostPath } from "../hosts";
import { size } from "../refs/act";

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
  const agents = agentsOf(h);
  const broken = h.agents.filter((a) => a.error); // agents.json's that did not answer
  const detects = h.agentSetup !== undefined;
  const [busy, setBusy] = useState(false);
  const redetect = () => {
    setBusy(true);
    store
      .refreshAgents(h.name)
      .catch((e) => store.toast(`${h.name}: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  const hasManaged = h.agents.some((a) => a.source === "managed");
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
        {!h.self && (
          <button className="tbtn" onClick={() => openHost(h.name)} title={`${h.name}: its status, when it was last seen, and its fixes (restart, pair again, remove)`}>
            Details…
          </button>
        )}
      </h3>
      {!h.self && <HostStatusNote name={h.name} className="hostErr small" />}
      {h.reachable ? (
        <div className="muted mono small">
          {releaseLabel(h.version, h.release) && (
            <span className={h.release ? "" : "devBuild"} title={h.release ? "A signed dun release" : "Not a signed release: built from source"}>
              {releaseLabel(h.version, h.release)} ·{" "}
            </span>
          )}
          transport RFD {h.rfdRevision}
          <PreviewCache host={h.name} />
        </div>
      ) : h.self ? (
        <p className="hostErr small">Unreachable: {h.error || "no answer"}</p>
      ) : null}
      {h.reachable && detects && (
        <div className="agHostBar">
          {agents.length > 1 && (
            <label className="small">
              <span className="muted">New session starts with</span>
              <select
                className="agSelect"
                value={agents.find((a) => a.default)?.name ?? agents[0].name}
                onChange={(e) => void store.setDefaultAgent(h.name, e.target.value).catch((err) => store.toast(`Default agent: ${(err as Error).message}`))}
                aria-label={`Default agent on ${h.name}`}
              >
                {agents.map((a) => (
                  <option key={a.name} value={a.name}>
                    {a.label || a.name}
                  </option>
                ))}
              </select>
            </label>
          )}
          <span className="grow" />
          {agents.length > 0 && !hasManaged && <InstallDun h={h} quiet />}
          <button className="tbtn" onClick={redetect} disabled={busy} title={`Look for ACP agents on ${h.name} again`}>
            {busy ? "Looking…" : "Refresh agents"}
          </button>
        </div>
      )}
      {h.reachable && agents.length === 0 && <NoAgents h={h} />}
      {agents.map((a) => (
        <AgentRow key={a.name} host={h.name} a={a} state={conns[connKey(h.name, a.name)] ?? (a.running ? "running" : "not started")} home={h.home ?? ""} disabled={!h.reachable} />
      ))}
      {broken.map((a) => (
        <p key={a.name} className="hostErr small">
          {a.name} (agents.json): {a.error}
        </p>
      ))}
      {agents.length > 0 && <Failures h={h} />}
      {h.reachable && h.updates !== undefined && <UpdatesSection h={h} />}
    </section>
  );
}

/** The host's previews cache (internal/acpgw/lru.go): what it keeps of the files and pages it showed. */
function PreviewCache({ host }: { host: string }) {
  const [st, setSt] = useState<{ cache: { entries: number; bytes: number; maxBytes: number; hits: number; misses: number }; open: number } | null>(null);
  useEffect(() => {
    let live = true;
    gwFetch(hostPath(host, "preview/stats"), { credentials: "same-origin" })
      .then((r) => (r.ok ? r.json() : null))
      .then(
        (j) => live && setSt(j),
        () => {},
      );
    return () => {
      live = false;
    };
  }, [host]);
  if (!st) return null;
  const c = st.cache;
  return (
    <span title={`Previews: ${st.open} open; the cache holds ${c.entries} answers, ${size(c.bytes)} of ${size(c.maxBytes)}; ${c.hits} hits, ${c.misses} misses`}>
      {" "}
      · previews: {st.open} open, {c.entries} kept ({size(c.bytes)}), {c.hits} of {c.hits + c.misses} from the cache
    </span>
  );
}

function AgentRow({ host, a, state, home, disabled }: { host: string; a: AgentInfo; state: string; home: string; disabled: boolean }) {
  const name = a.name;
  const [cwd, setCwd] = useState(store.lastCwd(host, name) || home);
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
  const start = () => {
    const dir = cwd.trim();
    if (!dir) return;
    store.rememberCwd(host, name, dir);
    void store.startSession(host, name, dir, "right");
  };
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
  const id = `cwd-${host}-${name}`;
  return (
    <div className="agent">
      <div className="agentHead">
        <strong>
          <AgentName a={a} />
        </strong>
        {a.default && <span className="agDefault">default</span>}
        <span className="muted small">{state}</span>
      </div>
      {a.source && (
        <div className="agMeta muted small">
          <span>{a.source === "managed" ? "installed by dun-acp" : a.source === "PATH" ? "found on PATH" : "agents.json"}</span>
          {a.path && <span className="mono agPath">{a.path}</span>}
          <span className="mono">{a.name}</span>
        </div>
      )}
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
      <form
        className="agentNew"
        onSubmit={(e) => {
          e.preventDefault();
          start();
        }}
      >
        <label className="sr" htmlFor={id}>
          Working directory for {name} on {host}
        </label>
        <input id={id} className="mono" value={cwd} onChange={(e) => setCwd(e.target.value)} placeholder="/path/to/project" />
        <button type="button" disabled={disabled} onClick={() => pickFolder({ host, agent: name, cwd: cwd.trim() || home })} title="Pick the folder, from recent locations or by browsing (Enter in the field starts at the typed path)">
          New session…
        </button>
      </form>
    </div>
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
