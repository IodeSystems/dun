// Ctrl/⌘ + wheel (a trackpad's pinch arrives as one) zooms the image, not
// the page. React attaches wheel listeners as passive, so preventDefault
// in an onWheel prop is ignored ("Unable to preventDefault inside passive
// event listener") and the browser zooms the whole desk. This attaches a
// non-passive listener to the element itself, following ref to whatever
// element it holds after each render.
import { useEffect, useRef, type RefObject } from "react";

export function zoomDir(e: Pick<WheelEvent, "ctrlKey" | "metaKey" | "deltaY">): 1 | -1 | 0 {
  if (!e.ctrlKey && !e.metaKey) return 0;
  return e.deltaY < 0 ? 1 : -1;
}

export function useZoomWheel(ref: RefObject<HTMLElement | null>, zoomBy: (dir: 1 | -1) => void) {
  const fn = useRef(zoomBy);
  fn.current = zoomBy;
  const on = useRef<{ el: HTMLElement; h: (e: WheelEvent) => void } | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (on.current?.el === el) return;
    if (on.current) on.current.el.removeEventListener("wheel", on.current.h);
    on.current = null;
    if (!el) return;
    const h = (e: WheelEvent) => {
      const d = zoomDir(e);
      if (!d) return;
      e.preventDefault();
      fn.current(d);
    };
    el.addEventListener("wheel", h, { passive: false });
    on.current = { el, h };
  });
  useEffect(
    () => () => {
      if (on.current) on.current.el.removeEventListener("wheel", on.current.h);
      on.current = null;
    },
    [],
  );
}
