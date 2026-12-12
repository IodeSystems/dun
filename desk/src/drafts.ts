// A session's unsent draft: the text in its message box, kept per session
// (by its key, hosts.ts sessionKey) so a tile opened again for it starts
// with it, after a reload too, and so closing the session's last window
// can tell whether anything was typed (emptyclose.ts). The text is kept
// in localStorage, which a pop-out (popout.ts, another page of the same
// browser) shares; attachments only in memory, by count.

const PREFIX = "dun-acp.draft.";

const atts = new Map<string, number>(); // attachments in this page's tiles

function storage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

/** Keeps session key's draft: its text and how many attachments it has. */
export function setDraft(key: string, text: string, attachments = 0) {
  if (attachments > 0) atts.set(key, attachments);
  else atts.delete(key);
  const ls = storage();
  if (!ls) return;
  try {
    if (text.trim()) ls.setItem(PREFIX + key, text);
    else ls.removeItem(PREFIX + key);
  } catch {
    /* full or off: the tile's memory still has it */
  }
}

/** Session key's draft text, "" for none. */
export function draftText(key: string): string {
  return storage()?.getItem(PREFIX + key) ?? "";
}

/** Whether session key has unsent text or an attachment, in any window of this browser. */
export function hasDraft(key: string): boolean {
  return (atts.get(key) ?? 0) > 0 || draftText(key).trim() !== "";
}

/** Forgets session key's draft (the session is gone). */
export function dropDraft(key: string) {
  atts.delete(key);
  storage()?.removeItem(PREFIX + key);
}
