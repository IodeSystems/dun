// An ask's answer controls (plans.ts answerBody; POST /plans/answer), one
// row of actions with the primary on the right, Reject on the left of
// every kind (its reason optional: with one, the owner revises and the
// ask returns; with none, the owner drops it or finds another way), and
// Discuss beside it, which opens the session that asked (its chat):
// - choose, of options: the options as large targets; the person's own
//   words behind "Other…", not always shown; of images: Choose (the pick
//   is the document pane's);
// - clarify, with readings: each with what it would do, and the routes: a
//   reading or "Other…" decides it here; "Ask <the requester>" or "Ask
//   someone else…" (a name) has it asked, an outbox item to them; with
//   none, the answer's words;
// - approve: Approve;
// - outbox: "Approve and send" on the right.
// Once sent, the gateway's word ("step 8: you approved mail.txt").

import { useState } from "react";
import { answerAsk, answerBody, AnswerError, hasReadings, picksImages, type AnswerInput, type PlanAsk } from "./plans";

const OTHER = "\u0000other";
const ASK_REQ = "\u0000requester";
const ASK_ELSE = "\u0000else";

/** Whom "Ask the requester" names: the decides line's name when it is someone's, else the requester. */
export function requesterOf(a: PlanAsk): string {
  const d = (a.decides ?? "").trim();
  return d && !["you", "requester", "findable"].includes(d.toLowerCase()) ? d : "the requester";
}

export function AskAnswerBar({ a, pick, onSent, onDiscuss, beforeApprove }: { a: PlanAsk; pick?: number; onSent?: (said: string) => void; onDiscuss?: () => void; beforeApprove?: () => Promise<void> }) {
  const [choice, setChoice] = useState<string | undefined>();
  const [note, setNote] = useState("");
  const [who, setWho] = useState("");
  const [rejecting, setRejecting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const [err, setErr] = useState("");
  const send = async (v: AnswerInput) => {
    const b = answerBody(a, v);
    if (typeof b === "string") {
      setErr(b);
      return;
    }
    setBusy(true);
    setErr("");
    try {
      if (b.approve && beforeApprove) await beforeApprove();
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
  const field = (label: string, value: string, set: (v: string) => void, rows = 2) => (
    <label className="plNote">
      <span className="sr">{label}</span>
      <textarea rows={rows} placeholder={label} value={value} onChange={(e) => set(e.target.value)} disabled={busy} />
    </label>
  );
  if (rejecting)
    return (
      <div className="plBar">
        {field("Why (optional): with a reason the owner revises it", note, setNote)}
        <div className="plActs">
          {err && <span className="plErr">{err}</span>}
          <button type="button" onClick={() => setRejecting(false)} disabled={busy}>
            Back
          </button>
          <button type="button" className="primary" onClick={() => void send({ reject: true, note })} disabled={busy}>
            Reject
          </button>
        </div>
      </div>
    );

  const opt = (key: string, label: React.ReactNode, detail?: string) => (
    <li key={key} role="option" aria-selected={choice === key}>
      <button type="button" className={"plOpt" + (choice === key ? " on" : "")} onClick={() => setChoice(choice === key ? undefined : key)} disabled={busy}>
        <span className="plOptLabel">{label}</span>
        {detail && <span className="plOptDetail">{detail}</span>}
      </button>
    </li>
  );
  const options = (what: string) => (
    <ul className="plOpts" role="listbox" aria-label={what}>
      {a.options.map((o) =>
        opt(
          o.label,
          <>
            {o.label}
            {a.recommend === o.label && <span className="plRec"> (Recommended)</span>}
          </>,
          o.detail,
        ),
      )}
      {opt(OTHER, "Other…")}
      {hasReadings(a) && opt(ASK_REQ, "Ask " + requesterOf(a), "an outbox item to them; the step waits on their reply")}
      {hasReadings(a) && opt(ASK_ELSE, "Ask someone else…")}
    </ul>
  );
  // What the chosen option sends.
  const picked = (): AnswerInput => {
    if (choice === OTHER) return { note };
    if (choice === ASK_REQ) return { ask: requesterOf(a), note };
    if (choice === ASK_ELSE) return { ask: who, note };
    return { choice, note: "" };
  };
  const reject = (
    <button type="button" onClick={() => setRejecting(true)} disabled={busy} title="Send it back to the owner; a reason is optional">
      Reject
    </button>
  );
  return (
    <div className="plBar">
      {a.kind === "clarify" && a.decides && (
        <p className="plDecides">
          Whose call: {a.decides}
          {a.decidesWhy ? " · " + a.decidesWhy : ""}
        </p>
      )}
      {((a.kind === "choose" && !picksImages(a)) || hasReadings(a)) && options(a.kind === "clarify" ? "Readings and routes" : "Options")}
      {choice === OTHER && field(a.kind === "clarify" ? "Your own reading" : "Your own words", note, setNote)}
      {choice === ASK_ELSE && (
        <label className="plNote">
          <span className="sr">Who to ask</span>
          <input type="text" placeholder="Who to ask" value={who} onChange={(e) => setWho(e.target.value)} disabled={busy} />
        </label>
      )}
      {a.kind === "clarify" && !hasReadings(a) && field("Your answer", note, setNote, 3)}
      <div className="plActs">
        {err && <span className="plErr">{err}</span>}
        {reject}
        {onDiscuss && (
          <button type="button" onClick={onDiscuss} disabled={busy} title="Talk it over with the session that asked">
            Discuss
          </button>
        )}
        <span className="plGap" />
        {a.kind === "approve" ? (
          <button type="button" className="primary" onClick={() => void send({ approve: true })} disabled={busy} title="Approve it as shown">
            Approve
          </button>
        ) : a.kind === "outbox" ? (
          <button type="button" className="primary" onClick={() => void send({ approve: true })} disabled={busy} title={a.outbox?.mode === "draft" ? "Its owner publishes the draft at this version, and nothing else" : "Its owner sends exactly these words"}>
            Approve and send
          </button>
        ) : picksImages(a) ? (
          <button type="button" className="primary" onClick={() => void send({ pick })} disabled={busy}>
            Choose
          </button>
        ) : (
          <button type="button" className="primary" onClick={() => void send(a.kind === "clarify" && !hasReadings(a) ? { note } : picked())} disabled={busy}>
            Send
          </button>
        )}
      </div>
    </div>
  );
}
