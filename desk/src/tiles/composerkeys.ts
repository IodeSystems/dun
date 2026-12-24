// The composer's keys, for every box the person writes a message in (the
// session's composer, tiles/SessionTile.tsx; an ask's answer,
// plans/AskAnswerBar.tsx, and the phone's ask composer; Carl 2026-12-17:
// "the asks input should reuse the composer ... lots of keyboard
// functionality missing"): Enter sends (not on a phone, whose Enter is a
// new line), Shift+Enter and Alt+Enter make a new line, Cmd/Ctrl+Enter
// sends now, Up on the first line walks the sent messages (history.ts),
// Up and Down step while walking. Nothing while an IME composes.

import type { KeyboardEvent } from "react";
import * as history from "./history";

export interface KeyBox {
  text: string;
  /** The new text and where the caret goes. */
  set: (text: string, caret: number) => void;
  phone: boolean;
  send: () => void;
  /** Cmd/Ctrl+Enter: send now (the composer's past a running turn); else send. */
  sendNow?: () => void;
  /** The walk through the history under way, if any (the box resets it when the person types). */
  walk: { current: history.Walk | null };
}

/**
 * Handles a key in a message box as the composer does. between: keys
 * taken after Cmd/Alt+Enter and before the rest (the composer's slash
 * menu); true when it took the key.
 */
export function composerKeys(e: KeyboardEvent<HTMLTextAreaElement>, b: KeyBox, between?: (e: KeyboardEvent<HTMLTextAreaElement>) => boolean) {
  if (e.nativeEvent.isComposing) return;
  const el = e.currentTarget;
  const caret = (at: number) => requestAnimationFrame(() => el.setSelectionRange(at, at));
  if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
    e.preventDefault();
    (b.sendNow ?? b.send)();
    return;
  }
  if (e.key === "Enter" && e.altKey) {
    e.preventDefault();
    const a = el.selectionStart ?? b.text.length;
    const z = el.selectionEnd ?? a;
    b.set(b.text.slice(0, a) + "\n" + b.text.slice(z), a + 1);
    caret(a + 1);
    return;
  }
  if (between?.(e)) return;
  if ((e.key === "ArrowUp" || e.key === "ArrowDown") && !e.altKey && !e.metaKey && !e.ctrlKey && !e.shiftKey) {
    // History only from the end of the text: anywhere else the caret moves
    // as in any text box (Carl 2026-12-23).
    const a = el.selectionStart ?? 0;
    const end = el.selectionEnd === a && a === b.text.length;
    if (!b.walk.current && e.key === "ArrowUp" && end && !b.text.includes("\n")) b.walk.current = new history.Walk(b.text);
    if (b.walk.current && end) {
      const v = e.key === "ArrowUp" ? b.walk.current.up() : b.walk.current.down();
      if (b.walk.current.home) b.walk.current = null; // back at what was typed
      e.preventDefault();
      if (v !== null) {
        b.set(v, v.length);
        caret(v.length);
      }
      return;
    }
  }
  if (e.key === "Enter" && !e.shiftKey && !b.phone) {
    e.preventDefault();
    b.send();
  }
}
