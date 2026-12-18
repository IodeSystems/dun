// Waiting on you as a queue (docs/asks.md; docs/dun-acp.md "The queue"):
// one item at a time, in waitqueue.ts's order. The item is its owner's
// chat, prepared: the briefing on top (the decision in two lines, each
// option's pros, cons and risks, the recommendation marked, the links and
// files, a file opening in the desk's editor), the answer (a proposal keeps
// its Approve, primary on the right), and the owner's conversation with its
// composer, to discuss it. Later moves on without closing it; Next moves
// on; when the item resolves, the next opens in its place.
//
// Stale items (docs/asks.md "Stale asks"): opening an item whose owner
// stopped loads its chat, which starts its engine again (an open question
// comes back with the same id); one whose owner ended is handed to the
// step's parent with the briefing; a stale ask is reopened with the
// session whose plan asked it. On a phone it is the same, full screen.

import { useEffect, useRef, useState } from "react";
import { ChatPane } from "../artifact/ChatPane";
import { openFile } from "../editor/open";
import { folderName, sessionKey } from "../hosts";
import * as store from "../store";
import { AllDun } from "./AllDun";
import { AskCard } from "./AskCard";
import { askHead } from "./askcopy";
import { LIVE_MS } from "./AskFullView";
import { filePath, refreshPlans, usePlans, type Brief, type PlanSession } from "./plans";
import { usePinned } from "../pinned";
import { handOverText, itemLabel, itemState, nextOf, PIN_SECTION, queueOf, type QueueItem } from "./waitqueue";

// The items moved to the end with Later, for this page's life.
let later: string[] = [];
export const resetLaterForTest = () => (later = []);

export function QueueView({ at }: { at?: string }) {
  const hosts = store.useStore((s) => s.hosts);
  const { asks, askSteps } = usePlans({ hosts });
  const pins = usePinned(PIN_SECTION).map((p) => p.key);
  const [, redraw] = useState(0);
  const [cur, setCur] = useState(at);
  useEffect(() => setCur(at), [at]);
  const place = useRef(0);
  const q = queueOf(asks, askSteps, later, pins);
  let i = q.findIndex((it) => it.key === cur);
  if (i < 0) i = Math.min(place.current, q.length - 1); // resolved: the next takes its place
  place.current = Math.max(0, i);
  const it = i >= 0 ? q[i] : undefined;
  const host = it ? (it.kind === "ask" ? it.a.host : it.s.host) : "";
  useEffect(() => {
    if (!host) return;
    const t = setInterval(() => document.visibilityState === "visible" && void refreshPlans(host, true), LIVE_MS);
    return () => clearInterval(t);
  }, [host]);
  if (!it) return <div className="pane plansWin" aria-label="Waiting on you"><AllDun /></div>;
  const go = (to: QueueItem | undefined) => setCur(to?.key);
  const onLater = () => {
    later = [...later.filter((k) => k !== it.key), it.key];
    go(nextOf(queueOf(asks, askSteps, later, pins), it.key));
    redraw((n) => n + 1);
  };
  return (
    <div className="pane plansWin plQueue" aria-label="Waiting on you">
      <p className="plQBar">
        <button type="button" className="plQLater" onClick={onLater} disabled={q.length < 2} title="Keep it waiting and go on">
          Later
        </button>
        <span className="plQPos">
          {i + 1} of {q.length}
        </span>
        <button type="button" className="plQNext" onClick={() => go(nextOf(q, it.key))} disabled={q.length < 2}>
          Next
        </button>
      </p>
      <Item key={it.key} it={it} />
    </div>
  );
}

/** The item: its head, its briefing, its answer or what to do, and its owner's chat. */
function Item({ it }: { it: QueueItem }) {
  const state = itemState(it);
  const owner = chatOf(it);
  const [chat, setChat] = useState<string | undefined>(() => (owner ? attach(owner.host, owner.s) : undefined));
  const [sent, setSent] = useState("");
  const handTo = (to: { host: string; s: PlanSession }) => {
    const key = attach(to.host, to.s);
    const text = handOverText(it);
    let done = false;
    const go = () => {
      if (done || !store.get().sessions[key]) return done;
      done = true;
      store.send(key, text); // not connected yet: it waits in the session's queue
      return true;
    };
    if (!go()) {
      const unsub = store.subscribe(() => go() && unsub());
    }
    setChat(key);
    setSent(`Sent to ${who(to.s)}.`);
  };
  if (it.kind === "step") {
    const s = it.s;
    const b = s.brief;
    return (
      <>
        <h2 className="plHead">{itemLabel(it)}</h2>
        <p className="plQState">{state}</p>
        <p className="plBigQ">{b?.question || s.question}</p>
        {b?.brief && <BriefPanel b={b.brief} host={s.host} cwd={s.parent.cwd} />}
        {s.state === "stopped" ? (
          <p className="plSaid">Opening it starts it again; its question comes back here.</p>
        ) : (
          <p className="plActs">
            {sent ? (
              <span className="plSaid" role="status">
                {sent}
              </span>
            ) : (
              <button type="button" className="primary" onClick={() => handTo({ host: s.host, s: s.parent })}>
                Hand to {who(s.parent)}
              </button>
            )}
          </p>
        )}
        <ChatPane skey={chat} waiting="Opening its chat…" />
      </>
    );
  }
  const a = it.a;
  const parent = a.stale && a.owner?.parent ? parentOf(a.host, a.owner.parent, a) : undefined;
  return (
    <>
      <h2 className="plHead">{itemLabel(it)}</h2>
      <p className="plQState">{[askHead(a), state].filter(Boolean).join(" · ")}</p>
      {a.brief?.tldr && a.question && <p className="plBigQ">{a.question}</p>}
      {a.brief && <BriefPanel b={a.brief} host={a.host} cwd={a.cwd} />}
      {a.stale && parent ? (
        <p className="plActs">
          {sent ? (
            <span className="plSaid" role="status">
              {sent}
            </span>
          ) : (
            <button type="button" className="primary" onClick={() => handTo(parent)}>
              Reopen with {who(parent.s)}
            </button>
          )}
        </p>
      ) : (
        <AskCard a={a} chat />
      )}
      <ChatPane skey={chat} waiting="Opening the owner's chat…" />
    </>
  );
}

/** The briefing: the tl;dr, each option with its pros, cons and risks (the recommended one marked), why, the risks, the links and files. */
export function BriefPanel({ b, host, cwd }: { b: Brief; host: string; cwd: string }) {
  const part = (k: string, v?: string) =>
    v ? (
      <span className="plBriefP">
        <span className="plBriefK">{k}</span> {v}
      </span>
    ) : null;
  return (
    <div className="plBrief" aria-label="Briefing">
      {b.tldr && <p className="plBriefT">{b.tldr}</p>}
      {b.options.length > 0 && (
        <ul className="plBriefOpts">
          {b.options.map((o) => (
            <li key={o.label} className={o.label === b.recommend ? "rec" : undefined}>
              <span className="plBriefL">
                {o.label}
                {o.label === b.recommend && <span className="plBriefRec"> · recommended</span>}
              </span>
              {part("pros", o.pros)}
              {part("cons", o.cons)}
              {part("risks", o.risks)}
            </li>
          ))}
        </ul>
      )}
      {b.why && <p className="plBriefWhy">{b.recommend ? `${b.recommend}: ` : ""}{b.why}</p>}
      {b.risks && <p className="plBriefWhy">{part("risks", b.risks)}</p>}
      {b.links.length + b.files.length > 0 && (
        <p className="plBriefSee">
          {b.links.map((l) => (
            <a key={l} className="plLink" href={l} target="_blank" rel="noreferrer">
              {shortLink(l)}
            </a>
          ))}
          {b.files.map((f) => {
            const p = filePath(cwd, f);
            return p ? (
              <button key={f} type="button" className="plLink" onClick={() => openFile(host, p)} title={p}>
                {f}
              </button>
            ) : (
              <span key={f}>{f}</span>
            );
          })}
        </p>
      )}
    </div>
  );
}

/** A link as a row shows it: no scheme, cut to 48. */
export function shortLink(l: string): string {
  const s = l.replace(/^https?:\/\//, "").replace(/\/$/, "");
  return s.length > 48 ? s.slice(0, 47) + "…" : s;
}

const who = (s: PlanSession) => folderName(s.cwd) || s.name || "the main session";

/** The session whose chat an item opens: the asking owner's, a stopped owner's (loading it starts it); none for an ended or stale one. */
function chatOf(it: QueueItem): { host: string; s: PlanSession } | undefined {
  if (it.kind === "step") return it.s.state === "stopped" && it.s.ownerSession ? { host: it.s.host, s: it.s.ownerSession } : undefined;
  if (it.a.stale) return undefined;
  return { host: it.a.host, s: it.a };
}

/** The parent of a stale ask, as the desk opens it: dund's session id, on the ask's agent and folder. */
function parentOf(host: string, id: string, a: PlanSession): { host: string; s: PlanSession } {
  return { host, s: { agent: a.agent, sessionId: id, cwd: a.cwd } };
}

/** Loads a session's chat (a session/load of one the desk does not hold: a stopped engine starts again); its key. */
function attach(host: string, s: PlanSession): string {
  const key = sessionKey(host, s.agent, s.sessionId);
  if (!store.get().sessions[key]) store.attachSession(host, s.agent, s.sessionId, s.cwd);
  return key;
}
