// The phone's drawer: the side bar (SideNav.tsx, the same sections, its
// rows taller) sliding in from the left over a scrim, its top row Switch
// to… and + (NavEnds.tsx NavHead), then Windows · N (the open windows, the
// overview). The top bar's menu button opens it, and so does a
// swipe in from the left edge, the drawer following the finger; a tap on
// the scrim, Esc, Back (Phone.tsx) or a swipe back to the left closes it,
// and so does anything done in it.

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { drawerSettle } from "./model";
import { NavHead } from "./NavEnds";
import { SideNav } from "./SideNav";
import { Boundary } from "../debug/Boundary";

const START = 10; // px sideways before a touch is a swipe, not a tap or a scroll

const reduced = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

/**
 * A sideways drag's pointer handlers: onMove with dx while it is one, and
 * onEnd with dx and the speed (px per ms) when let go. A vertical move
 * first is a scroll, left alone. The click a drag ends in is swallowed.
 */
function useSideDrag(onMove: (dx: number) => void, onEnd: (dx: number, v: number) => void) {
  const d = useRef<{ x: number; y: number; id: number; on: boolean; lx: number; lt: number; v: number } | null>(null);
  const swallow = useRef(false);
  return {
    onPointerDown: (e: React.PointerEvent) => {
      d.current = { x: e.clientX, y: e.clientY, id: e.pointerId, on: false, lx: e.clientX, lt: e.timeStamp, v: 0 };
      swallow.current = false;
    },
    onPointerMove: (e: React.PointerEvent) => {
      const g = d.current;
      if (!g || g.id !== e.pointerId) return;
      const dx = e.clientX - g.x;
      const dy = e.clientY - g.y;
      if (!g.on) {
        if (Math.abs(dy) > START && Math.abs(dy) > Math.abs(dx)) {
          d.current = null; // a scroll
          return;
        }
        if (Math.abs(dx) <= START) return;
        g.on = true;
        e.currentTarget.setPointerCapture(e.pointerId); // only now, so a tap's click stays on its button
      }
      g.v = (e.clientX - g.lx) / Math.max(1, e.timeStamp - g.lt);
      g.lx = e.clientX;
      g.lt = e.timeStamp;
      onMove(dx);
    },
    onPointerUp: (e: React.PointerEvent) => {
      const g = d.current;
      d.current = null;
      if (!g?.on) return;
      swallow.current = true;
      onEnd(e.clientX - g.x, g.v);
    },
    onPointerCancel: () => {
      const g = d.current;
      d.current = null;
      if (g?.on) onEnd(0, 0);
    },
    onClickCapture: (e: React.MouseEvent) => {
      if (!swallow.current) return;
      swallow.current = false;
      e.preventDefault();
      e.stopPropagation();
    },
  };
}

/** The phone's open windows, as the drawer's Windows · N row opens them (Phone.tsx's overview: the title bar's count moved here, Carl 2026-12-26). */
export interface DrawerWindows {
  n: number;
  /** How many of them wait on the person. */
  waiting: number;
  onOpen: () => void;
}

export function Drawer({ open, onOpen, onClose, windows }: { open: boolean; onOpen: () => void; onClose: () => void; windows?: DrawerWindows }) {
  const panel = useRef<HTMLDivElement>(null);
  // The drawer's offset while a finger holds it: 0 open, -width closed.
  const [pull, setPull] = useState<number | null>(null);
  const [leaving, setLeaving] = useState(false);
  const swiped = useRef(false); // closed by a swipe: already out of sight, no slide out
  const width = () => panel.current?.offsetWidth || Math.min(340, innerWidth * 0.86);

  // Opening moves the focus into the drawer (a modal dialog); closing
  // slides it out first.
  const wasOpen = useRef(open);
  useLayoutEffect(() => {
    if (open && !wasOpen.current) panel.current?.focus({ preventScroll: true });
    if (!open && wasOpen.current) setLeaving(!swiped.current && !reduced());
    swiped.current = false;
    wasOpen.current = open;
  }, [open]);
  useEffect(() => {
    if (!open) return;
    const esc = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      onClose();
    };
    addEventListener("keydown", esc);
    return () => removeEventListener("keydown", esc);
  }, [open, onClose]);

  // In from the left edge: the drawer follows the finger.
  const edge = useSideDrag(
    (dx) => setPull(Math.min(0, Math.max(0, dx) - width())),
    (dx, v) => {
      setPull(null);
      if (drawerSettle(dx, v, width(), "closed") === "open") onOpen();
    },
  );
  // Back to the left, on the drawer or the scrim: it closes.
  const back = useSideDrag(
    (dx) => setPull(Math.min(0, dx)),
    (dx, v) => {
      setPull(null);
      if (drawerSettle(dx, v, width(), "open") === "closed") {
        swiped.current = true;
        onClose();
      }
    },
  );

  const shown = open || pull !== null || leaving;
  const frac = pull === null ? 1 : Math.max(0, Math.min(1, 1 + pull / width()));
  return (
    <>
      <div className="pEdge" aria-hidden {...edge} />
      {shown && (
        <>
          <div className={"pScrim" + (leaving ? " leaving" : "")} style={pull !== null ? { opacity: frac, animation: "none" } : undefined} onClick={onClose} {...back} aria-hidden />
          <div
            ref={panel}
            className={"pDrawer" + (leaving ? " leaving" : "")}
            style={pull !== null ? { transform: `translateX(${pull}px)`, animation: "none" } : undefined}
            role="dialog"
            aria-modal="true"
            aria-label="Menu"
            tabIndex={-1}
            onAnimationEnd={(e) => e.target === e.currentTarget && leaving && setLeaving(false)}
            {...back}
          >
            <NavHead variant="drawer" onDone={onClose} />
            {windows && (
              <button
                type="button"
                className="navWindows"
                aria-label={`Windows: ${windows.n}` + (windows.waiting ? `, ${windows.waiting} waiting on you` : "")}
                onClick={() => {
                  onClose();
                  windows.onOpen();
                }}
              >
                <span>Windows</span>
                <span className="navWindowsN">{windows.n}</span>
                {windows.waiting > 0 && <span className="navWindowsWait">{windows.waiting} waiting on you</span>}
              </button>
            )}
            {/* Its own boundary, as the desk's side bar (App.tsx): a throw in it leaves the window under it. */}
            <Boundary where="side bar">
              <SideNav variant="drawer" onDone={onClose} />
            </Boundary>
          </div>
        </>
      )}
    </>
  );
}
