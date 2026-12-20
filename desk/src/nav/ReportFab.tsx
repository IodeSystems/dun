// The report control, off the side bar's last line (NavEnds.tsx NavFoot)
// for a floating button: a dialog's scrim covers the side bar, and the
// person still has to be able to file what it did. The button sits above
// every scrim (its z-index is above .scrim's 50 and the phone drawer's
// 57/58), opens Report a bug on a click, and is dragged out of the way
// when it covers something; where it is let go is kept in this browser,
// so the next mount starts there.

import { useRef, useState } from "react";
import { openBug } from "../debug/BugDialog";
import "./reportfab.css";

/** The button's size and its room from the viewport's edge. */
export const FAB_SIZE = 48;
export const FAB_EDGE = 8;
/** Above every dialog layer: .scrim 50, the phone drawer 57/58, image viewers 90. */
export const FAB_Z = 100;
export const FAB_KEY = "dun-acp.reportFab";
const DRAG_MIN = 5; // px before a press is a drag, not a click

export interface FabPos {
  x: number;
  y: number;
}

/** A position kept inside the viewport, top-left, by the button's size. */
export function clampFabPos(p: FabPos, width: number, height: number): FabPos {
  const maxX = Math.max(FAB_EDGE, width - FAB_SIZE - FAB_EDGE);
  const maxY = Math.max(FAB_EDGE, height - FAB_SIZE - FAB_EDGE);
  return { x: Math.round(Math.min(maxX, Math.max(FAB_EDGE, p.x))), y: Math.round(Math.min(maxY, Math.max(FAB_EDGE, p.y))) };
}

/** How far above the bottom edge the default sits: clear of a composer's Send and its icon row (the phone walks tapped the button for Send). */
export const FAB_CLEAR = 176;

/** The default: right, above the composer, clear of the desk's edge. */
export function defaultFabPos(): FabPos {
  const width = typeof window === "undefined" ? 1024 : window.innerWidth;
  const height = typeof window === "undefined" ? 768 : window.innerHeight;
  return clampFabPos({ x: width - FAB_SIZE - 16, y: height - FAB_SIZE - FAB_CLEAR }, width, height);
}

/** A kept position, if it is one; anything else is no position. */
export function parseFabPos(raw: string | null): FabPos | null {
  if (raw === null) return null;
  try {
    const p = JSON.parse(raw) as Partial<FabPos>;
    if (typeof p?.x === "number" && typeof p?.y === "number" && Number.isFinite(p.x) && Number.isFinite(p.y)) return { x: p.x, y: p.y };
  } catch {
    /* not kept */
  }
  return null;
}

function readFabPos(): FabPos {
  try {
    const kept = parseFabPos(typeof localStorage === "undefined" ? null : localStorage.getItem(FAB_KEY));
    if (kept) {
      const width = typeof window === "undefined" ? 1024 : window.innerWidth;
      const height = typeof window === "undefined" ? 768 : window.innerHeight;
      return clampFabPos(kept, width, height);
    }
  } catch {
    /* private mode: the default, for this mount */
  }
  return defaultFabPos();
}

/** Keeps a position for the next mount. */
export function setFabPos(p: FabPos) {
  try {
    localStorage.setItem(FAB_KEY, JSON.stringify(p));
  } catch {
    /* private mode: kept for this mount only */
  }
}

interface Drag {
  id: number;
  startX: number;
  startY: number;
  orig: FabPos;
  moved: boolean;
}

export function ReportFab() {
  const [pos, setPos] = useState<FabPos>(readFabPos);
  const drag = useRef<Drag | null>(null);
  const swallow = useRef(false); // the click that ends a drag must not open the report

  const onPointerDown = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (e.button !== 0) return;
    drag.current = { id: e.pointerId, startX: e.clientX, startY: e.clientY, orig: pos, moved: false };
    swallow.current = false;
    try {
      e.currentTarget.setPointerCapture(e.pointerId); // moves keep coming to the button off it
    } catch {
      /* capture is a nicety: a move on the button still drags */
    }
  };

  const onPointerMove = (e: React.PointerEvent<HTMLButtonElement>) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    if (!d.moved && Math.hypot(e.clientX - d.startX, e.clientY - d.startY) < DRAG_MIN) return;
    d.moved = true;
    e.preventDefault();
    setPos(clampFabPos({ x: d.orig.x + e.clientX - d.startX, y: d.orig.y + e.clientY - d.startY }, window.innerWidth, window.innerHeight));
  };

  const onPointerEnd = (e: React.PointerEvent<HTMLButtonElement>) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    drag.current = null;
    if (!d.moved) return;
    const final = clampFabPos({ x: d.orig.x + e.clientX - d.startX, y: d.orig.y + e.clientY - d.startY }, window.innerWidth, window.innerHeight);
    setPos(final);
    setFabPos(final);
    swallow.current = true;
  };

  return (
    <button
      type="button"
      className="reportFab"
      aria-label="Report a bug"
      title="Report a bug: what happened, with the debug report — drag to move"
      style={{ left: pos.x, top: pos.y, zIndex: FAB_Z }}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerEnd}
      onPointerCancel={onPointerEnd}
      onClick={() => {
        if (swallow.current) {
          swallow.current = false;
          return;
        }
        openBug();
      }}
    >
      <BugIcon />
    </button>
  );
}

function BugIcon() {
  return (
    <svg width={24} height={24} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <ellipse cx="12" cy="14" rx="5" ry="7" />
      <path d="M12 7V4m-4 2.5L6 5m8 2.5L18 5M7 13H2m20 0h-5M7.5 17.5 4 21m13 0-3.5-3.5" />
    </svg>
  );
}
