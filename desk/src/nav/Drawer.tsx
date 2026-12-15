// The phone's drawer: the side navigation (SideNav.tsx) sliding in from
// the left over a scrim. The top bar's menu button opens it, and so does a
// swipe in from the left edge, the drawer following the finger; a tap on
// the scrim, Esc, Back (Phone.tsx) or a swipe back to the left closes it,
// and so does anything done in it.

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import * as store from "../store";
import { drawerSettle } from "./model";
import { NavModes } from "./modes";
import { InstallRow, useInstallOffer } from "./NavEnds";
import { runAction } from "../debug/actions";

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

export function Drawer({ open, onOpen, onClose }: { open: boolean; onOpen: () => void; onClose: () => void }) {
  const panel = useRef<HTMLDivElement>(null);
  // The drawer's offset while a finger holds it: 0 open, -width closed.
  const [pull, setPull] = useState<number | null>(null);
  const [leaving, setLeaving] = useState(false);
  const swiped = useRef(false); // closed by a swipe: already out of sight, no slide out
  const auth = store.useStore((s) => s.auth);
  const host = store.useStore((s) => s.host);
  const offer = useInstallOffer();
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
            <div className="pDrawerHead">
              <svg className="pDrawerMark" width="30" height="30" viewBox="0 0 44 44" aria-hidden>
                <rect x="1" y="1" width="42" height="42" rx="11" fill="#1b2130" stroke="#2f3a52" />
                <rect x="10" y="11" width="11" height="22" rx="3" fill="none" stroke="#5b9cff" strokeWidth="2.4" />
                <rect x="24" y="11" width="10" height="9" rx="3" fill="none" stroke="#5b9cff" strokeWidth="2.4" opacity=".65" />
                <rect x="24" y="24" width="10" height="9" rx="3" fill="none" stroke="#5b9cff" strokeWidth="2.4" opacity=".4" />
              </svg>
              <div className="pTitle">
                <strong>dun-acp</strong>
                <span className="mono muted">{host}</span>
              </div>
              <button className="pIcon" aria-label="Close the menu" onClick={onClose}>
                ×
              </button>
            </div>
            <NavModes variant="drawer" onDone={onClose} />
            <InstallRow offer={offer} className="pDrawerFoot" />
            {/* The side bar's footer has it; a phone has no Ctrl K to reach it otherwise. */}
            <div className="pDrawerFoot">
              <span className="grow" />
              <button
                onClick={() => {
                  onClose();
                  runAction("debug.report");
                }}
              >
                Report a bug
              </button>
            </div>
            {auth.session && (
              <div className="pDrawerFoot">
                <span className="muted small">{auth.email}</span>
                <span className="grow" />
                <button onClick={() => void store.logOut()}>Log out</button>
              </div>
            )}
          </div>
        </>
      )}
    </>
  );
}
