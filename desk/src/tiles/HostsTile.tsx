import { useState } from "react";
import * as store from "../store";
import { lastCwd, rememberCwd } from "../Switcher";

export function HostsTile() {
  const agents = store.useStore((s) => s.agents);
  const conns = store.useStore((s) => s.conns);
  const host = store.useStore((s) => s.host);
  const home = store.useStore((s) => s.home);
  const rfd = store.useStore((s) => s.rfd);
  return (
    <div className="pane hosts">
      <section>
        <h3>
          {host} <span className="muted">· this gateway</span>
        </h3>
        <div className="muted mono small">transport RFD {rfd}</div>
        {agents.length === 0 && <p className="muted">No agents. Add them to agents.json on this host (dun-acp agents shows where).</p>}
        {agents.map((a) => (
          <AgentRow key={a.name} name={a.name} state={conns[a.name] ?? (a.running ? "running" : "not started")} home={home} />
        ))}
      </section>
      <p className="muted small">Other hosts come in a later step.</p>
    </div>
  );
}

function AgentRow({ name, state, home }: { name: string; state: string; home: string }) {
  const [cwd, setCwd] = useState(lastCwd(name) || home);
  const start = () => {
    const dir = cwd.trim();
    if (!dir) return;
    rememberCwd(name, dir);
    void store.startSession(name, dir, "right");
  };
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
        <label className="sr" htmlFor={"cwd-" + name}>
          Working directory for {name}
        </label>
        <input id={"cwd-" + name} className="mono" value={cwd} onChange={(e) => setCwd(e.target.value)} placeholder="/path/to/project" />
        <button type="submit">New session</button>
      </div>
    </form>
  );
}
