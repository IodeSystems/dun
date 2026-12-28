// The settings' row "Agents may run scripts on any site" (docs/dun-acp.md
// "Asking first"; docs/decisions.md "Only the person turns on scripts on
// any site"): per host, off by default. On, an agent's browser_eval on
// that host is never asked. On is the person's: a system change approved
// at that host with the passkey or the code (Approve), which the gateway
// reads from the system's log. Off is a PATCH. A host in no system cannot
// turn it on. A host that does not answer is not shown.

import { useEffect, useState } from "react";
import { Approve } from "../relay/Approve";
import * as relayApp from "../relay/app";
import { newRequest } from "../sandbox";
import * as store from "../store";
import { getBrowserSettings, scriptsAsk, scriptsOff, type BrowserSettings } from "./browsers";

export const SCRIPTS_LABEL = "Agents may run scripts on any site";
export const SCRIPTS_EXPOSES = "A script runs as you in your logged-in pages: it can read filled passwords and call the site as you.";

/** The question the person approves, for host. */
export function scriptsQuestion(host: string): string {
  return `Let agents run scripts on any site on ${host}, never asked? It goes to History.`;
}

/** A host in no system: why its row cannot be turned on. */
export function noSystemWords(host: string): string {
  return `${host} is in no system: turning this on takes your passkey or code there.`;
}

export function ScriptSettings() {
  const hosts = store.useStore((s) => s.hosts);
  const names = hosts.filter((h) => h.reachable).map((h) => h.name);
  const key = names.join("\n");
  const [got, setGot] = useState<Record<string, BrowserSettings>>({});
  const [asking, setAsking] = useState<{
    host: string;
    request: string;
  } | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    let live = true;
    void Promise.all(names.map(async (n) => [n, await getBrowserSettings(n).catch(() => null)] as const)).then((rs) => {
      if (!live) return;
      const m: Record<string, BrowserSettings> = {};
      for (const [n, v] of rs) if (v) m[n] = v;
      setGot(m);
    });
    return () => {
      live = false;
    };
  }, [key]);
  const shown = names.filter((n) => n in got);
  if (!shown.length) return null;
  const reread = async (host: string) => {
    const v = await getBrowserSettings(host);
    if (v) setGot((m) => ({ ...m, [host]: v }));
    return v;
  };
  const flip = async (host: string, on: boolean) => {
    setErr("");
    if (on) {
      setAsking({ host, request: newRequest() });
      return;
    }
    setAsking(null);
    try {
      await scriptsOff(host);
      await reread(host);
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  const approved = async (host: string) => {
    setAsking(null);
    try {
      const v = await reread(host);
      if (!v?.scriptsAnySite) setErr(`${host} did not turn it on: try again.`);
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  return (
    <div className="notifyRow" aria-label={SCRIPTS_LABEL}>
      {shown.map((n) => {
        const g = got[n];
        const canOn = !!g.subject;
        const ask = asking?.host === n ? asking : null;
        return (
          <div key={n}>
            <label>
              <input type="checkbox" checked={g.scriptsAnySite || !!ask} disabled={!g.scriptsAnySite && !canOn} onChange={(e) => void flip(n, e.currentTarget.checked)} /> {SCRIPTS_LABEL}
              {shown.length > 1 && <span className="muted"> on {n}</span>}
            </label>
            {!g.scriptsAnySite && !canOn && <p className="small muted">{noSystemWords(n)}</p>}
            {ask && g.subject && (
              <Approve
                ask={scriptsAsk(g.subject, ask.request, scriptsQuestion(n))}
                action="Turn on"
                at={relayApp.hostByLabel(n)?.ref.mailbox ?? n}
                onCancel={() => setAsking(null)}
                onDone={() => approved(n)}
                autoFocus={false}
              >
                <p>{scriptsQuestion(n)}</p>
              </Approve>
            )}
          </div>
        );
      })}
      <p className="small muted">{SCRIPTS_EXPOSES}</p>
      {err && (
        <p className="small" role="alert">
          {err}
        </p>
      )}
    </div>
  );
}
