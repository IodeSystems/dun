// The desktop side bar's edge (Carl 2026-12-15: "I'm not sure icon sidebar
// is useful, let's toggle between no sidebar and the expanded, and the
// expanded has a minimum width that one could drag larger"). Shown, the
// side bar is at least NAV_MIN wide, and its right edge drags it wider (to
// NAV_MAX); dragged under NAV_HIDE it hides. Hidden, the same edge is a thin
// strip at the window's left: a click shows the side bar, and a drag pulls
// it out. Ctrl/Cmd+B toggles it as before.

import { useRef } from "react";
import * as store from "../store";

export const NAV_MIN = 248;
export const NAV_HIDE = 120;
export const navMax = () => Math.max(NAV_MIN, Math.min(640, Math.round(innerWidth * 0.5)));

/** The width a drag to x gives (null: hide it). */
export function widthAt(x: number): number | null {
  if (x < NAV_HIDE) return null;
  return Math.max(NAV_MIN, Math.min(navMax(), Math.round(x)));
}

export function NavResize({ open }: { open: boolean }) {
  const drag = useRef<{ id: number; x0: number; moved: boolean } | null>(null);
  const nav = () => document.getElementById("sidenav");
  return (
    <div
      className={"navEdge" + (open ? " open" : "")}
      role="separator"
      aria-orientation="vertical"
      aria-label={open ? "Side bar width: drag to resize, or to the left to hide it" : "Show the side bar"}
      aria-valuemin={NAV_MIN}
      aria-valuemax={navMax()}
      aria-valuenow={open ? store.get().sidenavW : 0}
      title={open ? "Drag to resize; drag left to hide" : "Show the side bar (drag to size it)"}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        try {
          e.currentTarget.setPointerCapture(e.pointerId);
        } catch {
          /* a pointer the browser does not know: the drag still works over the edge */
        }
        drag.current = { id: e.pointerId, x0: e.clientX, moved: false };
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d || d.id !== e.pointerId) return;
        if (!d.moved && Math.abs(e.clientX - d.x0) < 3) return;
        d.moved = true;
        const w = widthAt(e.clientX);
        const el = nav();
        // While dragging, the element only: the store (and the desk's save)
        // takes the width once, on release.
        if (el) {
          el.classList.add("sizing");
          el.style.setProperty("--navW", (w ?? 0) + "px");
          el.classList.toggle("hidden", w === null);
        }
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        if (!d || d.id !== e.pointerId) return;
        drag.current = null;
        const el = nav();
        el?.classList.remove("sizing");
        el?.style.removeProperty("--navW");
        el?.classList.toggle("hidden", !open);
        if (!d.moved) {
          if (!open) store.set({ sidenav: true });
          return;
        }
        const w = widthAt(e.clientX);
        if (w === null) store.set({ sidenav: false });
        else store.set({ sidenav: true, sidenavW: w });
      }}
      onPointerCancel={() => {
        drag.current = null;
        const el = nav();
        el?.classList.remove("sizing");
        el?.style.removeProperty("--navW");
        el?.classList.toggle("hidden", !open);
      }}
      onDoubleClick={() => open && store.set({ sidenavW: NAV_MIN })}
    />
  );
}
