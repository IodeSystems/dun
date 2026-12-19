// The side bar's Background section (docs/desk-sections.md "Background:
// viewable and terminable"): every active agent and every running command
// on the hosts the desk reaches (background.ts), grouped by kind, Agents,
// Commands, Tool calls: the kind says how a thing ends (Stop engine, Kill,
// End call) and how long is long; the owner is on every row, a click away.
// A row says what runs, its owner session and for how long. A click opens
// it: a job or a tool call in the tool window (its output live, Kill or
// End call there), an agent its session. On hover: pin (pinned.ts: the
// row stays at the top, across reloads and devices), the owner session
// (and its plan, when the row works a step), for a dun engine Stop
// engine, asked first, here, and for a sub-agent Stop: with something
// running under it, Stop agent or Stop all (tiles/StopAsk.tsx), else it
// stops.

import { useEffect, useState, type ReactNode } from "react";
import * as store from "../store";
import { usePlansNow } from "../plans/plans";
import { loadPinned, pinnedFirst, togglePin, unpin, usePinned, type Pin } from "../pinned";
import type { NavSession } from "../nav/model";
import type { SectionId } from "../nav/fold";
import type { Activity } from "../recent";
import { StatusIcon } from "../nav/SessRows";
import { threeWords } from "../nav/tree";
import { folderName } from "../hosts";
import { GROUPS, pinKey, runningFor, useBackground, type BgItem } from "./background";
import { StopAsk, useStopPress } from "../tiles/StopAsk";
import "./background.css";

export const SECTION = "background";

type Sec = (id: SectionId, name: string, count: number, body: ReactNode, act?: ReactNode, cls?: string) => ReactNode;
type How = "new" | "tab" | "right" | "down";

const kindWord: Record<BgItem["kind"], string> = { engine: "engine", agent: "sub-agent", job: "command", call: "tool call", task: "task", review: "review" };

function activityOf(it: BgItem): Activity {
  if (it.kind !== "engine") return "working";
  return it.state === "asking" ? "waiting" : it.state === "idle" ? "your-turn" : "working";
}

/** Opens an item: a job or a call in the tool window, an agent its session. */
export function openBackground(it: BgItem, how: How) {
  if (it.kind === "review") return; // a closed session's review: nothing to open (opening the session would unarchive it)
  if (it.job) store.openRunning(it.host, it.agent, it.sessionId, it.cwd ?? "", { job: it.job }, how);
  else if (it.call) store.openRunning(it.host, it.agent, it.sessionId, it.cwd ?? "", { call: it.call.id }, how);
  else store.resumeSession(it.host, it.agent, it.sessionId, it.cwd ?? "", how);
}

/** Opens the item's owner session. */
export function openOwner(it: BgItem, how: How) {
  if (it.kind === "review") return;
  store.resumeSession(it.host, it.agent, it.kind === "agent" && it.parent && !it.call ? it.parent : it.sessionId, it.cwd ?? "", how);
}

/** Now, a second at a time while on: the running times. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [on]);
  return now;
}

export function BackgroundSection({ sec, how, done, sessions }: { sec: Sec; how: How; done: (f: () => void) => () => void; sessions: NavSession[] }) {
  const st = store.useStore((s) => s);
  const hosts = st.hosts.filter((h) => h.reachable).map((h) => h.name);
  // What changes when something starts or ends: the sessions' running state and their jobs.
  const sig = sessions.map((n) => n.key + ":" + n.activity + ":" + (n.s.jobs?.filter((j) => j.state === "running").length ?? 0)).join(",");
  const items = useBackground(hosts, st.sessions, sig);
  const pins = usePinned(SECTION);
  const plans = usePlansNow().plans;
  const now = useNow(items.length > 0);
  const [stopping, setStopping] = useState<string | null>(null);
  // The pins, read from the gateway once there is something to show (and as the hosts are polled again).
  const any = items.length > 0;
  useEffect(() => {
    if (any) void loadPinned();
  }, [any]);

  const byKey = new Map(items.map((it) => [pinKey(it), it]));
  const top = pinnedFirst(items, pinKey, pins).filter((it) => pins.some((p) => p.key === pinKey(it)));
  const gone = pins.filter((p) => !byKey.has(p.key));
  const rest = items.filter((it) => !top.includes(it));
  const groups = GROUPS.map((g) => ({ ...g, items: rest.filter((it) => g.kinds.includes(it.kind)) })).filter((g) => g.items.length);
  const count = items.length;
  if (count === 0 && gone.length === 0) return null;

  const planOf = (it: BgItem) => (it.step ? plans.find((p) => p.host === it.host && ((p.agent === it.agent && p.sessionId === it.sessionId) || p.session === it.sessionId)) : undefined);
  const row = (it: BgItem) => (
    <BgRow
      key={pinKey(it)}
      it={it}
      now={now}
      pinned={pins.some((p) => p.key === pinKey(it))}
      onOpen={done(() => openBackground(it, how))}
      onOwner={done(() => openOwner(it, how))}
      onPlan={planOf(it) ? done(() => store.openPlan(it.host, planOf(it)!.session, how)) : undefined}
      stopping={stopping === pinKey(it)}
      setStopping={(v) => setStopping(v ? pinKey(it) : null)}
    />
  );
  return (
    <>
      {sec(
        "jobs",
        "Background",
        count,
        <ul className="navList bgList">
          {top.map(row)}
          {gone.map((p) => (
            <GoneRow key={p.key} p={p} />
          ))}
          {groups.map((g) => (
            <li key={g.id} className="bgGroup">
              {(groups.length > 1 || top.length + gone.length > 0) && <div className="navSubHead">{g.name}</div>}
              <ul className="navList">{g.items.map(row)}</ul>
            </li>
          ))}
        </ul>,
      )}
    </>
  );
}

/** The pin of a side bar row (Background's, Waiting on you's). */
export function PinIcon({ on }: { on: boolean }) {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill={on ? "currentColor" : "none"} stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" aria-hidden>
      <path d="M9 4h6l-1 6 3 3H7l3-3zM12 13v7" />
    </svg>
  );
}

function BgRow({ it, now, pinned, onOpen, onOwner, onPlan, stopping, setStopping }: { it: BgItem; now: number; pinned: boolean; onOpen: () => void; onOwner: () => void; onPlan?: () => void; stopping: boolean; setStopping: (v: boolean) => void }) {
  const t = runningFor(it, now);
  const owner = it.job && it.job.owner !== "main" ? `${it.owner ?? "session"} ${it.job.owner}` : it.owner;
  const what = it.title || (it.call?.name ?? kindWord[it.kind]);
  const sub = it.kind === "agent" && !it.call; // a sub-agent's session: Stop, in two layers
  // A sub-agent is named as a session is (the names rule): its folder, then
  // three words of what it does; the folder is then not said again.
  const folder = sub ? folderName(it.cwd ?? "") : "";
  const meta = [folder ? "" : owner, t].filter(Boolean).join(" · ");
  const tip = [what, it.call?.args && it.call.args !== what ? it.call.args : "", `${kindWord[it.kind]}${it.state ? " " + it.state : ""}`, owner && `in ${owner}`, it.step && `step ${it.step}`, t && `for ${t}`, it.host].filter(Boolean).join(" · ");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const canStop = it.kind === "engine" || sub;
  const stop = async () => {
    setBusy(true);
    const e = await store.stopEngine(it.host, it.agent, it.sessionId);
    setBusy(false);
    if (e) setErr(e);
    else setStopping(false);
  };
  // A sub-agent's Stop is its turn's (dund's stop of a sub-agent is an
  // interrupt); Stop all ends what runs under it too.
  const subStop = useStopPress(it.host, it.agent, it.sessionId, () => {
    void store.stopEngine(it.host, it.agent, it.sessionId).then((e) => e && setErr(e));
  });
  const stopAll = async () => {
    setBusy(true);
    const e = await store.stopAll(it.host, it.agent, it.sessionId);
    setBusy(false);
    if (e) setErr(e);
    else subStop.close();
  };
  return (
    <li className={"bgItem" + (pinned ? " pinned" : "")} data-bg={it.kind}>
      <button className="navB" onClick={onOpen} title={tip} aria-label={tip}>
        <StatusIcon activity={activityOf(it)} />
        <span className="navT">
          {folder ? (
            <>
              <span className="navFolder">{folder}</span> {threeWords(what)}
            </>
          ) : (
            what
          )}
        </span>
        {meta && <span className="navM">{meta}</span>}
      </button>
      <span className="navActs">
        <button className={"navAct navPin" + (pinned ? " on" : "")} aria-label={pinned ? `Unpin ${what}` : `Pin ${what}`} aria-pressed={pinned} title={pinned ? "Unpin" : "Pin: keep it at the top"} onClick={() => void togglePin({ section: SECTION, key: pinKey(it), host: it.host, title: what })}>
          <PinIcon on={pinned} />
        </button>
        {onPlan && (
          <button className="navAct bgStep" aria-label={`Step ${it.step}`} title={`Its plan, at step ${it.step}`} onClick={onPlan}>
            {it.step}
          </button>
        )}
        {it.kind !== "review" && (
          <button className="navAct bgOwner" aria-label={`Open ${it.owner ?? "its session"}`} title={`Open its session${it.owner ? ": " + it.owner : ""}`} onClick={onOwner}>
            <svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" aria-hidden>
              <path d="M6 3H3v10h10v-3M9 3h4v4M13 3L7 9" />
            </svg>
          </button>
        )}
        {canStop && (
          <button
            className="navAct bgStop"
            aria-label={sub ? `Stop: ${what}` : `Stop engine: ${what}`}
            title={sub ? "Stop the sub-agent: asks first when commands run under it" : "Stop engine: the conversation is kept"}
            disabled={subStop.asking}
            onClick={() => (sub ? void subStop.press() : setStopping(true))}
          >
            <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden>
              <rect x="2" y="2" width="8" height="8" rx="1" fill="currentColor" />
            </svg>
          </button>
        )}
      </span>
      {subStop.ask && (
        <StopAsk
          d={subStop.ask}
          what="it"
          busy={busy}
          err={err}
          onClose={() => {
            setErr("");
            subStop.close();
          }}
          onAgent={() => {
            setErr("");
            subStop.close();
            void store.stopEngine(it.host, it.agent, it.sessionId).then((e) => e && setErr(e));
          }}
          onAll={() => void stopAll()}
        />
      )}
      {err && !subStop.ask && !stopping && <p className="navAskErr bgStopErr">{err}</p>}
      {stopping && (
        <div className="navAsk" role="group" aria-label="Stop engine">
          <p className="navAskQ">Stop this engine? The conversation is kept; the next message starts it again.</p>
          {err && <p className="navAskErr">{err}</p>}
          <div className="navAskBtns">
            <button type="button" disabled={busy} onClick={() => setStopping(false)}>
              Cancel
            </button>
            <button type="button" className="primary" disabled={busy} onClick={() => void stop()} autoFocus>
              {busy ? "Stopping…" : "Stop engine"}
            </button>
          </div>
        </div>
      )}
    </li>
  );
}

/** A pinned item no host lists now: it ended. Unpin takes it away. */
function GoneRow({ p }: { p: Pin }) {
  const what = p.title || "An item";
  return (
    <li className="bgItem pinned gone">
      <div className="navB" title={`${what}: it ended${p.host ? " · " + p.host : ""}`}>
        <StatusIcon activity="done" />
        <span className="navT">{what}</span>
        <span className="navM">ended</span>
      </div>
      <span className="navActs">
        <button className="navAct navPin on" aria-label={`Unpin ${what}`} aria-pressed title="Unpin" onClick={() => void unpin(SECTION, p.key)}>
          <PinIcon on />
        </button>
      </span>
    </li>
  );
}
