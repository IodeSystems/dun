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
import { readFailed, readWorked } from "../readfail";
import { actionLabel, CHANNELS, channelAsk, channelBlocked, checkWords, freshResult, hasUpdate, newestWord, runWords, staleRun, stateWords, updatesCall, type InstallUpdate, type UpdatesAnswer } from "../updates";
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
/** How long after a press the window keeps asking often: a press may restart the gateway (dun-acp's own switch or update), and what it did is read from the new one. */
export const FOLLOW_MS = 2 * 60_000;

/** A host's /updates, kept fresh while shown: the answer and an action. A failed read is the host window's line (readfail.ts); a failed action a toast. */
export function useUpdates(h: HostInfo) {
  const [ans, setAns] = useState<UpdatesAnswer | null>(null);
  const [busy, setBusy] = useState(false);
  const [follow, setFollow] = useState(0);
  const seen = useRef<number | undefined>(undefined);
  const on = h.reachable && h.updates !== undefined;
  const call = useCallback(
    async (action?: string, body?: unknown) => {
      try {
        const a = await updatesCall(h.name, action, body);
        setAns(a);
        readWorked(h.name, "updates");
        // The badge (from /hosts) follows what this window sees.
        if (seen.current !== undefined && seen.current !== a.available) void store.refreshHosts().catch(() => {});
        seen.current = a.available;
        return a;
      } catch (e) {
        if (action) store.toast(`Updates on ${h.name}: ${(e as Error).message}`);
        else readFailed(h.name, "updates", e);
        return null;
      }
    },
    [h.name],
  );
  const running = !!ans?.installs.some((u) => u.run?.state === "running" && !staleRun(u.run));
  // A press is followed for FOLLOW_MS whatever its answer: it may restart
  // the gateway, whose answers then come from a new process.
  useEffect(() => {
    if (!follow) return;
    const t = setTimeout(() => setFollow(0), FOLLOW_MS);
    return () => clearTimeout(t);
  }, [follow]);
  const fast = running || follow > 0;
  useEffect(() => {
    if (!on) return;
    void call();
    const t = setInterval(() => document.visibilityState === "visible" && void call(), fast ? FAST_MS : SLOW_MS);
    return () => clearInterval(t);
    // Asked again when the host's own view moves: a new dun-acp (a
    // restart), a detection (an install changed), the badge's count.
  }, [on, call, fast, h.version, h.detected, h.updates?.available]);
  const act = (action: string, body?: unknown) => {
    setBusy(true);
    setFollow(Date.now());
    void call(action, body).finally(() => setBusy(false));
  };
  const refresh = () => void call();
  return { ans: on ? ans : null, busy, act, refresh };
}
export type Updates = ReturnType<typeof useUpdates>;

/**
 * dun-acp's own update, under the host's name: only when there is
 * something to say (an update to take, one running, its check, a
 * failure). A failed check offers Roll back, on the right.
 */
export function SelfLine({ u }: { u: Updates }) {
  const s = u.ans?.self;
  if (!s) return null;
  const fresh = s.lastLogAt && Date.now() - Date.parse(s.lastLogAt) < 10 * 60_000;
  const check = checkWords(s.check);
  const failed = s.check?.state === "failed";
  if (s.state !== "available" && !s.lastError && !fresh && !check) return null;
  return (
    <div className="hostLine small">
      {check && <span className={failed ? "hostErr" : "muted"}>{check}</span>}
      {failed && !s.canRollback && s.rollbackWhy && <span className="muted">Can't roll back from here: {s.rollbackWhy}</span>}
      {s.state === "available" && <span>dun-acp {s.latest} is out</span>}
      {s.lastError && <span className="hostErr">Last update failed: {s.lastError}</span>}
      {!s.lastError && fresh && s.state !== "available" && <span className="muted">{since(s.lastLogAt)}: {s.lastLog}</span>}
      {s.command && s.state === "available" && !s.canRun && <CopyCommand cmd={s.command} />}
      {s.canRun && s.state === "available" && (
        <button className="primary" disabled={u.busy} onClick={() => u.act("self")} title={`${s.auto ? `Updates automatically${s.every ? ` (${s.every})` : ""}. ` : ""}Now: run dun-acp's update timer, which installs the release and restarts dun-acp`}>
          Update dun-acp
        </button>
      )}
      {failed && s.canRollback && (
        <button className="primary" disabled={u.busy} onClick={() => u.act("rollback")} title="Put back the previous dun-acp (dun-acp.prev) and restart it">
          Roll back
        </button>
      )}
    </div>
  );
}

/** An agent's update, on its row: only an update to take, one running, one that failed, or what a run just found. */
export function InstallLine({ x, u }: { x: InstallUpdate; u: Updates }) {
  const label = actionLabel(x);
  // A run that says running for longer than any lasts was lost by its
  // gateway (a restart): no answer, and a way to ask again.
  const lost = staleRun(x.run);
  const run = lost ? "No answer from the host about this update." : runWords(x.run);
  const running = x.run?.state === "running" && !lost;
  const failed = x.run?.state === "failed" || lost;
  const ended = freshResult(x.run);
  if (x.state !== "available" && !running && !failed && !ended) return null;
  // A press that just found nothing newer is not offered again until the next check says otherwise.
  const offer = x.state === "available" && !(ended && x.run?.state === "current");
  return (
    <span className="agUpd small">
      {running ? <span className="muted">{run}</span> : failed ? <span className="hostErr">{run}</span> : ended ? <span className="muted">{run}</span> : <span>{stateWords(x.state, x.current, x.latest, x.channel)}</span>}
      {lost && (
        <button className="linkish" disabled={u.busy} onClick={() => u.refresh?.()}>
          Check again
        </button>
      )}
      {x.command && x.state === "available" && !label && <CopyCommand cmd={x.command} />}
      {label && !running && offer && (
        <button className="primary" disabled={u.busy} onClick={() => u.act("run", { id: x.id })} title={buttonTitle(x) + ". A running session keeps the version it started on; new sessions start on the new one."}>
          {label}
        </button>
      )}
    </span>
  );
}

/**
 * Release · Beta · Unstable for dun-acp (id "self") or a release dun: the
 * one followed marked, the others quiet links; a switch says once what it
 * means, in place (Cancel left, Switch right). Unstable is not offered
 * where the host has no unstable build.
 */
export function ChannelChoice({ id, what, channel, u }: { id: string; what: string; channel?: string; u: Updates }) {
  const [ask, setAsk] = useState("");
  const cur = CHANNELS.some(([c]) => c === channel) ? channel! : "release";
  const blocked = (c: string) => channelBlocked(u.ans, c);
  const why = blocked("unstable");
  if (ask)
    return (
      <span className="updChan small" role="alertdialog" aria-label={`${what}: switch channel`}>
        <span>{channelAsk(ask, what, cur)}</span>
        <button className="linkish" onClick={() => setAsk("")}>
          Cancel
        </button>
        <button
          className="primary"
          disabled={u.busy}
          onClick={() => {
            u.act("channel", { id, channel: ask });
            setAsk("");
          }}
        >
          Switch
        </button>
      </span>
    );
  return (
    <span className="updChan small">
      {CHANNELS.map(([c, label], i) => (
        <span key={c}>
          {i > 0 && <span className="hwFaint"> · </span>}
          {c === cur ? (
            <span aria-current="true">{label}</span>
          ) : (
            <button className="linkish" disabled={u.busy || !!blocked(c)} title={blocked(c) || `Follow ${label}`} onClick={() => setAsk(c)}>
              {label}
            </button>
          )}
        </span>
      ))}
      {cur !== "unstable" && why && why !== "no unstable info" && <span className="hwFaint"> ({why})</span>}
    </span>
  );
}

/** The window's last line for a host: the release, when it was checked, Check now; auto-update switches. */
export function UpdatesFoot({ u, names }: { u: Updates; names: Record<string, string> }) {
  const a = u.ans;
  if (!a) return null;
  const auto = a.installs.filter((x) => x.autoEligible);
  return (
    <div className="hostFoot muted small">
      <span title={a.summary || ""}>
        {a.release ? `Newest release ${a.release}` : "No release info"}
        {a.beta && followed(a, "beta") ? ` · newest beta ${a.beta}` : ""}
        {a.unstable && followed(a, "unstable") ? ` · newest unstable ${a.unstable}` : ""}
        {a.checked ? ` · checked ${since(a.checked)}` : ""}
      </span>
      {a.error && <span className="hostErr"> · the last check failed: {a.error}</span>}
      <button className="linkish" disabled={u.busy} onClick={() => u.act("check")} title="Look for a new signed release now">
        Check now
      </button>
      {auto.map((x) => (
        <label key={x.id} className="updAuto" title="dun-acp's update timer runs its dun update when a new release is out">
          <input type="checkbox" checked={!!x.auto} disabled={u.busy} onChange={(e) => u.act("auto", { id: x.id, on: e.target.checked })} /> auto-update {names[x.id] ?? x.label}
        </label>
      ))}
    </div>
  );
}

/** Something on the host follows channel: its newest is worth a word. */
function followed(a: UpdatesAnswer, channel: string): boolean {
  return a.self.channel === channel || a.installs.some((x) => x.channel === channel);
}

function buttonTitle(u: InstallUpdate): string {
  if (u.action === "install") return `Install the newest ${newestWord(u.channel)} now (as the update timer does)`;
  if (u.action === "release-install") return "Install the newest signed release over this dun (the old one is kept beside it as .prev)";
  return `Run ${u.command ?? "dun update"}`;
}

export function CopyCommand({ cmd }: { cmd: string }) {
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
  const open = () => store.openHostWin(h.name, "new");
  return (
    <button className="updBadge" onClick={onOpen ? onOpen(open) : open} aria-label={`${n} update${n === 1 ? "" : "s"} on ${h.name}`} title={`${n} update${n === 1 ? "" : "s"} available on ${h.name}: open its window`}>
      <span aria-hidden>●</span>
    </button>
  );
}
