// An image full size, over the desk (the whole screen on a phone): fit to
// the window or at its own size, zoomed with + and − (or Ctrl and the
// wheel), dragged when larger than the window, downloaded. Esc, Back, a
// click beside it or × close it.

import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useBackLayer } from "../back";
import { acquire, knownSize, type Loaded } from "./load";
import { refName, type ImageRef } from "./ref";

const ZOOMS = [0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4, 6, 8];

export function Viewer({ img, host, onClose }: { img: ImageRef; host: string; onClose: () => void }) {
  const [got, setGot] = useState<Loaded | null>(null);
  const [err, setErr] = useState("");
  const [zoom, setZoom] = useState<number | "fit">("fit");
  const [nat, setNat] = useState<{ w: number; h: number } | null>(null);
  const stage = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useBackLayer(true, () => close.current());

  useEffect(() => {
    let live = true;
    let held: Loaded | null = null;
    acquire(img, host, "full").then(
      (l) => {
        if (live) setGot((held = l));
        else l.release();
      },
      (e) => live && setErr(String(e?.message ?? e)),
    );
    return () => {
      live = false;
      held?.release();
    };
  }, [img, host]);

  // The scale the image is fit at, for stepping from "fit" to a zoom.
  const fitScale = () => {
    const s = stage.current;
    if (!s || !nat) return 1;
    return Math.min(1, s.clientWidth / nat.w, s.clientHeight / nat.h);
  };
  const step = (dir: 1 | -1) =>
    setZoom((z) => {
      const cur = z === "fit" ? fitScale() : z;
      const next = dir > 0 ? ZOOMS.find((x) => x > cur + 1e-3) : [...ZOOMS].reverse().find((x) => x < cur - 1e-3);
      return next ?? cur;
    });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      let used = true;
      if (e.key === "Escape") close.current();
      else if (e.key === "+" || e.key === "=") step(1);
      else if (e.key === "-" || e.key === "_") step(-1);
      else if (e.key === "0") setZoom("fit");
      else if (e.key === "1") setZoom(1);
      else used = false;
      if (used) {
        e.preventDefault();
        e.stopPropagation();
      }
    };
    addEventListener("keydown", onKey, true);
    return () => removeEventListener("keydown", onKey, true);
  });

  // Dragging a zoomed image pans the stage.
  const drag = useRef<{ x: number; y: number; l: number; t: number; moved: boolean } | null>(null);
  const name = refName(img);
  const size = knownSize(img, host);
  const w = nat?.w ?? size.w;
  const h = nat?.h ?? size.h;
  const fit = zoom === "fit";
  const scale = fit ? null : zoom;
  const caption = [w && h ? `${w}×${h}` : "", size.bytes ? (size.bytes / 1024 < 1024 ? `${Math.round(size.bytes / 1024)} KB` : `${(size.bytes / (1 << 20)).toFixed(1)} MB`) : ""].filter(Boolean).join(" · ");

  return createPortal(
    <div className="imgViewer" role="dialog" aria-modal="true" aria-label={"Image: " + name}>
      <div className="ivBar">
        <span className="ivName" title={img.kind === "path" ? img.path : img.kind === "url" ? img.url : name}>
          {name}
        </span>
        {caption && <span className="ivSize mono">{caption}</span>}
        <span className="grow" />
        <button type="button" onClick={() => step(-1)} aria-label="Zoom out" title="Zoom out (−)">
          −
        </button>
        <button type="button" className="ivZoom mono" onClick={() => setZoom(fit ? 1 : "fit")} title={fit ? "Its own size (1)" : "Fit the window (0)"}>
          {fit ? "Fit" : Math.round((zoom as number) * 100) + "%"}
        </button>
        <button type="button" onClick={() => step(1)} aria-label="Zoom in" title="Zoom in (+)">
          +
        </button>
        {got && (
          <a className="ivDl" href={got.url} download={name} target={img.kind === "url" ? "_blank" : undefined} rel="noopener noreferrer" title="Download">
            Download
          </a>
        )}
        <button type="button" className="ivClose" onClick={() => close.current()} aria-label="Close" title="Close (Esc)">
          ×
        </button>
      </div>
      <div
        ref={stage}
        className={"ivStage" + (fit ? " fit" : "")}
        onClick={(e) => {
          if (e.target === e.currentTarget && !drag.current?.moved) close.current();
        }}
        onWheel={(e) => {
          if (!e.ctrlKey && !e.metaKey) return;
          e.preventDefault();
          step(e.deltaY < 0 ? 1 : -1);
        }}
        onPointerDown={(e) => {
          const s = stage.current;
          if (!s || fit || e.button !== 0) return;
          drag.current = { x: e.clientX, y: e.clientY, l: s.scrollLeft, t: s.scrollTop, moved: false };
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          const s = stage.current;
          if (!d || !s) return;
          if (Math.abs(e.clientX - d.x) + Math.abs(e.clientY - d.y) > 3) d.moved = true;
          s.scrollLeft = d.l - (e.clientX - d.x);
          s.scrollTop = d.t - (e.clientY - d.y);
        }}
        onPointerUp={() => setTimeout(() => (drag.current = null))}
      >
        {err ? (
          <div className="ivErr">
            {name}: {err}
          </div>
        ) : got ? (
          <img
            src={got.url}
            alt={name}
            draggable={false}
            referrerPolicy="no-referrer"
            onLoad={(e) => setNat({ w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })}
            style={scale && w && h ? { width: w * scale, height: h * scale, maxWidth: "none", maxHeight: "none" } : undefined}
          />
        ) : (
          <div className="ivErr">Loading…</div>
        )}
      </div>
    </div>,
    document.body,
  );
}
