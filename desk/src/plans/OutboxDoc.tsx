// An outbox item as the person reviews it (docs/dun-acp.md "Outbox"; Carl
// 2026-12-17: "anything without a draft like a slack message, goes through
// text review"): what it answers, then the draft's link at its version, or
// the text itself, editable in place (each saved edit is a revision the
// gateway keeps, POST /plans/revise: the owner is given the approved one);
// the owner's why; and what of the session's calls the publish gate cannot
// see. Plain lines, no boxes.

import { useEffect, useRef, useState, type MutableRefObject } from "react";
import { DocumentPane, type Passage } from "../artifact/DocumentPane";
import { askCopy } from "./askcopy";
import { reviseAsk, type PlanAsk } from "./plans";

export function OutboxDoc({
  a,
  saveRef,
  onQuote,
  marks,
  showWhy = true,
}: {
  a: PlanAsk;
  /** Set to what saves an unsaved edit: the answer bar calls it before Approve and send. */
  saveRef?: MutableRefObject<(() => Promise<void>) | undefined>;
  onQuote?: (p: Passage) => void;
  marks?: { from: number; to: number; outdated: boolean }[];
  showWhy?: boolean;
}) {
  const o = a.outbox!;
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(o.text ?? "");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const dirty = editing && text !== (o.text ?? "");
  const save = async () => {
    if (!dirty) {
      setEditing(false);
      return;
    }
    setBusy(true);
    try {
      await reviseAsk(a.host, a.id, text);
      setEditing(false);
      setErr("");
    } catch (e) {
      setErr(String((e as Error).message || e));
      throw e;
    } finally {
      setBusy(false);
    }
  };
  const live = useRef(save);
  live.current = save;
  useEffect(() => {
    if (!saveRef) return;
    saveRef.current = () => live.current();
    return () => void (saveRef.current = undefined);
  }, [saveRef]);
  const copy = askCopy(a);
  return (
    <div className="obDoc">
      {(o.inReplyTo || a.inReplyTo) && <p className="obReply">In reply to {o.inReplyTo || a.inReplyTo}</p>}
      {o.mode === "draft" ? (
        <p className="obDraft">
          <a href={o.link} target="_blank" rel="noreferrer" className="plLink">
            {o.link}
          </a>{" "}
          <span className="muted">at version {o.version}</span>
        </p>
      ) : editing ? (
        <div className="obEdit">
          <label className="plNote">
            <span className="sr">The text to send</span>
            <textarea rows={Math.min(12, Math.max(3, text.split("\n").length + 1))} value={text} onChange={(e) => setText(e.target.value)} disabled={busy} />
          </label>
          <p className="obEditActs">
            <button type="button" className="docLink" onClick={() => (setText(o.text ?? ""), setEditing(false))} disabled={busy}>
              Cancel
            </button>
            <button type="button" className="docLink" onClick={() => void save().catch(() => {})} disabled={busy}>
              Save
            </button>
          </p>
        </div>
      ) : (
        <>
          {copy && <DocumentPane doc={copy} host={a.host} cwd={a.cwd} onQuote={onQuote} marks={marks} />}
          <button type="button" className="docLink obEditBtn" onClick={() => (setText(o.text ?? ""), setEditing(true))}>
            Edit
          </button>
        </>
      )}
      {err && <p className="plErr">{err}</p>}
      {showWhy && a.why && <p className="obWhy">Why: {a.why}</p>}
      {o.ungated.length > 0 && <p className="obUngated">The publish gate does not see {o.ungated.join("; ")}.</p>}
    </div>
  );
}
