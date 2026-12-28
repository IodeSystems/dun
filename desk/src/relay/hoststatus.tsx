// A host's status where it is shown, and its fixes (docs/relay.md "When a
// host is down"): the side bar's row and the Hosts window say why a host
// is down in a few words with its likeliest fix; its details say what
// happened, when it was last seen, each fix (the exact lines to run, with
// Copy), and Remove. The same for the hostless app's hosts (the system's
// list) and a gateway's (hosts.json). Buttons: Cancel on the left, the
// action on the right (Carl's rule).

import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import * as store from "../store";
import * as app from "./app";
import { b64, fromB64, equal } from "./bytes";
import { membersOf, type Member } from "./flows";
import { Approve } from "./Approve";
import { kindWords } from "./pathplan";
import { hostStatus, lastSeenWords, type CommandLine, type Fix, type HostStatus } from "./status";

// ---- what is known of a host, as a status

function useNow(every = 30000): number {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(t);
  }, [every]);
  return now;
}

/** A host's status by its desk name (/h/<name>/): the hostless app's view of it, else the gateway's /hosts row. */
export function useHostStatus(name: string): HostStatus | null {
  const hostless = app.useHostless((s) => s.on === true);
  const view = app.useHostless((s) => s.hosts.find((h) => h.label === name));
  const adm = app.useHostless((s) => s.admission);
  const admissionError = app.useHostless((s) => s.admissionError);
  const inviteOnly = app.useHostless((s) => s.invite);
  const seen = app.useHostless((s) => (view ? s.seen[view.ref.mailbox] : undefined));
  const relayStarted = app.useHostless((s) => s.relayStarted);
  const info = store.useStore((s) => s.hosts.find((h) => h.name === name));
  const now = useNow();
  if (hostless) {
    if (!view) return null;
    return hostStatus({
      mode: "hostless",
      now,
      name,
      admission: adm,
      admissionError,
      inviteOnly,
      tunnel: { state: view.state, why: view.why, cause: view.cause, wasOpen: view.wasOpen, slowMs: view.slowMs },
      direct: view.direct,
      seen,
      relayStarted,
      lastReached: view.lastReached,
      os: view.os,
      version: view.version || info?.version,
      old: view.old,
    });
  }
  if (!info || info.self) return null;
  return hostStatus({ mode: "gateway", now, name, reachable: info.reachable, error: info.error, os: info.os || store.hostOS(name), version: info.version });
}

// ---- the host's details (a dialog over the desk, in both modes)

type Detail = null | { host: string; step: "info" | "remove" | "unlist" } | { device: string; name: string; step: "remove" };

let detail: Detail = null;
const subs = new Set<() => void>();
function setDetail(d: Detail) {
  detail = d;
  for (const f of subs) f();
}
const useDetail = () =>
  useSyncExternalStore(
    (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    () => detail,
    () => detail,
  );

/** Opens a host's details (step: straight to Remove). */
export function openHost(host: string, step: "info" | "remove" | "unlist" = "info") {
  setDetail({ host, step });
}

/** Opens Remove for a device of the system (key: its Ed25519 key, base64). */
export function openRemoveDevice(device: string, name: string) {
  setDetail({ device, name, step: "remove" });
}

export const closeHost = () => setDetail(null);

/** What a fix's button says. */
export function fixLabel(f: Fix): string {
  switch (f.kind) {
    case "redeem":
      return "Redeem an invite";
    case "repair":
      return "Pair it again";
    case "restart":
      return "How to restart it";
    case "update":
      return "How to update it";
    case "retry":
    case "sync":
      return "Try again";
    case "remove":
      return "Remove host…";
    case "unlist":
      return "Remove from hosts.json…";
    case "token":
      return "Fix its token";
  }
}

/** Runs a fix that is an action (the lines are shown, not run). */
async function runFix(f: Fix, host: string) {
  const view = app.hostByLabel(host);
  switch (f.kind) {
    case "redeem":
      closeHost();
      return app.openDialog({ kind: "system", redeem: true });
    case "repair":
      closeHost();
      return app.openDialog({ kind: "addHost", replaces: host });
    case "retry":
    case "sync":
      if (app.active()) await app.retryHost(f.kind === "sync" ? undefined : view?.ref.mailbox);
      return store.refreshHosts(true);
    case "remove":
      return setDetail({ host, step: "remove" });
    case "unlist":
      return setDetail({ host, step: "unlist" });
    default:
      return openHost(host);
  }
}

/** One line to run, with Copy. */
export function CommandBlock({ c }: { c: CommandLine }) {
  const [done, setDone] = useState(false);
  return (
    <div className="hsCmd">
      <span className="muted small">{c.label}</span>
      <div className="hsCmdRow">
        <pre className="sysLine mono" aria-label={c.label}>
          {c.line}
        </pre>
        <button
          className="tbtn"
          onClick={() =>
            void navigator.clipboard?.writeText(c.line).then(
              () => {
                setDone(true);
                setTimeout(() => setDone(false), 1500);
              },
              () => store.toast("Copy failed: select the line and copy it"),
            )
          }
          title="Copy the line"
          aria-label={"Copy: " + c.line}
        >
          {done ? "Copied" : "Copy"}
        </button>
      </div>
    </div>
  );
}

/** A down host's few words and its likeliest fix, on its row (the side bar, the Hosts window). */
export function HostStatusNote({ name, className = "navHostErr", onOpen }: { name: string; className?: string; onOpen?: (f: () => void) => () => void }) {
  const s = useHostStatus(name);
  const [busy, setBusy] = useState(false);
  if (!s || (!s.down && !s.note && s.cause !== "connecting")) return null;
  const wrap = onOpen ?? ((f: () => void) => f);
  const first = s.fixes[0];
  const act = (f: Fix) =>
    wrap(() => {
      setBusy(true);
      void runFix(f, name)
        .catch((e) => store.toast(`${name}: ${(e as Error).message}`))
        .finally(() => setBusy(false));
    });
  return (
    <p className={className + (s.down ? "" : " hsSoft")} role="status" aria-label={`${name}: ${s.label}`}>
      <span title={s.detail}>{s.down || s.cause === "connecting" ? s.label : s.note}</span>
      {first && (s.down || first.kind === "redeem") && (
        <>
          {" — "}
          <button className="hsLink" disabled={busy} onClick={first.kind === "restart" || first.kind === "update" ? wrap(() => openHost(name)) : act(first)}>
            {fixLabel(first)}
          </button>
        </>
      )}{" "}
      <button className="hsLink hsMore" onClick={wrap(() => openHost(name))} aria-label={`Details of ${name}`}>
        Details…
      </button>
    </p>
  );
}

/**
 * A down host's fixes as the side bar's host row shows them on hover or
 * focus (always in the phone's drawer), in place of its status: its
 * likeliest fix ("How to restart it") and Details…; what happened is the
 * row's tooltip (hostDownTip). Its row says only "offline".
 */
export function HostFixes({ name, onOpen }: { name: string; onOpen?: (f: () => void) => () => void }) {
  const s = useHostStatus(name);
  const [busy, setBusy] = useState(false);
  const wrap = onOpen ?? ((f: () => void) => f);
  const first = s?.fixes[0];
  return (
    <>
      {first && (
        <button
          className="hsLink"
          disabled={busy}
          onClick={
            first.kind === "restart" || first.kind === "update"
              ? wrap(() => openHost(name))
              : wrap(() => {
                  setBusy(true);
                  void runFix(first, name)
                    .catch((e) => store.toast(`${name}: ${(e as Error).message}`))
                    .finally(() => setBusy(false));
                })
          }
        >
          {fixLabel(first)}
        </button>
      )}
      <button className="hsLink hsMore" onClick={wrap(() => openHost(name))} aria-label={`Details of ${name}`}>
        Details…
      </button>
    </>
  );
}

/** A down host's tooltip: why, in its words, and what happened. */
export function hostDownTip(name: string, s: HostStatus | null, error?: string): string {
  const why = s ? [s.label, s.detail].filter(Boolean).join(". ") : error ? `Unreachable: ${error}` : "Unreachable";
  return `${name}: offline. ${why}`;
}

/** The host's details, Remove, and the device Remove (mounted once, in App). */
export function HostDetailDialog() {
  const d = useDetail();
  if (!d) return null;
  return (
    <div className="scrim" onMouseDown={closeHost}>
      <div className="sysDialog hsDialog" role="dialog" aria-label={"host" in d ? `Host ${d.host}` : `Device ${d.name}`} onMouseDown={(e) => e.stopPropagation()}>
        {"device" in d ? <RemoveMember kind="device" name={d.name} keyB64={d.device} /> : d.step === "remove" ? <RemoveMember kind="host" name={d.host} /> : d.step === "unlist" ? <Unlist host={d.host} /> : <HostInfoView host={d.host} />}
      </div>
    </div>
  );
}

function HostInfoView({ host }: { host: string }) {
  const s = useHostStatus(host);
  const view = app.useHostless((x) => x.hosts.find((h) => h.label === host));
  const seen = app.useHostless((x) => (view ? x.seen[view.ref.mailbox] : undefined));
  const relayStarted = app.useHostless((x) => x.relayStarted);
  const info = store.useStore((x) => x.hosts.find((h) => h.name === host));
  const now = useNow(5000);
  const [busy, setBusy] = useState("");
  if (!s)
    return (
      <>
        <h2>{host}</h2>
        <p className="muted">This host is no longer in the list.</p>
        <div className="sysButtons">
          <button className="primary" onClick={closeHost}>
            Close
          </button>
        </div>
      </>
    );
  const seenWords = view ? lastSeenWords({ seen, lastReached: view.lastReached, relayStarted, now }) : "";
  const actions = s.fixes.filter((f) => f.kind !== "restart" && f.kind !== "update" && f.kind !== "token" && f.kind !== "remove" && f.kind !== "unlist");
  const lines = s.fixes.flatMap((f) => (f.kind === "restart" || f.kind === "update" ? f.lines : []));
  const canRemove = app.active() ? !!view : !!info && !info.self;
  return (
    <>
      <h2>
        <span className={"dot " + (s.down ? "disconnected" : s.cause === "ok" ? "up" : "idle")} /> {host}
      </h2>
      <p className={s.down ? "err" : ""} role="status">
        <strong>{s.label}</strong>
      </p>
      <p className="small">{s.detail}</p>
      {s.note && <p className="small muted">{s.note}</p>}
      <dl className="hsFacts small">
        {seenWords && (
          <>
            <dt>Seen</dt>
            <dd>{s.cause === "ok" ? "connected now" : seenWords}</dd>
          </>
        )}
        {(view?.version || info?.version) && (
          <>
            <dt>dun-acp</dt>
            <dd className="mono">{view?.version || info?.version}</dd>
          </>
        )}
        {(view?.os || info?.os || store.hostOS(host)) && (
          <>
            <dt>OS</dt>
            <dd>{view?.os || info?.os || store.hostOS(host)}</dd>
          </>
        )}
        {view && (
          <>
            <dt>Mailbox</dt>
            <dd className="mono sysRelayID">{view.ref.mailbox}</dd>
            <dt>Path</dt>
            <dd>
              {view.state === "open" ? (view.path === "direct" ? "local, on this machine (loopback)" : view.path === "webrtc" ? `direct over WebRTC${view.rtc.kind ? " (" + kindWords(view.rtc.kind) + ")" : ""}` : "through the relay") : "none"}
              {view.direct.state === "failed" || view.direct.state === "blocked" ? `; loopback ${view.direct.state}${view.direct.why ? ": " + view.direct.why : ""}` : ""}
              {view.path !== "webrtc" && view.rtc.state === "failed" ? `; WebRTC failed${view.rtc.why ? ": " + view.rtc.why : ""}` : ""}
            </dd>
          </>
        )}
        {info?.url && (
          <>
            <dt>Gateway</dt>
            <dd className="mono">{info.url}</dd>
          </>
        )}
      </dl>
      {lines.length > 0 && (
        <div className="hsLines">
          <p className="small">On {host} (a shell on that machine):</p>
          {lines.map((c) => (
            <CommandBlock key={c.line} c={c} />
          ))}
        </div>
      )}
      {s.fixes.some((f) => f.kind === "token") && (
        <div className="hsLines">
          <p className="small">On {host}, print its gateway's token; on this gateway's machine, put it in the file hosts.json's token_file names (dun-acp hosts shows the file):</p>
          <CommandBlock c={{ label: `On ${host}`, line: "dun-acp token" }} />
          <CommandBlock c={{ label: "Here", line: "dun-acp hosts" }} />
        </div>
      )}
      <div className="sysButtons">
        {canRemove ? (
          <button onClick={() => setDetail({ host, step: app.active() ? "remove" : "unlist" })}>
            {app.active() ? "Remove host…" : "Remove from hosts.json…"}
          </button>
        ) : (
          <span />
        )}
        {actions.map((f) => (
          <button
            key={f.kind}
            disabled={!!busy}
            onClick={() => {
              setBusy(f.kind);
              void runFix(f, host)
                .catch((e) => store.toast(`${host}: ${(e as Error).message}`))
                .finally(() => setBusy(""));
            }}
          >
            {busy === f.kind ? "…" : fixLabel(f)}
          </button>
        ))}
        <button className="primary" onClick={closeHost}>
          Done
        </button>
      </div>
    </>
  );
}

/** The system's members as its hosts last said (null: no system). */
export function useMembers(): Member[] | null {
  const sys = app.useHostless((s) => s.sys);
  return useMemo(() => (sys ? membersOf(sys) : null), [sys]);
}

/**
 * Remove (revoke) a host or a device: a teardown, approved like every
 * change (a passkey or the code) but needing no majority (docs/relay.md
 * "Every change is approved"); removal wins when the sides of a split
 * meet. Cancel on the left, Remove on the right.
 */
function RemoveMember({ kind, name, keyB64 }: { kind: "host" | "device"; name: string; keyB64?: string }) {
  const sys = app.useHostless((s) => s.sys);
  const view = app.useHostless((s) => (kind === "host" ? s.hosts.find((h) => h.label === name) : undefined));
  const inviteOnly = app.useHostless((s) => s.admission?.invite ?? s.invite);
  const hosts = app.useHostless((s) => s.hosts);
  const members = useMembers();
  const [me, setMe] = useState<Uint8Array | null>(null);
  const [done, setDone] = useState<string | null>(null);
  useEffect(() => {
    void app.deviceKeys().then((k) => setMe(k.sign.pub));
  }, []);
  const target = members?.find((m) => (kind === "host" ? view && equal(m.key, view.ref.key) : keyB64 && equal(m.key, fromB64(keyB64))));
  const self = kind === "device" && !!target && !!me && equal(target.key, me);
  const devices = members?.filter((m) => m.kind === "device").length ?? 0;
  const othersOn = hosts.filter((h) => h.state === "open" && (!view || h.ref.mailbox !== view.ref.mailbox)).length;
  const back = () => (kind === "host" ? openHost(name) : closeHost());
  if (done)
    return (
      <>
        <h2>{`${name} removed`}</h2>
        <p role="status">{done}</p>
        <div className="sysButtons">
          <button className="primary" onClick={closeHost} autoFocus>
            Done
          </button>
        </div>
      </>
    );
  const rec = target && { kind: target.kind, key: b64(target.key), dh: b64(target.dh), name: target.name };
  return (
    <>
      <h2>{self ? `Leave ${sys?.name}?` : `Remove ${kind} ${name}?`}</h2>
      {!target && members && <p className="err">{name} is not in the system any more.</p>}
      {self ? (
        <p className="small sysNote" role="note">
          This browser leaves <strong>{sys?.name}</strong>: the system's hosts refuse it from now on, and it forgets the system and its keys here. To come back, join with a code from another device.
        </p>
      ) : kind === "host" ? (
        <p className="small">
          {name} leaves <strong>{sys?.name}</strong>: its tunnels close now, every host and device of the system stops using it{inviteOnly ? ", and the relay drops its mailbox and refuses it" : ""}. It works even while {name} is down: if it comes back it is refused. To use it again, pair it again.
        </p>
      ) : (
        <p className="small">
          The device {name} leaves <strong>{sys?.name}</strong>: its sessions on every host close now, and it reaches none of them after.
        </p>
      )}
      {self && devices <= 1 && <p className="err">This is the system's only device: a system keeps at least one. Add another device first, or forget the system in this browser (the System dialog).</p>}
      {kind === "host" && othersOn === 0 && view?.state !== "open" && <p className="err">No other host of the system is on to approve it: bring one back first{hosts.length <= 1 ? ` (${name} is the only host: restart it, then remove it, or add another host)` : ""}.</p>}
      <Approve
        ask={rec ? { op: "remove", key: rec.key } : () => null}
        action={self ? "Leave" : "Remove"}
        danger
        avoid={view?.ref.mailbox}
        disabled={!rec || (self && devices <= 1)}
        onCancel={back}
        onDone={async (r) => {
          if (!rec) return;
          if (self) {
            await app.leaveSystem();
            closeHost();
            return;
          }
          const a = await app.afterRevoke(rec);
          const by = app.get().hosts.find((h) => h.ref.mailbox === r.at)?.label ?? "a host";
          setDone(
            `${by} approved it; the system's other hosts take it from there.` +
              (a.relay === "dropped" ? " The relay dropped it: it refuses it from now on." : a.relay === "open" ? (kind === "host" ? " This relay keeps no systems: the app gives the host its removal when it is next on." : "") : a.relay ? ` The relay was not told (${a.relay.replace(/^failed: /, "")}); the hosts refuse it regardless.` : ""),
          );
          void store.refreshHosts().catch(() => {});
        }}
      />
    </>
  );
}

/** Gateway mode: remove a host from the gateway's hosts.json. */
function Unlist({ host }: { host: string }) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  return (
    <>
      <h2>Remove {host} from hosts.json?</h2>
      <p className="small">This gateway stops relaying to {host} and the desk stops showing it; the file's other hosts stay as they are. Nothing changes on {host} itself. To add it back, put it in hosts.json again.</p>
      {err && (
        <p className="err" role="alert">
          {err}
        </p>
      )}
      <div className="sysButtons">
        <button onClick={() => openHost(host)} disabled={busy}>
          Cancel
        </button>
        <button
          className="primary danger"
          disabled={busy}
          onClick={() => {
            setBusy(true);
            setErr(null);
            store
              .unlistHost(host)
              .then(closeHost, (e) => setErr((e as Error).message))
              .finally(() => setBusy(false));
          }}
        >
          {busy ? "Removing…" : "Remove"}
        </button>
      </div>
    </>
  );
}
