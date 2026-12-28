// What a chat's log (SessionTile.tsx ChatLog) and its composer
// (ChatComposer.tsx) share, apart or together: the session they draw (a
// held one, or a stand-in for a chat not made yet), and the log's "back
// to the newest", which a send asks for wherever the composer is (under
// the log in a tile; in a phone screen's foot).

import { useMemo } from "react";
import { newSession, type Item, type Session } from "../session";
import * as store from "../store";

/** A chat that does not exist yet (a resource's chat before its first message, artifact/ResourceWin.tsx): its host, agent and folder, and what its first send does (start the chat with the words). */
export interface Pending {
  host: string;
  agent: string;
  cwd: string;
  onSend: (text: string) => void;
}

/** Chat skey's session as held, else, for a pending chat, a stand-in under the same key: empty, or, once something is sent to it (store.queuePending), the brief's line still to come and the queued messages; undefined while neither. */
export function useChatSession(skey: string, pending?: Pending): Session | undefined {
  const held = store.useStore((st) => st.sessions[skey]);
  const queued = store.useStore((st) => (pending ? st.pendingQ?.[skey] : undefined));
  const host = pending?.host ?? "", agent = pending?.agent ?? "", cwd = pending?.cwd ?? "";
  const stand = useMemo(
    () => (pending ? { ...newSession("", agent, cwd, host), key: skey, ...(queued?.length ? { queued, items: [BRIEF_TO_COME] } : {}) } : undefined),
    [!!pending, skey, host, agent, cwd, queued], // eslint-disable-line react-hooks/exhaustive-deps
  );
  return held ?? stand;
}

/** A discussion's brief before its sub-agent exists: its folded line, in the place the brief takes (SessionTile briefLine: no text yet). */
const BRIEF_TO_COME: Item = { kind: "user", text: "", instr: { kind: "brief", from: "", file: "" } };

const latest = new Map<string, Set<(behavior: ScrollBehavior) => void>>();

/** A log of chat skey says how it goes back to its newest entry; the returned function stops it. */
export function onLatest(skey: string, f: (behavior: ScrollBehavior) => void): () => void {
  let s = latest.get(skey);
  if (!s) latest.set(skey, (s = new Set()));
  s.add(f);
  return () => {
    s.delete(f);
    if (!s.size) latest.delete(skey);
  };
}

/** Every log of chat skey on screen goes back to its newest entry (a send: aw4 i_1ma5cn4z63c0g8zeccvr6x). */
export function toLatest(skey: string, behavior: ScrollBehavior) {
  for (const f of latest.get(skey) ?? []) f(behavior);
}

/**
 * Chat skey's composer field on screen: its textarea carries data-chat
 * (its id is its mount's own, React's useId: two composers bind one chat,
 * a tile and its popout, a phone screen's foot and a tile behind it).
 * The one shown wins over one hidden; none, null.
 */
export function composerField(skey: string): HTMLTextAreaElement | null {
  const all = [...document.querySelectorAll<HTMLTextAreaElement>(`textarea[data-chat="${CSS.escape(skey)}"]`)];
  return all.find((t) => t.getClientRects().length > 0) ?? all[0] ?? null;
}

/** Puts the caret in chat skey's composer (a queued message taken back into it). */
export function focusComposer(skey: string) {
  composerField(skey)?.focus();
}
