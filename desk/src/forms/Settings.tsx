// A session's settings (its config options: model, thinking, Run until,
// any agent's own) and its usage (the context meter and the cost). On the
// desktop they sit in the message bar; on the phone in the session's
// sheet, opened from its title in the top bar.

import { sessionName } from "../hosts";
import { useEffect } from "react";
import type { ConfigOption, Session } from "../session";
import * as store from "../store";
import { costText, currentName, goalPending, grouped, layoutConfig, meter, tokens } from "./settings";
import { openMCP } from "../mcp/MCPPanel";
import type { BarItem, Row } from "../tiles/cbar";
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

/** The context meter and the cost; compact (a narrow bar): a ring and the
 *  percentage, the rest in its tooltip. */
export function UsageMeter({ s, compact }: { s: Session; compact?: boolean }) {
  const u = s.usage;
  if (!u) return null;
  const m = meter(u);
  const cost = u.cost ? costText(u.cost) : "";
  const title = `Context: ${m.text} (${m.pct})${u.cost ? ` · cost so far ${cost}${u.cost.estimate ? " (estimated by the agent)" : ""}` : ""}${s.startup?.summary ? ` · startup: ${s.startup.summary}` : ""}`;
  if (compact)
    return (
      <span className={"usage compact " + m.level} title={title}>
        <svg className="usageRing" viewBox="0 0 16 16" role="meter" aria-label="Context used" aria-valuemin={0} aria-valuemax={u.size} aria-valuenow={u.used} aria-valuetext={`${m.pct} of the context`}>
          <circle cx="8" cy="8" r="6" pathLength={100} />
          <circle cx="8" cy="8" r="6" pathLength={100} strokeDasharray={`${m.frac * 100} 100`} transform="rotate(-90 8 8)" />
        </svg>
        <span className="usagePct">{m.pct}</span>
      </span>
    );
  return (
    <span className={"usage " + m.level} title={title}>
      <span className="usageBar" role="meter" aria-label="Context used" aria-valuemin={0} aria-valuemax={u.size} aria-valuenow={u.used} aria-valuetext={`${m.pct} of the context`}>
        <span style={{ width: m.pct }} />
      </span>
      <span className="usagePct">{m.pct}</span>
      {cost && <span className="usageCost">{cost}</span>}
    </span>
  );
}

/** A setting as a row of the bar's "⋮" menu: a select's choices as a
 *  sub-list, a boolean as a check. */
export function configRow(o: ConfigOption, skey: string, busy: boolean, name = o.name): Row {
  if (o.type === "boolean") return { kind: "check", label: name, checked: o.current, disabled: busy, onSelect: () => void store.setConfig(skey, o.id, !o.current) };
  const known = o.choices.some((c) => c.value === o.current);
  const rows: Row[] = [];
  if (!known) rows.push({ kind: "check", radio: true, label: o.current, checked: true, onSelect: () => {} });
  for (const [g, cs] of grouped(o.choices)) {
    if (g) rows.push({ kind: "head", label: g });
    for (const c of cs) rows.push({ kind: "check", radio: true, label: c.name, checked: c.value === o.current, onSelect: () => void store.setConfig(skey, o.id, c.value) });
  }
  return { kind: "sub", label: name, value: busy ? "switching…" : currentName(o), disabled: busy, rows };
}

/** The settings as items of the message bar (desktop), in its order: the
 *  pickers ("cfg:<id>"), Run until ("run"), the rest ("cfg:<id>"); and
 *  the pickers' ids (the bar keeps the first, the model, longest). */
export function configItems(s: Session): { items: BarItem[]; pickers: string[] } {
  if (s.config.length === 0) return { items: [], pickers: [] };
  const l = layoutConfig(s.config);
  const busy = (o: ConfigOption) => s.configBusy?.includes(o.id) ?? false;
  const one = (o: ConfigOption): BarItem => ({ key: "cfg:" + o.id, bar: <Picker o={o} skey={s.key} />, rows: [configRow(o, s.key, busy(o))] });
  const items = l.pickers.map(one);
  if (l.mode || l.cap)
    items.push({
      key: "run",
      bar: <RunUntil mode={l.mode} cap={l.cap} skey={s.key} />,
      rows: [...(l.mode ? [configRow(l.mode, s.key, busy(l.mode))] : []), ...(l.cap ? [configRow(l.cap, s.key, busy(l.cap), "At most turns")] : [])],
    });
  items.push(...l.rest.map(one));
  return { items, pickers: l.pickers.map((o) => o.id) };
}

/** The usage as a row of the "⋮" menu: "Usage: 12k / 262k · $0.42". */
export function usageRow(s: Session): Row | null {
  const u = s.usage;
  if (!u) return null;
  const m = meter(u);
  return { kind: "info", label: `Usage: ${tokens(u.used)} / ${tokens(u.size)} (${m.pct})${u.cost ? " · " + costText(u.cost) : ""}` };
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
        <strong>{sessionName(s)}</strong>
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
