// How a text shows (docs/decisions.md "Proposals show a text by its type",
// Carl 2026-12-27): by its MIME type when it carries one, else its name's
// extension. A proposal's artifact records no MIME type (planfile.Artifact:
// name, link, version, text), so today the name decides. A text with no
// extension is text: it is used word for word, so it shows as it is.

/** html: a page in the sandboxed frame; markdown: rendered; svg: an image; text: as it is. */
export type TextKind = "html" | "markdown" | "svg" | "text";

const byMime: Record<string, TextKind> = { "text/html": "html", "text/markdown": "markdown", "image/svg+xml": "svg" };
const byExt: Record<string, TextKind> = { html: "html", htm: "html", md: "markdown", markdown: "markdown", svg: "svg" };

/** The kind of a text named name (a file name or path), of MIME type mime if known. */
export function textKind(name?: string, mime?: string): TextKind {
  const m = mime?.split(";")[0].trim().toLowerCase();
  if (m && byMime[m]) return byMime[m];
  const ext = /\.([a-z0-9]+)$/i.exec(name ?? "")?.[1]?.toLowerCase();
  return (ext && byExt[ext]) || "text";
}
