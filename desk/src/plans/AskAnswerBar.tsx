// An ask's answer controls (plans.ts answerBody; POST /plans/answer): by
// its kind, the options and the person's own words, a note with Ask for
// changes and Approve, a note with Choose (the pick is the document
// pane's), or a text. The primary action on the right. Once sent, the
// gateway's word ("step 8: you approved revision 3 of mail.txt").

import { useState } from "react";
import { answerAsk, answerBody, AnswerError, type PlanAsk } from "./plans";

export function AskAnswerBar({ a, pick, onSent }: { a: PlanAsk; pick?: number; onSent?: (said: string) => void }) {
  const [choice, setChoice] = useState<string | undefined>();
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const [err, setErr] = useState("");
  const send = async (v: { approve?: boolean }) => {
    const b = answerBody(a, { choice, pick, note, ...v });
    if (typeof b === "string") {
      setErr(b);
      return;
    }
    setBusy(true);
    setErr("");
    try {
      const s = await answerAsk(a.host, b);
      setSaid(s);
      onSent?.(s);
    } catch (e) {
      setErr(e instanceof AnswerError && e.gone ? "Already answered or cancelled." : String((e as Error).message || e));
    } finally {
      setBusy(false);
    }
  };
  if (said)
    return (
      <p className="plSaid" role="status">
        Sent: {said}
      </p>
    );
  const noteField = (label: string, rows = 2) => (
    <label className="plNote">
      <span className="sr">{label}</span>
      <textarea rows={rows} placeholder={label} value={note} onChange={(e) => setNote(e.target.value)} disabled={busy} />
    </label>
  );
  return (
    <div className="plBar">
      {a.kind === "answer" && (
        <>
          <ul className="plOpts" role="listbox" aria-label="Options">
            {a.options.map((o) => (
              <li key={o.label} role="option" aria-selected={choice === o.label}>
                <button type="button" className={"plOpt" + (choice === o.label ? " on" : "")} onClick={() => setChoice(choice === o.label ? undefined : o.label)} disabled={busy}>
                  <span className="plOptLabel">
                    {o.label}
                    {a.recommend === o.label && <span className="plRec"> (Recommended)</span>}
                  </span>
                  {o.detail && <span className="plOptDetail">{o.detail}</span>}
                </button>
              </li>
            ))}
          </ul>
          {noteField("Your own words", 1)}
        </>
      )}
      {a.kind === "approve" && noteField("Note for the owner")}
      {a.kind === "choose" && noteField("Note (optional)", 1)}
      {a.kind === "text" && noteField("Your answer", 3)}
      <div className="plActs">
        {err && <span className="plErr">{err}</span>}
        {a.kind === "approve" ? (
          <>
            <button type="button" onClick={() => void send({ approve: false })} disabled={busy} title="Send it back to the owner with your note">
              Ask for changes
            </button>
            <button type="button" className="primary" onClick={() => void send({ approve: true })} disabled={busy} title={a.rev > 0 ? `Approve revision ${a.rev}, as shown` : "Approve it as shown"}>
              Approve
            </button>
          </>
        ) : (
          <button type="button" className="primary" onClick={() => void send({})} disabled={busy}>
            {a.kind === "choose" ? "Choose" : "Send"}
          </button>
        )}
      </div>
    </div>
  );
}
