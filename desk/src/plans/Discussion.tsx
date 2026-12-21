// One item's discussion (docs/asks.md "One discussion per item"): a
// sub-agent of the session that owns the item, for this item alone, keyed
// by it (a plan step's proposal or kept ask, one of the person's asks, or
// a session review: store.DiscussOf). A review's session is closed: its
// host asks the gateway (POST /reviews/discuss), whose session for the
// review's discussions is the sub-agent's parent, made with the first
// message (plans.discussReview). Lazy: opening the item only looks it up; nothing runs
// until the person writes to it or presses Discuss, and then the words go
// to it as its first message. Found again when the item is opened again.
// Its chat shows "Discussing with sub-agent N" above it; the parent's
// chat is loaded (the request goes through it) but not shown. An agent
// with no discussions shows its own chat, as before.

import { useEffect, useState } from "react";
import { ChatPane } from "../artifact/ChatPane";
import { MessageBox } from "../forms/MessageBox";
import { sessionKey } from "../hosts";
import * as store from "../store";
import { discussReview, type PlanSession } from "./plans";
import "../artifact/artifact.css";

/** The discussion's own session: the owner's sub-agent n ("<session>.<n>"), held. */
export function discussionKey(host: string, s: PlanSession, n: number): string {
  const key = sessionKey(host, s.agent, `${s.sessionId}.${n}`);
  if (!store.get().sessions[key]) store.attachSession(host, s.agent, `${s.sessionId}.${n}`, s.cwd);
  return key;
}

/** Item of's discussion on its owner s (the session parent): its sub-agent n and the owner (a review's is the host's session for it), null when the owner has no discussions, or why not. */
async function lookUp(host: string, s: PlanSession, parent: string, of: store.DiscussOf, start: boolean): Promise<{ n: number; s: PlanSession } | null | string> {
  if ("review" in of) return discussReview(host, of.review, start);
  const r = await store.discuss(parent, of, start);
  return typeof r === "number" ? { n: r, s } : r;
}

export function ItemDiscussion({ host, s, parent, of, placeholder = "Ask about this item", onAgent, prefill = "" }: { host: string; s: PlanSession; parent: string; of: store.DiscussOf; placeholder?: string; onAgent?: (key: string | undefined) => void; /** The first message's start: the item quoted, when the discussion is its step's (the Asks view). */ prefill?: string }) {
  const [n, setN] = useState<number | null | undefined>(undefined); // undefined: looking; null: not offered
  const [owner, setOwner] = useState(s);
  const [err, setErr] = useState("");
  const [text, setText] = useState(prefill);
  const [busy, setBusy] = useState(false);
  const ofKey = JSON.stringify(of);
  useEffect(() => setText(prefill), [prefill]);
  const take = (r: { n: number; s: PlanSession } | null) => {
    if (r) setOwner(r.s);
    setN(r ? r.n : null);
  };
  useEffect(() => {
    let live = true;
    setN(undefined);
    void lookUp(host, s, parent, of, false).then((r) => {
      if (!live) return;
      if (typeof r === "string") setErr(r);
      else take(r);
    });
    return () => void (live = false);
  }, [parent, ofKey]);
  const child = n ? discussionKey(host, owner, n) : undefined;
  useEffect(() => onAgent?.(child), [child]);
  const start = async (first?: string) => {
    if (busy) return;
    setBusy(true);
    setErr("");
    const r = await lookUp(host, s, parent, of, true);
    setBusy(false);
    if (typeof r === "string") return setErr(r);
    if (!r?.n) return setErr("The discussion did not start.");
    take(r);
    const key = discussionKey(host, r.s, r.n);
    if (first?.trim()) {
      const go = () => !!store.get().sessions[key] && (store.send(key, first), true); // not connected yet: it waits in its queue
      if (!go()) {
        const unsub = store.subscribe(() => go() && unsub());
      }
    }
  };
  if (n === null) return <ChatPane skey={parent} waiting="Opening the owner's chat…" />;
  if (child)
    return (
      <>
        {/* Plain words over the discussion: who it is is in its tip ("sub-agent" was a word Sam did not have, the first desk round). */}
        <p className="plQDisc" title={`Answered by sub-agent ${n} of the session that asked, for this item alone. Nothing changes until you answer.`}>
          Your questions about it
        </p>
        <ChatPane skey={child} waiting="Opening the discussion…" />
      </>
    );
  return (
    <div className="chatPane" aria-label="Discussion">
      {err && (
        <p className="plSaid" role="status">
          {err}
        </p>
      )}
      {n === undefined && !err ? (
        <p className="chatWait muted">Opening its discussion…</p>
      ) : (
        <p className="chatWait">
          <MessageBox
            className="plQAsk"
            rows={2}
            placeholder={placeholder}
            aria-label={placeholder}
            value={text}
            disabled={busy}
            onChange={setText}
            onSend={(v) => {
              setText("");
              void start(v);
            }}
          />
          <button type="button" className="docLink chatStart" disabled={busy} onClick={() => void start(text).then(() => setText(""))} title="A sub-agent talks this item over with you">
            Discuss
          </button>
        </p>
      )}
    </div>
  );
}
