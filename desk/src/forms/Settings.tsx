// A session's settings (its config options: model, thinking, Run until,
// any agent's own) and its usage (the context meter and the cost). On the
// desktop they sit in the message bar; on the phone in the session's
// sheet, opened from its title in the top bar.

import { useEffect } from "react";
import type { ConfigOption, Session } from "../session";
import * as store from "../store";
import { costText, currentName, goalPending, grouped, layoutConfig, meter } from "./settings";
import { openMCP } from "../mcp/MCPPanel";
import "./forms.css";

function Picker({ o, skey, label }: { o: ConfigOption; skey: string; label?: boolean }) {
  const busy = store.useStore((st) => st.sessions[skey]?.configBusy?.includes(o.id) ?? false);
  const tip = (o.type === "select" ? o.choices.find((c) => c.value === o.current)?.description : undefined) ?? o.description;
  const title = `${o.name}: ${currentName(o)}${tip ? " — " + tip : ""}${busy ? " (switching…)" : ""}`;
  if (o.type === "boolean") {
    return (
      <label className={"cfg cfgBool" + (busy ? " busy" : "")} title={title}>
        <input type="checkbox" checked={o.current} disabled={busy} onChange={(e) => void store.setConfig(skey, o.id, e.target.checked)} />
        <span>{o.name}</span>
      </label>
    );
  }
  const groups = grouped(o.choices);
  const known = o.choices.some((c) => c.value === o.current);
  return (
    <label className={"cfg" + (busy ? " busy" : "")} title={title}>
      {label && <span className="cfgName">{o.name}</span>}
      <select aria-label={o.name} value={o.current} disabled={busy} onChange={(e) => void store.setConfig(skey, o.id, e.target.value)}>
        {!known && <option value={o.current}>{o.current}</option>}
        {groups.map(([g, cs]) => {
          const opts = cs.map((c) => (
            <option key={c.value} value={c.value} title={c.description}>
              {c.name}
            </option>
          ));
          return g ? (
            <optgroup key={g} label={g}>
              {opts}
            </optgroup>
          ) : (
            opts
          );
        })}
      </select>
      {busy && <span className="cfgSpin" aria-label="switching" />}
    </label>
  );
}

/** Run until … · at most N turns: the mode and dun's turn cap together. */
function RunUntil({ mode, cap, skey }: { mode?: ConfigOption; cap?: ConfigOption; skey: string }) {
  if (!mode && !cap) return null;
  const pending = goalPending(mode);
  return (
    <span className="cfgRun" title={[mode?.description, cap?.description].filter(Boolean).join("\n")}>
      {mode && (
        <>
          <span className="cfgName">{mode.name}</span>
          <Picker o={mode} skey={skey} />
          {pending && <span className="cfgPending" title="The next message you send is the goal">goal: next message</span>}
        </>
      )}
      {cap && (
        <>
          <span className="cfgName">· at most</span>
          <Picker o={cap} skey={skey} />
          <span className="cfgName">turns</span>
        </>
      )}
    </span>
  );
}

/** The context meter and the cost. */
export function UsageMeter({ s }: { s: Session }) {
  const u = s.usage;
  if (!u) return null;
  const m = meter(u);
  const cost = u.cost ? costText(u.cost) : "";
  return (
    <span className={"usage " + m.level} title={`Context: ${m.text} (${m.pct})${u.cost ? ` · cost so far ${cost}${u.cost.estimate ? " (estimated by the agent)" : ""}` : ""}${s.startup?.summary ? ` · startup: ${s.startup.summary}` : ""}`}>
      <span className="usageBar" role="meter" aria-label="Context used" aria-valuemin={0} aria-valuemax={u.size} aria-valuenow={u.used} aria-valuetext={`${m.pct} of the context`}>
        <span style={{ width: m.pct }} />
      </span>
      <span className="usagePct">{m.pct}</span>
      {cost && <span className="usageCost">{cost}</span>}
    </span>
  );
}

/** The settings in the message bar (desktop): the pickers, Run until, the
 *  rest. Nothing when the agent publishes none. */
export function ConfigBar({ s }: { s: Session }) {
  if (s.config.length === 0) return null;
  const l = layoutConfig(s.config);
  return (
    <>
      {l.pickers.map((o) => (
        <Picker key={o.id} o={o} skey={s.key} />
      ))}
      <RunUntil mode={l.mode} cap={l.cap} skey={s.key} />
      {l.rest.map((o) => (
        <Picker key={o.id} o={o} skey={s.key} />
      ))}
    </>
  );
}

/** The phone's session sheet: every setting labelled, one per row, and
 *  the usage. */
export function SettingsSheet({ skey, onClose }: { skey: string; onClose: () => void }) {
  const s = store.useStore((st) => st.sessions[skey]);
  useEffect(() => {
    const esc = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
  }, [onClose]);
  if (!s) return null;
  const l = layoutConfig(s.config);
  return (
    <div className="pSheet cfgSheet" role="dialog" aria-modal="true" aria-label="Session settings">
      <div className="pOvHead">
        <strong>{s.title || s.agent}</strong>
        <span className="grow" />
        <button onClick={onClose}>Done</button>
      </div>
      <div className="pSheetBody cfgSheetBody">
        <p className="muted mono">
          {s.agent} @ {s.host} · {s.cwd}
        </p>
        {s.usage ? (
          <div className="cfgRow">
            <span className="cfgName">Context and cost</span>
            <UsageMeter s={s} />
          </div>
        ) : null}
        {s.startup?.summary && (
          <div className="cfgRow">
            <span className="cfgName">Startup</span>
            <span className="mono">{s.startup.summary}</span>
          </div>
        )}
        {s.turnPhases?.summary && (
          <div className="cfgRow">
            <span className="cfgName">Last turn, before the model</span>
            <span className="mono">{s.turnPhases.summary}</span>
          </div>
        )}
        {[...l.pickers, ...(l.mode ? [l.mode] : []), ...(l.cap ? [l.cap] : []), ...l.rest].map((o) => (
          <div key={o.id} className="cfgRow">
            {o.type === "select" && <span className="cfgName">{o.name}</span>}
            <Picker o={o} skey={s.key} />
            {o === l.mode && goalPending(o) && <span className="cfgPending">goal: next message</span>}
            {o.description && <span className="ffDesc">{o.description}</span>}
          </div>
        ))}
        {s.config.length === 0 && s.modes.length > 0 && (
          <div className="cfgRow">
            <span className="cfgName">Mode</span>
            <select aria-label="Mode" value={s.mode} onChange={(e) => void store.setMode(s.key, e.target.value)}>
              {s.modes.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
            </select>
          </div>
        )}
        <div className="cfgRow">
          <span className="cfgName">Servers &amp; rules</span>
          <button
            onClick={() => {
              onClose();
              openMCP({ host: s.host, agent: s.agent, sessionId: s.id, cwd: s.cwd });
            }}
          >
            This session's MCP servers and rules…
          </button>
          <span className="ffDesc">Its own, over its project's and the host's. A change reloads the session.</span>
        </div>
      </div>
    </div>
  );
}
