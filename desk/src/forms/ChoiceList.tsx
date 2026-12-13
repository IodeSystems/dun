// One way to ask the person something (Carl 2026-12-12, "sameness is
// simpleness": every ask reads like the agent's ask_user choice list).
// The question in bold (no "who" line: the tile already says whose
// session it is), then the answers stacked as
// full-width rows, each with its number key on the left; an optional
// muted detail line under a label and an optional "recommended" in plain
// green on the right. No borders or boxes: hover and the highlight are a
// background only.
//
// Keys: 1–9 answer at once (not while typing in the free-text row), ↑ ↓
// move the highlight, Enter picks the highlighted answer, Esc cancels. A
// click answers at once. The recommended answer, else the first, starts
// highlighted. Close… (close/CloseAsk.tsx) is its first user; the other
// asks can move onto it.

import { useEffect, useRef, useState, type ReactNode } from "react";
import "./forms.css";

export interface Choice {
  id: string;
  label: ReactNode;
  detail?: ReactNode; // a muted line under the label
  recommended?: boolean;
  muted?: boolean; // a quiet answer (Cancel, Skip, a refusal): muted text
}

export interface ChoiceListProps {
  question: ReactNode;
  choices: Choice[];
  onPick: (id: string) => void;
  onCancel?: () => void; // Esc; shown as "Esc cancel" in the footer
  // An optional free-text row under the answers (Close…'s note).
  text?: { label: string; value: string; onChange: (v: string) => void };
  footer?: ReactNode; // the footer's left side (Close…'s review toggle)
  autoFocus?: boolean;
  busy?: boolean; // an answer is on its way: the rows do nothing
  onHighlight?: (id: string) => void; // the highlighted answer changed (Close… shows its review default)
}

/** The answer that starts highlighted: the recommended one, else the first. */
export function startIndex(choices: Pick<Choice, "recommended">[]): number {
  return Math.max(0, choices.findIndex((c) => c.recommended));
}

export function ChoiceList({ question, choices, onPick, onCancel, text, footer, autoFocus = true, busy = false, onHighlight }: ChoiceListProps) {
  const [hi, setHi] = useState(() => startIndex(choices));
  useEffect(() => {
    if (choices[hi]) onHighlight?.(choices[hi].id);
  }, [hi]);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (autoFocus) box.current?.focus({ preventScroll: true });
  }, [autoFocus]);
  const pick = (i: number) => {
    if (busy || !choices[i]) return;
    onPick(choices[i].id);
  };
  const onKey = (e: React.KeyboardEvent) => {
    const typing = (e.target as HTMLElement).tagName === "INPUT";
    if (e.key === "Escape" && onCancel) {
      e.preventDefault();
      e.stopPropagation();
      onCancel();
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      e.stopPropagation();
      pick(hi);
      return;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const n = choices.length;
      setHi((h) => (h + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
      return;
    }
    if (!typing && !e.ctrlKey && !e.metaKey && !e.altKey && /^[1-9]$/.test(e.key)) {
      const i = Number(e.key) - 1;
      if (i < choices.length) {
        e.preventDefault();
        e.stopPropagation();
        pick(i);
      }
    }
  };
  return (
    <div ref={box} className="choices" role="group" tabIndex={-1} onKeyDown={onKey} aria-busy={busy || undefined}>
      <div className="chQ">{question}</div>
      <div className="chRows" role="listbox" aria-activedescendant={choices[hi] ? `ch-${choices[hi].id}` : undefined}>
        {choices.map((c, i) => (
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
            <span className="chNum">{i < 9 ? i + 1 : ""}</span>
            <span className="chText">
              <span className="chLabel">{c.label}</span>
              {c.detail && <span className="chDetail">{c.detail}</span>}
            </span>
            {c.recommended && <span className="chRec">recommended</span>}
          </button>
        ))}
      </div>
      {text && <input className="chFree" type="text" aria-label={text.label} placeholder={text.label} value={text.value} onChange={(e) => text.onChange(e.target.value)} />}
      {(footer || onCancel) && (
        <div className="chFoot">
          <span>{footer}</span>
          {onCancel && (
            <button type="button" className="chEsc" onClick={onCancel}>
              Esc cancel
            </button>
          )}
        </div>
      )}
    </div>
  );
}
