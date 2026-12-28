// The settings' row "Agents may run scripts on any site" (docs/dun-acp.md
// "Asking first"): per host, a gateway setting (browser.json's
// scripts_any_site), off by default. On, an agent's browser_eval on that
// host is never asked. A host that does not answer is not shown.

import { useEffect, useState } from "react";
import * as store from "../store";
import { getBrowserSettings, setScriptsAnySite } from "./browsers";

export const SCRIPTS_LABEL = "Agents may run scripts on any site";
export const SCRIPTS_EXPOSES = "A script runs as you in your logged-in pages: it can read filled passwords and call the site as you.";

export function ScriptSettings() {
  const hosts = store.useStore((s) => s.hosts);
  const names = hosts.filter((h) => h.reachable).map((h) => h.name);
  const key = names.join("\n");
  const [on, setOn] = useState<Record<string, boolean>>({});
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    void Promise.all(names.map(async (n) => [n, await getBrowserSettings(n).catch(() => null)] as const)).then((rs) => {
      if (!live) return;
      const m: Record<string, boolean> = {};
      for (const [n, v] of rs) if (v) m[n] = v.scriptsAnySite;
      setOn(m);
    });
    return () => {
      live = false;
    };
  }, [key]);
  const shown = names.filter((n) => n in on);
  if (!shown.length) return null;
  const flip = async (host: string, v: boolean) => {
    try {
      await setScriptsAnySite(host, v);
      setOn((m) => ({ ...m, [host]: v }));
      setErr("");
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  return (
    <div className="notifyRow" aria-label={SCRIPTS_LABEL}>
      {shown.map((n) => (
        <label key={n}>
          <input type="checkbox" checked={on[n]} onChange={(e) => void flip(n, e.currentTarget.checked)} /> {SCRIPTS_LABEL}
          {shown.length > 1 && <span className="muted"> on {n}</span>}
        </label>
      ))}
      <p className="small muted">{SCRIPTS_EXPOSES}</p>
      {err && (
        <p className="small" role="alert">
          {err}
        </p>
      )}
    </div>
  );
}
