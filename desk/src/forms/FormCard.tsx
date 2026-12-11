// An agent's form (elicitation/create) in the session, where its
// permission questions appear: the fields, Submit on the right, Decline
// and Cancel on the left. The values live in this component only: a
// secret never reaches the store, the log or the console.

import { useEffect, useMemo, useRef, useState } from "react";
import type { Ask } from "../session";
import { askMetaOf, contentOf, countdown, customTyped, formOf, initialValues, RADIO_MAX, validate, type Field, type Form, type Values } from "./form";
import "./forms.css";

const OTHER = "\u0000other"; // the Other… entry of a select

/** agent: the session's agent's name; where: the session, "title (agent @ host)". */
export function FormCard({ ask, agent, where }: { ask: Ask; agent: string; where: string }) {
  const form = useMemo<Form>(() => {
    try {
      return formOf(ask.params);
    } catch {
      return { message: String(ask.params?.message ?? ""), fields: [], unusable: "The agent's form could not be read." };
    }
  }, [ask.params]);
  const meta = useMemo(() => askMetaOf(ask.params), [ask.params]);
  const [values, setValues] = useState<Values>(() => initialValues(form));
  const [otherOn, setOtherOn] = useState(false);
  const [tried, setTried] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const root = useRef<HTMLFormElement>(null);
  const otherInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (meta.deadline === undefined) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [meta.deadline]);
  // Focus the form when nothing else has the keyboard, so a person at the
  // keys can answer at once without the form taking it from the message bar.
  useEffect(() => {
    if (document.activeElement && document.activeElement !== document.body) return;
    root.current?.querySelector<HTMLElement>("input, select, textarea, button")?.focus({ preventScroll: true });
  }, []);
  useEffect(() => {
    if (!otherOn) return;
    otherInput.current?.focus({ preventScroll: true });
    // The field grew the card: keep its buttons in sight (on a phone they
    // would go under the message bar).
    root.current?.querySelector(".askButtons")?.scrollIntoView({ block: "nearest" });
  }, [otherOn]);

  const errs = validate(form, values);
  if (form.custom && otherOn && !customTyped(form, values)) errs[form.custom.field] = "Type your answer, or pick a choice";
  const ok = !form.unusable && Object.keys(errs).length === 0;
  const set = (name: string, v: Values[string]) => setValues((x) => ({ ...x, [name]: v }));
  const submit = () => {
    setTried(true);
    if (!ok) {
      root.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus();
      return;
    }
    ask.answer({ action: "accept", content: contentOf(form, values) });
  };
  const decline = () => ask.answer({ action: "decline" });
  const cancel = () => ask.answer({ action: "cancel" });

  const pickOther = (on: boolean, single: boolean) => {
    setOtherOn(on);
    if (!on && form.custom) set(form.custom.field, "");
    if (on && single && form.custom) set(form.custom.with, "");
  };

  const fieldView = (f: Field) => {
    if (form.custom && f.name === form.custom.field) return null; // shown with its choices
    const err = tried ? errs[f.name] : undefined;
    const id = `ff-${ask.rid ?? ""}-${f.name}`;
    const label = (
      <span className="ffLabel">
        {f.title}
        {f.required && <span className="ffReq" aria-label="required"> *</span>}
      </span>
    );
    const desc = f.description && <span className="ffDesc">{f.description}</span>;
    const errView = err && (
      <span className="ffErr" role="alert">
        {err}
      </span>
    );
    const withCustom = form.custom?.with === f.name;
    switch (f.kind) {
      case "choice": {
        const v = String(values[f.name] ?? "");
        if (f.choices.length > RADIO_MAX) {
          return (
            <label key={f.name} className="ff">
              {label}
              {desc}
              <select
                id={id}
                aria-invalid={!!err}
                value={otherOn ? OTHER : v}
                onChange={(e) => {
                  if (e.target.value === OTHER) return pickOther(true, true);
                  pickOther(false, true);
                  set(f.name, e.target.value);
                }}
              >
                <option value="">Choose…</option>
                {f.choices.map((c) => (
                  <option key={c.value} value={c.value}>
                    {c.label}
                    {meta.recommended.includes(c.value) ? " (recommended)" : ""}
                  </option>
                ))}
                {withCustom && <option value={OTHER}>Other…</option>}
              </select>
              {withCustom && otherView()}
              {errView}
            </label>
          );
        }
        return (
          <fieldset key={f.name} className="ff" aria-invalid={!!err}>
            <legend>{label}</legend>
            {desc}
            <div className="ffChoices" role="radiogroup">
              {f.choices.map((c) => (
                <label key={c.value} className={"ffChoice" + (v === c.value && !otherOn ? " on" : "")}>
                  <input
                    type="radio"
                    name={id}
                    value={c.value}
                    checked={v === c.value && !otherOn}
                    onChange={() => {
                      pickOther(false, true);
                      set(f.name, c.value);
                    }}
                  />
                  <span>{c.label}</span>
                  {meta.recommended.includes(c.value) && <span className="ffRec">recommended</span>}
                </label>
              ))}
              {withCustom && (
                <label className={"ffChoice" + (otherOn ? " on" : "")}>
                  <input type="radio" name={id} value={OTHER} checked={otherOn} onChange={() => pickOther(true, true)} />
                  <span>Other…</span>
                </label>
              )}
            </div>
            {withCustom && otherView()}
            {errView}
          </fieldset>
        );
      }
      case "multi": {
        const v = Array.isArray(values[f.name]) ? (values[f.name] as string[]) : [];
        return (
          <fieldset key={f.name} className="ff" aria-invalid={!!err}>
            <legend>{label}</legend>
            {desc}
            <div className="ffChoices">
              {f.choices.map((c) => (
                <label key={c.value} className={"ffChoice" + (v.includes(c.value) ? " on" : "")}>
                  <input type="checkbox" checked={v.includes(c.value)} onChange={(e) => set(f.name, e.target.checked ? [...v, c.value] : v.filter((x) => x !== c.value))} />
                  <span>{c.label}</span>
                  {meta.recommended.includes(c.value) && <span className="ffRec">recommended</span>}
                </label>
              ))}
              {withCustom && (
                <label className={"ffChoice" + (otherOn ? " on" : "")}>
                  <input type="checkbox" checked={otherOn} onChange={(e) => pickOther(e.target.checked, false)} />
                  <span>Other…</span>
                </label>
              )}
            </div>
            {withCustom && otherView()}
            {errView}
          </fieldset>
        );
      }
      case "boolean":
        return (
          <label key={f.name} className="ff ffBool">
            <input id={id} type="checkbox" checked={values[f.name] === true} onChange={(e) => set(f.name, e.target.checked)} />
            {label}
            {desc}
          </label>
        );
      case "number":
        return (
          <label key={f.name} className="ff">
            {label}
            {desc}
            <input
              id={id}
              type="number"
              inputMode={f.integer ? "numeric" : "decimal"}
              step={f.integer ? 1 : "any"}
              min={f.minimum}
              max={f.maximum}
              aria-invalid={!!err}
              value={String(values[f.name] ?? "")}
              onChange={(e) => set(f.name, e.target.value)}
            />
            {errView}
          </label>
        );
      case "text": {
        const type = f.secret ? "password" : f.format === "email" ? "email" : f.format === "uri" ? "url" : f.format === "date" ? "date" : f.format === "date-time" ? "datetime-local" : "text";
        return (
          <label key={f.name} className="ff">
            {label}
            {desc}
            {f.fallback && <span className="ffDesc">Asked as text: this desk does not know a “{f.fallback}” field.</span>}
            <input
              id={id}
              type={type}
              autoComplete={f.secret ? "new-password" : "off"}
              spellCheck={!f.secret}
              minLength={f.minLength}
              maxLength={f.maxLength}
              aria-invalid={!!err}
              value={String(values[f.name] ?? "")}
              onChange={(e) => set(f.name, e.target.value)}
            />
            {errView}
          </label>
        );
      }
    }
  };

  // The custom answer, below its choices: shown once Other… is picked,
  // or when it has words. Its words win over a single pick.
  function otherView() {
    const c = form.custom!;
    const cf = form.fields.find((x) => x.name === c.field);
    const words = String(values[c.field] ?? "");
    if (!otherOn && !words) return null;
    const err = tried ? errs[c.field] : undefined;
    return (
      <span className="ffOther">
        <input
          ref={otherInput}
          type="text"
          aria-label={cf?.title ?? "Your own answer"}
          placeholder={cf?.description ?? "Your own answer"}
          aria-invalid={!!err}
          value={words}
          onChange={(e) => {
            set(c.field, e.target.value);
            if (!otherOn) setOtherOn(true);
          }}
        />
        {err && (
          <span className="ffErr" role="alert">
            {err}
          </span>
        )}
      </span>
    );
  }

  const left = meta.deadline !== undefined ? meta.deadline - now : undefined;
  const question = meta.question ?? form.message;
  return (
    <form
      ref={root}
      className="ask form"
      role="group"
      aria-label="The agent asks"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          cancel();
        } else if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing && (e.target as HTMLElement).tagName !== "TEXTAREA" && (e.target as HTMLElement).tagName !== "BUTTON") {
          e.preventDefault();
          submit();
        }
      }}
    >
      <div className="askHead ffHead">
        <span className="ffWho">{meta.agent ?? agent} asks</span>
        <span className="ffWhere">{where}</span>
        {meta.seq !== undefined && meta.seq > 1 && <span className="ffSeq">question {meta.seq}</span>}
        {left !== undefined && (
          <span className={"ffClock" + (left < 30000 ? " soon" : "")} title={meta.onTimeout ? `Then ${meta.onTimeout}.` : undefined}>
            {left > 0 ? `⏱ ${countdown(left)}` : "time's up"}
          </span>
        )}
      </div>
      {question && <div className="ffQ">{question}</div>}
      {left !== undefined && meta.onTimeout && (
        <div className="ffDesc">
          {left > 0 ? "If not answered in time, " : "Not answered in time: "}
          {meta.onTimeout}.
        </div>
      )}
      {form.unusable ? <div className="ffDesc">{form.unusable}</div> : form.fields.map(fieldView)}
      <div className="askButtons">
        <button type="button" onClick={cancel} title="Leave the question unanswered (Esc)">
          Cancel
        </button>
        <button type="button" onClick={decline} title="Say no to the question">
          Decline
        </button>
        <span className="grow" />
        {!form.unusable && (
          <button type="submit" className="primary" aria-disabled={tried && !ok} title="Send the answer (Enter)">
            Submit
          </button>
        )}
      </div>
    </form>
  );
}
