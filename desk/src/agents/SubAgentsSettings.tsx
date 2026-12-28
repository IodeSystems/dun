// The settings' row "Sub-agents at once" (docs/dun-acp.md "Sub-agents at
// once"; docs/nudges.md "Limits"): per reachable host, dun's agents.max,
// where it comes from, a number to save and Reset to default. The host's
// env var wins: then the row shows it, read-only, and why. Running
// sessions read a value within a second; /limits agents N in a session
// wins there. A
// host that does not answer /nudges is not shown.

import { useEffect, useState } from "react";
import * as store from "../store";
import { getNudges, setNudge, type NudgeSetting } from "./nudges";
import "./agents.css";

export const SUBAGENTS_LABEL = "Sub-agents at once";
export const SUBAGENTS_NOTE = "Running sessions use it within a second. One session: /limits agents N.";
const KEY = "agents.max";

/** Where the value comes from, in plain words. */
export function sourceText(s: NudgeSetting): string {
  if (s.source === "env") return `Set by ${s.env}=${s.value} in this host's environment, which wins over this setting.`;
  if (s.source === "file") return `Set here (default ${s.default}).`;
  return "Default.";
}

export function SubAgentsSettings() {
  const hosts = store.useStore((s) => s.hosts);
  const names = hosts.filter((h) => h.reachable).map((h) => h.name);
  const key = names.join("\n");
  const [rows, setRows] = useState<Record<string, NudgeSetting>>({});
  useEffect(() => {
    let live = true;
    void Promise.all(names.map(async (n) => [n, await getNudges(n).catch(() => null)] as const)).then((rs) => {
      if (!live) return;
      const m: Record<string, NudgeSetting> = {};
      for (const [n, a] of rs) {
        const s = a?.settings.find((x) => x.key === KEY);
        if (s) m[n] = s;
      }
      setRows(m);
    });
    return () => {
      live = false;
    };
  }, [key]);
  const shown = names.filter((n) => n in rows);
  if (!shown.length) return null;
  return (
    <div className="notifyRow" aria-label={SUBAGENTS_LABEL}>
      {shown.map((n) => (
        <HostRow key={n} host={n} named={shown.length > 1} s={rows[n]} saved={(s) => setRows((m) => ({ ...m, [n]: s }))} />
      ))}
      <p className="small muted">{SUBAGENTS_NOTE}</p>
    </div>
  );
}

function HostRow({ host, named, s, saved }: { host: string; named: boolean; s: NudgeSetting; saved: (s: NudgeSetting) => void }) {
  const [v, setV] = useState(String(s.value));
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => setV(String(s.value)), [s.value]);
  const env = s.source === "env";
  const n = Number(v);
  const ok = Number.isInteger(n) && n >= s.min && n <= s.max;
  const save = async (to: number | "reset") => {
    setBusy(true);
    try {
      const a = await setNudge(host, KEY, to);
      const got = a.settings.find((x) => x.key === KEY);
      if (got) saved(got);
      setErr("");
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <div className="notifyLine subAgentsLine">
        <label>
          {SUBAGENTS_LABEL}
          {named && <span className="muted"> on {host}</span>}
          <input
            type="number"
            min={s.min}
            max={s.max}
            step={1}
            value={v}
            disabled={env || busy}
            onChange={(e) => setV(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && ok && n !== s.value) void save(n);
            }}
          />
        </label>
        {s.source === "file" && (
          <button disabled={busy} onClick={() => void save("reset")}>
            Reset to default
          </button>
        )}
        {!env && n !== s.value && (
          <button className="primary" disabled={busy || !ok} onClick={() => void save(n)}>
            Save
          </button>
        )}
      </div>
      <p className="small muted">
        {sourceText(s)}
        {!env && !ok && ` ${s.min} to ${s.max}.`}
      </p>
      {err && (
        <p className="small" role="alert">
          {err}
        </p>
      )}
    </>
  );
}
