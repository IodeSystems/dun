// A host's MCP servers and rules (docs/dun-acp.md "MCP, mcpx and rules (as
// built)"): its three scopes, this host's (global), a project's (a folder)
// and a session's, each a list of servers (on or off, inline or mcpx, add,
// edit, remove) and the rules text. Opened from the side navigation's host
// row, the hosts window, and a session's settings (its session scope).
// Primary action on the right.

import { useEffect, useState, useSyncExternalStore } from "react";
import { tilde } from "../hosts";
import * as store from "../store";
import {
  fetchConfig,
  fromForm,
  isOn,
  kindOf,
  masked,
  MASK,
  resolvedLine,
  saveRoute,
  saveScope,
  summary,
  toForm,
  upsert,
  type Form,
  type MCPConfig,
  type Scope,
  type ScopeConfig,
  type ServerEntry,
  type Target,
} from "./mcp";
import "./mcp.css";

let req: (Target & { scope?: Scope }) | null = null;
const subs = new Set<() => void>();

/** Opens the panel on host; with a session, on its session scope. */
export function openMCP(t: Target & { scope?: Scope }) {
  req = t;
  store.set({ switcher: false, mode: null });
  for (const f of subs) f();
}

export function closeMCP() {
  req = null;
  for (const f of subs) f();
}

function useReq() {
  return useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => req,
  );
}

export function MCPPanel() {
  const r = useReq();
  if (!r) return null;
  return <Panel key={`${r.host}/${r.agent ?? ""}/${r.sessionId ?? ""}`} t={r} />;
}

function Panel({ t }: { t: Target & { scope?: Scope } }) {
  const [cfg, setCfg] = useState<MCPConfig | null>(null);
  const [err, setErr] = useState("");
  const [scope, setScope] = useState<Scope>(t.scope ?? (t.sessionId ? "session" : "global"));
  const [projectPath, setProjectPath] = useState(t.cwd ?? "");
  const home = store.homeOf(t.host);
  const load = () =>
    fetchConfig({ ...t, cwd: projectPath || t.cwd })
      .then((c) => {
        setCfg(c);
        if (c.projectPath && !projectPath) setProjectPath(c.projectPath);
        setErr("");
      })
      .catch((e) => setErr((e as Error).message));
  useEffect(() => {
    void load();
    const esc = (e: KeyboardEvent) => e.key === "Escape" && closeMCP();
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const scopes: { id: Scope; label: string }[] = [
    ...(t.sessionId ? [{ id: "session" as Scope, label: "This session" }] : []),
    { id: "project", label: "Project" },
    { id: "global", label: `Host ${t.host}` },
  ];
  const current: ScopeConfig | null =
    cfg === null ? null : scope === "global" ? cfg.global : scope === "session" ? (cfg.session ?? {}) : (cfg.projects.find((p) => p.path === projectPath) ?? cfg.project ?? {});
  return (
    <div className="scrim" onMouseDown={closeMCP}>
      <div className="picker mcpPanel" role="dialog" aria-label={`MCP servers and rules on ${t.host}`} onMouseDown={(e) => e.stopPropagation()}>
        <div className="mcpHead">
          <strong>MCP servers &amp; rules</strong>
          <span className="muted small">
            {t.host}
            {t.sessionId ? ` · ${t.agent} session in ${tilde(t.cwd ?? "", home)}` : ""}
          </span>
          <span className="grow" />
          <div className="mcpTabs" role="tablist">
            {scopes.map((s) => (
              <button key={s.id} role="tab" aria-selected={scope === s.id} className={scope === s.id ? "on" : ""} onClick={() => setScope(s.id)}>
                {s.label}
              </button>
            ))}
          </div>
        </div>
        {err && (
          <div className="mcpErr" role="alert">
            {err}
          </div>
        )}
        {cfg && scope === "project" && (
          <ProjectPick cfg={cfg} path={projectPath} home={home} onPick={(p) => setProjectPath(p)} />
        )}
        {cfg && current && (
          <ScopeEditor
            key={scope + projectPath + JSON.stringify(current)}
            scope={scope}
            initial={current}
            cfg={cfg}
            disabled={scope === "project" && !projectPath.startsWith("/")}
            onSave={async (c) => {
              await saveScope(t.host, saveRoute(scope, t, projectPath), c);
              await load();
              store.toast(scope === "session" ? "Saved: the session reloads if its servers or instructions changed" : "Saved");
            }}
          />
        )}
        {cfg && t.sessionId && scope === "session" && (cfg.resolved?.length ?? 0) > 0 && (
          <section className="mcpResolved" aria-label="In effect for this session">
            <h4>In effect for this session</h4>
            <ul>
              {cfg.resolved!.map((r) => (
                <li key={r.id}>
                  <span className={"mcpDot " + (r.isOn ? "on" : "off")} aria-hidden />
                  <span className="mono">{r.id}</span> <span className="muted small">{resolvedLine(r)}</span>
                </li>
              ))}
            </ul>
          </section>
        )}
        {cfg && (
          <p className="muted small mcpNote">
            <b>inline</b>: in the agent's tool list. <b>mcpx</b>: from the agent's bash with <span className="mono">dunctl mcp</span>
            {cfg.dunctl ? "" : " (no dunctl on this host: mcpx servers are not reachable)"}. The nearest scope decides a server's definition, its on/off and its via; rules add up, host first.
            {cfg.podman ? "" : " No podman here: image servers will not start."}
          </p>
        )}
        <div className="pkFoot">
          <span className="grow" />
          <button type="button" onClick={closeMCP}>
            Close
          </button>
        </div>
      </div>
    </div>
  );
}

function ProjectPick({ cfg, path, home, onPick }: { cfg: MCPConfig; path: string; home: string; onPick: (p: string) => void }) {
  const [typed, setTyped] = useState(path);
  useEffect(() => setTyped(path), [path]);
  const known = cfg.projects.map((p) => p.path!).filter(Boolean);
  return (
    <div className="mcpProject">
      <label className="muted small" htmlFor="mcpProjectPath">
        Folder
      </label>
      <input
        id="mcpProjectPath"
        className="mono"
        value={typed}
        placeholder="/path/to/a/project"
        list="mcpProjects"
        onChange={(e) => setTyped(e.target.value)}
        onKeyDown={(e) => e.key === "Enter" && onPick(typed.trim())}
        onBlur={() => typed.trim() !== path && onPick(typed.trim())}
      />
      <datalist id="mcpProjects">
        {known.map((p) => (
          <option key={p} value={p} />
        ))}
      </datalist>
      <span className="muted small">{known.includes(path) ? "has its own servers or rules" : `kept in the gateway's home, not in the repo; a session in it or below uses it${home ? "" : ""}`}</span>
    </div>
  );
}

function ScopeEditor({
  scope,
  initial,
  cfg,
  disabled,
  onSave,
}: {
  scope: Scope;
  initial: ScopeConfig;
  cfg: MCPConfig;
  disabled: boolean;
  onSave: (c: ScopeConfig) => Promise<void>;
}) {
  const [servers, setServers] = useState<ServerEntry[]>(initial.servers ?? []);
  const [rules, setRules] = useState(initial.rules ?? "");
  const [editing, setEditing] = useState<{ id: string | null; form: Form } | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const dirty = JSON.stringify(servers) !== JSON.stringify(initial.servers ?? []) || rules !== (initial.rules ?? "");
  const below = scope === "session" ? [cfg.project, cfg.global] : scope === "project" ? [cfg.global] : [];
  const belowNames = scope === "session" ? ["project", `host ${cfg.host}`] : [`host ${cfg.host}`];
  // Where a reference's definition is, the nearest lower scope that has one.
  const definedAt = (id: string) => {
    const i = below.findIndex((c) => c?.servers?.some((x) => x.id === id && kindOf(x) !== "reference"));
    return i < 0 ? undefined : belowNames[i];
  };
  const inherited = below
    .flatMap((c) => c?.servers ?? [])
    .map((e) => e.id)
    .filter((id, i, a) => a.indexOf(id) === i && !servers.some((s) => s.id === id));
  const setOn = (id: string, on: boolean) => setServers((ss) => ss.map((s) => (s.id === id ? { ...s, on, disabled: undefined } : s)));
  const setVia = (id: string, via: string) => setServers((ss) => ss.map((s) => (s.id === id ? { ...s, via } : s)));
  const save = async () => {
    setBusy(true);
    setErr("");
    try {
      await onSave({ servers, rules });
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="mcpScope">
      <section aria-label="Servers">
        <h4>Servers</h4>
        {servers.length === 0 && <p className="muted small">None at this scope.</p>}
        <ul className="mcpList">
          {servers.map((s) => (
            <li key={s.id} className="mcpRow">
              <label className="mcpOn" title={isOn(s) === undefined ? "Not switched here: a lower scope decides" : undefined}>
                <input type="checkbox" checked={isOn(s) ?? kindOf(s) !== "reference"} onChange={(e) => setOn(s.id, e.target.checked)} aria-label={`${s.id} on`} />
              </label>
              <span className="mcpId mono">{s.id}</span>
              <span className="mcpWhat muted small mono" title={summary(s, definedAt(s.id))}>
                {summary(s, definedAt(s.id))}
                {s.description ? ` — ${s.description}` : ""}
              </span>
              <select aria-label={`${s.id}: inline or mcpx`} value={s.via === "inline" ? "inline" : "mcpx"} onChange={(e) => setVia(s.id, e.target.value)}>
                <option value="mcpx">mcpx</option>
                <option value="inline">inline</option>
              </select>
              <button className="tbtn" onClick={() => setEditing({ id: s.id, form: toForm(s) })}>
                Edit
              </button>
              <button className="tbtn" onClick={() => setServers((ss) => ss.filter((x) => x.id !== s.id))} aria-label={`Remove ${s.id}`}>
                Remove
              </button>
            </li>
          ))}
        </ul>
        {inherited.length > 0 && (
          <p className="muted small">
            From below:{" "}
            {inherited.map((id) => (
              <button key={id} className="tbtn mcpInherit" title={`Switch ${id} at this scope`} onClick={() => setServers((ss) => [...ss, { id, on: false }])}>
                {id}: switch here
              </button>
            ))}
          </p>
        )}
        {editing ? (
          <ServerForm
            initial={editing.form}
            isNew={editing.id === null}
            onCancel={() => setEditing(null)}
            onDone={(e) => {
              setServers((ss) => upsert(ss, editing.id, e));
              setEditing(null);
            }}
          />
        ) : (
          <button className="tbtn" onClick={() => setEditing({ id: null, form: toForm() })}>
            Add server…
          </button>
        )}
      </section>
      <section aria-label="Rules">
        <h4>Rules</h4>
        <textarea
          className="mcpRules"
          rows={5}
          value={rules}
          placeholder={scope === "session" ? "Text for this session's agent, after the host's and the project's." : "Text for every agent's system prompt at this scope. Short: it rides every request."}
          onChange={(e) => setRules(e.target.value)}
          aria-label="Rules"
        />
      </section>
      {err && (
        <div className="mcpErr" role="alert">
          {err}
        </div>
      )}
      <div className="mcpSave">
        <span className="muted small">{disabled ? "Name the project's folder first." : dirty ? "Not saved." : ""}</span>
        <span className="grow" />
        <button
          type="button"
          disabled={!dirty || busy}
          onClick={() => {
            setServers(initial.servers ?? []);
            setRules(initial.rules ?? "");
          }}
        >
          Revert
        </button>
        <button type="button" className="primary" disabled={!dirty || busy || disabled} onClick={() => void save()}>
          Save {scope === "global" ? "host" : scope}
        </button>
      </div>
    </div>
  );
}

function ServerForm({ initial, isNew, onCancel, onDone }: { initial: Form; isNew: boolean; onCancel: () => void; onDone: (e: ServerEntry) => void }) {
  const [f, setF] = useState<Form>(initial);
  const [err, setErr] = useState("");
  const set = (p: Partial<Form>) => setF((x) => ({ ...x, ...p }));
  const secretNote = masked(f.env) || masked(f.headers) || masked(f.bearer) ? `Values shown as ${MASK} are kept as they are; type over one to change it.` : "";
  return (
    <form
      className="mcpForm"
      onSubmit={(e) => {
        e.preventDefault();
        const r = fromForm(f);
        if (typeof r === "string") setErr(r);
        else onDone(r);
      }}
    >
      <div className="mcpGrid">
        <label>
          <span>Id</span>
          <input className="mono" value={f.id} onChange={(e) => set({ id: e.target.value })} disabled={!isNew} autoFocus={isNew} />
        </label>
        <label>
          <span>Runs as</span>
          <select value={f.kind} onChange={(e) => set({ kind: e.target.value as Form["kind"] })}>
            <option value="command">a command (stdio)</option>
            <option value="url">a url (Streamable HTTP)</option>
            <option value="image">a container image (podman)</option>
            <option value="reference">dun's server of this id</option>
          </select>
        </label>
        {f.kind === "command" && (
          <label>
            <span>Command</span>
            <input className="mono" value={f.command} onChange={(e) => set({ command: e.target.value })} />
          </label>
        )}
        {f.kind === "image" && (
          <label>
            <span>Image</span>
            <input className="mono" value={f.image} onChange={(e) => set({ image: e.target.value })} placeholder="ghcr.io/org/server:tag" />
          </label>
        )}
        {(f.kind === "command" || f.kind === "image") && (
          <label>
            <span>Args, one a line</span>
            <textarea className="mono" rows={2} value={f.args} onChange={(e) => set({ args: e.target.value })} />
          </label>
        )}
        {(f.kind === "command" || f.kind === "image") && (
          <label>
            <span>Env, KEY=value a line ($NAME reads the host's)</span>
            <textarea className="mono" rows={2} value={f.env} onChange={(e) => set({ env: e.target.value })} spellCheck={false} autoComplete="off" />
          </label>
        )}
        {f.kind === "url" && (
          <>
            <label>
              <span>Url</span>
              <input className="mono" value={f.url} onChange={(e) => set({ url: e.target.value })} />
            </label>
            <label>
              <span>Headers, Name: value a line</span>
              <textarea className="mono" rows={2} value={f.headers} onChange={(e) => set({ headers: e.target.value })} spellCheck={false} autoComplete="off" />
            </label>
            <label>
              <span>Bearer token</span>
              <input className="mono" type="password" value={f.bearer} onChange={(e) => set({ bearer: e.target.value })} autoComplete="off" />
            </label>
          </>
        )}
        <label>
          <span>Description</span>
          <input value={f.description} onChange={(e) => set({ description: e.target.value })} placeholder="a few words: the agent sees it" />
        </label>
        <label>
          <span>Via</span>
          <select value={f.via} onChange={(e) => set({ via: e.target.value as Form["via"] })}>
            <option value="mcpx">mcpx (dunctl mcp, from bash)</option>
            <option value="inline">inline (in the tool list)</option>
          </select>
        </label>
        <label>
          <span>At this scope</span>
          <select value={f.on} onChange={(e) => set({ on: e.target.value as Form["on"] })}>
            <option value="on">on</option>
            <option value="off">off</option>
            <option value="unset">not switched here</option>
          </select>
        </label>
      </div>
      {secretNote && <p className="muted small">{secretNote}</p>}
      {err && (
        <div className="mcpErr" role="alert">
          {err}
        </div>
      )}
      <div className="mcpSave">
        <span className="grow" />
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        <button type="submit" className="primary">
          {isNew ? "Add" : "Done"}
        </button>
      </div>
    </form>
  );
}
