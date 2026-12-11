// A ```mermaid block: the diagram, fitted to the width it has, with a
// switch to its source and Copy. Clicked, the diagram opens full size over
// the page (Esc, a click or Back closes it). While it cannot be drawn yet,
// or does not parse, the block shows its source.

import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useBackLayer } from "../back";
import { Diagram, type DiagramState } from "./diagram";
import { drawn, renderMermaid } from "./mermaid";

/** The width mermaid drew the diagram at (its max-width), at least the screen's, as CSS. */
function naturalWidth(svg: string): string | undefined {
  const w = /max-width:\s*([\d.]+)px/.exec(svg)?.[1];
  return w ? `max(${Math.ceil(+w) + 34}px, min(92vw, 900px))` : undefined;
}

export function DiagramBlock({ text, copy }: { text: string; copy: React.ReactNode }) {
  const [st, setSt] = useState<DiagramState>(() => ({ svg: drawn(text), stale: false, error: null }));
  const [source, setSource] = useState(false);
  const [big, setBig] = useState(false);
  const ctl = useRef<Diagram | null>(null);
  useEffect(() => {
    const d = new Diagram(renderMermaid, setSt, drawn(text));
    ctl.current = d;
    return () => d.dispose();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps -- one per block; text goes to set()
  useEffect(() => ctl.current?.set(text), [text]);
  useBackLayer(big, () => setBig(false));
  useEffect(() => {
    if (!big) return;
    const k = (e: KeyboardEvent) => e.key === "Escape" && (e.stopPropagation(), setBig(false));
    addEventListener("keydown", k, true);
    return () => removeEventListener("keydown", k, true);
  }, [big]);
  const showSvg = !source && st.svg !== null && !st.error;
  return (
    <div className="mdCode mdDiagram">
      <div className="mdCodeHead">
        <span className="mono">mermaid</span>
        {st.error && <span className="mdNote" title={st.error}>diagram didn't parse</span>}
        {st.stale && !source && <span className="mdNote quiet">updating…</span>}
        <span className="grow" />
        {st.svg !== null && !st.error && (
          <button type="button" className="mdCopy" onClick={() => setSource(!source)}>
            {source ? "Diagram" : "Source"}
          </button>
        )}
        {copy}
      </div>
      {showSvg ? (
        <div
          className={"mdSvg" + (st.stale ? " stale" : "")}
          role="img"
          aria-label="Diagram"
          title="Open full size"
          onClick={() => setBig(true)}
          // mermaid's output, sanitised by it under securityLevel "strict"
          dangerouslySetInnerHTML={{ __html: st.svg! }}
        />
      ) : (
        <pre>
          <code>{text}</code>
        </pre>
      )}
      {big &&
        showSvg &&
        createPortal(
          <div className="mdBig" role="dialog" aria-label="Diagram, full size" onClick={() => setBig(false)}>
            <div className="mdBigSvg" style={{ width: naturalWidth(st.svg!) }} dangerouslySetInnerHTML={{ __html: st.svg! }} />
          </div>,
          document.body,
        )}
    </div>
  );
}
