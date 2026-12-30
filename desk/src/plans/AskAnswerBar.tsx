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
//   someone else…" (a name) has it asked; with none, the answer's words;
// - model (dund's ask: a spawn's move to a costlier model): Deny on the
//   left; Allow for this session, and Allow once, the primary, on the right;
// - approve (a document, a proposal): Approve; a session review's
//   proposal approves the items ticked (items), by number; a harness
//   review's is "Report to <the tracker>": Report a bug opens prefilled
//   with the items ticked (friction.ts), and only the report the person
//   sends from there approves them, its ref in the answer. Where reports
//   are not set up: that, and Copy; nothing is sent.
// Once sent, the gateway's word ("step 8: you approved mail.txt").

import { useEffect, useState } from "react";
import { MessageBox } from "../forms/MessageBox";
import { openBug } from "../debug/BugDialog";
import { info, type Info } from "../debug/reports";
import { frictionReport } from "./friction";
import { answerAsk, answerBody, AnswerError, hasReadings, isProposal, isStale, MODEL_DENY, MODEL_ONCE, MODEL_SESSION, picksImages, refreshPlans, withdrawAsk, type AnswerInput, type PlanAsk } from "./plans";

const OTHER = "\u0000other";
const ASK_REQ = "\u0000requester";
const ASK_ELSE = "\u0000else";

/** Whom "Ask the requester" names: the decides line's name when it is someone's, else the requester. */
export function requesterOf(a: PlanAsk): string {
  const d = (a.decides ?? "").trim();
  return d && !["you", "requester", "findable"].includes(d.toLowerCase()) ? d : "the requester";
}

export function AskAnswerBar({ a, pick, items, onSent, onDiscuss, inTab, unread }: { a: PlanAsk; pick?: number; /** Its document was revised on screen and the person has not read the new text yet (askcopy.ts useShownCopy): Approve waits. */ unread?: boolean; /** A review's: the items ticked (none given: all). */ items?: number[]; onSent?: (said: string) => void; onDiscuss?: () => void; /** A resource tab's (artifact/ResourceWin.tsx): no Send back or Reject (words in its chat's composer are that: docs/product.md "A proposal's answer is read by its own chat"); Withdraw a quiet text action; Approve the one filled action, on the right. */ inTab?: boolean }) {
  const [choice, setChoice] = useState<string | undefined>();
  const [note, setNote] = useState("");
  const [who, setWho] = useState("");
  const [rejecting, setRejecting] = useState(false);
  const [withdrawing, setWithdrawing] = useState(false);
  // An approval refused because the proposal changed since it was shown:
  // what changed, and the version now on screen to approve again.
  const [stale, setStale] = useState<{ said: string; from: number } | null>(null);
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
      const s = await answerAsk(a.host, b, a);
      setSaid(s);
      onSent?.(s);
    } catch (e) {
      if (isStale(e)) {
        setStale({ said: staleWords((e as Error).message), from: a.version ?? 1 });
        void refreshPlans(a.host, true); // the version now, to read and approve again
      } else setErr(e instanceof AnswerError && e.gone ? "Already answered or cancelled." : String((e as Error).message || e));
    } finally {
      setBusy(false);
    }
  };
  const withdraw = async () => {
    if (!note.trim()) {
      setErr("Say why, in a line: the agent reads it");
      return;
    }
    setBusy(true);
    setErr("");
    try {
      const s = await withdrawAsk(a.host, a.id, note.trim(), a);
      setSaid(s);
      onSent?.(s);
    } catch (e) {
      setErr(e instanceof AnswerError && e.gone ? "Already answered or withdrawn." : String((e as Error).message || e));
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
  // The words: the composer's keys (Enter sends the answer, Shift+Enter a new line).
  const field = (label: string, value: string, set: (v: string) => void, onSend: () => void, rows = 2) => (
    <label className="plNote">
      <span className="sr">{label}</span>
      <MessageBox rows={rows} placeholder={label} value={value} onChange={set} onSend={() => !busy && onSend()} disabled={busy} />
    </label>
  );
  if (withdrawing)
    return (
      <div className="plBar">
        {field("Why withdraw it (one line, for the agent)", note, setNote, () => void withdraw())}
        <div className="plActs">
          {err && <span className="plErr">{err}</span>}
          <button type="button" className={inTab ? "plQuiet" : undefined} onClick={() => setWithdrawing(false)} disabled={busy}>
            Back
          </button>
          <button type="button" className="primary" onClick={() => void withdraw()} disabled={busy || !note.trim()}>
            Withdraw
          </button>
        </div>
      </div>
    );
  if (rejecting)
    return (
      <div className="plBar">
        {field("Why (optional): with a reason the owner revises it", note, setNote, () => void send({ reject: true, note }))}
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

  if (a.kind === "model")
    return (
      <div className="plBar">
        <div className="plActs">
          {err && <span className="plErr">{err}</span>}
          <button type="button" onClick={() => void send({ choice: MODEL_DENY })} disabled={busy} title="The sub-agent is not started on this model">
            {MODEL_DENY}
          </button>
          <span className="plGap" />
          <button type="button" onClick={() => void send({ choice: MODEL_SESSION })} disabled={busy} title="This move, for the rest of this session">
            {MODEL_SESSION}
          </button>
          <button type="button" className="primary" onClick={() => void send({ choice: MODEL_ONCE })} disabled={busy} title="This move, this once">
            {MODEL_ONCE}
          </button>
        </div>
      </div>
    );

  const opt = (key: string, label: React.ReactNode, detail?: string, brief?: { pros?: string; cons?: string; risks?: string }) => (
    <li key={key} role="option" aria-selected={choice === key}>
      <button type="button" className={"plOpt" + (choice === key ? " on" : "")} onClick={() => setChoice(choice === key ? undefined : key)} disabled={busy}>
        <span className="plOptLabel">{label}</span>
        {detail && <span className="plOptDetail">{detail}</span>}
        {/* The briefing's pros, cons and risks of it, here and not in a list of their own above (the options were said twice). */}
        {(["pros", "cons", "risks"] as const).map((k) =>
          brief?.[k] ? (
            <span key={k} className="plOptDetail">
              <span className="plBriefK">{k}</span> {brief[k]}
            </span>
          ) : null,
        )}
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
          a.brief?.options.find((b) => b.label === o.label),
        ),
      )}
      {opt(OTHER, "Other…")}
      {hasReadings(a) && opt(ASK_REQ, "Ask " + requesterOf(a), "the owner asks them; the step waits on their reply")}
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
  // Send waits for something to send: a pick, or the words its field asks for
  // (the walks found it live before any option was chosen).
  const v = a.kind === "clarify" && !hasReadings(a) ? { note } : picked();
  const ready = typeof answerBody(a, v) !== "string";
  const reject = (
    <button type="button" onClick={() => setRejecting(true)} disabled={busy} title="Send it back to the owner; a reason is optional">
      Reject
    </button>
  );
  const changed = stale && (a.version ?? 1) > stale.from;
  return (
    <div className="plBar">
      {stale && (
        <div className="plStale" role="alert">
          <p>{changed ? `It changed to v${a.version} while you read it. Read it again; Approve approves what is shown now.` : "It changed while you read it. Loading the new version…"}</p>
          {stale.said && <p className="plStaleWhat">{stale.said}</p>}
        </div>
      )}
      {unread && (
        <p className="plStale" role="status">
          Revised while you read it. Open what changed, or read the new text, to approve it.
        </p>
      )}
      {a.kind === "clarify" && a.decides && (
        <p className="plDecides">
          Whose call: {a.decides}
          {a.decidesWhy ? " · " + a.decidesWhy : ""}
        </p>
      )}
      {((a.kind === "choose" && !picksImages(a)) || hasReadings(a)) && options(a.kind === "clarify" ? "Readings and routes" : "Options")}
      {choice === OTHER && field(a.kind === "clarify" ? "Your own reading" : "Your own words", note, setNote, () => void send(picked()))}
      {choice === ASK_ELSE && (
        <label className="plNote">
          <span className="sr">Who to ask</span>
          <input type="text" placeholder="Who to ask" value={who} onChange={(e) => setWho(e.target.value)} disabled={busy} />
        </label>
      )}
      {a.kind === "clarify" && !hasReadings(a) && field("Your answer", note, setNote, () => void send({ note }), 3)}
      <div className="plActs">
        {err && <span className="plErr">{err}</span>}
        {!inTab && reject}
        {onDiscuss && (
          <button type="button" onClick={onDiscuss} disabled={busy} title={a.review ? "Talk it over in a session of its own; it approves nothing" : "Talk it over with the session that asked"}>
            Discuss
          </button>
        )}
        <span className="plGap" />
        {isProposal(a) && !a.review && (
          <button type="button" className={inTab ? "plQuiet" : undefined} onClick={() => setWithdrawing(true)} disabled={busy} title="Take it back: its step is dropped and the agent told why">
            Withdraw
          </button>
        )}
        {a.review?.kind === "harness" ? (
          <HarnessReport a={a} items={items ?? a.review.items.map((i) => i.n)} busy={busy} send={send} />
        ) : a.review ? (
          <ReviewApprove a={a} items={items ?? a.review.items.map((i) => i.n)} busy={busy} send={send} />
        ) : a.kind === "approve" ? (
          <button type="button" className="primary" onClick={() => void send({ approve: true })} disabled={busy || (!!stale && !changed) || !!unread} title={(a.artifacts?.length ?? 0) > 0 ? "Approve these artifacts, as shown, for this use" : "Approve it as shown"}>
            Approve
          </button>
        ) : picksImages(a) ? (
          <button type="button" className="primary" onClick={() => void send({ pick })} disabled={busy}>
            Choose
          </button>
        ) : (
          <button type="button" className="primary" onClick={() => void send(a.kind === "clarify" && !hasReadings(a) ? { note } : picked())} disabled={busy || !ready}>
            Send
          </button>
        )}
      </div>
    </div>
  );
}

/** What a stale refusal says changed: its "What changed:" lines, each "…revised by X, v1 → v2: <the delta>" cut to the delta. */
export function staleWords(msg: string): string {
  const m = /What changed:\n([\s\S]*?)\nRead it again/.exec(msg);
  if (!m) return "";
  return m[1]
    .split("\n")
    .map((l) => l.replace(/^proposal \S+ \(step [^)]*\) /, ""))
    .join("\n");
}

/** A review's Approve: the items ticked, "Approve" when all are, "Approve 2 of 3" when some. */
function ReviewApprove({ a, items, busy, send }: { a: PlanAsk; items: number[]; busy: boolean; send: (v: AnswerInput) => Promise<void> }) {
  const all = a.review!.items.length;
  const label = items.length === all ? "Approve" : `Approve ${items.length} of ${all}`;
  return (
    <button type="button" className="primary" onClick={() => void send({ approve: true, items })} disabled={busy || items.length === 0} title={`Submit the ticked items: ${a.use ?? ""}`}>
      {label}
    </button>
  );
}

/** A harness review's: "Report to <the tracker>" opens Report a bug with the friction report; with no tracker, Copy. */
function HarnessReport({ a, items, busy, send }: { a: PlanAsk; items: number[]; busy: boolean; send: (v: AnswerInput) => Promise<void> }) {
  const [inf, setInf] = useState<Info | null>(null);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    let live = true;
    void info().then(
      (i) => live && setInf(i),
      () => live && setInf({ available: false }),
    );
    return () => {
      live = false;
    };
  }, []);
  const rep = () => frictionReport(a.review!, items);
  if (inf && !inf.available)
    return (
      <>
        <span className="plErr" role="status">
          Bug reports are not set up here
        </span>
        <button
          type="button"
          className="primary"
          disabled={items.length === 0}
          onClick={() =>
            void navigator.clipboard.writeText(rep().text).then(
              () => setCopied(true),
              () => {},
            )
          }
          title="Copy the items ticked as text, to send another way"
        >
          {copied ? "Copied" : "Copy"}
        </button>
      </>
    );
  return (
    <button
      type="button"
      className="primary"
      disabled={busy || !inf || items.length === 0}
      title="Read the report, edit it if you like, and send it"
      onClick={() => openBug(undefined, { ...rep(), onFiled: (f) => void send({ approve: true, items, report: { issue: f.issue, url: f.url } }) })}
    >
      {inf?.label ? `Report to ${inf.label}` : "Report"}
    </button>
  );
}
