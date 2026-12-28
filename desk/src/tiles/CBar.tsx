// The composer's bar (docs/dun-acp.md, "The composer's bar"): its items
// left of a spacer (those marked mid between two spacers, those marked
// right after them), then the "⋮" menu
// (it opens over the bar's width, anchored at its right)
// holding what does not fit, then Stop and Send, which always stay. The
// bar measures itself and each item (a ResizeObserver) and cbar.ts decides
// what fits, with hysteresis.

import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { fit, hostOf, inMore, shapeAt, step, stops, type BarItem, type Row, type Step, type Widths } from "./cbar";

/** Widths for an item not measured yet (it has always been in the menu). */
const guess = (key: string) => (key.endsWith("~c") ? 44 : key === "jobs" ? 160 : key === "usage" ? 80 : 34);

export type Placed = BarItem & { right?: boolean; mid?: boolean };

export function CBar({ items, steps, end }: { items: Placed[]; steps: Step[]; end: ReactNode }) {
  const bar = useRef<HTMLDivElement>(null);
  const widths = useRef(new Map<string, number>());
  const avail = useRef(0);
  const [n, setN] = useState(0);
  const live = useRef({ items, steps, n });
  live.current = { items, steps, n };

  const decide = useCallback(() => {
    const { items, steps, n } = live.current;
    if (avail.current <= 0) return;
    const w: Widths = {
      item: (k) => widths.current.get(k) ?? guess(k),
      end: widths.current.get("~end") ?? 32,
      more: widths.current.get("~more") ?? 26,
      gap: parseFloat(bar.current ? getComputedStyle(bar.current).columnGap : "") || 4,
    };
    const mids = items.filter((i) => i.mid).map((i) => i.key);
    const next = fit(avail.current, items.map((i) => i.key), steps, w, Math.min(n, steps.length), mids);
    if (next !== n) setN(next);
  }, []);

  // One observer: the bar's width, each item's, the end's and ⋮'s.
  const ro = useRef<ResizeObserver | null>(null);
  if (!ro.current && typeof ResizeObserver !== "undefined")
    ro.current = new ResizeObserver((es) => {
      for (const e of es) {
        const el = e.target as HTMLElement;
        if (el === bar.current) {
          avail.current = e.contentRect.width;
        } else if (el.dataset.ci) widths.current.set(el.dataset.ci, e.borderBoxSize?.[0]?.inlineSize ?? el.offsetWidth);
      }
      decide();
    });
  useEffect(() => () => ro.current?.disconnect(), []);
  const refs = useRef(new Map<string, (el: HTMLElement | null) => void>());
  const watch = (key: string) => {
    let f = refs.current.get(key);
    if (!f) {
      let cur: HTMLElement | null = null;
      f = (el) => {
        if (cur) ro.current?.unobserve(cur);
        cur = el;
        if (el) {
          widths.current.set(key, el.offsetWidth + 0.5); // offsetWidth rounds; the observer's next note is exact
          ro.current?.observe(el);
        }
      };
      refs.current.set(key, f);
    }
    return f;
  };
  const barRef = useCallback((el: HTMLDivElement | null) => {
    bar.current = el;
    if (el) {
      avail.current = el.clientWidth;
      ro.current?.observe(el);
    }
  }, []);
  // Before the first paint and when the items change, decide from what is
  // measured now, so the bar is never drawn overflowing.
  const sig = items.map((i) => i.key).join() + "|" + steps.map((s) => s.key + s.to).join();
  useLayoutEffect(decide, [sig, decide]);

  const shape = shapeAt(steps, Math.min(n, steps.length));
  const more = new Set(inMore(shape));
  const part = (it: BarItem) => {
    if (shape.menu.has(it.key)) return null;
    const c = shape.compact.has(it.key) && it.compact;
    const key = c ? it.key + "~c" : it.key;
    const draw = c ? it.compact : it.bar;
    const extra = typeof draw === "function" ? items.filter((i) => shape.menu.has(i.key) && hostOf(shape, i.key) === it.key).flatMap((i) => i.rows) : [];
    return (
      <span key={key} className="cItem" data-ci={key} ref={watch(key)}>
        {typeof draw === "function" ? draw(extra) : draw}
      </span>
    );
  };
  const rows = items.filter((i) => more.has(i.key)).flatMap((i) => i.rows);
  const mids = items.filter((i) => i.mid && !shape.menu.has(i.key));
  return (
    <div className="cBar" ref={barRef}>
      {items.filter((i) => !i.right && !i.mid).map(part)}
      <span className="grow" />
      {mids.length > 0 && (
        <>
          {mids.map(part)}
          <span className="grow" />
        </>
      )}
      {items.filter((i) => i.right).map(part)}
      {rows.length > 0 && (
        <span className="cItem" data-ci="~more" ref={watch("~more")}>
          <MoreMenu rows={rows} />
        </span>
      )}
      <span className="cItem cEnd" data-ci="~end" ref={watch("~end")}>
        {end}
      </span>
    </div>
  );
}

/** The kebab: three dots stacked, drawn like the bar's other icons. */
export function IconKebab() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className="kebab">
      <circle cx="12" cy="5.5" r="1.6" />
      <circle cx="12" cy="12" r="1.6" />
      <circle cx="12" cy="18.5" r="1.6" />
    </svg>
  );
}

type View = Row | { kind: "back"; label: string };

/** The "⋮" button and its menu: a row per thing the bar gave up, each
 *  working as it does on the bar. ↑ ↓ (Home, End) move, Enter, Space or →
 *  open a sub-list (a select's choices) or choose, ← or Esc go back out
 *  of a sub-list, Esc closes and puts the focus back on ⋮; Tab or a click
 *  away closes. The bar's icon menus (the computer, done when) are the
 *  same menu behind their own button: icon, label (its aria-label, the
 *  value in it), and the menu anchored at the icon (right: its right
 *  edge) instead of the bar's. */
export function MoreMenu({
  rows,
  icon,
  label = "More",
  title = "More: what does not fit on the bar",
  name,
  badge,
  right,
}: {
  rows: Row[];
  icon?: ReactNode;
  label?: string;
  title?: string;
  name?: string; // the menu's own label, when not the button's
  badge?: ReactNode; // drawn inside the button after the icon: a count, a dot
  right?: boolean;
}) {
  const own = !!icon;
  const [open, setOpen] = useState(false);
  const [path, setPath] = useState<number[]>([]);
  const [at, setAt] = useState(-1);
  const btn = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLSpanElement>(null);
  const menu = useRef<HTMLDivElement>(null);

  let list: Row[] = rows;
  const subs: (Row & { kind: "sub" })[] = [];
  for (const i of path) {
    const r = list[i];
    if (r?.kind !== "sub") break;
    subs.push(r);
    list = r.rows;
  }
  const sub = subs[subs.length - 1];
  const view: View[] = sub ? [{ kind: "back", label: sub.label }, ...list] : list;
  const stopsAt = view.map((r, i) => (r.kind === "back" ? i : -1)).filter((i) => i >= 0);
  stopsAt.push(...stops(list).map((i) => i + (sub ? 1 : 0)));
  stopsAt.sort((a, b) => a - b);

  const close = (refocus: boolean) => {
    setOpen(false);
    setPath([]);
    setAt(-1);
    if (refocus) btn.current?.focus();
  };
  // The focus follows at.
  useLayoutEffect(() => {
    if (!open) return;
    const el = menu.current?.querySelector<HTMLElement>(`[data-i="${at}"]`);
    (el ?? menu.current)?.focus();
  }, [open, at, path]);
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && close(false);
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [open]);

  const first = (v: View[], offset: number, inner: Row[]) => {
    const checked = inner.findIndex((r) => r.kind === "check" && r.checked && !r.disabled);
    if (checked >= 0) return checked + offset;
    const s = stops(inner);
    return s.length ? s[0] + offset : v.length && v[0].kind === "back" ? 0 : -1;
  };
  const openAt = (last: boolean) => {
    setOpen(true);
    setPath([]);
    const s = stops(rows);
    setAt(s.length ? (last ? s[s.length - 1] : s[0]) : -1);
  };
  const back = () => {
    const out = path[path.length - 1];
    setPath(path.slice(0, -1));
    setAt(path.length > 1 ? out + 1 : out); // the sub's row, one down if a back row heads the list
  };
  const choose = (i: number) => {
    const r = view[i];
    if (!r) return;
    if (r.kind === "back") return back();
    if (r.kind === "sub") {
      if (r.disabled) return;
      const li = i - (sub ? 1 : 0);
      setPath([...path, li]);
      setAt(first([{ kind: "back", label: r.label }, ...r.rows], 1, r.rows));
      return;
    }
    if (r.kind === "action" || r.kind === "check") {
      if (r.disabled) return;
      r.onSelect();
      close(true);
    }
  };
  const key = (e: React.KeyboardEvent) => {
    const k = e.key;
    if (k === "ArrowDown" || k === "ArrowUp") setAt(step(stopsAt, at, k === "ArrowDown" ? 1 : -1));
    else if (k === "Home") setAt(stopsAt[0] ?? -1);
    else if (k === "End") setAt(stopsAt[stopsAt.length - 1] ?? -1);
    else if (k === "Enter" || k === " ") choose(at);
    else if (k === "ArrowRight") {
      if (view[at]?.kind === "sub") choose(at);
      else return;
    } else if (k === "ArrowLeft") {
      if (path.length) back();
      else return;
    } else if (k === "Escape") {
      if (path.length) back();
      else close(true);
    } else if (k === "Tab") {
      close(false);
      return;
    } else return;
    e.preventDefault();
    e.stopPropagation();
  };

  return (
    <span className={"tmenuBox" + (own ? "" : " cMoreBox")} ref={box}>
      <button
        ref={btn}
        type="button"
        className={"cIcon" + (own ? (badge ? " cWide" : "") : " cMore") + (open ? " on" : "")}
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        title={title}
        onClick={() => (open ? close(false) : openAt(false))}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            openAt(e.key === "ArrowUp");
          }
        }}
      >
        {icon ?? <IconKebab />}
        {badge}
      </button>
      {open && <div className="cDim" aria-hidden="true" onClick={() => close(false)} />}
      {open && (
        <div className={"tmenu " + (own ? "cPopMenu" + (right ? " cRight" : "") : "cMoreMenu")} role="menu" aria-label={sub ? sub.label : (name ?? label)} tabIndex={-1} ref={menu} onKeyDown={key}>
          {view.map((r, i) => {
            const on = { "data-i": i, tabIndex: i === at ? 0 : -1, onClick: () => choose(i), onMouseEnter: () => stopsAt.includes(i) && setAt(i) };
            switch (r.kind) {
              case "back":
                return (
                  <button key={i} type="button" role="menuitem" className="cMoreBack" {...on}>
                    ‹ {r.label}
                  </button>
                );
              case "sub":
                return (
                  <button key={i} type="button" role="menuitem" aria-haspopup="menu" aria-label={r.value ? `${r.label}: ${r.value}` : r.label} disabled={r.disabled} {...on}>
                    <span className="cMoreLabel">
                      {r.label}
                      {r.value && <span className="cMoreVal">: {r.value}</span>}
                    </span>
                    <span className="cMoreGo" aria-hidden="true">
                      ›
                    </span>
                  </button>
                );
              case "action":
                return (
                  <button key={i} type="button" role="menuitem" disabled={r.disabled} {...on}>
                    <span className="cMoreLabel">{r.label}</span>
                    {r.hint && <span className="cMoreHint">{r.hint}</span>}
                  </button>
                );
              case "check":
                return (
                  <button key={i} type="button" role={r.radio ? "menuitemradio" : "menuitemcheckbox"} aria-checked={r.checked} disabled={r.disabled} {...on}>
                    <span className="tmenuMark">{r.radio ? (r.checked ? "●" : "○") : r.checked ? "✓" : ""}</span>
                    <span className="cMoreLabel">{r.label}</span>
                    {r.hint && <span className="cMoreHint">{r.hint}</span>}
                  </button>
                );
              case "info":
                // A button drawn in an info row (the phone bar's About: an ask's Review) closes the menu as a row does.
                return (
                  <div key={i} role="none" className="cMoreInfo" onClick={(e) => (e.target as Element).closest("button") && close(false)}>
                    {r.label}
                    {r.node}
                  </div>
                );
              case "head":
                return (
                  <div key={i} role="none" className="tmenuHead">
                    {r.label}
                  </div>
                );
              case "sep":
                return <div key={i} role="separator" className="tmenuSep" />;
            }
          })}
        </div>
      )}
    </span>
  );
}
