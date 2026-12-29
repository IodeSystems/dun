// Close…: one way to finish a session (docs/dun-acp.md "Closing,
// archiving and deleting sessions"). The reasons as a choice list
// (forms/ChoiceList.tsx): one click, or 1–5, closes; the note can be
// typed first; the footer's "Review" shows the highlighted
// reason's default (or the person's last choice for it) until the person
// toggles it, and a toggled choice is remembered for the reason picked.
// In a row (the side bar's, the session list's) it is inline; elsewhere
// (the switcher's "Close this session…") a minimal dialog.

import { useState } from "react";
import { ChoiceList } from "../forms/ChoiceList";
import { sessionName } from "../hosts";
import { useDescendants } from "../model/chain";
import * as store from "../store";
import type { Session } from "../session";
import { closeCloseDialog, REASONS, rememberReview, reviewFor, useCloseDialog, type Reason } from "./close";

export interface CloseAskProps {
  title: string; // the session's name
  spawned?: string[]; // the sessions it spawned, every level: closing it closes them (the cascade)
  onClose: (reason: Reason, note: string, review: boolean) => Promise<boolean> | boolean | void;
  onCancel: () => void;
  autoFocus?: boolean;
}

/** The Close… prompt itself. */
export function CloseAsk({ title, spawned = [], onClose, onCancel, autoFocus = true }: CloseAskProps) {
  const [note, setNote] = useState("");
  const [hi, setHi] = useState<Reason>(REASONS[0].id);
  const [touched, setTouched] = useState<boolean | null>(null); // the person's toggle, if any
  const [busy, setBusy] = useState(false);
  const review = touched ?? reviewFor(hi);
  const pick = async (id: string) => {
    const r = id as Reason;
    const on = touched ?? reviewFor(r);
    if (touched !== null) rememberReview(r, touched);
    setBusy(true);
    try {
      await onClose(r, note.trim(), on);
    } finally {
      setBusy(false);
    }
  };
  return (
    <ChoiceList
      question={spawned.length ? `Close “${title}” and the ${spawned.length === 1 ? "session" : `${spawned.length} sessions`} it started (${spawned.join(", ")}) because…` : `Close “${title}” because…`}
      choices={REASONS.map((r) => ({ id: r.id, label: r.label }))}
      onPick={(id) => void pick(id)}
      onCancel={onCancel}
      onHighlight={(id) => setHi(id as Reason)}
      text={{ label: "Note (optional)", value: note, onChange: setNote }}
      busy={busy}
      autoFocus={autoFocus}
      footer={
        <label title="Review it in the background: one review of dun, one of the project; what they propose waits for you to approve">
          <input type="checkbox" checked={review} onChange={(e) => setTouched(e.target.checked)} />
          Review
        </label>
      }
    />
  );
}

/**
 * Close… for session key, closing it through the store; done is told when
 * it closed or was cancelled. stand: the session as a side bar row knows
 * it, for one the desk does not hold (a host's log row, a favorite).
 */
export function CloseSession({ skey, done, autoFocus, s: stand }: { skey: string; done: () => void; autoFocus?: boolean; s?: Session }) {
  const s = store.useStore((st) => st.sessions[skey]) ?? stand;
  const kids = useDescendants(s?.host ?? "", s?.agent ?? "", s?.id ?? "");
  if (!s) return null;
  return (
    <CloseAsk
      title={sessionName(s)}
      spawned={kids.map((k) => k.title)}
      autoFocus={autoFocus}
      onCancel={done}
      onClose={async (reason, note, review) => {
        const ok = await store.closeSession(skey, reason, note, review, stand);
        if (ok) done();
        return ok;
      }}
    />
  );
}

/** The minimal dialog, where the session's row is not visible. */
export function CloseDialog() {
  const key = useCloseDialog();
  if (!key) return null;
  return (
    <div className="scrim" onMouseDown={closeCloseDialog}>
      <div className="closeDialog" role="dialog" aria-modal="true" aria-label="Close session" onMouseDown={(e) => e.stopPropagation()}>
        <CloseSession skey={key} done={closeCloseDialog} />
      </div>
    </div>
  );
}
