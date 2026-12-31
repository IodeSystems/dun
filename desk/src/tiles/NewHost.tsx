// New host: the host window as a setup (docs/dun-acp.md "A window per
// host"; mockup docs/mockups/hosts.html "Add a host"). Each step ticks as
// the host reports it (newhost.ts): the line run on the machine, Approve
// (and its name), dun found or installed, a model, the first session.
// In the hostless app the line pairs the machine through the relay; on a
// gateway's own desk this machine is a host already, so it starts at dun
// and the model (the local-first story), and another machine is added to
// hosts.json.

import { useEffect, useRef, useState } from "react";
import * as store from "../store";
import * as relayApp from "../relay/app";
import { issue, WrongCodeError, type Issued } from "../relay/pair";
import { issuerPending, type Pending } from "../relay/flows";
import { checkTOTP, fromBase32 } from "../relay/system";
import { Approve, type Approved1 } from "../relay/Approve";
import { relayURL } from "../relay/ui";
import { pickFolder } from "../FolderPicker";
import { agentsOf } from "../hosts";
import { InstallDun } from "../agents/Agents";
import { CopyCommand } from "./Updates";
import { ModelSetup } from "./ModelSetup";
import { failWords, hostNameOK, newHostSteps, pairLine, SEPARATE_USER, type FailWhy, type Pairing, type Step } from "./newhost";
import { hostFacts } from "./hostwin";
import type { Isolation } from "./hostsec";
import "./hostwin.css";

export function NewHost() {
  const hostless = relayApp.useHostless((s) => s.on === true && !!s.sys);
  return hostless ? <PairHost /> : <ThisHost />;
}

/** The pairing, as the window walks it: a code, the host's hello, the approval. */
function usePairing() {
  const [p, setP] = useState<Pairing>({ phase: "asking" });
  const [round, setRound] = useState(0);
  const pending = useRef<Pending | null>(null);
  useEffect(() => {
    let live = true;
    let mine: Issued | null = null;
    pending.current = null;
    setP({ phase: "asking" });
    void (async () => {
      const fail = (why: FailWhy, e?: unknown) => live && setP({ phase: "failed", why, error: failWords(why, e instanceof Error ? e.message : e ? String(e) : "") });
      try {
        mine = await issue(relayURL(), undefined, await relayApp.memberKey());
      } catch (e) {
        return fail("relay", e);
      }
      if (!live) return mine.cancel();
      setP({ phase: "waiting", code: mine.code, expires: mine.expires });
      try {
        const ch = await mine.accept();
        const sys = relayApp.get().sys!;
        const pd = await issuerPending(ch, sys, await relayApp.deviceKeys(), relayApp.sysOps, async (s) => relayApp.adopt(s), relayApp.vouchMembers);
        if (!live) return void pd.refuse("the window closed");
        pending.current = pd;
        setP({ phase: "arrived", name: pd.hello.name });
      } catch (e) {
        if (e instanceof WrongCodeError) return fail("wrongCode");
        const left = mine ? mine.expires - Date.now() : 0;
        fail(left <= 0 ? "expired" : "relay", e);
      }
    })();
    return () => {
      live = false;
      mine?.cancel();
      void pending.current?.refuse("the window closed").catch(() => {});
    };
  }, [round]);

  /**
   * The approval (docs/relay.md "Every change is approved"). The first
   * host: the authenticator's code, checked here against the secret this
   * app holds until a host has it, then the host checks it and approves its
   * own addition. A later host: the Approve window drafts its addition at
   * a host of the system and approves it there (a passkey or the code);
   * then joined() hands the new host the log and the secret.
   */
  const approve = async (code: string, name: string) => {
    const pd = pending.current;
    if (!pd) return;
    const sys = relayApp.get().sys!;
    if (sys.totpPending && !(await checkTOTP(fromBase32(sys.totpPending), code))) {
      setP({ phase: "arrived", name, error: "That code is not right. Check the authenticator's clock, and type the code it shows now." });
      return;
    }
    setP({ phase: "approving", name });
    try {
      await pd.confirmFirst(code, name);
      pending.current = null;
      setP({ phase: "joined", name });
      void store.refreshHosts().catch(() => {});
    } catch (e) {
      pending.current = null;
      const msg = e instanceof Error ? e.message : String(e);
      setP({ phase: "failed", why: /code|totp|authenticator/i.test(msg) ? "approval" : "refused", error: failWords(/code|totp|authenticator/i.test(msg) ? "approval" : "refused", msg), name });
    }
  };
  /** A later host, approved at one of the system's hosts: it joins. */
  const joined = async (r: Approved1, name: string) => {
    const pd = pending.current;
    if (!pd) return;
    setP({ phase: "approving", name });
    try {
      await pd.join({ approved: r.approved, at: r.at }, r.approval, name);
      pending.current = null;
      setP({ phase: "joined", name });
      void store.refreshHosts().catch(() => {});
    } catch (e) {
      pending.current = null;
      // Approved, but it did not join (the log has its addition: Devices can revoke it).
      setP({ phase: "failed", why: "approval", error: failWords("approval", e instanceof Error ? e.message : String(e)), name });
    }
  };
  const refuse = () => {
    const pd = pending.current;
    pending.current = null;
    void pd?.refuse();
    setP({ phase: "failed", why: "refused", error: "You refused it: nothing was added.", name: p.phase === "arrived" ? p.name : undefined });
  };
  /** The number typed wrong: the host was refused (checkNumber), the pairing is spent. */
  const numberWrong = (name: string) => {
    pending.current = null;
    setP({ phase: "failed", why: "refused", error: "The number did not match. Get a new code and run the new line.", name });
  };
  return { p, approve, joined, refuse, numberWrong, pending, again: () => setRound((r) => r + 1) };
}

function useClock(on: boolean): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

/** Which user host's dun-acp runs as (its /host), asked while the setup shows. */
function useIso(host: string | undefined, up: boolean): Isolation | undefined {
  const [iso, setIso] = useState<Isolation | undefined>();
  useEffect(() => {
    if (!host || !up) return;
    let live = true;
    const ask = () =>
      void hostFacts(host)
        .then((f) => live && setIso(f?.isolation))
        .catch(() => {});
    ask();
    const t = setInterval(ask, 5000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, [host, up]);
  return iso;
}

/** The folders step: a separate user's grants are asked and approved in its Security window. */
function FoldersStep({ host }: { host: string }) {
  return (
    <div className="nhForm">
      <span className="msButtons">
        <button className="primary" onClick={() => store.openHostSec(host)}>
          Add folder…
        </button>
      </span>
    </div>
  );
}

function PairHost() {
  const { p, approve, joined, refuse, numberWrong, pending, again } = usePairing();
  const [separate, setSeparate] = useState(true);
  const user = separate ? SEPARATE_USER : "";
  const now = useClock(p.phase === "waiting");
  const name = p.phase === "joined" ? p.name : "";
  const host = store.useStore((s) => (name ? s.hosts.find((h) => h.name === name || h.name === name.replace(/[^A-Za-z0-9._-]/g, "-")) : undefined));
  const hasSession = store.useStore((s) => !!host && Object.values(s.sessions).some((x) => x.host === host.name));
  useEffect(() => {
    if (!name || host?.reachable) return;
    const t = setInterval(() => void store.refreshHosts().catch(() => {}), 3000);
    return () => clearInterval(t);
  }, [name, host?.reachable]);
  const iso = useIso(host?.name, !!host?.reachable);
  const steps = newHostSteps({ pairing: p, now, host, hasSession, separate, iso });
  const origin = relayURL();
  const code = p.phase === "waiting" ? p.code : "";
  return (
    <div className="pane hw" aria-label="Set up a host">
      <div className="hwHead">
        <h3>Set up a host</h3>
        <span className="hwM">a machine this desk can run agents on</span>
      </div>
      {steps.map((s, i) => (
        <StepRow key={s.id} n={i + 1} s={s} act={s.id === "run" && code && s.state === "now" ? <CopyButton text={pairLine(origin, code, user)} /> : undefined}>
          {s.id === "run" && code && s.state === "now" && (
            <>
              <pre className="nhLine" aria-label="The install line">
                {pairLine(origin, code, user)}
              </pre>
              <div className="nhD">
                {separate ? (
                  <>
                    It runs dun-acp as <span className="mono">{SEPARATE_USER}</span>, a user of its own: its agents reach only the folders you grant it, not your git credentials, keys or logins. It asks for root once, to set up trust; each later privileged step is a run you approve.{" "}
                  </>
                ) : (
                  <>It runs dun-acp as you, with no root: simpler, and less isolated (its agents reach everything your account can). </>
                )}
                <button className="hwQuiet" onClick={() => setSeparate(!separate)}>
                  {separate ? "Run it as your own user instead" : "Run it as a separate user (recommended)"}
                </button>
              </div>
              <details className="nhD">
                <summary>Download and check it first</summary>
                The script is{" "}
                <a href={`${origin}/install.sh`} target="_blank" rel="noreferrer">
                  {origin}/install.sh
                </a>
                : read it, then run it with <span className="mono">--pair {code} --relay {origin}</span>. It downloads dun-acp from the release, checks its signature and sha256 against the signed manifest, {separate ? (
                  <>
                    creates the user <span className="mono">{SEPARATE_USER}</span> (asking for root once), sets up trust (agentkit's <span className="mono">trust exec</span>, pinned to this device), installs dun-acp in that user's home, pairs it, and starts it as a hardened system service. No open port.
                  </>
                ) : (
                  "installs it to ~/.local/bin, pairs it, and starts it as a user service. No root, no open port."
                )}
              </details>
              <div className="nhD">If the script stops with an install.sh: line, that line says why: fix it and run the same line again while the code is good.</div>
            </>
          )}
          {s.id === "approve" && (p.phase === "arrived" || p.phase === "approving") && <ApproveStep name={p.name} busy={p.phase === "approving"} pending={pending.current} onApprove={approve} onJoin={joined} onRefuse={refuse} onNumberWrong={numberWrong} />}
          {s.id === "folders" && s.state === "now" && host && iso?.separate && <FoldersStep host={host.name} />}
          {s.id === "dun" && s.state !== "ok" && host?.reachable && <InstallDun h={host} />}
          {s.id === "model" && s.state === "now" && host && <ModelSetup host={host.name} />}
          {s.id === "session" && s.state === "now" && host && <FirstSession host={host.name} />}
        </StepRow>
      ))}
      {p.phase === "failed" && (
        <div className="nhForm">
          <span className="msButtons">
            <button className="primary" onClick={again}>
              New code
            </button>
          </span>
        </div>
      )}
      {p.phase === "waiting" && steps[0].state === "bad" && (
        <div className="nhForm">
          <span className="msButtons">
            <button className="primary" onClick={again}>
              New code
            </button>
          </span>
        </div>
      )}
    </div>
  );
}

function CopyButton({ text }: { text: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      className="hwQuiet"
      onClick={() =>
        void navigator.clipboard?.writeText(text).then(
          () => {
            setDone(true);
            setTimeout(() => setDone(false), 1500);
          },
          () => store.toast("Copy failed: select the line and copy it"),
        )
      }
      title="Copy the line"
    >
      {done ? "Copied" : "Copy"}
    </button>
  );
}

/** A step: its number (a tick once done), what it is, its words, and what it needs now. */
function StepRow({ n, s, children, act }: { n: number; s: Step; children?: React.ReactNode; act?: React.ReactNode }) {
  return (
    <div className={"nhStep " + s.state} aria-label={`Step ${n}: ${s.title}`} data-step={s.id} data-state={s.state}>
      <span className="nhN" aria-hidden>
        {s.state === "ok" ? "✓" : s.state === "bad" ? "!" : n}
      </span>
      <div className="nhT">
        <b>{s.title}</b>
        {s.detail && <div className={"nhD" + (s.state === "bad" ? " hostErr" : "")}>{s.detail}</div>}
        {children}
      </div>
      <span>{act}</span>
    </div>
  );
}

/**
 * Approve and name it: first the number the host prints, when its hello
 * asked (docs/relay.md "Either side shows the code"; one try); then its
 * name (the host's hostname as it said; renamable), then the approval.
 * The first host's is the authenticator's code, checked here; a later
 * host's is the Approve window's (relay/Approve.tsx: a passkey or the
 * code, at a host of the system). Refuse on the left, Add on the right.
 */
export function ApproveStep({ name: said, busy, pending, onApprove, onJoin, onRefuse, onNumberWrong }: { name: string; busy: boolean; pending: Pending | null; onApprove: (code: string, name: string) => void; onJoin: (r: Approved1, name: string) => void; onRefuse: () => void; onNumberWrong: (name: string) => void }) {
  const [name, setName] = useState(said);
  const [code, setCode] = useState("");
  const [number, setNumber] = useState("");
  const [numberOK, setNumberOK] = useState(false);
  if (pending?.needsNumber && !numberOK)
    return (
      <form
        className="nhForm"
        onSubmit={(e) => {
          e.preventDefault();
          void pending.checkNumber(number).then((ok) => (ok ? setNumberOK(true) : onNumberWrong(said)));
        }}
      >
        <p className="nhD">
          Type the number shown on <strong>{said}</strong>.
        </p>
        <label className="sr" htmlFor="nhNumber">
          The number shown on {said}
        </label>
        <input id="nhNumber" className="mono" inputMode="numeric" autoComplete="off" maxLength={2} value={number} onChange={(e) => setNumber(e.target.value.replace(/\D/g, ""))} autoFocus />
        <span className="msButtons">
          <button type="button" onClick={onRefuse}>
            Refuse
          </button>
          <button type="submit" className="primary" disabled={number.length !== 2}>
            Next
          </button>
        </span>
      </form>
    );
  const nameOK = hostNameOK(name.trim());
  const nameField = (
    <>
      <label className="sr" htmlFor="nhName">
        The host's name
      </label>
      <input id="nhName" value={name} onChange={(e) => setName(e.target.value)} maxLength={64} disabled={busy} title="Letters, digits, '.', '_' and '-'" />
      {!nameOK && name.trim() && <p className="hostErr small">A name is letters, digits, '.', '_' and '-'.</p>}
    </>
  );
  if (pending && !pending.first)
    return (
      <div className="nhForm">
        <Approve ask={() => (nameOK ? pending.ask(name.trim()) : null)} action="Add the host" before={() => pending.admit()} disabled={busy || !nameOK} onCancel={onRefuse} cancelLabel="Refuse" onDone={(r) => onJoin(r, name.trim())} autoFocus={false}>
          {nameField}
        </Approve>
      </div>
    );
  const ok = nameOK && code.replace(/\s/g, "").length === 6;
  return (
    <form
      className="nhForm"
      onSubmit={(e) => {
        e.preventDefault();
        if (ok) onApprove(code.replace(/\s/g, ""), name.trim());
      }}
    >
      {nameField}
      <label className="sr" htmlFor="nhCode">
        The authenticator's code
      </label>
      <input id="nhCode" className="mono" inputMode="numeric" autoComplete="one-time-code" placeholder="6 digits" value={code} onChange={(e) => setCode(e.target.value)} maxLength={8} disabled={busy} autoFocus />
      <span className="msButtons">
        <button type="button" onClick={onRefuse} disabled={busy}>
          Refuse
        </button>
        <button type="submit" className="primary" disabled={busy || !ok}>
          {busy ? "Adding…" : "Add the host"}
        </button>
      </span>
    </form>
  );
}

function FirstSession({ host }: { host: string }) {
  const h = store.useStore((s) => s.hosts.find((x) => x.name === host));
  const a = agentsOf(h)[0];
  if (!h || !a) return null;
  return (
    <div className="nhForm">
      <span className="msButtons">
        <button className="primary" onClick={() => pickFolder({ host, agent: a.name, cwd: store.lastCwd(host, a.name) || h.home || "" })}>
          Pick a folder
        </button>
      </span>
    </div>
  );
}

/** A gateway's own desk: this machine is a host already (steps 3 on), and another is added to hosts.json. */
function ThisHost() {
  const self = store.useStore((s) => s.hosts.find((h) => h.self) ?? s.hosts.find((h) => h.name === s.host));
  const hasSession = store.useStore((s) => !!self && Object.values(s.sessions).some((x) => x.host === self.name));
  const iso = useIso(self?.name, !!self?.reachable);
  if (!self) return <div className="pane hw muted">Asking this gateway about itself…</div>;
  const steps = newHostSteps({ pairing: { phase: "joined", name: self.name }, now: Date.now(), host: self, hasSession, iso, separate: iso?.separate }).slice(2);
  return (
    <div className="pane hw" aria-label="Set up a host">
      <div className="hwHead">
        <h3>{self.name} is a host already</h3>
        <span className="hwM">you opened its own desk: dun-acp runs here</span>
      </div>
      {steps.map((s, i) => (
        <StepRow key={s.id} n={i + 1} s={s}>
          {s.id === "folders" && s.state === "now" && iso?.separate && <FoldersStep host={self.name} />}
          {s.id === "dun" && s.state !== "ok" && <InstallDun h={self} />}
          {s.id === "model" && s.state === "now" && <ModelSetup host={self.name} />}
          {s.id === "session" && s.state === "now" && <FirstSession host={self.name} />}
        </StepRow>
      ))}
      <p className="hwNote">
        Another machine: run dun-acp there, then add its gateway to <span className="mono">hosts.json</span> beside this gateway's agents.json (<span className="mono">dun-acp hosts</span> shows where). Or use the app: it pairs machines through the relay.
      </p>
      <CopyCommand cmd="dun-acp hosts" />
    </div>
  );
}
