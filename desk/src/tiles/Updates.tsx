// A host's Updates, in the hosts window (docs/relay.md "Updating"): dun-acp
// itself, and each dun on the host with where it came from, where it stands
// against the newest signed release, and what may be done: the managed dun
// and a release dun are updated from here (the latter by its own dun
// update, or, from before dun update, by dun-acp installing the release
// over it), a go install or source build is told how. And the side bar's
// badge for a host with an update.

import { useCallback, useEffect, useRef, useState } from "react";
import type { HostInfo } from "../hosts";
import * as store from "../store";
import { actionLabel, hasUpdate, originWords, runWords, selfWords, stateWords, updatesCall, type InstallUpdate, type UpdatesAnswer } from "../updates";
import "./updates.css";

function since(iso?: string): string {
  if (!iso) return "";
  const s = Math.max(0, (Date.now() - Date.parse(iso)) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} days ago`;
}

const SLOW_MS = 60_000;
const FAST_MS = 1_500;

export function UpdatesSection({ h }: { h: HostInfo }) {
  const [ans, setAns] = useState<UpdatesAnswer | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const seen = useRef<number | undefined>(undefined);
  const call = useCallback(
    async (action?: string, body?: unknown) => {
      try {
        const a = await updatesCall(h.name, action, body);
        setAns(a);
        setErr("");
        // The badge (from /hosts) follows what this window sees.
        if (seen.current !== undefined && seen.current !== a.available) void store.refreshHosts().catch(() => {});
        seen.current = a.available;
        return a;
      } catch (e) {
        if (action) store.toast(`Updates on ${h.name}: ${(e as Error).message}`);
        else setErr((e as Error).message);
        return null;
      }
    },
    [h.name],
  );
  const running = !!ans?.installs.some((u) => u.run?.state === "running");
  useEffect(() => {
    void call();
    const t = setInterval(() => document.visibilityState === "visible" && void call(), running ? FAST_MS : SLOW_MS);
    return () => clearInterval(t);
    // Asked again when the host's own view moves: a new dun-acp (a
    // restart), a detection (an install changed), the badge's count.
  }, [call, running, h.version, h.detected, h.updates?.available]);
  const act = (action: string, body?: unknown) => {
    setBusy(true);
    void call(action, body).finally(() => setBusy(false));
  };
  if (!ans) return err ? <p className="hostErr small">Updates: {err}</p> : null;
  return (
    <section className="updates" aria-label={`Updates on ${h.name}`}>
      <div className="updHead">
        <strong>Updates</strong>
        <span className="muted small">
          {ans.release ? `newest release ${ans.release}` : "no release info"}
          {ans.checked ? ` · checked ${since(ans.checked)}` : ""}
        </span>
        <span className="grow" />
        <button className="tbtn" disabled={busy} onClick={() => act("check")} title="Look for a new signed release now">
          Check now
        </button>
      </div>
      {ans.error && <p className="hostErr small">{ans.release ? "The last check failed" : "No update info"}: {ans.error}</p>}
      <SelfRow ans={ans} busy={busy} act={act} />
      {ans.installs.map((u) => (
        <InstallRow key={u.id} u={u} busy={busy} act={act} />
      ))}
      {ans.installs.length > 0 && (
        <p className="muted small updNote">Updating a dun never stops a running session: it keeps the version it started on, and new sessions start on the new one.</p>
      )}
    </section>
  );
}

function SelfRow({ ans, busy, act }: { ans: UpdatesAnswer; busy: boolean; act: (a: string, b?: unknown) => void }) {
  const s = ans.self;
  const last = s.lastLog ? `${s.lastLogAt ? since(s.lastLogAt) + ": " : ""}${s.lastLog}` : "";
  return (
    <div className="updRow" aria-label="dun-acp">
      <div className="updMain">
        <span className={"updDot " + s.state} aria-hidden />
        <span className="updText">
          <strong>{selfWords(s)}</strong>
          <span className="muted small">{s.auto ? `Updates automatically${s.every ? ` (${s.every})` : ""}: the update timer installs a new release and restarts dun-acp.` : s.note}</span>
          {s.lastError && <span className="hostErr small">Last update: {s.lastError}</span>}
          {last && !s.lastError && <span className="muted small mono updLog">{last}</span>}
          {s.command && s.state === "available" && <CopyCommand cmd={s.command} />}
        </span>
        {s.canRun && s.state === "available" && (
          <button className="primary" disabled={busy} onClick={() => act("self")} title="Run dun-acp's update timer now: it installs the release and restarts dun-acp">
            Update now
          </button>
        )}
      </div>
    </div>
  );
}

function InstallRow({ u, busy, act }: { u: InstallUpdate; busy: boolean; act: (a: string, b?: unknown) => void }) {
  const label = actionLabel(u);
  const run = runWords(u.run);
  const running = u.run?.state === "running";
  return (
    <div className="updRow" aria-label={u.label}>
      <div className="updMain">
        <span className={"updDot " + u.state} aria-hidden />
        <span className="updText">
          <strong>{u.label}</strong>
          <span className="small">
            <span className="muted">{originWords(u.origin)} · </span>
            {stateWords(u.state, u.current, u.latest)}
          </span>
          {u.note && <span className="muted small">{u.note}</span>}
          {u.command && u.state === "available" && !label && <CopyCommand cmd={u.command} />}
          {u.autoEligible && (
            <label className="small updAuto">
              <input type="checkbox" checked={!!u.auto} disabled={busy} onChange={(e) => act("auto", { id: u.id, on: e.target.checked })} /> Update automatically
              <span className="muted"> (dun-acp's update timer runs its dun update when a new release is out)</span>
            </label>
          )}
          {run && <span className={"small" + (u.run?.state === "failed" ? " hostErr" : "")}>{run}</span>}
        </span>
        {label && (
          <button className="primary" disabled={busy || running} onClick={() => act("run", { id: u.id })} title={buttonTitle(u)}>
            {running ? "Updating…" : label}
          </button>
        )}
      </div>
    </div>
  );
}

function buttonTitle(u: InstallUpdate): string {
  if (u.action === "install") return "Install the newest release now (as the update timer does)";
  if (u.action === "release-install") return "Install the newest signed release over this dun (the old one is kept beside it as .prev)";
  return `Run ${u.command ?? "dun update"}`;
}

function CopyCommand({ cmd }: { cmd: string }) {
  const [done, setDone] = useState(false);
  return (
    <span className="updCmd">
      <code className="mono small">{cmd}</code>
      <button
        className="tbtn"
        onClick={() =>
          void navigator.clipboard?.writeText(cmd).then(
            () => {
              setDone(true);
              setTimeout(() => setDone(false), 1500);
            },
            () => store.toast("Copy failed: select the command and copy it"),
          )
        }
        title="Copy the command"
      >
        {done ? "Copied" : "Copy"}
      </button>
    </span>
  );
}

/** The side bar's mark on a host with an update; opens the hosts window. */
export function UpdateBadge({ h, onOpen }: { h: HostInfo; onOpen?: (f: () => void) => () => void }) {
  if (!hasUpdate(h.updates)) return null;
  const n = h.updates!.available;
  const open = () => store.openHosts("right");
  return (
    <button className="updBadge" onClick={onOpen ? onOpen(open) : open} aria-label={`${n} update${n === 1 ? "" : "s"} on ${h.name}`} title={`${n} update${n === 1 ? "" : "s"} available on ${h.name}: open Hosts`}>
      <span aria-hidden>●</span>
    </button>
  );
}
