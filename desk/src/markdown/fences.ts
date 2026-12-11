// What a message holds that the desk draws as a form (docs/dun-acp.md,
// "Forms in Markdown"), found without loading flowdown: an ```ask or
// ```quiz fence, or Generative Markdown's tags (a <form>, an <input>, a
// <state>, …). The form itself is drawn by modules loaded only then.

/** The fence languages drawn as a form. */
export const FORM_FENCES = new Set(["ask", "quiz"]);

/**
 * The tags that make a message one of widgets: flowdown's primitives a
 * reply writes at the start of a line (the prompt it teaches says
 * "unindented"). An inline <badge> alone does not.
 */
const WIDGET_TAG = /^<(form|state|let|card|row|col|grid|grid-item|divider|title|caption|metric|progress|chart|slider|input|textarea|switch|button|pressable|radio-group|radio|checkbox)(?=[\s/>]|$)/;

const FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;

/** The lines outside fenced code, each with whether it is one. */
function* prose(text: string): Generator<string> {
  let open: string | null = null;
  for (const line of text.split("\n")) {
    const m = FENCE.exec(line);
    if (open) {
      if (m && m[1][0] === open[0] && m[1].length >= open.length && !m[2].trim()) open = null;
      continue;
    }
    if (m && !(m[1][0] === "`" && m[2].includes("`"))) {
      open = m[1];
      continue;
    }
    yield line;
  }
}

/** Whether a message writes Generative Markdown's tags (outside code). */
export function hasWidgets(text: string): boolean {
  if (!text.includes("<")) return false;
  for (const line of prose(text)) if (WIDGET_TAG.test(line)) return true;
  return false;
}

/**
 * The fence still being written at the end of a message (a reply that
 * streams), as its language and the text so far; null when every fence is
 * closed. A form waits for its fence to close before it takes answers.
 */
export function tailFence(text: string): { lang: string; body: string } | null {
  let open: { mark: string; lang: string; lines: string[] } | null = null;
  for (const line of text.split("\n")) {
    const m = FENCE.exec(line);
    if (open) {
      if (m && m[1][0] === open.mark[0] && m[1].length >= open.mark.length && !m[2].trim()) open = null;
      else open.lines.push(line);
      continue;
    }
    if (m && !(m[1][0] === "`" && m[2].includes("`"))) open = { mark: m[1], lang: m[2].trim().split(/\s+/)[0] ?? "", lines: [] };
  }
  return open && { lang: open.lang, body: open.lines.join("\n") };
}

/** Whether the fence of this language and body is the one still being written. */
export function growing(text: string, lang: string, body: string): boolean {
  const t = tailFence(text);
  return !!t && t.lang === lang && t.body.replace(/\n$/, "") === body.replace(/\n$/, "");
}
