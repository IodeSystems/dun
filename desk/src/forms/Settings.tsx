// A session's settings (its config options: model, thinking, Run until,
// any agent's own) and its usage (the context meter and the cost). In the
// message bar they are behind its icons (tiles/Composer.tsx); on the
// phone also all in the session's sheet, opened from its title.

import { sessionName } from "../hosts";
import { useEffect, useState } from "react";
import type { ConfigOption, Session } from "../session";
import * as store from "../store";
import { costText, currentName, goalPending, grouped, layoutConfig, meter, tokens } from "./settings";
import { openMCP } from "../mcp/MCPPanel";
import type { Row } from "../tiles/cbar";
import { asksFirst, noZdr } from "../tiles/composer";
import { SpendLine } from "../usage/SpendViews";
import "./forms.css";

function Picker({ o, skey, label }: { o: ConfigOption; skey: string; label?: boolean }) {
  const [ask, setAsk] = useState<{ value: string; warn: string } | null>(null);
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
  const pick = (v: string) => {
    const c = o.choices.find((x) => x.value === v);
    const nz = v !== o.current ? asksFirst(c) : null;
    if (nz) setAsk({ value: v, warn: nz.warn });
    else void store.setConfig(skey, o.id, v);
  };
  if (ask)
    return (
      <div className="cfg cZdrAsk" role="alertdialog" aria-label="Without zero data retention">
        <span className="cZdrWarn">{ask.warn}</span>
        <span className="cZdrBtns">
          <button type="button" onClick={() => setAsk(null)}>
            Cancel
          </button>
          <button
            type="button"
            className="primary"
            onClick={() => {
              void store.setConfig(skey, o.id, ask.value, { dun: { withoutZdr: true } });
              setAsk(null);
            }}
          >
            Use it without ZDR
          </button>
        </span>
      </div>
    );
  return (
    <label className={"cfg" + (busy ? " busy" : "")} title={title}>
      {label && <span className="cfgName">{o.name}</span>}
      <select aria-label={o.name} value={o.current} disabled={busy} onChange={(e) => pick(e.target.value)}>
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
    for (const c of cs) {
      // A model that can't honour zero data retention is asked about
      // first, as the composer's picker does: one step in, the warning,
      // then Cancel and Use it without ZDR (the primary last).
      const nz = c.value !== o.current ? asksFirst(c) : null;
      if (nz) {
        rows.push({
          kind: "sub",
          label: c.name,
          value: nz.mark,
          rows: [
            { kind: "info", label: nz.warn },
            { kind: "action", label: "Cancel", onSelect: () => {} },
            { kind: "action", label: "Use it without ZDR", onSelect: () => void store.setConfig(skey, o.id, c.value, { dun: { withoutZdr: true } }) },
          ],
        });
        continue;
      }
      // A blessed one is used at once, its mark kept ("no ZDR · blessed").
      rows.push({ kind: "check", radio: true, label: c.name, hint: noZdr(c)?.mark, checked: c.value === o.current, onSelect: () => void store.setConfig(skey, o.id, c.value) });
    }
  }
  return { kind: "sub", label: name, value: busy ? "switching…" : currentName(o), disabled: busy, rows };
}

/** The usage as a row of the "⋮" menu: "Usage: 12k / 262k · today $0.42"
 *  (the spend in the person's window, with sub-chats: usage/spend.ts). */
export function usageRow(s: Session): Row | null {
  const u = s.usage;
  if (!u) return null;
  const m = meter(u);
  return { kind: "info", label: `Usage: ${tokens(u.used)} / ${tokens(u.size)} (${m.pct})`, node: <SpendLine s={s} /> };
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
        {s.modes.length > 0 && (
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
