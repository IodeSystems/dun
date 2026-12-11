// The hosts window: every host the desk's gateway knows (/hosts: this one
// first, then hosts.json's), each with its agents and a New session per
// agent, or why it cannot be reached.

import { useEffect, useState } from "react";
import { openBrowser } from "../browser/open";
import { connKey, modelSetupAction, type AgentInfo, type HostInfo } from "../hosts";
import * as store from "../store";
import { openTerminal } from "../term/open";

const REFRESH_MS = 15_000;

export function HostsTile() {
  const hosts = store.useStore((s) => s.hosts);
  const conns = store.useStore((s) => s.conns);
  const [busy, setBusy] = useState(false);
  const refresh = () => {
    setBusy(true);
    store
      .refreshHosts()
      .catch((e) => store.toast(`Hosts: ${(e as Error).message}`))
      .finally(() => setBusy(false));
  };
  // Hosts come and go: asked again while the window shows.
  useEffect(() => {
    const t = setInterval(() => document.visibilityState === "visible" && void store.refreshHosts().catch(() => {}), REFRESH_MS);
    return () => clearInterval(t);
  }, []);
  return (
    <div className="pane hosts">
      <div className="hostsBar">
        <span className="muted small">
          {hosts.length} host{hosts.length === 1 ? "" : "s"}
        </span>
        <span className="grow" />
        <button className="tbtn" onClick={refresh} disabled={busy} aria-label="Check the hosts again" title="Check the hosts again">
          ↻
        </button>
      </div>
      {hosts.map((h) => (
        <HostSection key={h.name} h={h} conns={conns} />
      ))}
      {hosts.length <= 1 && (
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
        <span className="grow" />
        <button className="tbtn" disabled={!h.reachable || !h.home} title={`A shell on ${h.name}, in ${h.home ?? "its home"}`} onClick={() => openTerminal(h.name, h.home ?? "")}>
          Terminal
        </button>
        <button className="tbtn hostBrowser" disabled={!h.reachable} onClick={() => void openBrowser(h.name, "right")} title={`A browser on ${h.name}: its localhost is ${h.name}'s`}>
          Browser
        </button>
      </h3>
      {h.reachable ? (
        <div className="muted mono small">transport RFD {h.rfdRevision}</div>
      ) : (
        <p className="hostErr small">Unreachable: {h.error || "no answer"}</p>
      )}
      {h.reachable && h.agents.length === 0 && <p className="muted">No agents. Add them to agents.json on {h.name} (dun-acp agents shows where).</p>}
      {h.agents.map((a) => (
        <AgentRow key={a.name} host={h.name} a={a} state={conns[connKey(h.name, a.name)] ?? (a.running ? "running" : "not started")} home={h.home ?? ""} disabled={!h.reachable} />
      ))}
    </section>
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
        <strong>{name}</strong>
        <span className="muted small">{state}</span>
      </div>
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
              <button type="submit" disabled={busy || !url.trim() || !model.trim()}>
                {busy ? "Saving…" : "Save"}
              </button>
              <button type="button" onClick={closeSetup}>
                Cancel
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
        <button type="submit" disabled={disabled}>
          New session
        </button>
      </form>
    </div>
  );
}
