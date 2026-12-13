// An ```ask or ```quiz fence in an agent's message, drawn as the desk's
// asks are (docs/dun-acp.md "Asking the person: one choice list"): one
// question with one answer is a choice list (forms/ChoiceList.tsx), a
// click or its number answering, its "Other: ___" a "Something else…"
// row; several questions, several picks or typed answers keep their
// fields, with Send at the bottom right. Answered, it folds to one line,
// "question · you chose answer" (a quiz's marked right or wrong), which a
// click opens to the whole form, read-only. flowdown reads the
// fence (its quiz model: questions, choices, blanks, the right answers);
// the desk draws it and sends the answer as the person's next message
// (answers.ts), which is also how it is shown answered after a reload.
// Loaded only when a message holds such a fence (Markdown.tsx).

import { useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { readForm, type QuizForm, type QuizKind } from "@localix-ai/flowdown/quiz";
import { answerMessage, answersOf, draftError, firstDrafts, formAnswers, formLabel, otherLabel, type Draft } from "./answers";
import { Answered, ChoiceList } from "../forms/ChoiceList";
import { FormHostContext, ItemAt } from "./formhost";
import "../forms/forms.css";

interface Node {
  type: string;
  children?: Node[];
  position?: { start: { offset?: number }; end: { offset?: number } };
}

/** The Markdown of a part of the fence (its intro, a question's words, an explanation), cut from its body. */
function sliceOf(body: string, blocks: Node[] | undefined): string {
  const first = blocks?.[0]?.position?.start.offset;
  const last = blocks?.at(-1)?.position?.end.offset;
  return first === undefined || last === undefined ? "" : body.slice(first, last).trim();
}

interface Parts {
  intro: string[];
  questions: { prompt: string; explain: string }[];
}

/** The fence's Markdown around its questions, by the tree flowdown made of it. */
function partsOf(body: string, root: Node): Parts {
  const out: Parts = { intro: [], questions: [] };
  for (const c of root.children ?? []) {
    if (c.type === "quizIntro") out.intro.push(sliceOf(body, c.children));
    if (c.type !== "quizQuestion") continue;
    const part = (t: string) => sliceOf(body, c.children?.find((x) => x.type === t)?.children);
    out.questions.push({ prompt: part("quizPrompt"), explain: part("quizExplain") });
  }
  return out;
}

export interface MdFormProps {
  kind: QuizKind;
  body: string;
  meta: string;
  /** The fence is still being written: shown, not yet answered. */
  growing: boolean;
  /** Draws a part of the fence as Markdown (the message's own renderer). */
  md: (text: string) => ReactNode;
  /** What shows when the fence holds no question: the code it is. */
  fallback: ReactNode;
}

export default function MdForm({ kind, body, meta, growing, md, fallback }: MdFormProps) {
  const read = useMemo(() => {
    try {
      const r = readForm(kind, body, meta);
      return r && { form: r.form, parts: partsOf(body, r.node as Node) };
    } catch {
      return null;
    }
  }, [kind, body, meta]);
  if (!read) return <>{fallback}</>;
  // A form starts again when it becomes another (a fence still growing).
  return <FormView key={read.form.id + ":" + read.form.questions.length} form={read.form} parts={read.parts} growing={growing} md={md} />;
}

function FormView({ form, parts, growing, md }: { form: QuizForm; parts: Parts; growing: boolean; md: (t: string) => ReactNode }) {
  const host = useContext(FormHostContext);
  const at = useContext(ItemAt);
  const label = formLabel(form);
  const kept = useMemo(() => (host && at >= 0 ? formAnswers(form, host.after(at, label)) : null), [host, at, form, label]);
  const [drafts, setDrafts] = useState<Draft[]>(() => firstDrafts(form));
  const [sent, setSent] = useState<string | null>(null);
  const [tried, setTried] = useState(false);
  const root = useRef<HTMLFormElement>(null);

  const answered = !!kept || sent !== null;
  // Answered: the choices as the message that answered it says them.
  const shown: Draft[] = kept ? form.questions.map((q) => kept.find((a) => a.question === q.id) ?? { choice: [], text: "" }) : drafts;
  const live = !answered && !growing && !!host?.send;
  const errs = form.questions.map((q, i) => draftError(q, shown[i] ?? { choice: [], text: "" }));
  const ok = errs.every((e) => e === null);
  const set = (i: number, d: Draft) => setDrafts((all) => all.map((x, j) => (j === i ? d : x)));
  const marks = form.kind === "quiz" && answered;
  const verdicts = marks ? answersOf(form, shown).map((a) => a.correct) : [];

  const submit = () => {
    if (!live) return;
    setTried(true);
    if (!ok) {
      root.current?.querySelector<HTMLElement>("[aria-invalid=true] input, input[aria-invalid=true]")?.focus();
      return;
    }
    const text = answerMessage(form, answersOf(form, drafts));
    setSent(text);
    host!.send!(text);
  };

  const several = form.questions.length > 1;
  const id = `mdf-${at}-${form.id}`;
  const q0 = form.questions[0];
  // One question, one answer, open: a choice list.
  if (!answered && !several && q0 && q0.answer === "one" && host?.send) {
    const other = q0.options.find((o) => o.other);
    const d = drafts[0] ?? { choice: [], text: "" };
    const send = (dr: Draft) => {
      if (!live) return;
      const text = answerMessage(form, answersOf(form, [dr]));
      setSent(text);
      host!.send!(text);
    };
    return (
      <div className="mdForm">
        <ChoiceList
          label={label}
          question={form.title || q0.text || label}
          context={
            <>
              {parts.intro.filter(Boolean).map((t, i) => (
                <div key={"i" + i} className="mdfText">
                  {md(t)}
                </div>
              ))}
              {parts.questions[0]?.prompt && <div className="mdfText">{md(parts.questions[0].prompt)}</div>}
              {form.title && q0.text && q0.text !== form.title && <div className="ffLabel">{q0.text}</div>}
              {growing && <div className="chTime">being written…</div>}
            </>
          }
          choices={q0.options.filter((o) => !o.other).map((o) => ({ id: String(o.index), label: o.text }))}
          onPick={(i) => send({ choice: [Number(i)], text: "" })}
          busy={!live}
          autoFocus={false}
          text={
            other
              ? { label: (otherLabel(other.text) && otherLabel(other.text) !== "Other" ? otherLabel(other.text) : "Something else") + "…", row: true, value: d.text, onChange: (t) => set(0, { choice: [other.index], text: t.replace(/\n/g, " ") }), onSubmit: (t) => send({ choice: [other.index], text: t }) }
              : undefined
          }
        />
      </div>
    );
  }
  const whole = (
    <form
      ref={root}
      className={"ffAsk form mdForm" + (answered ? " answered" : "")}
      role="group"
      aria-label={label}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      {several && <div className="chTime">{form.questions.length} questions</div>}
      {growing && <div className="chTime">being written…</div>}
      {form.title && <div className="chQ">{form.title}</div>}
      {parts.intro.filter(Boolean).map((t, i) => (
        <div key={"i" + i} className="mdfText">
          {md(t)}
        </div>
      ))}
      {form.questions.map((q, i) => {
        const d = shown[i] ?? { choice: [], text: "" };
        const err = tried && !answered ? errs[i] : null;
        const name = `${id}-${i}`;
        const titled = several || q.text !== form.title;
        const prompt = parts.questions[i]?.prompt;
        const explain = parts.questions[i]?.explain;
        const verdict = verdicts[i];
        const legend = (
          <legend>
            {titled && <span className="ffLabel">{q.text || `Question ${i + 1}`}</span>}
            {verdict !== undefined && verdict !== null && <span className={"mdfVerdict " + (verdict ? "right" : "wrong")}>{verdict ? "right" : "wrong"}</span>}
          </legend>
        );
        const words = (placeholder: string, aria: string) => (
          <input
            type="text"
            aria-label={aria}
            placeholder={placeholder}
            aria-invalid={!!err}
            readOnly={!live}
            value={d.text}
            onChange={(e) => {
              const other = q.options.find((o) => o.other);
              const choice = other && !d.choice.includes(other.index) ? (q.answer === "many" ? [...d.choice, other.index] : [other.index]) : d.choice;
              set(i, { choice, text: e.target.value.replace(/\n/g, " ") });
            }}
          />
        );
        return (
          <fieldset key={q.id} className="ff" aria-invalid={!!err} disabled={!live && !answered}>
            {(titled || verdict !== undefined) && legend}
            {prompt && <div className="mdfText">{md(prompt)}</div>}
            {q.answer === "text" ? (
              <span className="ffOther">{words("Your answer", q.text || "Your answer")}</span>
            ) : (
              <div className="ffChoices" role={q.answer === "one" ? "radiogroup" : undefined}>
                {q.options.map((o) => {
                  const on = d.choice.includes(o.index);
                  const right = marks && o.correct === true;
                  return (
                    <label key={o.index} className={"ffChoice" + (on ? " on" : "") + (right ? " right" : "")}>
                      <input
                        type={q.answer === "many" ? "checkbox" : "radio"}
                        name={name}
                        checked={on}
                        disabled={!live}
                        onChange={(e) => {
                          if (q.answer === "many") set(i, { ...d, choice: e.target.checked ? [...d.choice, o.index] : d.choice.filter((x) => x !== o.index) });
                          else set(i, { choice: [o.index], text: o.other ? d.text : "" });
                        }}
                      />
                      <span>{o.other ? (otherLabel(o.text) && otherLabel(o.text) !== "Other" ? otherLabel(o.text) : "Something else") + "…" : o.text}</span>
                    </label>
                  );
                })}
              </div>
            )}
            {q.answer !== "text" && q.options.some((o) => o.other && d.choice.includes(o.index)) && (
              <span className="ffOther">{words("Your own answer", otherLabel(q.options.find((o) => o.other)!.text) || "Your own answer")}</span>
            )}
            {q.answer === "many" && live && <span className="ffDesc">Pick any.</span>}
            {err && (
              <span className="ffErr" role="alert">
                {err}
              </span>
            )}
            {marks && explain && <div className="mdfText mdfExplain">{md(explain)}</div>}
          </fieldset>
        );
      })}
      {!answered && (
        <div className="askButtons">
          {!host?.send ? <span className="ffDesc">Not answered.</span> : <span />}
          {host?.send && (
            <button type="submit" className="primary" disabled={growing} aria-disabled={tried && !ok} title="Send the answer as your next message">
              Send
            </button>
          )}
        </div>
      )}
    </form>
  );
  if (!answered) return whole;
  // Answered: one line; a click shows the whole form, read-only.
  const lines = answerMessage(form, answersOf(form, shown)).split("\n").slice(1).map((l) => l.replace(/^- /, ""));
  const said = several ? lines.join(" · ") : lines.map((l) => l.slice(l.indexOf(": ") + 2)).join(" · ");
  return (
    <div className="mdForm answered">
      <Answered question={label} answer={said}>
        {whole}
      </Answered>
    </div>
  );
}
