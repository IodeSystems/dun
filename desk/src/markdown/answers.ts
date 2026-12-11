// An ```ask or ```quiz form's answer as the person's next message, and
// back: the message is the record. A form is answered when a message the
// person sent after it holds its answer (formAnswers), so a reload, a
// replayed log or another device shows it answered with the same choices.
//
//     Answers to "Which database?":
//     - Which database?: Other: DuckDB
//
// The list is flowdown's answerText; the heading names the form.

import { answerText, grade, type QuizAnswer, type QuizForm, type QuizQuestion } from "@localix-ai/flowdown/quiz";

/** The words that name a form: its title, else its first question. */
export function formLabel(form: QuizForm): string {
  return (form.title || form.questions[0]?.text || "the form").replace(/\s+/g, " ").trim();
}

export function answerHeading(form: QuizForm): string {
  return `Answers to "${formLabel(form)}":`;
}

/** The message that answers a form. */
export function answerMessage(form: QuizForm, answers: readonly QuizAnswer[]): string {
  const list = answerText({ ...form, title: "" }, answers);
  return answerHeading(form) + "\n" + list;
}

/** A question's name in the list, as answerText writes it. */
const nameOf = (q: QuizQuestion) => q.text || `Question ${q.index + 1}`;

/** An "Other: ___" choice's label ("Other"), or "" for a bare blank. */
export const otherLabel = (text: string) => text.replace(/_{3,}\s*$/, "").trim().replace(/:$/, "");

/** What a question's line said, read back into choices and typed words. */
function readSaid(q: QuizQuestion, said: string): { choice: number[]; text: string } | null {
  if (q.answer === "text") return { choice: [], text: said };
  const choice: number[] = [];
  let text = "";
  const fixed = q.options.filter((o) => !o.other).sort((a, b) => b.text.length - a.text.length);
  const other = q.options.find((o) => o.other);
  let rest = said;
  while (rest) {
    const hit = fixed.find((o) => rest === o.text || rest.startsWith(o.text + "; "));
    if (hit) {
      choice.push(hit.index);
      rest = rest.slice(hit.text.length).replace(/^; /, "");
      continue;
    }
    if (!other) return null;
    // The person's own words run to the end, less any choices after them.
    const label = otherLabel(other.text);
    let own = label && rest.startsWith(label + ": ") ? rest.slice(label.length + 2) : rest;
    const after: number[] = [];
    for (;;) {
      const tail = fixed.find((o) => own.endsWith("; " + o.text));
      if (!tail) break;
      after.unshift(tail.index);
      own = own.slice(0, -(tail.text.length + 2));
    }
    choice.push(other.index, ...after);
    text = own;
    break;
  }
  return choice.length ? { choice, text } : null;
}

/**
 * The answers a message holds for a form, by its heading; null when it
 * holds none. A line that cannot be read back leaves its question out.
 */
export function readAnswers(form: QuizForm, message: string): QuizAnswer[] | null {
  const lines = message.split("\n");
  const at = lines.findIndex((l) => l.trim() === answerHeading(form));
  if (at < 0) return null;
  const out: QuizAnswer[] = [];
  for (const line of lines.slice(at + 1)) {
    if (!line.startsWith("- ")) break;
    for (const q of form.questions) {
      const head = `- ${nameOf(q)}: `;
      if (!line.startsWith(head) || out.some((a) => a.question === q.id)) continue;
      const said = line.slice(head.length).replace(/ \((right|wrong)\)$/, "");
      const read = readSaid(q, said);
      if (!read) continue;
      out.push({ form: form.id, question: q.id, index: q.index, ...read, correct: grade(q, read) });
      break;
    }
  }
  return out;
}

/** The first of the messages after a form that answers it, read back. */
export function formAnswers(form: QuizForm, later: readonly string[]): QuizAnswer[] | null {
  for (const m of later) {
    const a = readAnswers(form, m);
    if (a) return a;
  }
  return null;
}

/** A draft: what is picked and typed for one question. */
export interface Draft {
  choice: number[];
  text: string;
}

/** The first drafts: an ask's `- [x]` choices picked. */
export function firstDrafts(form: QuizForm): Draft[] {
  return form.questions.map((q) => ({ choice: q.options.filter((o) => o.preset).map((o) => o.index), text: "" }));
}

/** Why a question's draft cannot be sent yet, or null. */
export function draftError(q: QuizQuestion, d: Draft): string | null {
  if (q.answer === "text") return d.text.trim() ? null : "Type your answer";
  if (d.choice.length === 0) return q.answer === "many" ? "Pick at least one" : "Pick one";
  if (d.choice.some((i) => q.options[i]?.other) && !d.text.trim()) return "Type your answer, or pick a choice";
  return null;
}

/** The drafts as answers, every question's (checked for a quiz). */
export function answersOf(form: QuizForm, drafts: readonly Draft[]): QuizAnswer[] {
  return form.questions.map((q, i) => {
    const d = drafts[i] ?? { choice: [], text: "" };
    const text = d.choice.some((c) => q.options[c]?.other) || q.answer === "text" ? d.text.trim() : "";
    const choice = [...d.choice].sort((a, b) => a - b);
    return { form: form.id, question: q.id, index: q.index, choice, text, correct: grade(q, { choice, text }) };
  });
}
