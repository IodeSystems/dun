// A markdown file opens rendered: one CodeMirror document whose source stays
// markdown. Rendered mode is a decoration layer over the same text — it hides
// the syntax markers and styles the elements (headings, emphasis, code,
// links) — so switching between modes is display-only and edits survive it.
// Detection is the path's extension. Everything here is headless: the field
// can be read off an EditorState without a view.

import { RangeSetBuilder, StateField, Text, type Extension } from "@codemirror/state";
import { Decoration, EditorView, type DecorationSet } from "@codemirror/view";

const MARKDOWN_EXT = /\.(md|markdown)$/i;

/** Whether path names a markdown file: the extension, case-insensitive. */
export function isMarkdown(path: string): boolean {
  return MARKDOWN_EXT.test(path);
}

// The classes the decorations carry. markdownDecorations' baseTheme styles them.
const CLS_HEADING = "cm-md-heading";
const CLS_BOLD = "cm-md-bold";
const CLS_EM = "cm-md-em";
const CLS_CODE = "cm-md-code";
const CLS_LINK = "cm-md-link";

const fenceRe = /^(\s*)(`{3,}|~{3,})/;
const headingRe = /^(#{1,6})[ \t]+/;
const inlineRe = /(`[^`\n]+`)|(\*\*[^*\n]+\*\*)|(\*[^*\n]+\*)|(__[^_\n]+__)|(_[^_\n]+_)|(\[[^\]\n]*\]\([^)\n]*\))/g;

/** Hides the syntax markers of text and styles the elements, line by line.
 * Positions are document offsets; the caller walks the document's lines so
 * the builder sees them in order. Fenced blocks hide their fences and style
 * their content; headings hide their '#'; inline runs hide their markers and
 * style what is between them. */
function decorateLine(b: RangeSetBuilder<Decoration>, from: number, text: string, inFence: { v: boolean }): void {
  const hide = (a: number, c: number) => {
    if (c > a) b.add(from + a, from + c, Decoration.replace({}));
  };
  const mark = (a: number, c: number, cls: string) => {
    if (c > a) b.add(from + a, from + c, Decoration.mark({ class: cls }));
  };
  const fence = text.match(fenceRe);
  if (fence) {
    hide(fence[1].length, text.length); // the fence line itself
    if (!inFence.v) inFence.v = true;
    else inFence.v = false;
    return;
  }
  if (inFence.v) {
    mark(0, text.length, CLS_CODE);
    return;
  }
  const heading = text.match(headingRe);
  if (heading) {
    // A heading is styled whole; its content is not scanned for inline runs
    // (a mark nested at the same position would break the builder's order).
    hide(0, heading[0].length);
    mark(heading[0].length, text.length, `${CLS_HEADING} cm-md-h${heading[1].length}`);
    return;
  }
  let m: RegExpExecArray | null;
  inlineRe.lastIndex = 0;
  while ((m = inlineRe.exec(text))) {
    const s = m.index;
    const e = s + m[0].length;
    // Added in position order — left marker, content, right marker — as the
    // builder requires.
    if (m[1]) {
      // `code`: hide the backticks, style what is between.
      hide(s, s + 1);
      mark(s + 1, e - 1, CLS_CODE);
      hide(e - 1, e);
    } else if (m[2] || m[4]) {
      // **bold** / __bold__: hide the marker pair, style what is between.
      hide(s, s + 2);
      mark(s + 2, e - 2, CLS_BOLD);
      hide(e - 2, e);
    } else if (m[3] || m[5]) {
      // *em* / _em_: hide the marker, style what is between.
      hide(s, s + 1);
      mark(s + 1, e - 1, CLS_EM);
      hide(e - 1, e);
    } else {
      // [text](url): hide the brackets and parens, style the text.
      const close = m[0].indexOf("](");
      hide(s, s + 1);
      mark(s + 1, s + close, CLS_LINK);
      hide(s + close, e);
    }
  }
}

function build(doc: Text): DecorationSet {
  const b = new RangeSetBuilder<Decoration>();
  const inFence = { v: false };
  let from = 0;
  for (const line of doc.iterLines()) {
    decorateLine(b, from, line, inFence);
    from += line.length + 1; // the newline
  }
  return b.finish();
}

/** The decoration layer rendered mode adds. Read it off a state —
 * state.field(markdownField) — to see what a buffer renders as. */
export const markdownField = StateField.define<DecorationSet>({
  create: (state) => build(state.doc),
  update: (deco, tr) => (tr.docChanged ? build(tr.state.doc) : deco.map(tr.changes)),
  provide: (f) => EditorView.decorations.from(f),
});

/** The extension rendered mode turns on: the decoration layer plus the
 * styles its classes carry. */
export function markdownDecorations(): Extension {
  return [
    markdownField,
    EditorView.baseTheme({
      [`& .${CLS_HEADING}`]: { fontWeight: "700", color: "var(--accent)" },
      [`& .cm-md-h1`]: { fontSize: "1.4em" },
      [`& .cm-md-h2`]: { fontSize: "1.25em" },
      [`& .cm-md-h3`]: { fontSize: "1.1em" },
      [`& .${CLS_BOLD}`]: { fontWeight: "700" },
      [`& .${CLS_EM}`]: { fontStyle: "italic" },
      [`& .${CLS_CODE}`]: { fontFamily: "var(--mono, ui-monospace, monospace)", background: "var(--line)" },
      [`& .${CLS_LINK}`]: { color: "var(--accent)", textDecoration: "underline" },
    }),
  ];
}