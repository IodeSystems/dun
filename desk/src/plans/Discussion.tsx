// One item's discussion (docs/asks.md "One discussion per item"): a
// sub-agent of the session that owns the item, for this item alone, keyed
// by it (a plan step's proposal or kept ask, one of the person's asks, or
// a session review: store.DiscussOf). A review's session is closed: its
// host asks the gateway (POST /reviews/discuss), whose session for the
// review's discussions is the sub-agent's parent, made with the first
// message (plans.discussReview). Lazy: opening the item only looks it up; nothing runs
// until the person writes to it in the chat's own composer, and then the
// words go to it as its first message, shown queued at once (useItemChat).
// Found again when the item is opened again.
// The discussion is a session of its own (6e: dund spawns it, SpawnedBy
// the owner); the owner's chat is loaded (the request goes through it) but
// not shown. An agent
// with no discussions shows its own chat, as before.

import { useEffect, useRef, useState } from "react";
import { ChatPane } from "../artifact/ChatPane";
import { SessionTile } from "../tiles/SessionTile";
import { sessionKey } from "../hosts";
import * as drafts from "../drafts";
import * as store from "../store";
import { discussReview, type PlanSession } from "./plans";
import { merged } from "../queue";
import "../artifact/artifact.css";

/** The discussion's own session id (a spawned session; an older engine's "<session>.<n>"), held. */
export function discussionKey(host: string, s: PlanSession, id: string): string {
  const key = sessionKey(host, s.agent, id);
  if (!store.get().sessions[key]) store.attachSession(host, s.agent, id, s.cwd);
  return key;
}

/** Item of's discussion on its owner s (the session parent): its session id ("" none yet) and the owner (a review's is the host's session for it), null when the owner has no discussions, or why not. */
async function lookUp(host: string, s: PlanSession, parent: string, of: store.DiscussOf, start: boolean, say?: string): Promise<{ id: string; s: PlanSession; started?: boolean; said?: boolean } | null | string> {
  if ("review" in of) return discussReview(host, of.review, start); // the gateway's: no say, its kickoff line
  const r = await store.discuss(parent, of, start, say);
  return r && typeof r === "object" ? { id: r.id, s, started: r.started, said: r.said } : r;
}

/**
 * Item of's chat on its owner s (the session parent), found or started:
 * n is undefined while looking, null when the owner has no item chats, else
 * its session id ("" none yet); child is that chat's session key, held. start(first)
 * queues first under the chat's pending key (pkey) at once, shown in its
 * log as queued, kept on this device, then makes the chat with the queued
 * words as its first message (say: no kickoff turn); said, they are marked
 * so (store.sayPending) and sent nowhere else. An engine that does not
 * take say gets them in the chat's queue once it exists
 * (store.adoptPending), delivered once. A failed start keeps them: err says why, start() again retries. A
 * window that places the chat's log and composer apart
 * (artifact/ResourceWin.tsx on a phone) reads this; ItemDiscussion draws
 * it whole.
 */
export function useItemChat(host: string, s: PlanSession, parent: string, of: store.DiscussOf, onAgent?: (key: string | undefined) => void) {
  const [n, setN] = useState<string | null | undefined>(undefined); // undefined: looking; null: not offered; "": none yet
  const [owner, setOwner] = useState(s);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const ofKey = JSON.stringify(of);
  const pkey = "pending:" + host + ":" + ofKey;
  useEffect(() => store.loadPending(pkey), [pkey]); // what this device kept from before a reload, shown
  const waiting = store.useStore((st) => !!st.pendingQ?.[pkey]?.length);
  // The owner's session, loaded: the request goes through it. Looked up
  // before it was (attached in the same render), the answer was "no
  // discussions" and the owner's chat showed in its place.
  const held = store.useStore((st) => !parent || !!st.sessions[parent]);
  const take = (r: { id: string; s: PlanSession } | null) => {
    if (r) setOwner(r.s);
    setN(r ? r.id : null);
  };
  const starting = useRef(false);
  const start = async (first?: string) => {
    if (first?.trim()) store.queuePending(pkey, first); // shown queued in this render, before any request
    if (starting.current) return;
    starting.current = true;
    setBusy(true);
    setErr("");
    // What waits for the chat, as one first message; an image goes through
    // its queue. All of it: a chat this start makes has none of it.
    const qs = store.pendingQueue(pkey);
    const say = qs.length && qs.every((q) => q.atts.length === 0) ? merged(qs).text : undefined;
    const r = await lookUp(host, s, parent, of, true, say);
    starting.current = false;
    setBusy(false);
    if (typeof r === "string") return setErr(r);
    if (!r?.id) return setErr("The discussion did not start.");
    if (r.said) store.sayPending(pkey, qs.map((q) => q.id), true);
    // A chat made anew has none of what an earlier start said: it goes through its queue.
    else if (r.started) store.sayPending(pkey, qs.filter((q) => q.state === "steered").map((q) => q.id), false);
    take(r);
  };
  useEffect(() => {
    let live = true;
    setN(undefined);
    if (!held) return;
    void lookUp(host, s, parent, of, false).then((r) => {
      if (!live) return;
      if (typeof r === "string") setErr(r);
      else {
        take(r);
        // Sent before a reload, with no chat made yet: make it now.
        if (r && !r.id && store.pendingQueue(pkey).length) void start();
      }
    });
    return () => void (live = false);
  }, [parent, ofKey, held]);
  const child = n ? discussionKey(host, owner, n) : undefined;
  useEffect(() => onAgent?.(child), [child]);
  // The chat exists: what was queued for it goes into its queue, once.
  const childHeld = store.useStore((st) => !!child && !!st.sessions[child]);
  const childLog = store.useStore((st) => (child ? st.sessions[child]?.items.length ?? 0 : 0)); // a said message leaves once its log has it
  useEffect(() => {
    if (child && childHeld && waiting) store.adoptPending(pkey, child);
  }, [child, childHeld, waiting, pkey, childLog]);
  return { n, child, owner, err, busy, start, ofKey, pkey, waiting };
}

/** A passage the person selected in the item's document, quoted into the composer of chat key: "> " lines, a blank line, then what was written there; the caret after it. */
export function quoteInto(key: string, text: string, root?: HTMLElement | null) {
  const q = text.trim().split("\n").map((l) => "> " + l).join("\n") + "\n\n";
  const was = drafts.draftText(key);
  drafts.setDraft(key, was.trim() ? was.replace(/\s*$/, "\n\n") + q : q);
  const input = root?.querySelector<HTMLTextAreaElement>("form.composer textarea");
  input?.focus({ preventScroll: true });
}

/** Quotes quote into chat key's composer once per n (a new Quote). */
export function useQuote(key: string | undefined, quote: { text: string; n: number } | undefined, root: React.RefObject<HTMLElement | null>) {
  const done = useRef(0);
  useEffect(() => {
    if (!key || !quote || quote.n === done.current) return;
    done.current = quote.n;
    quoteInto(key, quote.text, root.current);
  }, [key, quote?.n]);
}

export function ItemDiscussion({
  host,
  s,
  parent,
  of,
  subject: given,
  onAgent,
  title,
  about,
  head,
  quote,
}: {
  host: string;
  s: PlanSession;
  parent: string;
  of: store.DiscussOf;
  /** What its composer names when there is no about: "Ask about <subject>…" (this item by default; a review's, this review). */
  subject?: string;
  onAgent?: (key: string | undefined) => void;
  /** The line over its chat: what it is about. */
  title?: string;
  /** A resource tab's (artifact/ResourceWin.tsx): what it is about, for its composer ("Ask about <about>…"), the chat's own composer before the chat exists too; never the owner's chat in its place. */
  about?: string;
  /** The item itself as the first entry of its conversation, in the chat's one scroll (an ask's page, yourasks/AskItemView.tsx); its title line under it. Without one, the title is a line over the chat. */
  head?: React.ReactNode;
  /** A passage the person selected in the item's document, for its composer; n counts the Quotes. */
  quote?: { text: string; n: number };
}) {
  const subject = about ?? given ?? "this item";
  const { n, child, owner, err, busy, start, pkey, waiting } = useItemChat(host, s, parent, of, onAgent);
  const root = useRef<HTMLDivElement>(null);
  // The composer shown: the chat's once it exists and has what was queued, before it the pending one's.
  useQuote(n === null ? (about === undefined ? parent : undefined) : child && !waiting ? child : n === undefined ? undefined : pkey, quote, root);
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
  if (n === null)
    return (
      <div className="discRoot" ref={root}>
        <ChatPane skey={parent} waiting="Opening the owner's chat…" />
      </div>
    );
  const headed = (line: React.ReactNode) =>
    head && (
      <>
        {head}
        {line}
      </>
    );
  // Until what was sent before it existed is in its queue (useItemChat's
  // adoptPending), the pending chat stays: the message never leaves the log.
  if (child && !waiting) {
    // Plain words over the discussion: who it is is in its tip ("sub-agent" was a word Sam did not have, the first desk round).
    const line = (
      <p className="plQDisc" title="Answered by a chat of the session that asked, for this item alone. Nothing changes until you answer.">
        {title ?? "Your questions about it"}
      </p>
    );
    return (
      <div className="discRoot" ref={root}>
        {!head && line}
        <ChatPane skey={child} waiting="Opening the discussion…" about={about} head={headed(line)} />
      </div>
    );
  }
  // One composer, the chat's own (SessionTile), before the chat exists
  // too (Carl 2026-12-28: "Why am I seeing this shit instead of a composer
  // box?" at the queue's old box and Discuss link): its first send starts
  // the chat with the words (start(first)), shown queued at once,
  // delivered once.
  return (
    <div className="discRoot" ref={root}>
      {!head && <p className="plQDisc">{title ?? "Your questions about it"}</p>}
      {err && (
        <p className="plSaid discErr" role="status">
          <span>{err}</span>
          {waiting && (
            <button type="button" className="docLink" disabled={busy} onClick={() => void start()} title="Start the discussion again; what you sent goes to it">
              Retry
            </button>
          )}
        </p>
      )}
      <div className="chatPane" aria-label="Discussion">
        <SessionTile skey={pkey} discussion about={subject} head={headed(<p className="plQDisc">{title ?? "Your questions about it"}</p>)} pending={{ host, agent: owner.agent, cwd: owner.cwd, onSend: (v) => void start(v) }} />
      </div>
    </div>
  );
}

/** Whether a discussion's head (the item it is about, the first entry of its chat: an ask's page, the queue's item) is out of its chat's view (read up past it); false with no chat. With nothing said yet, its chat starts at the item's top. */
export function useAway(el: HTMLElement | null): boolean {
  const [away, setAway] = useState(false);
  useEffect(() => {
    setAway(false);
    const log = el?.closest<HTMLElement>(".log");
    if (!el || !log) return;
    if (!log.querySelector(".msg.user, .msg.agent")) toItem(el, "auto");
    if (typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver((es) => setAway(!es[es.length - 1].isIntersecting), { root: log });
    io.observe(el);
    return () => io.disconnect();
  }, [el]);
  return away;
}

/** Scrolls its chat (only the chat: never the page) to the item's top. */
export function toItem(el: HTMLElement, behavior: ScrollBehavior) {
  const log = el.closest<HTMLElement>(".log");
  if (!log) return;
  const by = el.getBoundingClientRect().top - log.getBoundingClientRect().top - 8;
  if (typeof log.scrollBy === "function") log.scrollBy({ top: by, behavior });
  else log.scrollTop += by;
}
