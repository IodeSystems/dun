// A column's right edge that drags it wider or narrower, and folds it away
// (the Asks view's columns; the side bar's own edge is nav/NavResize.tsx,
// which this follows). Shown, the column is between min and max wide;
// dragged under half of min it folds. Folded, the edge is a thin strip: a
// click shows the column again, a drag pulls it out. Double-click: its
// default width. Arrow keys move it by 16 pixels; Enter folds or shows it.
// The width is the caller's to keep: onChange is told on release (and on
// each key), never during a drag, which moves only the element's own
// style through the column's CSS variable.

import { useRef } from "react";

export interface SplitterProps {
  /** What it sizes, for its label: "Contexts", "Asks". */
  name: string;
  width: number;
  open: boolean;
  min: number;
  max: number;
  /** Double-click's width. */
  initial: number;
  /** The column's element, whose CSS variable `cssVar` is its width while dragged. */
  column: () => HTMLElement | null;
  cssVar: string;
  onChange: (v: { width: number; open: boolean }) => void;
}

/** The width a drag to dx from w0 gives: null folds it. */
export function dragWidth(w0: number, dx: number, min: number, max: number): number | null {
  const w = w0 + dx;
  if (w < min / 2) return null;
  return Math.max(min, Math.min(max, Math.round(w)));
}

export function Splitter({ name, width, open, min, max, initial, column, cssVar, onChange }: SplitterProps) {
  const drag = useRef<{ id: number; x0: number; w0: number; moved: boolean } | null>(null);
  const end = () => {
    const el = column();
    el?.style.removeProperty(cssVar);
    el?.classList.remove("folded-drag");
  };
  return (
    <div
      className={"splitter" + (open ? "" : " folded")}
      role="separator"
      tabIndex={0}
      aria-orientation="vertical"
      aria-label={open ? `${name} width: drag to resize, or to the left to fold` : `Show ${name}`}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={open ? width : 0}
      title={open ? "Drag to resize; drag left to fold" : `Show ${name}`}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        try {
          e.currentTarget.setPointerCapture(e.pointerId);
        } catch {
          /* a pointer the browser does not know: the drag still works over the edge */
        }
        drag.current = { id: e.pointerId, x0: e.clientX, w0: open ? width : 0, moved: false };
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d || d.id !== e.pointerId) return;
        if (!d.moved && Math.abs(e.clientX - d.x0) < 3) return;
        d.moved = true;
        const w = dragWidth(d.w0, e.clientX - d.x0, min, max);
        const el = column();
        if (el) {
          el.style.setProperty(cssVar, (w ?? 0) + "px");
          el.classList.toggle("folded-drag", w === null);
        }
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        if (!d || d.id !== e.pointerId) return;
        drag.current = null;
        end();
        if (!d.moved) {
          if (!open) onChange({ width, open: true });
          return;
        }
        const w = dragWidth(d.w0, e.clientX - d.x0, min, max);
        onChange(w === null ? { width, open: false } : { width: w, open: true });
      }}
      onPointerCancel={() => {
        drag.current = null;
        end();
      }}
      onDoubleClick={() => onChange({ width: initial, open: true })}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onChange({ width, open: !open });
        } else if (open && (e.key === "ArrowLeft" || e.key === "ArrowRight")) {
          e.preventDefault();
          onChange({ width: Math.max(min, Math.min(max, width + (e.key === "ArrowLeft" ? -16 : 16))), open: true });
        }
      }}
    />
  );
}
