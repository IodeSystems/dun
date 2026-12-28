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
import { SessionTile } from "../tiles/SessionTile";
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

/**
 * Item of's chat on its owner s (the session parent), found or started:
 * n is undefined while looking, null when the owner has no item chats, else
 * its sub-agent; child is that chat's session key, held. start(first)
 * makes the chat and sends first to it once (not connected yet: it waits
 * in its queue). A window that places the chat's log and composer apart
 * (artifact/ResourceWin.tsx on a phone) reads this; ItemDiscussion draws
 * it whole.
 */
export function useItemChat(host: string, s: PlanSession, parent: string, of: store.DiscussOf, onAgent?: (key: string | undefined) => void) {
  const [n, setN] = useState<number | null | undefined>(undefined); // undefined: looking; null: not offered
  const [owner, setOwner] = useState(s);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const ofKey = JSON.stringify(of);
  // The owner's session, loaded: the request goes through it. Looked up
  // before it was (attached in the same render), the answer was "no
  // discussions" and the owner's chat showed in its place.
  const held = store.useStore((st) => !parent || !!st.sessions[parent]);
  const take = (r: { n: number; s: PlanSession } | null) => {
    if (r) setOwner(r.s);
    setN(r ? r.n : null);
  };
  useEffect(() => {
    let live = true;
    setN(undefined);
    if (!held) return;
    void lookUp(host, s, parent, of, false).then((r) => {
      if (!live) return;
      if (typeof r === "string") setErr(r);
      else take(r);
    });
    return () => void (live = false);
  }, [parent, ofKey, held]);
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
      // Once: a send changes the store, which calls this again before the
      // subscription is let go (a walk saw it twice, one "queued").
      let sent = false;
      const go = () => {
        if (sent || !store.get().sessions[key]) return sent;
        sent = true;
        store.send(key, first); // not connected yet: it waits in its queue
        return true;
      };
      if (!go()) {
        const unsub = store.subscribe(() => go() && unsub());
      }
    }
  };
  return { n, child, owner, err, busy, start, ofKey };
}

export function ItemDiscussion({
  host,
  s,
  parent,
  of,
  placeholder: given,
  onAgent,
  title,
  about,
  head,
}: {
  host: string;
  s: PlanSession;
  parent: string;
  of: store.DiscussOf;
  placeholder?: string;
  onAgent?: (key: string | undefined) => void;
  /** The line over its chat: what it is about. */
  title?: string;
  /** A resource tab's (artifact/ResourceWin.tsx): what it is about, for its composer ("Ask about <about>…"), the chat's own composer before the chat exists too; never the owner's chat in its place. */
  about?: string;
  /** The item itself as the first entry of its conversation, in the chat's one scroll (an ask's page, yourasks/AskItemView.tsx); its title line under it. Without one, the title is a line over the chat. */
  head?: React.ReactNode;
}) {
  const placeholder = given ?? (about !== undefined ? `Ask about ${about}…` : "Ask about this item");
  const [text, setText] = useState("");
  const { n, child, owner, err, busy, start, ofKey } = useItemChat(host, s, parent, of, onAgent);
  // A resource tab's words go to its own chat or nowhere: never the owner's.
  const noChat = <p className="chatWait muted resNoChat">This chat's agent cannot hold a chat about {about}. Ask about it in the main chat.</p>;
  if (n === null && about !== undefined)
    return head ? (
      <div className="discAlone">
        {head}
        {noChat}
      </div>
    ) : (
      noChat
    );
  if (n === null) return <ChatPane skey={parent} waiting="Opening the owner's chat…" />;
  const headed = (line: React.ReactNode) =>
    head && (
      <>
        {head}
        {line}
      </>
    );
  if (child) {
    // Plain words over the discussion: who it is is in its tip ("sub-agent" was a word Sam did not have, the first desk round).
    const line = (
      <p className="plQDisc" title={`Answered by sub-agent ${n} of the session that asked, for this item alone. Nothing changes until you answer.`}>
        {title ?? "Your questions about it"}
      </p>
    );
    return (
      <>
        {!head && line}
        <ChatPane skey={child} waiting="Opening the discussion…" about={about} head={headed(line)} />
      </>
    );
  }
  // A resource tab's: one composer, the chat's own (SessionTile), before
  // the chat exists too: its first send starts the chat with the words
  // (start(first)), delivered once; no box of its own.
  if (about !== undefined)
    return (
      <>
        {!head && <p className="plQDisc">{title ?? "Your questions about it"}</p>}
        {err && (
          <p className="plSaid" role="status">
            {err}
          </p>
        )}
        <div className="chatPane" aria-label="Discussion">
          <SessionTile skey={"pending:" + host + ":" + ofKey} discussion about={about} head={headed(<p className="plQDisc">{title ?? "Your questions about it"}</p>)} pending={{ host, agent: owner.agent, cwd: owner.cwd, onSend: (v) => void start(v) }} />
        </div>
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
