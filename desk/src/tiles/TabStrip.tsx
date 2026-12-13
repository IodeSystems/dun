// A tile's tabs (App.tsx Tile): each keeps a readable width, and when they
// do not fit the strip shows a run of whole tabs, never a clipped one (a
// wheel or a trackpad moves the run a tab at a time; the active tab is
// kept in it). A quiet "+N" at its end, while some
// tabs are out of view, lists every tab, the waiting ones first, with a
// filter box past FILTER_AT; it carries an amber dot when a tab out of view
// waits on the person. Picking a row shows that tab (tabstrip.ts).

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import * as store from "../store";
import { FILTER_AT, overflowRows, tabWindow, type TabRow } from "./tabstrip";

export function TabStrip({ rows, active, children }: { rows: TabRow[]; active: string; children: ReactNode }) {
  const strip = useRef<HTMLDivElement>(null);
  const viewport = useRef<HTMLDivElement>(null);
  const [run, setRun] = useState({ start: 0, end: rows.length - 1 });
  const at = useRef({ start: 0, active });
  at.current.active = active;
  const ids = rows.map((r) => r.id).join("\n");

  /** Lays the run of whole tabs out; with follow, one holding the active tab. */
  const lay = (follow: boolean, start = at.current.start) => {
    const el = strip.current;
    const vp = viewport.current;
    const row = vp?.firstElementChild as HTMLElement | null;
    if (!el || !vp || !row) return;
    const avail = el.clientWidth;
    // No tab wider than the strip: the active tab's folder gives way (.tab's max-width).
    el.style.setProperty("--strip", Math.max(0, avail - MORE) + "px");
    const tabs = [...row.querySelectorAll<HTMLElement>(".tab[data-tab]")];
    const boxes = tabs.map((t) => ({ left: t.offsetLeft, right: t.offsetLeft + t.offsetWidth }));
    const i = tabs.findIndex((t) => t.dataset.tab === at.current.active);
    const r = tabWindow(boxes, avail, start, MORE, follow && i >= 0 ? i : undefined);
    at.current.start = r.start;
    if (r.end >= r.start) {
      vp.style.width = boxes[r.end].right - boxes[r.start].left + "px";
      row.style.transform = `translateX(${-boxes[r.start].left}px)`;
    }
    tabs.forEach((t, k) => {
      const out = k < r.start || k > r.end;
      t.toggleAttribute("data-out", out);
      t.tabIndex = out ? -1 : 0;
    });
    setRun((x) => (x.start === r.start && x.end === r.end ? x : r));
  };

  // The active tab in the run, as it changes or the tabs do.
  useLayoutEffect(() => lay(true), [active, ids]);

  useEffect(() => {
    const el = strip.current;
    if (!el) return;
    // A wheel or a trackpad's swipe moves the run a tab at a time.
    let acc = 0;
    const wheel = (e: WheelEvent) => {
      const d = Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY;
      if (!d || el.querySelectorAll(".tab[data-out]").length === 0) return;
      e.preventDefault();
      acc += d;
      if (Math.abs(acc) < 40) return;
      const step = acc > 0 ? 1 : -1;
      acc = 0;
      lay(false, at.current.start + step);
    };
    el.addEventListener("wheel", wheel, { passive: false });
    // The strip or its tabs resized (the tile, a title, the active tab's folder).
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => lay(true)) : null;
    ro?.observe(el);
    const row = viewport.current?.firstElementChild;
    if (row) ro?.observe(row);
    return () => {
      el.removeEventListener("wheel", wheel);
      ro?.disconnect();
    };
  }, []);

  const hidden = rows.filter((_, k) => k < run.start || k > run.end).map((r) => r.id);
  return (
    <div className="tabStrip" ref={strip}>
      <div className="tabView" ref={viewport}>
        {children}
      </div>
      {hidden.length > 0 && <TabOverflow rows={rows} hidden={hidden} active={active} />}
    </div>
  );
}

/** The pixels "+N" takes (with its amber dot). */
const MORE = 52;

/** The "+N" control and its list of every tab. */
export function TabOverflow({ rows, hidden, active }: { rows: TabRow[]; hidden: string[]; active: string }) {
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState("");
  const [at, setAt] = useState(0);
  const box = useRef<HTMLSpanElement>(null);
  const btn = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const waits = rows.some((r) => r.dot === "waiting" && hidden.includes(r.id));
  const shown = overflowRows(rows, filter);
  const withFilter = rows.length > FILTER_AT;

  const close = (refocus: boolean) => {
    setOpen(false);
    setFilter("");
    if (refocus) btn.current?.focus();
  };
  const pick = (id: string | undefined) => {
    if (!id) return;
    close(false);
    store.focusWin(id);
  };
  useEffect(() => {
    if (!open) return;
    setAt(0); // the top: the waiting ones
    (withFilter ? input.current : list.current)?.focus();
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && close(false);
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [open]);
  useEffect(() => setAt(0), [filter]);
  useLayoutEffect(() => {
    if (open) list.current?.querySelector<HTMLElement>(`[data-i="${at}"]`)?.scrollIntoView({ block: "nearest" });
  }, [open, at]);

  const onKey = (e: React.KeyboardEvent) => {
    const n = shown.length;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    } else if (e.key === "ArrowDown" && n) {
      e.preventDefault();
      setAt((at + 1) % n);
    } else if (e.key === "ArrowUp" && n) {
      e.preventDefault();
      setAt((at - 1 + n) % n);
    } else if (e.key === "Enter") {
      e.preventDefault();
      pick(shown[at]?.id);
    }
  };

  return (
    <span className="tabMore" ref={box}>
      <button
        ref={btn}
        className="tabMoreBtn"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={`All ${rows.length} tabs (${hidden.length} out of view${waits ? ", one waiting on you" : ""})`}
        title="All tabs"
        onPointerDown={(e) => e.stopPropagation()}
        onClick={() => (open ? close(false) : setOpen(true))}
      >
        {waits && <span className="dot waiting" />}+{hidden.length}
      </button>
      {open && (
        <div className="tabMenu" onKeyDown={onKey} onPointerDown={(e) => e.stopPropagation()}>
          {withFilter && <input ref={input} className="tabFilter" placeholder="Filter tabs" aria-label="Filter tabs" value={filter} onChange={(e) => setFilter(e.target.value)} />}
          <div ref={list} className="tabMenuList" role="listbox" tabIndex={-1} aria-label="Tabs">
            {shown.map((r, i) => (
              <div key={r.id} data-i={i} role="option" aria-selected={i === at} className={"tabMenuRow" + (i === at ? " at" : "") + (r.id === active ? " on" : "")} onPointerEnter={() => setAt(i)} onClick={() => pick(r.id)}>
                <span className={"dot " + r.dot} />
                <span className="tabName">{r.title}</span>
              </div>
            ))}
            {!shown.length && <div className="tabMenuNone muted">No tab is called that.</div>}
          </div>
        </div>
      )}
    </span>
  );
}
