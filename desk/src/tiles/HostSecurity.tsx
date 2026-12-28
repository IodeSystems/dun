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
import { b64 } from "../relay/bytes";
import { approvalAsk, approveRun, approveSplitRun, askRun, denyRun, fingerprintWords, hardeningLines, heldBy, isolationWords, keypartLines, relinkCommand, removeHelperCommand, runDetail, runWords, signedWords, trustState, type TrustAnswer, type TrustRun } from "./hostsec";
import { setUpSplit, type Made } from "../relay/keypartflow";
import type { KPRecord } from "../relay/keypart";
import { NAMES, NONE, belowMinimumWords, defaultAsk, nameOf, minimumAsk, type Sandboxes } from "../sandbox";
import { onTrust } from "../model/live";
import "./hostwin.css";

const RUNS = 8;

export function HostSecurity({ host }: { host: string }) {
  const [t, setT] = useState<TrustAnswer | null | undefined>(undefined);
  const [facts, setFacts] = useState<HostFacts | null>(null);
  const [err, setErr] = useState("");
  const [kp, setKp] = useState<KPRecord[]>([]);
  const [split, setSplit] = useState<{ host: string; key_id: string } | null>(null);
  const lines = keypartLines(kp);
  const mailbox = relayApp.hostByLabel(host)?.ref.mailbox;
  const reload = useCallback(() => {
    // The split key's History, kept by the host that holds part 1.
    const mb = relayApp.hostByLabel(host)?.ref.mailbox;
    if (mb)
      relayApp
        .keypartHistory(mb)
        .then((h) => {
          setKp(h.history ?? []);
          setSplit(h.split ?? null);
        })
        .catch(() => setKp([]));
    // Drafts for this device's key: any device of the system may approve.
    relayApp
      .deviceKeys()
      .then(
        (k) => b64(k.sign.pub),
        () => undefined,
      )
      .then((dev) => trustState(host, dev))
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
    const off = onTrust(host, reload); // a trust event, or the state read again (model/live.ts)
    return () => {
      clearInterval(i);
      off();
    };
  }, [reload, host]);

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
      {pending && t.subject && !pending.draft?.split && <ApproveRun host={host} subject={t.subject} run={pending} onDone={reload} />}
      {pending && t.subject && pending.draft?.split && split && <SplitApproveRun host={host} subject={t.subject} run={pending} primary={split.host} onDone={reload} />}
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
              <span className="hwM" title={r.sha256}>
                {[runWords(r, Date.now()), runDetail(r)].filter(Boolean).join(" · ")}
              </span>
            </li>
          ))}
        </Section>
      )}
      {iso.separate && (
        <Section name="Signed items" count={t.signed.length} open={false}>
          {/* products, releases and grants this host has signed */}
          {t.signed.length === 0 && <p className="hwNone">None yet.</p>}
          {t.signed.slice(0, RUNS).map((s) => (
            <li key={s.id} className="hwRunRow">
              <span className="hwT">{signedWords(s, Date.now())}</span>
              <span className="hwM">{s.kind === "grant" ? "grant" : s.version ? "release" : "product"}</span>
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
          <li className="hwM">
            {t.split
              ? `Root runs here are signed by the split key ${t.split}: part 1 on the system's primary host, part 2 on your device under its passkey, part 3 your backup. Any device of the system approves; none signs alone.`
              : "No split key: each device signs root runs with its own key."}
          </li>
          {!t.split && split && (
            <li className="hwM">
              The system's split key is {split.key_id}. Root runs here move to it when root links again, on {host}:
              <CopyCommand cmd={relinkCommand(iso.person || "you", iso.user)} />
            </li>
          )}
          {!split && mailbox && <SplitSetup primary={mailbox} onDone={reload} />}
          <li className="hwM">A run here is given no secret: trust's secrets are refused to every run on this host.</li>
          {lines.map((l, i) => (
            <li key={i} className="hwM">
              {l.words}
            </li>
          ))}
          <li className="hwM">Remove the helper: root's, so it is a command, run on {host}.</li>
          <CopyCommand cmd={removeHelperCommand(t.unit)} />
        </Section>
      )}
      <SandboxesSection host={host} p={t.sandboxes} onSet={reload} />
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

/** A waiting run's head: what it does, and beside it trust's request code, which the approve sends back. */
function RunHead({ run }: { run: TrustRun }) {
  const fp = fingerprintWords(run);
  return (
    <p>
      <b>{run.summary}</b>
      {fp && (
        <>
          {" · "}
          <span className="mono" aria-label="Request code">
            {fp}
          </span>
        </>
      )}
    </p>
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
            await approveRun(host, run, relayApp.deviceSign);
          } catch (e) {
            store.toast(`${host}: ${(e as Error).message}`);
          }
          onDone();
        }}
        autoFocus={false}
      >
        <RunHead run={run} />
        <p className="hwM">
          root runs <span className="mono">{run.script}</span> ({run.sha256.slice(0, 12)}), as shipped in the release. It goes to History.
        </p>
      </Approve>
    </div>
  );
}

/** The sessions' sandboxes (sandbox.ts): agentkit's, the
 *  minimum (the system's and this host's: the stricter applies), the
 *  default (this host's, else the system's; never below the minimum), the
 *  sessions running looser than the minimum and who confirmed each; Set
 *  the minimum… and Set the default… are system changes, approved. */
function SandboxesSection({ host, p, onSet }: { host: string; p: Sandboxes; onSet: () => void }) {
  const [editing, setEditing] = useState<"minimum" | "default" | null>(null);
  const [which, setWhich] = useState<"system" | "host">("host");
  const [to, setTo] = useState<string>(NONE);
  const eff = nameOf(p.effective);
  const at = relayApp.hostByLabel(host)?.ref.mailbox ?? host;
  const set = editing === "default" ? p.default : p.minimum;
  const cur = which === "system" ? nameOf(set.system) : nameOf(set.host);
  const hasDefault = !!p.subjects.hostDefault;
  const below = hasDefault ? belowMinimumWords(p) : "";
  const edit = (k: "minimum" | "default") => (setEditing(k), setTo(NONE));
  return (
    <Section name="Sandboxes" count={p.sessions.length} open={false}>
      <li className="hwM">
        minimum {eff} · the system's {nameOf(p.minimum.system)} · {host}'s {nameOf(p.minimum.host)}
      </li>
      {p.minimum.error && <li className="hostErr small">A minimum could not be read ({p.minimum.error}): every session start asks you.</li>}
      {hasDefault && (
        <li className="hwM">
          default {nameOf(p.start)} · the system's {nameOf(p.default.system)} · {host}'s {nameOf(p.default.host)}
        </li>
      )}
      {below && <li className="hwM">{below}</li>}
      {p.default.error && <li className="hostErr small">A default could not be read ({p.default.error}): new sessions start at the minimum.</li>}
      <li className="hwM" title={p.sandboxes.map((s) => `${s.name}@${s.revision} sha256:${s.hash}`).join("\n")}>
        {p.sandboxes.map((s) => s.name).join(" · ")}
        {p.sandboxes[0] ? ` (agentkit ${p.sandboxes[0].revision})` : ""}
      </li>
      {p.sessions.length === 0 && <p className="hwNone">No session runs looser than the minimum.</p>}
      {p.sessions.map((r) => (
        <li key={r.agent + "/" + r.session} className="hwRunRow">
          <span className="hwT">{r.title || r.session}</span>
          <span className="hwM">
            {r.external ? `${r.agent} · no sandbox` : r.sandbox}
            {r.below ? " · below the minimum" : " · widened"}
            {r.by ? ` · confirmed by ${r.by}${r.method ? ` (${r.method})` : ""}` : " · not confirmed: started before the minimum"}
          </span>
        </li>
      ))}
      <li className="hwM">Not enforced yet: dun records, gates and shows the sandbox; its commands do not run in a box yet.</li>
      {!p.system ? (
        <p className="hwNone">{host} is in no system: a minimum is a system setting.</p>
      ) : editing ? (
        <div className="nhForm">
          <span className="msButtons">
            <select value={which} onChange={(e) => setWhich(e.target.value as "system" | "host")} aria-label={editing === "default" ? "Whose default" : "Whose minimum"}>
              <option value="host">
                {host}'s {editing}
              </option>
              <option value="system">the system's {editing}</option>
            </select>
            <select value={to} onChange={(e) => setTo(e.target.value)} aria-label={editing === "default" ? "Default sandbox" : "Minimum sandbox"}>
              {[NONE, ...NAMES].map((n) => (
                <option key={n} value={n}>
                  {n === NONE ? `no ${editing}` : n}
                </option>
              ))}
            </select>
          </span>
          <Approve
            ask={() => (to === cur ? null : editing === "default" ? defaultAsk(p, which, to) : minimumAsk(p, which, to))}
            action="Set it"
            at={at}
            disabled={to === cur}
            onCancel={() => setEditing(null)}
            onDone={() => (setEditing(null), onSet())}
            autoFocus={false}
          >
            {editing === "default" ? (
              <p>
                {which === "system" ? "Every host's new sessions" : `${host}'s new sessions`} that name no sandbox start at {to === NONE ? (which === "host" ? "the system's default, else the minimum" : "the minimum") : `${to}, or the minimum when ${to} is below it`}. A pick looser than the default, at or above the minimum, asks nothing. It goes to History.
              </p>
            ) : (
              <p>
                {which === "system" ? "Every host's sessions" : `${host}'s sessions`} start at {to === NONE ? "no sandbox" : to} or stricter; a looser one is confirmed with your passkey or code. It goes to History.
              </p>
            )}
          </Approve>
        </div>
      ) : (
        <span className="msButtons">
          {hasDefault && (
            <button className="hwQuiet" onClick={() => edit("default")}>
              Set the default…
            </button>
          )}
          <button className="hwQuiet" onClick={() => edit("minimum")}>
            Set the minimum…
          </button>
        </span>
      )}
    </Section>
  );
}

/** A run the split key signs: one tap approves it in the system and signs it with the device's part, at the primary host. */
export function SplitApproveRun({ host, subject, run, primary, onDone }: { host: string; subject: string; run: TrustRun; primary: string; onDone: () => void }) {
  const [busy, setBusy] = useState(false);
  const [need, setNeed] = useState(false);
  const [part, setPart] = useState("");
  const approve = async () => {
    setBusy(true);
    try {
      const dev = b64((await relayApp.deviceKeys()).sign.pub);
      await approveSplitRun(host, subject, run, relayApp.keypartAt(primary), dev, need ? async () => part : undefined);
      onDone();
    } catch (e) {
      const m = (e as Error).message;
      if (/keeps no part/.test(m)) setNeed(true);
      else store.toast(`${host}: ${m}`);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="nhForm" aria-label="A privileged change waits">
      <RunHead run={run} />
      <p className="hwM">
        root runs <span className="mono">{run.script}</span> ({run.sha256.slice(0, 12)}), as shipped in the release. One tap approves it and signs it with the split key. It goes to History.
      </p>
      {need && (
        <textarea aria-label="Part 2 or 3" className="mono small" placeholder="This device keeps no part of the key: paste part 2 or 3 from your backup (trust-part-v1.…)" value={part} onChange={(e) => setPart(e.target.value)} />
      )}
      <span className="msButtons">
        <button className="hwQuiet" disabled={busy} onClick={() => void denyRun(host, run.id, "refused in the desk").finally(onDone)}>
          Refuse
        </button>
        <button className="primary" disabled={busy || (need && !part.trim())} onClick={() => void approve()}>
          Approve
        </button>
      </span>
    </div>
  );
}

/** Setting the split up at this host (it becomes the primary): one tap, then part 3 to keep off this device. */
export function SplitSetup({ primary, onDone }: { primary: string; onDone: () => void }) {
  const [step, setStep] = useState<"off" | "ask" | "busy">("off");
  const [made, setMade] = useState<Made | null>(null);
  const [err, setErr] = useState("");
  if (made) {
    const download = () => {
      const a = document.createElement("a");
      a.href = URL.createObjectURL(new Blob([made.part3 + "\n"], { type: "text/plain" }));
      a.download = `split-key-${made.minisign}-part3.txt`;
      a.click();
      URL.revokeObjectURL(a.href);
    };
    return (
      <li className="nhForm" aria-label="Part 3">
        <p className="hwM">
          The split key {made.keyId} is made. Part 3 is your backup: keep it off this device, in a password manager, or download it and keep the file (or a printout) somewhere safe. It is shown only now.
        </p>
        <textarea readOnly aria-label="Part 3 of the split key" className="mono small" value={made.part3} />
        {made.part2 && (
          <>
            <p className="hwM">This passkey gives no PRF, so part 2 is not kept on this device: keep it in your password manager too. Each approval asks for it.</p>
            <textarea readOnly aria-label="Part 2 of the split key" className="mono small" value={made.part2} />
          </>
        )}
        {made.notice && <p className="hwM">{made.notice}</p>}
        <span className="msButtons">
          <button className="hwQuiet" onClick={onDone}>
            Done
          </button>
          <button className="primary" onClick={download}>
            Download part 3
          </button>
        </span>
      </li>
    );
  }
  if (step === "off")
    return (
      <li>
        <span className="msButtons">
          <button className="hwQuiet" onClick={() => setStep("ask")}>
            Set up the split key…
          </button>
        </span>
      </li>
    );
  const split = async () => {
    setStep("busy");
    setErr("");
    try {
      setMade(await setUpSplit(relayApp.keypartAt(primary), primary));
    } catch (e) {
      setErr((e as Error).message);
      setStep("ask");
    }
  };
  return (
    <li className="nhForm" aria-label="Set up the split key">
      <p className="hwM">A new key in three parts, any two of which sign: part 1 stays on this host, part 2 on this device under your passkey, part 3 is your backup. One passkey tap.</p>
      {err && <p className="hostErr small">{err}</p>}
      <span className="msButtons">
        <button className="hwQuiet" disabled={step === "busy"} onClick={() => setStep("off")}>
          Cancel
        </button>
        <button className="primary" disabled={step === "busy"} onClick={() => void split()}>
          Split
        </button>
      </span>
    </li>
  );
}
