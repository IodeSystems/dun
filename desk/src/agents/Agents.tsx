// A host's ACP agents in the desk (docs/dun-acp.md "Agents on a host (as
// built)"): the agent picker New session uses everywhere, and what a host
// with no agent shows: "No ACP agents here", Install dun (from its signed
// release, checked on the host) and the adapters' setup guides. Carl
// 2026-12-11: "it should be able to see what ACP enabled agents we have on
// the host; if none, we propose dun."

import { useEffect, useState } from "react";
import { agentLabel, agentsOf, inSetup, modelSetupAction, progressText, splitLabel, type AgentInfo, type HostInfo } from "../hosts";
import * as store from "../store";
import { ModelSetup } from "../tiles/ModelSetup";
import { agentNoZdr, withMark } from "./zdr";
import "./agents.css";

/** The agent picker: every agent on the host, the default first, each with its label. */
export function AgentChoice({ h, value, onChange, id }: { h: HostInfo | undefined; value: string; onChange: (name: string) => void; id?: string }) {
  const agents = agentsOf(h);
  if (agents.length === 0) return null;
  if (agents.length === 1) {
    return (
      <span className="agChosen" title={agents[0].path ?? agents[0].name}>
        <AgentName a={agents[0]} /> <span className="muted">@ {h?.name}</span>
        {agentNoZdr(agents[0]) && <span className="cNoZdr small">{agentNoZdr(agents[0])!.mark}</span>}
      </span>
    );
  }
  return (
    <select id={id} className="agSelect" value={value} onChange={(e) => onChange(e.target.value)} aria-label={`Agent on ${h?.name}`}>
      {agents.map((a) => (
        <option key={a.name} value={a.name} title={a.path}>
          {withMark(agentLabel(a), a)}
          {a.default ? " — default" : ""}
        </option>
      ))}
    </select>
  );
}

/** An agent's name and version, and where it is, muted. */
export function AgentName({ a }: { a: AgentInfo }) {
  const [what, where] = splitLabel(a);
  return (
    <span className="agName">
      <span>{what}</span>
      {where && <span className="muted"> · {where}</span>}
    </span>
  );
}

/**
 * What an agent needs first, if anything. A dun with no model gets Set up
 * a model, which opens the setup form here (ModelSetup: the key stays on
 * host); once saved the hosts are fetched again and the note is gone.
 * Anything else is the gateway's words.
 */
export function AgentSetupNote({ a, host }: { a: AgentInfo | undefined; host: string }) {
  const [open, setOpen] = useState(false);
  if (a && modelSetupAction(a)) {
    return (
      <div className="agSetup small" role="note">
        <p>
          dun has no model on {host}: nothing it starts can work until it has one.{" "}
          {!open && (
            <button className="linkish" onClick={() => setOpen(true)}>
              Set up a model
            </button>
          )}
        </p>
        {open && <ModelSetup host={host} onDone={() => setOpen(false)} onCancel={() => setOpen(false)} />}
      </div>
    );
  }
  if (!a?.setup) return null;
  return (
    <p className="agSetup small" role="note">
      {a.setup}
    </p>
  );
}

/** Install dun on host, with its progress, result and error. Primary unless quiet. */
export function InstallDun({ h, quiet }: { h: HostInfo; quiet?: boolean }) {
  const i = h.install;
  const can = (h.agentSetup?.install ?? []).includes("dun");
  if (!can) return null;
  if (i?.state === "running") {
    const pct = i.total ? Math.round(((i.done ?? 0) * 100) / i.total) : 0;
    return (
      <div className="agInstall" aria-live="polite">
        <div className="agBar" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={`Installing dun on ${h.name}`}>
          <span style={{ width: `${Math.max(4, pct)}%` }} />
        </div>
        <span className="muted small">{i.total ? `Downloading dun: ${progressText(i)}` : "Checking dun's signed release…"}</span>
      </div>
    );
  }
  return (
    <div className="agInstall">
      {i?.state === "failed" && (
        <p className="hostErr small" role="alert">
          Could not install dun: {i.error}
        </p>
      )}
      <button className={quiet ? "agInstallBtn" : "primary agInstallBtn"} disabled={!h.reachable} onClick={() => void store.installDun(h.name)} title={`Install dun on ${h.name} from its signed release (checked on ${h.name}), in dun-acp's own folder: nothing on your PATH changes`}>
        {i?.state === "failed" ? "Try again" : "Install dun"}
      </button>
    </div>
  );
}

const ACTION: Record<string, string> = { setup: "Set up", restart: "Restart dund" };
const RUNNING: Record<string, string> = { installing: "Installing dun…", starting: "Starting dund…", restarting: "Restarting dund…" };

/**
 * A host in setup mode (internal/acpgw/setup.go; docs/product.md "Phase 0,
 * step by step" step 9): one row, what is wrong on the left and its one
 * action on the right. While the row shows, the host's status is followed
 * (GET /setup?wait=1), so dund coming up, by the action or by itself,
 * brings the host's agents and model in with no reload.
 */
export function DundSetup({ h }: { h: HostInfo }) {
  const d = h.dund;
  useEffect(() => store.followSetup(h.name), [h.name]);
  if (!d || d.up) return null;
  const running = d.state ? RUNNING[d.state] ?? "Working…" : "";
  const i = d.install;
  return (
    <div className="dsRow" role="group" aria-label={`Setup on ${h.name}`}>
      <div className="dsText">
        <p className="dsSay">{d.say || `dund isn't running on ${h.name}`}</p>
        {d.detail && <p className="muted small">{d.detail}</p>}
        {d.error && (
          <p className="hostErr small mono" role="alert">
            {d.error}
          </p>
        )}
      </div>
      {running ? (
        <span className="muted small dsRunning" aria-live="polite">
          {d.state === "installing" && i?.total ? `Downloading dun: ${progressText(i)}` : running}
        </span>
      ) : (
        d.action && (
          <button className="primary dsAct" disabled={!h.reachable} onClick={() => void store.setupDund(h.name)}>
            {d.problem === "failed" ? "Try again" : ACTION[d.action] ?? "Set up"}
          </button>
        )
      )}
    </div>
  );
}

/** A host with no ACP agent: say so, offer dun, and link the adapters' guides. A host in setup mode is its setup row. */
export function NoAgents({ h, compact }: { h: HostInfo; compact?: boolean }) {
  if (inSetup(h)) return <DundSetup h={h} />;
  const docs = h.agentSetup?.docs ?? [];
  const detected = h.agentSetup !== undefined; // an older gateway does not detect
  return (
    <div className={"agNone" + (compact ? " compact" : "")} role="group" aria-label={`No ACP agents on ${h.name}`}>
      <p className="agNoneHead">No ACP agents here</p>
      {!compact && (
        <p className="muted small">
          {detected
            ? `dun-acp looked on ${h.name}'s PATH and found no agent that speaks ACP. Install dun: it comes from dun's signed release, is checked on ${h.name}, and goes in dun-acp's own folder.`
            : `Add agents to agents.json on ${h.name} (dun-acp agents shows where).`}
        </p>
      )}
      <InstallDun h={h} quiet={compact} />
      {!compact && docs.length > 0 && (
        <p className="muted small agDocs">
          Or set up an ACP adapter:{" "}
          {docs.map((d, i) => (
            <span key={d.kind}>
              {i > 0 && " · "}
              <a href={d.url} target="_blank" rel="noreferrer">
                {d.title}
              </a>
            </span>
          ))}
          , then Refresh.
        </p>
      )}
      {!compact && <Failures h={h} />}
    </div>
  );
}

/** What was found on the host but did not answer as an ACP agent, and why. */
export function Failures({ h }: { h: HostInfo }) {
  const f = h.failed ?? [];
  if (f.length === 0) return null;
  return (
    <details className="agFailed">
      <summary className="muted small">
        {f.length} found that did not answer as an ACP agent
      </summary>
      <ul>
        {f.map((x) => (
          <li key={x.id} className="small">
            <span className="mono">{x.path || x.id}</span>
            <span className="hostErr"> {x.error}</span>
          </li>
        ))}
      </ul>
    </details>
  );
}

/** The question before an agent without zero data retention starts (zdr.ts): its warning, then Deny on the left and Allow for this session, Allow once (the primary) on the right, as a model approval's. */
export function AgentZdrAsk({ warn, onAnswer }: { warn: string; onAnswer: (a: "deny" | "once" | "session") => void }) {
  return (
    <div className="approve" role="alertdialog" aria-label="Without zero data retention">
      <p>{warn}. Start it?</p>
      <div className="sysButtons">
        <button type="button" onClick={() => onAnswer("deny")}>
          Deny
        </button>
        <button type="button" onClick={() => onAnswer("session")}>
          Allow for this session
        </button>
        <button type="button" className="primary" autoFocus onClick={() => onAnswer("once")}>
          Allow once
        </button>
      </div>
    </div>
  );
}
