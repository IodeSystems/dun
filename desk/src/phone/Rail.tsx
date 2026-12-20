// The phone view's gutter rail (docs/mockups/plan-rail.html, rail.ts):
// a thin stack of slim, coloured icons flush to one screen edge, one pip
// per live thing from pipsOf, the grip at the bottom. The grip is the
// stack's only control: a tap collapses the stack to the grip alone and
// a second tap opens it again; a drag across the screen moves the rail
// to the other edge, and the grip's dots point the way a drag moves.
// No text, border or plate on a pip: the state's colour is the whole of
// it, 1px between pips, each pip rounding only its bottom inside corner.
// The caller passes pipsOf's result (the grip is rendered here, always
// last) and places the rail in the flex row beside the conversation, so
// the column narrows by --rw instead of anything being covered; hiding
// the rail while the keyboard is up is the caller's, with it.
//
// --pip is the one variable driving the rail's width and each pip's
// square side (44px, the platform's minimum tap target); the glyphs
// scale off it. Side is controlled when `side` is passed (onSide then
// reports a drag's new edge) and held locally otherwise.

import { useRef, useState, type CSSProperties } from "react";
import type { Pip } from "./rail";

export type RailSide = "right" | "left";

const START = 12; // px sideways before a press is a drag, not a tap
const MOVE = 24; // px sideways a drag must travel to change edge

const GLYPH: Record<Exclude<Pip["kind"], "grip">, { mark: string; color: string }> = {
  ask: { mark: "?", color: "var(--wait)" }, // waiting on you
  job: { mark: "▶", color: "var(--accent)" }, // a job running
  verdict: { mark: "✓", color: "var(--ok)" }, // answered, finished
  log: { mark: "☰", color: "var(--muted)" }, // a parked conversation log
};

export function Rail({
  pips,
  side,
  onSide,
  onPip,
}: {
  /** The content pips (pipsOf); the grip is added by the rail itself. */
  pips: readonly Pip[];
  /** The edge the rail sits on. Omit to let the rail hold it locally. */
  side?: RailSide;
  /** Called when a drag moves the rail to the other edge. */
  onSide?: (side: RailSide) => void;
  /** Called when a content pip is tapped. */
  onPip?: (pip: Pip) => void;
}) {
  const [heldSide, setHeldSide] = useState<RailSide>("right");
  const [collapsed, setCollapsed] = useState(false);
  const current = side ?? heldSide;
  const moveTo = (next: RailSide) => {
    if (next === current) return;
    if (side === undefined) setHeldSide(next);
    onSide?.(next);
  };
  // An empty stack is the grip alone and stays open: tapping it has
  // nothing to collapse, so a later pip still shows without a tap.
  const isCollapsed = collapsed && pips.length > 0;
  const inner = current === "right" ? "0 0 0 3px" : "0 0 3px 0"; // bottom inside corner only
  const drag = useRef<{ x: number; y: number; id: number; on: boolean } | null>(null);
  const dragged = useRef(false); // the click a drag ends in is not a tap

  const grip = (
    <button
      type="button"
      className="railGrip"
      data-grip
      data-side={current}
      aria-expanded={!isCollapsed}
      aria-label={pips.length === 0 ? "Rail" : isCollapsed ? "Expand rail" : "Collapse rail"}
      title={pips.length === 0 ? "Rail" : isCollapsed ? "Expand rail" : "Collapse rail"}
      style={{
        width: "var(--pip)",
        height: "var(--pip)",
        padding: 0,
        border: 0,
        background: "transparent",
        color: "var(--text-2)",
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        borderRadius: inner,
        touchAction: "pan-y",
        cursor: "grab",
      }}
      onPointerDown={(e) => {
        drag.current = { x: e.clientX, y: e.clientY, id: e.pointerId, on: false };
        dragged.current = false;
      }}
      onPointerMove={(e) => {
        const g = drag.current;
        if (!g || g.id !== e.pointerId) return;
        const dx = e.clientX - g.x;
        const dy = e.clientY - g.y;
        if (!g.on) {
          if (Math.abs(dy) > START && Math.abs(dy) > Math.abs(dx)) {
            drag.current = null; // a scroll, not a drag
            return;
          }
          if (Math.abs(dx) <= START) return;
          g.on = true;
          dragged.current = true;
          try {
            e.currentTarget.setPointerCapture(e.pointerId);
          } catch {
            /* gone already */
          }
        }
      }}
      onPointerUp={(e) => {
        const g = drag.current;
        drag.current = null;
        if (!g?.on || g.id !== e.pointerId) return;
        const dx = e.clientX - g.x;
        if (Math.abs(dx) >= MOVE) moveTo(dx < 0 ? "left" : "right");
      }}
      onPointerCancel={() => {
        drag.current = null;
      }}
      onClickCapture={(e) => {
        if (!dragged.current) return;
        dragged.current = false; // a drag's release is not a tap
        e.preventDefault();
        e.stopPropagation();
      }}
      onClick={() => {
        if (pips.length > 0) setCollapsed(!isCollapsed);
      }}
    >
      {/* Dots pointing the way a drag moves: left on the right rail,
          right on the left one. */}
      <svg width={22} height={22} viewBox="0 0 24 24" fill="currentColor" aria-hidden focusable="false">
        {current === "right" ? (
          <>
            <circle cx={16} cy={12} r={1.6} />
            <circle cx={12} cy={12} r={1.6} />
            <circle cx={8} cy={12} r={1.6} />
            <path d="M7 7 2.5 12 7 17" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" />
          </>
        ) : (
          <>
            <circle cx={8} cy={12} r={1.6} />
            <circle cx={12} cy={12} r={1.6} />
            <circle cx={16} cy={12} r={1.6} />
            <path d="M17 7 21.5 12 17 17" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" />
          </>
        )}
      </svg>
    </button>
  );

  const railStyle: CSSProperties = {
    // One variable drives the width (--rw, what the caller narrows the
    // column by) and each pip's square side (--pip).
    "--pip": "44px",
    "--rw": "var(--pip)",
    width: "var(--pip)",
    display: "flex",
    flexDirection: "column",
    gap: "1px",
    padding: 0,
    margin: 0,
    flex: "0 0 auto",
    userSelect: "none",
    WebkitUserSelect: "none",
    WebkitTapHighlightColor: "transparent",
  } as CSSProperties;

  return (
    <div className="rail" role="group" aria-label="Rail" data-side={current} data-collapsed={isCollapsed} style={railStyle}>
      {!isCollapsed &&
        pips.map((pip) => {
          if (pip.kind === "grip") return null; // the grip is rendered below, once
          const g = GLYPH[pip.kind];
          return (
            <button
              key={pip.key}
              type="button"
              className="railPip"
              data-pip
              data-kind={pip.kind}
              data-pip-key={pip.key}
              aria-label={pip.title}
              title={pip.title}
              style={{
                width: "var(--pip)",
                height: "var(--pip)",
                padding: 0,
                border: 0,
                background: "transparent",
                color: g.color,
                display: "inline-flex",
                alignItems: "center",
                justifyContent: "center",
                fontSize: "calc(var(--pip) * 0.45)",
                lineHeight: 1,
                borderRadius: inner,
              }}
              onClick={() => onPip?.(pip)}
            >
              <span aria-hidden>{g.mark}</span>
            </button>
          );
        })}
      {grip}
    </div>
  );
}
