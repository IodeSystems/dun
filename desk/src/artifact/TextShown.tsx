// A text shown by its type (kind.ts: its MIME type, else its name's
// extension, else sniffed; docs/decisions.md "Proposals show a text by
// its type", Carl 2026-12-27): an HTML page drawn in the sandboxed
// frame (preview/frame.tsx PageFrame, no network), Markdown rendered (raw
// HTML stays text), an SVG as an image (an <img> of a data: URL: its
// scripts do not run and it is never in the desk's DOM), anything else as
// it is, coloured by its language when the name says one (.sql, .go: the
// messages' highlighter, markdown/highlight.ts; Carl 2026-12-28: "No sql
// code syntax highlighter?"). A drawn one has "Source" (the text as it is,
// coloured too) and back. Used by a
// proposal (plans/ProposalDoc.tsx) and the artifact window (DocumentPane).

import { useEffect, useState, type ReactNode } from "react";
import { colour, Markdown } from "../markdown/Markdown";
import { highlight, languageOfPath, type Piece } from "../markdown/highlight";
import { PageFrame } from "../preview/frame";
import { textKind, type TextKind } from "./kind";

const drawnWord: Record<Exclude<TextKind, "text">, string> = { html: "Page", markdown: "Page", svg: "Image" };

export function TextShown({ name, text, mime, host, cwd, kind = textKind(name, mime, text), lead, trail, preClass = "obText", bodyClass = "obMd", fold }: {
  name: string;
  text: string;
  /** Its MIME type, when the proposer gave one or its name's extension did (plansvc TextMime). */
  mime?: string;
  host: string;
  cwd: string;
  kind?: TextKind;
  /** The head's left (a name) and its right after Source (Open in a window). */
  lead?: ReactNode;
  trail?: ReactNode;
  /** The class of the text as it is, and of rendered Markdown. */
  preClass?: string;
  bodyClass?: string;
  /** Rendered Markdown's list items folded to their first line (Markdown fold). */
  fold?: boolean;
}) {
  const [source, setSource] = useState(false);
  const drawn = kind !== "text" && !source;
  const head = (lead || trail || kind !== "text") && (
    <div className="obTextHead">
      {lead}
      <span className="grow" />
      {kind !== "text" && (
        <button type="button" className="plLink obSrc" aria-pressed={source} onClick={() => setSource(!source)}>
          {source ? drawnWord[kind] : "Source"}
        </button>
      )}
      {trail}
    </div>
  );
  return (
    <>
      {head}
      {!drawn ? (
        <pre className={preClass + " hl"} aria-label={name}>
          <Coloured name={name} text={text} />
        </pre>
      ) : kind === "html" ? (
        <PageFrame title={name} html={text} />
      ) : kind === "svg" ? (
        <img className="obImg" src={"data:image/svg+xml;charset=utf-8," + encodeURIComponent(text)} alt={name} />
      ) : (
        <div className={bodyClass} aria-label={name}>
          <Markdown text={text} cwd={cwd} host={host} fold={fold} />
        </div>
      )}
    </>
  );
}

/** text coloured by the language name's extension says, else as it is (and until the colouring is ready). */
function Coloured({ name, text }: { name: string; text: string }) {
  const [pieces, setPieces] = useState<Piece[] | null>(null);
  useEffect(() => {
    let live = true;
    setPieces(null);
    void languageOfPath(name)
      .then((lang) => (lang ? highlight(text, lang) : null))
      .then((p) => live && setPieces(p));
    return () => void (live = false);
  }, [name, text]);
  const shown = pieces && pieces.map((p) => p.text).join("") === text ? pieces : null;
  return <>{shown ? colour(shown) : text}</>;
}
