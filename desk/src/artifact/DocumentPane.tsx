// A working copy with revisions, shown large (docs/dun-acp.md "An ask, full
// screen"; Carl 2026-12-16: "a chat with artifact"): a text shown by its
// type (TextShown.tsx: a page, Markdown, an SVG, plain text), or a set of
// images, as its owner revises it. Live: the
// caller passes each new revision; the pane marks it revised (quietly,
// "revision N") and shows what changed from the original only when asked.
// It knows nothing of asks or plans.

import { useEffect, useState } from "react";
import { Markdown } from "../markdown/Markdown";
import { gwFetch } from "../net";
import { baseName, diffCounts, lineDiff, setDiff } from "./diff";
import type { TextKind } from "./kind";
import { TextShown } from "./TextShown";
import "./artifact.css";

export type WorkingCopy =
  | { kind: TextKind; name?: string; text: string; rev: number; original?: string }
  | {
      kind: "images";
      name?: string;
      /** The current images' paths; route(n) is the gateway route of the n-th. */
      paths: string[];
      route: (n: number) => string;
      rev: number;
      /** The original images' names, when rev > 0. */
      originalNames?: string[];
    };

export interface DocumentPaneProps {
  doc: WorkingCopy;
  /** Where a Markdown document's links and images resolve. */
  host: string;
  cwd: string;
  /** An image set's pick: which one is chosen, and choosing one. */
  selected?: number;
  onSelect?: (n: number) => void;
  /** A tap on a passage of a text or Markdown document quotes it (the phone's artifact view). */
  onQuote?: (p: Passage) => void;
  /** The passages quoted into the discussion: a quiet marker on each; outdated once a later revision changed it. */
  marks?: { from: number; to: number; outdated: boolean }[];
}

/** A passage of a document: its lines (1-based, inclusive) and its text. */
export interface Passage {
  from: number;
  to: number;
  text: string;
}

/** A document's passages: runs of lines between blank lines, a fenced block whole. */
export function passagesOf(text: string): Passage[] {
  const lines = text.split("\n");
  const out: Passage[] = [];
  let start = -1;
  let fence = false;
  const end = (i: number) => {
    if (start >= 0) out.push({ from: start + 1, to: i, text: lines.slice(start, i).join("\n") });
    start = -1;
  };
  lines.forEach((l, i) => {
    if (/^\s*(```|~~~)/.test(l)) fence = !fence;
    if (!fence && l.trim() === "" && !/^\s*(```|~~~)/.test(l)) return end(i);
    if (start < 0) start = i;
  });
  end(lines.length);
  return out;
}

/** The lines from..to of text (1-based, inclusive). */
export const linesOf = (text: string, from: number, to: number) => text.split("\n").slice(from - 1, to).join("\n");

export function DocumentPane({ doc, host, cwd, selected, onSelect, onQuote, marks }: DocumentPaneProps) {
  const [changes, setChanges] = useState(false);
  return (
    <div className="docPane" aria-label={doc.name ? "Document " + doc.name : "Document"}>
      <div className="docHead">
        {doc.name && <span className="docName">{doc.name}</span>}
        {doc.rev > 0 && (
          <>
            <span className="docRev" role="status">
              revised · revision {doc.rev}
            </span>
            <button type="button" className="docLink" aria-expanded={changes} onClick={() => setChanges(!changes)}>
              {changes ? "Hide changes" : "What changed"}
            </button>
          </>
        )}
      </div>
      {changes && doc.rev > 0 && <Changes doc={doc} />}
      {doc.kind === "images" ? (
        <div className="docImgs" role={onSelect ? "group" : undefined} aria-label={onSelect ? "Pick one" : undefined}>
          {doc.paths.map((p, i) => {
            const fresh = doc.rev > 0 && doc.originalNames && !doc.originalNames.includes(baseName(p));
            const inner = (
              <>
                <RouteImg route={doc.route(i)} alt={baseName(p)} />
                <span className="docImgName">
                  {baseName(p)}
                  {fresh && <span className="docRev"> new</span>}
                </span>
              </>
            );
            return onSelect ? (
              <button key={p} type="button" className={"docImg" + (selected === i ? " on" : "")} aria-pressed={selected === i} onClick={() => onSelect(i)} title={p}>
                {inner}
              </button>
            ) : (
              <div key={p} className="docImg" title={p}>
                {inner}
              </div>
            );
          })}
        </div>
      ) : onQuote && (doc.kind === "markdown" || doc.kind === "text") ? (
        <div className={"docBody docPassages" + (doc.kind === "text" ? " docText" : "")}>
          {passagesOf(doc.text).map((p) => {
            const m = marks?.find((k) => k.from <= p.to && k.to >= p.from);
            return (
              <div
                key={p.from}
                role="button"
                tabIndex={0}
                className={"docPassage" + (m ? (m.outdated ? " quoted outdated" : " quoted") : "")}
                title={m ? (m.outdated ? "Quoted in the discussion; changed since" : "Quoted in the discussion") : "Tap to quote it"}
                onClick={() => onQuote(p)}
                onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), onQuote(p))}
              >
                {doc.kind === "markdown" ? <Markdown text={p.text} cwd={cwd} host={host} /> : p.text}
              </div>
            );
          })}
        </div>
      ) : (
        <TextShown key={doc.name} name={doc.name || "Document"} text={doc.text} host={host} cwd={cwd} kind={doc.kind} preClass="docBody docText" bodyClass="docBody" />
      )}
    </div>
  );
}

/** What changed from the original: the lines added and removed, or the images new and gone. */
function Changes({ doc }: { doc: WorkingCopy }) {
  if (doc.kind === "images") {
    const d = setDiff(doc.paths, doc.originalNames ?? []);
    return (
      <div className="docChanges" aria-label="What changed">
        {d.added.length === 0 && d.removed.length === 0 ? (
          <p>The same images, revised.</p>
        ) : (
          <>
            {d.added.length > 0 && <p className="docAdd">new: {d.added.join(", ")}</p>}
            {d.removed.length > 0 && <p className="docDel">removed: {d.removed.join(", ")}</p>}
          </>
        )}
      </div>
    );
  }
  const d = doc.original === undefined ? null : lineDiff(doc.original, doc.text);
  if (!d) return <div className="docChanges">{doc.original === undefined ? "The original is not known." : "Too long to compare."}</div>;
  const c = diffCounts(d);
  return (
    <div className="docChanges" aria-label="What changed">
      <p className="docCount">
        +{c.add} −{c.del} from the original
      </p>
      <pre className="docDiff">
        {d.map((l, i) => (
          <span key={i} className={"dl " + l.op}>
            {(l.op === "add" ? "+ " : l.op === "del" ? "- " : "  ") + l.text + "\n"}
          </span>
        ))}
      </pre>
    </div>
  );
}

/** An image at a gateway route, read with gwFetch (the relay's tunnel when hostless) and shown as a blob. */
export function RouteImg({ route, alt }: { route: string; alt: string }) {
  const [src, setSrc] = useState("");
  const [bad, setBad] = useState("");
  useEffect(() => {
    let url = "";
    let live = true;
    setBad("");
    gwFetch(route, { credentials: "same-origin" })
      .then(async (r) => {
        if (!r.ok) throw new Error((await r.text().catch(() => "")).trim() || `the host answered ${r.status}`);
        const b = await r.blob();
        if (!live) return;
        url = URL.createObjectURL(b);
        setSrc(url);
      })
      .catch((e) => live && setBad(String(e.message || e)));
    return () => {
      live = false;
      if (url) URL.revokeObjectURL(url);
    };
  }, [route]);
  if (bad) return <span className="docImgBad">{bad}</span>;
  return src ? <img src={src} alt={alt} /> : <span className="docImgWait" aria-label="loading" />;
}
