// How a text shows (docs/decisions.md "Proposals show a text by its type",
// Carl 2026-12-27; "A proposed text carries its MIME type", Carl
// 2026-12-28): by its MIME type when it carries one, else its name's
// extension. A proposal's text with neither (an engine before mime, a
// proposer that gave none) is sniffed: Markdown structure draws it as
// Markdown, with Source; else it shows as it is. A file (no text given)
// is never sniffed: a Makefile's "# " lines are not headings.

/** html: a page in the sandboxed frame; markdown: rendered; svg: an image; text: as it is. */
export type TextKind = "html" | "markdown" | "svg" | "text";

const byMime: Record<string, TextKind> = { "text/html": "html", "text/markdown": "markdown", "image/svg+xml": "svg", "text/plain": "text" };
const byExt: Record<string, TextKind> = { html: "html", htm: "html", md: "markdown", markdown: "markdown", svg: "svg" };

/**
 * The kind of a text named name (a file name or path), of MIME type mime
 * if known. text, when given, is sniffed if neither says (looksMarkdown).
 */
export function textKind(name?: string, mime?: string, text?: string): TextKind {
  const m = mime?.split(";")[0].trim().toLowerCase();
  if (m && byMime[m]) return byMime[m];
  const ext = /\.([a-z][a-z0-9]*)$/i.exec(name ?? "")?.[1]?.toLowerCase();
  if (ext && byExt[ext]) return byExt[ext];
  if (m || ext || text === undefined) return "text";
  return looksMarkdown(text) ? "markdown" : "text";
}

const heading = /^#{1,6}[ \t]+\S/m;
const listLine = /^[ \t]*(?:[-*+]|\d{1,3}[.)])[ \t]+\S/;
const fenceLine = /^[ \t]*(?:```|~~~)/;
const link = /\[[^\]\n]+\]\([^)\s]+\)/;
const bold = /\*\*[^*\s][^*\n]*\*\*/;

/**
 * text has Markdown structure: a heading line ("# x"), a list of 2+
 * lines in a row ("- x", "* x", "1. x"), a fenced block (an opening and a
 * closing fence line), a link "[x](y)", or "**bold**". A script ("#!")
 * is not.
 */
export function looksMarkdown(text: string): boolean {
  if (text.startsWith("#!")) return false;
  if (heading.test(text) || link.test(text) || bold.test(text)) return true;
  const lines = text.split("\n");
  if (lines.filter((l) => fenceLine.test(l)).length >= 2) return true;
  let run = 0;
  for (const l of lines) {
    run = listLine.test(l) ? run + 1 : 0;
    if (run >= 2) return true;
  }
  return false;
}
