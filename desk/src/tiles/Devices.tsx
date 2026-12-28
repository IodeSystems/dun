// Devices: the system's device management window (docs/relay.md "Device
// management"; docs/dun-acp.md "Devices (as built)"). For this system
// only: its devices and hosts (name, kind, added when and by whom, last
// seen, this device marked) with Rename and Revoke; this device's passkey;
// the lock; History (every change, by which device, approved how,
// "superseded by …" on the losers, with Apply again); and Prove isolation.
// Every change goes through Approve (relay/Approve.tsx). Signals only:
// rows and words, no boxes; nothing opens by itself.

import { useEffect, useMemo, useState } from "react";
import * as store from "../store";
import * as app from "../relay/app";
import { Approve } from "../relay/Approve";
import { b64 } from "../relay/bytes";
import { changeHash, settingText, textValue, type Ask, type Change, type LogCopy } from "../relay/log";
import { makePasskey, passkeysHere, passkeyWords } from "../relay/passkey";
import { approvedHow, CANARY, type HistoryItem, type MemberView } from "../relay/syscalls";
import { scanOrigin } from "../relay/isolation";
import { KNOWN_KEY, known, labelOf } from "../shell/systems";
import { systemColour } from "../shell/origin";
import "./hostwin.css";
import "./devices.css";

const when = (ms: number | undefined) => (ms ? new Date(ms).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "");

function ago(ms: number | undefined, now = Date.now()): string {
  if (!ms) return "not seen";
  const s = Math.max(0, Math.round((now - ms) / 1000));
  if (s < 90) return "seen just now";
  if (s < 5400) return `seen ${Math.round(s / 60)} min ago`;
  if (s < 129600) return `seen ${Math.round(s / 3600)} h ago`;
  return `seen ${Math.round(s / 86400)} d ago`;
}

/** Who added each member and when, from the log's copy (a compacted add is no longer there: unknown). */
function addedBy(log: LogCopy | null, members: MemberView[]): Map<string, { at: number; by: string }> {
  const out = new Map<string, { at: number; by: string }>();
  const name = (k: string) => members.find((m) => m.key === k)?.name ?? "a removed device";
  for (const e of log?.entries ?? []) if ((e.op === "add" || e.op === "create") && e.key) out.set(e.key, { at: e.at, by: e.op === "create" ? "made the system" : name(e.by) });
  return out;
}

/** The change a superseded entry asked for, to ask again as a new one (null: not in the copy, or not a device's change). */
export function askOf(c: Change | undefined): Ask | null {
  if (!c || c.op === "create" || c.op === "ack") return null;
  const a: Ask = { op: c.op };
  for (const k of ["kind", "key", "dh", "name", "subject", "value"] as const) if (c[k]) (a as unknown as Record<string, string>)[k] = c[k]!;
  if (c.op === "remove") return { op: "remove", key: c.key };
  if (c.op === "rename") return c.key ? { op: "rename", key: c.key, name: c.name } : { op: "rename", name: c.name };
  return a;
}

export function Devices() {
  const sys = app.useHostless((s) => s.sys);
  const view = app.useHostless((s) => s.view);
  const lock = app.useHostless((s) => s.lock);
  const label = app.useHostless((s) => s.relaySys);
  const [log, setLog] = useState<LogCopy | null>(null);
  const [round, setRound] = useState(0);
  useEffect(() => {
    let live = true;
    void app.logCopy().then((l) => live && setLog(l));
    return () => {
      live = false;
    };
  }, [view, round]);
  if (!sys) return <NoSystem />;
  const members = view?.members ?? sys.members.map((m) => ({ ...m, id: "" }) as MemberView);
  const added = addedBy(log, members);
  const refresh = () => {
    app.refreshView();
    setRound((r) => r + 1);
  };
  return (
    <div className="pane hw dv" aria-label="Devices">
      <SystemHead name={sys.name} label={label} />
      <LockSection />
      {!view && <p className="hwNote">Asking a host of the system who is in it…</p>}
      <Section title="Devices and hosts" count={members.length} open>
        <ul className="hwList">
          {members.map((m) => (
            <MemberRow key={m.key} m={m} added={added.get(m.key)} devices={members.filter((x) => x.kind === "device").length} done={refresh} />
          ))}
        </ul>
        <PasskeyRow you={members.find((m) => m.you)} done={refresh} />
        <AddRow />
      </Section>
      <Section title="History">
        <History log={log} again={refresh} />
      </Section>
      <Section title="Prove isolation">
        <ProveIsolation />
      </Section>
      <p className="hwNote">{lock.state === "none" ? "This system's hosts cannot lock it yet: update dun-acp on them." : ""}</p>
    </div>
  );
}

/** The way in for a new member: a browser or phone by a code, a machine by a line run on it. */
function AddRow() {
  return (
    <div className="dvLine dvAdd">
      <span className="grow">A phone or browser joins with a code shown here. A machine joins with a line you run on it.</span>
      <span className="dvActs">
        <button className="hwQuiet" onClick={() => app.openDialog({ kind: "addDevice" })}>
          Add a device
        </button>
        <button className="hwQuiet" onClick={() => store.openNewHost()}>
          Add a host
        </button>
      </span>
    </div>
  );
}

/** A gateway's own desk: no system, so no devices; another machine is a hosts.json entry, set up from New host. */
function NoSystem() {
  return (
    <div className="pane hw dv" aria-label="Devices">
      <p className="hwNote">This desk is a gateway's own: it has no system, so no devices to list. Devices and a system's hosts live in the dun app (the relay's address).</p>
      <div className="dvLine dvAdd">
        <span className="grow">Another machine joins this desk as a host in hosts.json. New host says how.</span>
        <span className="dvActs">
          <button className="hwQuiet" onClick={() => store.openNewHost()}>
            New host
          </button>
        </span>
      </div>
    </div>
  );
}

function Section({ title, count, open: start = false, children }: { title: string; count?: number; open?: boolean; children: React.ReactNode }) {
  const [open, setOpen] = useState(start);
  return (
    <div className={"hwSec" + (open ? " open" : "")}>
      <button className="hwHd" onClick={() => setOpen(!open)} aria-expanded={open}>
        <svg className="hwChev" width="10" height="10" viewBox="0 0 10 10" aria-hidden>
          <path d="M3 1.5 6.5 5 3 8.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
        </svg>
        {title}
        {count !== undefined && <span className="hwK">{count}</span>}
      </button>
      {open && children}
    </div>
  );
}

function SystemHead({ name, label }: { name: string; label: string }) {
  const [renaming, setRenaming] = useState(false);
  const [to, setTo] = useState(name);
  return (
    <div className="hwHead">
      <span className="sysDot" style={{ background: systemColour(label) }} aria-hidden />
      {renaming ? (
        <Approve ask={() => (to.trim() && to.trim() !== name ? { op: "rename", name: to.trim() } : null)} action="Rename" onCancel={() => setRenaming(false)} onDone={() => setRenaming(false)} disabled={!to.trim() || to.trim() === name} autoFocus={false}>
          <label className="sr" htmlFor="dvSysName">
            The system's name
          </label>
          <input id="dvSysName" value={to} onChange={(e) => setTo(e.target.value)} maxLength={64} autoFocus />
        </Approve>
      ) : (
        <>
          <h3>{name}</h3>
          <button className="linkish" onClick={() => (setTo(name), setRenaming(true))}>
            Rename
          </button>
          <span className="hwM">{location.host}</span>
        </>
      )}
    </div>
  );
}

const IDLE = [
  ["5", "5 min"],
  ["15", "15 min"],
  ["30", "30 min"],
  ["60", "an hour"],
  ["240", "4 hours"],
  ["0", "never"],
] as const;

/** The lock: Lock now; when it locks by itself (lock.idle, lock.close); and turning on lock.enforce, each a system change. */
function LockSection() {
  const view = app.useHostless((s) => s.view);
  const lock = app.useHostless((s) => s.lock);
  const [editing, setEditing] = useState<null | "enforce" | "idle" | "close">(null);
  const idle = settingText(view?.settings?.["lock.idle"]) || "30";
  const [idleTo, setIdleTo] = useState(idle);
  const keepOnClose = settingText(view?.settings?.["lock.close"]) === "0";
  if (!view) return null;
  const idleWords = IDLE.find(([v]) => v === idle)?.[1] ?? `${idle} min`;
  return (
    <div className="dvLock">
      <div className="dvLine">
        <span>
          {lock.state === "fresh" ? "Unlocked: made or joined here." : lock.state === "none" ? "Not locked." : `Unlocked${lock.until ? ` until ${when(lock.until)}` : ""}.`} It locks after {idle === "0" ? "no idle time" : idleWords + " idle"}
          {keepOnClose ? "" : ", and when the browser closes"}.
        </span>
        <button className="linkish" onClick={() => setEditing(editing === "idle" ? null : "idle")}>
          Change
        </button>
        <span className="grow" />
        {lock.state !== "none" && (
          <button className="hwQuiet" onClick={() => void app.lockNow()} title="Lock this system on this device now">
            Lock
          </button>
        )}
      </div>
      {editing === "idle" && (
        <Approve ask={() => (idleTo !== idle ? { op: "set", subject: "lock.idle", value: textValue(idleTo) } : null)} action="Set it" onCancel={() => setEditing(null)} onDone={() => setEditing(null)} disabled={idleTo === idle} autoFocus={false}>
          <label className="small">
            Lock after{" "}
            <select value={idleTo} onChange={(e) => setIdleTo(e.target.value)}>
              {IDLE.map(([v, w]) => (
                <option key={v} value={v}>
                  {w}
                </option>
              ))}
            </select>{" "}
            idle, on every device of the system
          </label>
          <button type="button" className="linkish small" onClick={() => setEditing("close")}>
            {keepOnClose ? "Lock when the browser closes too…" : "Stay unlocked when the browser closes…"}
          </button>
        </Approve>
      )}
      {editing === "close" && (
        <Approve ask={{ op: "set", subject: "lock.close", value: textValue(keepOnClose ? "1" : "0") }} action={keepOnClose ? "Lock on close" : "Stay unlocked"} onCancel={() => setEditing(null)} onDone={() => setEditing(null)} autoFocus={false}>
          <p className="small">{keepOnClose ? "Each device locks when its browser closes, as well as when idle." : "Each device stays unlocked across closing its browser, until it is idle or the unlock expires (12 hours at most)."}</p>
        </Approve>
      )}
      {!view.lock.enforced && lock.state !== "none" && (
        <div className="dvLine warn">
          <span>The hosts still answer this system's devices while they are locked: a stolen browser could reach them.</span>
          {editing !== "enforce" && (
            <button className="linkish warn" onClick={() => setEditing("enforce")}>
              Enforce the lock
            </button>
          )}
        </div>
      )}
      {editing === "enforce" && (
        <Approve ask={{ op: "set", subject: "lock.enforce", value: textValue("1") }} action="Enforce the lock" onCancel={() => setEditing(null)} onDone={() => setEditing(null)} autoFocus={false}>
          <p className="small">From now on every host of {app.get().sys?.name} serves a device nothing but the unlock until it unlocks with its passkey or the authenticator's code. Devices with a desk older than this one stop working until they are updated.</p>
        </Approve>
      )}
    </div>
  );
}

function MemberRow({ m, added, devices, done }: { m: MemberView; added?: { at: number; by: string }; devices: number; done: () => void }) {
  const [act, setAct] = useState<null | "rename" | "revoke">(null);
  const [to, setTo] = useState(m.name);
  const host = app.useHostless((s) => (m.kind === "host" ? s.hosts.find((h) => b64(h.ref.key) === m.key) : undefined));
  const lastSeen = m.kind === "host" && host?.state === "open" ? "connected" : m.you ? "this device" : ago(m.last_seen);
  return (
    <li className="dvMember">
      <div className="hwR">
        <span className={"dot " + (m.kind === "host" ? (host?.state === "open" ? "up" : "disconnected") : m.you ? "up" : "none")} aria-hidden />
        <span className="hwT">
          {m.name}
          {m.you && <span className="hwFaint"> · this device</span>}
          <span className="hwFaint">
            {" "}
            · {m.kind}
            {added ? ` · added ${when(added.at)}${added.by === "made the system" ? " (made the system)" : ` by ${added.by}`}` : ""}
          </span>
        </span>
        <span className="hwM">{m.you ? "" : lastSeen}</span>
        <span className="dvActs">
          <button className="linkish" onClick={() => (setTo(m.name), setAct(act === "rename" ? null : "rename"))}>
            Rename
          </button>
          <button className="linkish" onClick={() => setAct(act === "revoke" ? null : "revoke")} disabled={m.kind === "device" && devices <= 1} title={m.kind === "device" && devices <= 1 ? "A system keeps at least one device" : undefined}>
            {m.you ? "Leave" : "Revoke"}
          </button>
        </span>
      </div>
      {act === "rename" && (
        <Approve ask={() => (to.trim() && to.trim() !== m.name ? { op: "rename", key: m.key, name: to.trim() } : null)} action="Rename" onCancel={() => setAct(null)} onDone={() => (setAct(null), done())} disabled={!to.trim() || to.trim() === m.name} autoFocus={false}>
          <label className="sr" htmlFor={"dvName" + m.id}>
            {m.kind}'s new name
          </label>
          <input id={"dvName" + m.id} value={to} onChange={(e) => setTo(e.target.value)} maxLength={64} autoFocus />
        </Approve>
      )}
      {act === "revoke" && (
        <Approve
          ask={{ op: "remove", key: m.key }}
          action={m.you ? "Leave" : "Revoke"}
          danger
          avoid={host?.ref.mailbox}
          onCancel={() => setAct(null)}
          onDone={async () => {
            setAct(null);
            if (m.you) return app.leaveSystem();
            await app.afterRevoke({ kind: m.kind, key: m.key, dh: m.dh, name: m.name });
            void store.refreshHosts().catch(() => {});
            done();
          }}
        >
          <p className="small">
            {m.you
              ? "This browser leaves the system: its hosts refuse it from now on, and it forgets the system and its keys here."
              : m.kind === "host"
                ? `${m.name} leaves the system: its tunnels close now and it is refused if it comes back. It works while ${m.name} is down.`
                : `${m.name} reaches none of the system's hosts from now on; its sessions close.`}{" "}
            A removal needs no majority: any host on can approve it, and it wins when cut-off hosts meet again.
          </p>
        </Approve>
      )}
    </li>
  );
}

/** This device's passkey: add one (WebAuthn here, checked by a host, set by a change approved with the code), or remove it. */
function PasskeyRow({ you, done }: { you?: MemberView; done: () => void }) {
  const sysName = app.useHostless((s) => s.sys?.name ?? "");
  const [made, setMade] = useState<{ subject: string; value: string; id: string } | null>(null);
  const [removing, setRemoving] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  if (!you) return null;
  const subject = "passkey." + you.id;
  if (!passkeysHere()) return <p className="hwNote">This browser cannot make passkeys: approve with the authenticator's code.</p>;
  if (made)
    return (
      <Approve
        ask={{ op: "set", subject: made.subject, value: made.value }}
        action="Keep the passkey"
        onCancel={() => setMade(null)}
        onDone={async () => {
          await app.keepPasskey(made.id);
          setMade(null);
          done();
        }}
      >
        <p className="small">The passkey is made. Approve keeping it with the authenticator's code: from then on it unlocks {sysName} here and approves its changes.</p>
      </Approve>
    );
  if (removing)
    return (
      <Approve
        ask={{ op: "set", subject, value: "" }}
        action="Remove the passkey"
        danger
        onCancel={() => setRemoving(false)}
        onDone={async () => {
          await app.keepPasskey(undefined);
          setRemoving(false);
          done();
        }}
      >
        <p className="small">This device then unlocks and approves with the authenticator's code only. Remove it from the authenticator too.</p>
      </Approve>
    );
  return (
    <div className="dvLine">
      <span className="small">{you.passkey ? `This device has a passkey for ${sysName}.` : `No passkey on this device for ${sysName}: it unlocks and approves with the authenticator's code.`}</span>
      <span className="grow" />
      {you.passkey ? (
        <button className="linkish" onClick={() => setRemoving(true)}>
          Remove the passkey
        </button>
      ) : (
        <button
          className="linkish"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            setErr(null);
            try {
              const k = await app.deviceKeys();
              setMade(await app.newPasskey((c, rps) => makePasskey(c, rps, { key: k.sign.pub, name: you.name }, sysName)));
            } catch (e) {
              setErr(passkeyWords(e));
            } finally {
              setBusy(false);
            }
          }}
        >
          {busy ? "Making…" : "Add a passkey"}
        </button>
      )}
      {err && <p className="err small">{err}</p>}
    </div>
  );
}

function History({ log, again }: { log: LogCopy | null; again: () => void }) {
  const [items, setItems] = useState<HistoryItem[] | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [redo, setRedo] = useState<string | null>(null);
  const view = app.useHostless((s) => s.view);
  useEffect(() => {
    let live = true;
    app.fetchHistory().then(
      (h) => live && setItems(h),
      (e) => live && setErr(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
    };
  }, [view]);
  const byHash = useMemo(() => new Map((items ?? []).map((i) => [i.hash, i])), [items]);
  const [changes, setChanges] = useState<Map<string, Change>>(new Map());
  useEffect(() => {
    let live = true;
    void (async () => {
      const m = new Map<string, Change>();
      for (const e of log?.entries ?? []) m.set(b64(await changeHash(e)), e);
      if (live) setChanges(m);
    })();
    return () => {
      live = false;
    };
  }, [log]);
  if (err) return <p className="hostErr small">{err}</p>;
  if (!items) return <p className="hwNone">Asking a host…</p>;
  return (
    <ul className="hwList dvHistory">
      {[...items].reverse().map((i) => {
        const winner = i.fate.by ? byHash.get(i.fate.by) : undefined;
        const ask = i.fate.status === "superseded" ? askOf(changes.get(i.hash)) : null;
        return (
          <li key={i.hash} className={"dvH " + i.fate.status}>
            <div className="dvHLine">
              <span className="hwT">{i.summary}</span>
              <span className="hwFaint">
                {i.by_name || "a device"} · {approvedHow(i)} · {when(i.at)}
              </span>
            </div>
            {i.fate.status !== "applied" && (
              <div className="dvHFate small">
                {i.fate.status === "superseded" ? <>superseded by {winner ? `“${winner.summary}”` : "another change"}{i.fate.reason ? ` (${i.fate.reason})` : ""}</> : i.fate.status === "void" ? <>never took effect{i.fate.reason ? `: ${i.fate.reason}` : ""}</> : <>waiting for an entry it follows</>}
                {i.fate.status === "superseded" && (ask ? (
                  <button className="linkish" onClick={() => setRedo(redo === i.hash ? null : i.hash)}>
                    Apply again
                  </button>
                ) : (
                  <span className="hwFaint"> · compacted: only its summary is kept</span>
                ))}
              </div>
            )}
            {redo === i.hash && ask && (
              <Approve ask={ask} action="Apply it again" onCancel={() => setRedo(null)} onDone={() => (setRedo(null), again())} autoFocus={false}>
                <p className="small">A new change, “{i.summary}”, with its own approval.</p>
              </Approve>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/**
 * "Prove isolation": plant a canary at a host of this system; take it to
 * another system (switch, carrying nothing: the person copies it) and
 * look for it there: in every host of that system, and in that origin's
 * own storage. Here too, this origin's storage is searched for every
 * other system's address it knows outside the switcher's list.
 */
function ProveIsolation() {
  const [planted, setPlanted] = useState<{ canary: string; host: string } | null>(null);
  const [check, setCheck] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ lines: string[]; clean: boolean } | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    setErr(null);
    try {
      await f();
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const canaries = check.split(/[\s,]+/).filter(Boolean);
  const bad = canaries.find((c) => !CANARY.test(c));
  return (
    <div className="dvProve">
      <p className="hwNote">Plant a canary in this system, open another system (the switcher), and check for it there: its hosts and its storage in this browser must not have it.</p>
      <div className="dvLine">
        {planted ? (
          <span className="small">
            Planted at {planted.host}: <code className="mono">{planted.canary}</code>
          </span>
        ) : (
          <span className="small hwFaint">No canary planted from here yet.</span>
        )}
        <span className="grow" />
        {planted && (
          <button className="linkish" onClick={() => void navigator.clipboard?.writeText(planted.canary)}>
            Copy
          </button>
        )}
        <button className="linkish" disabled={busy} onClick={() => run(async () => setPlanted(await app.plantCanary()))}>
          Plant a canary
        </button>
      </div>
      <form
        className="dvLine"
        onSubmit={(e) => {
          e.preventDefault();
          if (!canaries.length || bad) return;
          void run(async () => {
            const hosts = await app.lookForCanaries(canaries);
            const others = known().map((k) => labelOf(k.url));
            const here = await scanOrigin([...canaries, ...others], [{ where: `localStorage[${KNOWN_KEY}]`, needles: others }]);
            const lines: string[] = [];
            for (const h of hosts) lines.push(h.error ? `${h.host}: did not answer (${h.error})` : h.found.length ? `${h.host}: FOUND ${h.found.map((f) => `${f.canary} in ${f.where}`).join(", ")}` : `${h.host}: not found (${h.files ?? 0} files and its log searched)`);
            lines.push(here.length ? `This browser, at this address: FOUND ${here.map((f) => `${f.needle.slice(0, 18)}… in ${f.where}`).join(", ")}` : `This browser, at this address: not found (every storage place searched${others.length ? `, and no other system's address outside the switcher's list` : ""})`);
            setResult({ lines, clean: !here.length && hosts.every((h) => !h.found.length && !h.error) });
          });
        }}
      >
        <label className="sr" htmlFor="dvCanary">
          Canaries from another system
        </label>
        <input id="dvCanary" className="mono grow" placeholder="a canary from another system: dun-canary-…" value={check} onChange={(e) => setCheck(e.target.value)} spellCheck={false} autoCapitalize="none" />
        <button type="submit" className="primary" disabled={busy || !canaries.length || !!bad}>
          {busy ? "Looking…" : "Look for it"}
        </button>
      </form>
      {bad && <p className="hostErr small">A canary is dun-canary- and 32 hex, as Plant gives it.</p>}
      {err && <p className="hostErr small">{err}</p>}
      {result && (
        <div className={"dvResult small " + (result.clean ? "ok" : "bad")} role="status">
          <b>{result.clean ? "Isolated: nothing of it is here." : "Not isolated: see below."}</b>
          {result.lines.map((l) => (
            <div key={l}>{l}</div>
          ))}
        </div>
      )}
    </div>
  );
}
