// A chat's unsent draft: the text in its composer and its attachments,
// per chat (by its key, hosts.ts sessionKey). This module is the draft's
// one writer: every composer bound to a chat (tiles/ChatComposer.tsx)
// reads it here and writes it here, so two composers on one chat (a
// phone's foot under two views, a tile and its pop-out's) show one draft,
// a composer mounted again starts with it, and closing the chat's last
// window can tell whether anything was typed (emptyclose.ts). The text
// is kept in localStorage too, which a pop-out (popout.ts, another page
// of the same browser) shares and a reload reads; attachments only in
// this page's memory.

import { useSyncExternalStore } from "react";
import type { Attachment } from "./attach";

const PREFIX = "dun-acp.draft.";

/** A chat's draft: what is typed, and what is attached. */
export interface Draft {
  text: string;
  atts: Attachment[];
}

const NONE: Attachment[] = [];
const mem = new Map<string, Draft>(); // read once from localStorage, then this page's copy
const subs = new Map<string, Set<() => void>>();

function storage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

function tell(key: string) {
  for (const f of subs.get(key) ?? []) f();
}

/** Chat key's draft. The same object until it changes. */
export function draftOf(key: string): Draft {
  let d = mem.get(key);
  if (!d) {
    d = { text: storage()?.getItem(PREFIX + key) ?? "", atts: NONE };
    mem.set(key, d);
  }
  return d;
}

/** Writes chat key's draft: its text, and its attachments when given. */
export function setDraft(key: string, text: string, atts?: Attachment[]) {
  const was = draftOf(key);
  const next = { text, atts: atts ?? was.atts };
  if (next.text === was.text && next.atts === was.atts) return;
  mem.set(key, next);
  const ls = storage();
  if (ls && next.text !== was.text) {
    try {
      if (text.trim()) ls.setItem(PREFIX + key, text);
      else ls.removeItem(PREFIX + key);
    } catch {
      /* full or off: this page's copy still has it */
    }
  }
  tell(key);
}

/** Chat key's draft, drawn: a composer's render reads it here. */
export function useDraft(key: string): Draft {
  return useSyncExternalStore(
    (f) => {
      let s = subs.get(key);
      if (!s) subs.set(key, (s = new Set()));
      s.add(f);
      return () => {
        s.delete(f);
        if (!s.size) subs.delete(key);
      };
    },
    () => draftOf(key),
    () => draftOf(key),
  );
}

/** Chat key's draft text, "" for none. */
export function draftText(key: string): string {
  return draftOf(key).text;
}

/** Whether chat key has unsent text or an attachment, in any window of this browser. */
export function hasDraft(key: string): boolean {
  const d = draftOf(key);
  return d.atts.length > 0 || d.text.trim() !== "" || (storage()?.getItem(PREFIX + key) ?? "").trim() !== "";
}

/** Forgets chat key's draft (the chat is gone, or the draft was sent). */
export function dropDraft(key: string) {
  const had = mem.has(key);
  mem.delete(key);
  storage()?.removeItem(PREFIX + key);
  if (had) tell(key);
}
