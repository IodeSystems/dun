// A text shown by its type (kind.ts; docs/decisions.md "Proposals show a
// text by its type", Carl 2026-12-27): an HTML page drawn in the sandboxed
// frame (preview/frame.tsx PageFrame, no network), Markdown rendered (raw
// HTML stays text), an SVG as an image (an <img> of a data: URL: its
// scripts do not run and it is never in the desk's DOM), anything else as
// it is. A drawn one has "Source" (the text as it is) and back. Used by a
// proposal (plans/ProposalDoc.tsx) and the artifact window (DocumentPane).

import { useState, type ReactNode } from "react";
import { Markdown } from "../markdown/Markdown";
import { PageFrame } from "../preview/frame";
import { textKind, type TextKind } from "./kind";

const drawnWord: Record<Exclude<TextKind, "text">, string> = { html: "Page", markdown: "Page", svg: "Image" };

export function TextShown({ name, text, host, cwd, kind = textKind(name), lead, trail, preClass = "obText", bodyClass = "obMd" }: {
  name: string;
  text: string;
  host: string;
  cwd: string;
  kind?: TextKind;
  /** The head's left (a name) and its right after Source (Open in a window). */
  lead?: ReactNode;
  trail?: ReactNode;
  /** The class of the text as it is, and of rendered Markdown. */
  preClass?: string;
  bodyClass?: string;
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
        <pre className={preClass} aria-label={name}>
          {text}
        </pre>
      ) : kind === "html" ? (
        <PageFrame title={name} html={text} />
      ) : kind === "svg" ? (
        <img className="obImg" src={"data:image/svg+xml;charset=utf-8," + encodeURIComponent(text)} alt={name} />
      ) : (
        <div className={bodyClass} aria-label={name}>
          <Markdown text={text} cwd={cwd} host={host} />
        </div>
      )}
    </>
  );
}
