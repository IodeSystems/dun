// One way to ask the person something (Carl 2026-12-12, "sameness is
// simpleness": every ask reads like the agent's ask_user choice list;
// docs/dun-acp.md "Asking the person: one choice list"). The question in
// bold (no "who" line: the tile already says whose session it is), what
// it is about under it (a command, a diff), then the answers stacked as
// full-width rows, each with its number key on the left; an optional
// muted detail line under a label and an optional "recommended" in plain
// green on the right. No borders or boxes: hover and the highlight are a
// background only. In a vertical list the main action comes first and
// Cancel or Skip last, muted.
//
// Keys: 1–9 answer at once (not while typing in the free-text row; the
// free-text row's own number puts the caret in it), ↑ ↓ move the
// highlight, Enter picks the highlighted answer (or sends the free text,
// when it has words and sends), Esc cancels. A click answers at once. The
// recommended answer, else the first, starts highlighted.
//
// Answered, an ask folds to one line (Answered, below): "question · you
// chose answer", a click showing the whole question again.

import { useEffect, useRef, useState, type ReactNode } from "react";
import "./forms.css";

export interface Choice {
  id: string;
  label: ReactNode;
  detail?: ReactNode; // a muted line under the label
  recommended?: boolean;
  muted?: boolean; // a quiet answer (Cancel, Skip, a refusal): muted text
}

export interface ChoiceText {
  label: string; // its placeholder and label: "Note (optional)", "Something else…"
  value: string;
  onChange: (v: string) => void;
  // row: a numbered row among the answers, after choices and before tail
  // ("Something else…", "Reject, and tell the agent…"); else an unnumbered
  // line under them (Close…'s note).
  row?: boolean;
  onSubmit?: (v: string) => void; // Enter with words in it sends them
}

export interface ChoiceListProps {
  question: ReactNode;
  context?: ReactNode; // what the question is about, between it and the answers
  choices: Choice[];
  tail?: Choice[]; // answers after the free-text row ("Skip")
  onPick: (id: string) => void;
  onCancel?: () => void; // Esc; shown as escLabel in the footer
  escLabel?: string; // "Esc cancel" (the default), "Esc skip"
  text?: ChoiceText;
  footer?: ReactNode; // the footer's left side (Close…'s review toggle)
  autoFocus?: boolean;
  busy?: boolean; // an answer is on its way: the rows do nothing
  onHighlight?: (id: string) => void; // the highlighted answer changed (Close… shows its review default)
  label?: string; // the group's accessible name
}

/** The answer that starts highlighted: the recommended one, else the first. */
export function startIndex(choices: Pick<Choice, "recommended">[]): number {
  return Math.max(0, choices.findIndex((c) => c.recommended));
}

export function ChoiceList({ question, context, choices, tail = [], onPick, onCancel, escLabel = "Esc cancel", text, footer, autoFocus = true, busy = false, onHighlight, label }: ChoiceListProps) {
  const all = [...choices, ...tail];
  const [hi, setHi] = useState(() => startIndex(all));
  useEffect(() => {
    if (all[hi]) onHighlight?.(all[hi].id);
  }, [hi]);
  const box = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (autoFocus) box.current?.focus({ preventScroll: true });
  }, [autoFocus]);
  const textRow = !!text?.row;
  // The number shown for answer i of all, and the free-text row's.
  const numOf = (i: number) => (textRow && i >= choices.length ? i + 2 : i + 1);
  const textNum = choices.length + 1;
  const pick = (i: number) => {
    if (busy || !all[i]) return;
    onPick(all[i].id);
  };
  const onKey = (e: React.KeyboardEvent) => {
    const typing = (e.target as HTMLElement).tagName === "INPUT";
    if (e.key === "Escape" && onCancel) {
      e.preventDefault();
      e.stopPropagation();
      onCancel();
      return;
    }
    if (e.key === "Enter" && !e.nativeEvent.isComposing) {
      e.preventDefault();
      e.stopPropagation();
      if (typing && text?.onSubmit && text.value.trim()) {
        if (!busy) text.onSubmit(text.value.trim());
        return;
      }
      pick(hi);
      return;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const n = all.length;
      setHi((h) => (h + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
      return;
    }
    if (!typing && !e.ctrlKey && !e.metaKey && !e.altKey && /^[1-9]$/.test(e.key)) {
      const k = Number(e.key);
      if (textRow && k === textNum) {
        e.preventDefault();
        input.current?.focus();
        return;
      }
      const i = all.findIndex((_, j) => numOf(j) === k);
      if (i >= 0) {
        e.preventDefault();
        e.stopPropagation();
        pick(i);
      }
    }
  };
  const row = (c: Choice, i: number) => (
    <button
      key={c.id}
      id={`ch-${c.id}`}
      type="button"
      role="option"
      aria-selected={i === hi}
      tabIndex={-1}
      className={"chRow" + (i === hi ? " on" : "") + (c.muted ? " muted" : "")}
      onMouseEnter={() => setHi(i)}
      onClick={() => pick(i)}
    >
      <span className="chNum">{numOf(i) <= 9 ? numOf(i) : ""}</span>
      <span className="chText">
        <span className="chLabel">{c.label}</span>
        {c.detail && <span className="chDetail">{c.detail}</span>}
      </span>
      {c.recommended && <span className="chRec">recommended</span>}
    </button>
  );
  const free = text && (
    <input ref={input} className={"chFree" + (textRow ? " row" : "")} type="text" aria-label={text.label} placeholder={text.label} value={text.value} onChange={(e) => text.onChange(e.target.value)} />
  );
  return (
    <div ref={box} className="choices" role="group" aria-label={label} tabIndex={-1} onKeyDown={onKey} aria-busy={busy || undefined}>
      <div className="chQ">{question}</div>
      {context}
      <div className="chRows" role="listbox">
        {choices.map(row)}
        {textRow && (
          <div className="chRow chTextRow" onClick={() => input.current?.focus()}>
            <span className="chNum">{textNum <= 9 ? textNum : ""}</span>
            {free}
          </div>
        )}
        {tail.map((c, j) => row(c, choices.length + j))}
      </div>
      {text && !textRow && free}
      {(footer || onCancel) && (
        <div className="chFoot">
          <span>{footer}</span>
          {onCancel && (
            <button type="button" className="chEsc" onClick={onCancel}>
              {escLabel}
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * An answered ask, folded to one line: "question · you chose answer". A
 * click shows the whole question (and what it was about) again; nothing
 * stays open by itself.
 */
export function Answered({ question, answer, no, children }: { question: string; answer: string; no?: boolean; children?: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <div className={"answered" + (open ? " open" : "")}>
      <button type="button" className="ansLine" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <span className="ansQ">{question}</span>
        <span className={"ansA" + (no ? " no" : "")}> · {no ? answer : `you chose ${answer}`}</span>
      </button>
      {open && children && <div className="ansFull">{children}</div>}
    </div>
  );
}
