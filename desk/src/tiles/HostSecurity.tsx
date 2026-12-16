// A host's security (docs/dun-acp.md "Trust: the one elevation"), opened
// from its host window: which user dun-acp runs as and how isolated, the
// folders that user can reach (Add folder, Remove: each a trust run you
// approve), the service's sandbox, trust's state (its scripts, "Remove
// the helper"), the recent privileged runs, and what that user holds.
// Signals only; the action on the right, Cancel on the left.

import { useCallback, useEffect, useState } from "react";
import * as store from "../store";
import * as relayApp from "../relay/app";
import { Approve } from "../relay/Approve";
import { CopyCommand } from "./Updates";
import { Section } from "./HostWindow";
import { hostFacts, type HostFacts } from "./hostwin";
import { approvalAsk, approveRun, askRun, denyRun, hardeningLines, heldBy, isolationWords, removeHelperCommand, runWords, trustState, type TrustAnswer, type TrustRun } from "./hostsec";
import "./hostwin.css";

const RUNS = 8;

export function HostSecurity({ host }: { host: string }) {
  const [t, setT] = useState<TrustAnswer | null | undefined>(undefined);
  const [facts, setFacts] = useState<HostFacts | null>(null);
  const [err, setErr] = useState("");
  const reload = useCallback(() => {
    trustState(host)
      .then((a) => {
        setT(a);
        setErr("");
      })
      .catch((e) => setErr((e as Error).message));
    hostFacts(host)
      .then(setFacts)
      .catch(() => {});
  }, [host]);
  useEffect(() => {
    reload();
    const i = setInterval(() => document.visibilityState === "visible" && reload(), 10_000);
    return () => clearInterval(i);
  }, [reload]);

  if (t === undefined) return <div className="pane hw muted">{err || `Asking ${host} about its security…`}</div>;
  if (t === null) return <div className="pane hw muted">{host}'s dun-acp is older than its security view: upgrade it, then look again.</div>;
  const iso = t.isolation;
  const held = heldBy(facts);
  const hard = hardeningLines(t.machine.hardening);
  const pending = t.runs.find((r) => r.state === "pending" && r.draft);
  return (
    <div className="pane hw" aria-label={`Security of ${host}`}>
      <div className="hwHead">
        <h3>{host}: security</h3>
        <span className="hwM">{iso.separate ? `runs as ${iso.user}, a separate user` : `runs as ${iso.user}, your own user · less isolated`}</span>
      </div>
      <p className="hwNote">{isolationWords(iso)}</p>
      {err && <p className="hostErr small">{err}</p>}
      {pending && t.subject && <ApproveRun host={host} subject={t.subject} run={pending} onDone={reload} />}
      {iso.separate && <Folders host={host} t={t} busy={!!pending} onAsked={reload} />}
      {iso.separate && (
        <Section name="Sandbox" count={hard.length} open={false}>
          {hard.length === 0 && <p className="hwNone">{t.machine.installed ? "Its unit names no sandbox." : "No unit for it on this machine."}</p>}
          {hard.map((l) => (
            <li key={l} className="mono hwM">
              {l}
            </li>
          ))}
        </Section>
      )}
      {iso.separate && (
        <Section name="Privileged changes" count={t.runs.length} open={false}>
          {t.runs.length === 0 && <p className="hwNone">None yet.</p>}
          {t.runs.slice(0, RUNS).map((r) => (
            <li key={r.id} className="hwRunRow">
              <span className="hwT">{r.summary || r.script}</span>
              <span className="hwM">{runWords(r, Date.now())}</span>
            </li>
          ))}
        </Section>
      )}
      <Section name={`Held by ${iso.user || "it"}`} count={held.mcp.length + held.providers.length} open={false}>
        {held.mcp.length + held.providers.length === 0 && <p className="hwNone">No MCP login or provider key.</p>}
        {held.mcp.map((m) => (
          <li key={"m" + m}>
            <span className="hwT">{m}</span> <span className="hwM">MCP login</span>
          </li>
        ))}
        {held.providers.map((p) => (
          <li key={"p" + p}>
            <span className="hwT">{p}</span> <span className="hwM">provider key</span>
          </li>
        ))}
        {iso.separate && <p className="hwNone">Your own git credentials, MCP logins, provider keys and browser do not carry over: log in again as {iso.user} where it needs them.</p>}
      </Section>
      {iso.separate && (
        <Section name="Trust" count={t.scripts.length} open={false}>
          <li className="hwM">{t.hostKey ? "trust exec is linked: root runs only the runs this device signs" : "trust exec is not linked yet: run the setup again"}</li>
          {t.scripts.map((s) => (
            <li key={s.name} className="mono hwM" title={s.sha256}>
              {s.name} {s.sha256.slice(0, 12)}
            </li>
          ))}
          <li className="hwM">Remove the helper: root's, so it is a command, run on {host}.</li>
          <CopyCommand cmd={removeHelperCommand(t.unit)} />
        </Section>
      )}
      <p className="hwNote hwFaint">sessions: box profile minimum {t.profiles.minimum || "—"}</p>
      {!iso.separate && (
        <div className="nhForm">
          <span className="msButtons">
            <button className="primary" onClick={() => store.openNewHost()}>
              Set up a separate user…
            </button>
          </span>
        </div>
      )}
    </div>
  );
}

/** The folders the separate user can reach: each with Remove, and Add folder. */
function Folders({ host, t, busy, onAsked }: { host: string; t: TrustAnswer; busy: boolean; onAsked: () => void }) {
  const [adding, setAdding] = useState(false);
  const [path, setPath] = useState("");
  const [err, setErr] = useState("");
  const ask = (step: string, arg: string) =>
    askRun(host, step, arg).then(
      () => {
        setAdding(false);
        setPath("");
        setErr("");
        onAsked();
      },
      (e) => setErr((e as Error).message),
    );
  return (
    <Section name="Can reach" count={t.machine.folders.length} open>
      {t.machine.folders.length === 0 && <p className="hwNone">No folder yet: it reaches only its own home.</p>}
      {t.machine.folders.map((f) => (
        <li key={f} className="hwRunRow">
          <span className="hwT mono">{f}</span>
          <span className="grow" />
          <button className="hwQuiet" disabled={busy} onClick={() => void ask("revoke", f)}>
            Remove
          </button>
        </li>
      ))}
      {err && <p className="hostErr small">{err}</p>}
      {adding ? (
        <form
          className="nhForm"
          onSubmit={(e) => {
            e.preventDefault();
            if (path.trim()) void ask("grant", path.trim());
          }}
        >
          <label className="sr" htmlFor="hsFolder">
            A folder of yours
          </label>
          <input id="hsFolder" className="mono" placeholder={`/home/${t.isolation.person || "you"}/src/project`} value={path} onChange={(e) => setPath(e.target.value)} autoFocus />
          <span className="msButtons">
            <button type="button" onClick={() => setAdding(false)}>
              Cancel
            </button>
            <button type="submit" className="primary" disabled={!path.trim()}>
              Ask
            </button>
          </span>
        </form>
      ) : (
        <span className="msButtons">
          <button className="hwQuiet" disabled={busy} onClick={() => setAdding(true)}>
            Add folder
          </button>
        </span>
      )}
    </Section>
  );
}

/** A run waiting for the person: the system's approval at the host, then this device's signature. */
export function ApproveRun({ host, subject, run, onDone }: { host: string; subject: string; run: TrustRun; onDone: () => void }) {
  const at = relayApp.hostByLabel(host)?.ref.mailbox ?? host;
  return (
    <div className="nhForm" aria-label="A privileged change waits">
      <Approve
        ask={approvalAsk(subject, run)}
        action="Approve"
        at={at}
        onCancel={() => void denyRun(host, run.id, "refused in the desk").finally(onDone)}
        cancelLabel="Refuse"
        onDone={async () => {
          try {
            await approveRun(host, run, async (m) => (await relayApp.deviceSign(m)).sig);
          } catch (e) {
            store.toast(`${host}: ${(e as Error).message}`);
          }
          onDone();
        }}
        autoFocus={false}
      >
        <p>
          <b>{run.summary}</b>
        </p>
        <p className="hwM">
          root runs <span className="mono">{run.script}</span> ({run.sha256.slice(0, 12)}), as shipped in the release. It goes to History.
        </p>
      </Approve>
    </div>
  );
}
