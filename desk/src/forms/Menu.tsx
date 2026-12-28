// The desk's context menu (docs/dun-acp.md "A tab's menu"): a session
// row's (nav/SessRows.tsx) and a tab's (tiles/TabMenu.tsx). It opens on a
// right-click, Shift+F10 or the Menu key (menuOpenProps), and a long press
// on touch (the caller's). Its items come in groups, a gap between them, no
// divider; an item that does not apply is left out, never greyed. ↑ ↓ Home
// End move, Enter picks, Esc or Tab closes it and gives the opener the
// focus back; a click outside closes it.
//
// RenameField is the inline name field both open from their Rename…: Enter
// saves, Esc or a click away leaves, an empty or unchanged name changes
// nothing, a failed save stays open with the error as its tip.

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

/** Where a menu opens: the pointer, or under the element the keys were on; back gets the focus when it closes. */
export interface MenuAt {
  x: number;
  y: number;
  back?: HTMLElement | null;
}

export interface MenuItem {
  label: ReactNode;
  run: () => void;
  danger?: boolean;
}

/** A context menu key: the Menu key, or Shift+F10. */
export const isMenuKey = (e: React.KeyboardEvent) => e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey);

/** The props that open a menu on an element: right-click, Shift+F10, the Menu key. open gets where. */
export function menuOpenProps(open: (at: MenuAt) => void) {
  return {
    onContextMenu: (e: React.MouseEvent<HTMLElement>) => {
      e.preventDefault();
      const r = e.currentTarget.getBoundingClientRect();
      // A keyboard's contextmenu comes at 0,0 (or the element's corner): under the element then.
      const kb = e.clientX === 0 && e.clientY === 0;
      open({ x: kb ? r.left + 12 : e.clientX, y: kb ? r.bottom : e.clientY, back: e.currentTarget });
    },
    onKeyDown: (e: React.KeyboardEvent<HTMLElement>) => {
      if (!isMenuKey(e)) return;
      e.preventDefault();
      const r = e.currentTarget.getBoundingClientRect();
      open({ x: r.left + 12, y: r.bottom, back: e.currentTarget });
    },
  };
}

/**
 * The menu at at, of groups of items (an empty group is skipped). onClose
 * is called on every close; a pick closes it, then runs the item.
 */
export function Menu({ at, label, groups, onClose, className = "" }: { at: MenuAt; label: string; groups: MenuItem[][]; onClose: () => void; className?: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const close = (focusBack = true) => {
    onClose();
    if (focusBack && at.back?.isConnected) at.back.focus({ preventScroll: true });
  };
  useLayoutEffect(() => {
    if (!box.current) return setPos(null);
    const r = box.current.getBoundingClientRect();
    setPos({ left: Math.max(4, Math.min(at.x, innerWidth - r.width - 4)), top: Math.max(4, Math.min(at.y, innerHeight - r.height - 4)) });
  }, [at]);
  // Placed (it is hidden until then, and a hidden item takes no focus): its first item has the focus.
  useLayoutEffect(() => {
    if (pos) box.current?.querySelector<HTMLElement>('[role="menuitem"]')?.focus({ preventScroll: true });
  }, [pos]);
  useEffect(() => {
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && close(false);
    addEventListener("pointerdown", away, true);
    return () => removeEventListener("pointerdown", away, true);
  }, [at]);
  const onKey = (e: React.KeyboardEvent) => {
    const all = [...(box.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = (j: number) => all[(j + all.length) % all.length]?.focus();
    switch (e.key) {
      case "ArrowDown":
        go(i + 1);
        break;
      case "ArrowUp":
        go(i - 1);
        break;
      case "Home":
        go(0);
        break;
      case "End":
        go(all.length - 1);
        break;
      case "Escape":
      case "Tab":
        close();
        break;
      default:
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  };
  const shown = groups.filter((g) => g.length);
  return (
    <div
      ref={box}
      className={"navMenu " + className}
      role="menu"
      aria-label={label}
      style={pos ? { left: pos.left, top: pos.top } : { left: at.x, top: at.y, visibility: "hidden" }}
      onKeyDown={onKey}
      onContextMenu={(e) => e.preventDefault()}
      onPointerDown={(e) => e.stopPropagation()}
    >
      {shown.map((g, gi) =>
        g.map((it, i) => (
          <button
            key={gi + "." + i}
            role="menuitem"
            tabIndex={-1}
            className={"navMenuItem" + (it.danger ? " danger" : "") + (gi > 0 && i === 0 ? " navMenuGroup" : "")}
            onClick={() => {
              close(false);
              it.run();
            }}
          >
            {it.label}
          </button>
        )),
      )}
    </div>
  );
}

/**
 * A name as a field: Enter calls save with the trimmed name (an empty or
 * unchanged one leaves instead), Esc or a click away leaves. A save that
 * throws keeps the field open, its error the field's tip.
 */
export function RenameField({ value, label, save, leave, className, maxLength = 40 }: { value: string; label: string; save: (name: string) => Promise<void> | void; leave: () => void; className?: string; maxLength?: number }) {
  const [v, setV] = useState(value);
  const [err, setErr] = useState("");
  const done = useRef(false);
  const out = () => {
    done.current = true;
    leave();
  };
  const commit = async () => {
    const t = v.trim();
    if (!t || t === value) return out();
    done.current = true;
    try {
      await save(t);
      leave();
    } catch (e) {
      done.current = false;
      setErr(String((e as Error).message ?? e));
    }
  };
  return (
    <input
      className={className}
      aria-label={label}
      autoFocus
      autoComplete="off"
      data-1p-ignore=""
      data-lpignore="true"
      maxLength={maxLength}
      value={v}
      title={err || undefined}
      aria-invalid={err ? true : undefined}
      onFocus={(e) => e.currentTarget.select()}
      onPointerDown={(e) => e.stopPropagation()}
      onChange={(e) => {
        setV(e.target.value);
        setErr("");
      }}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key === "Enter") {
          e.preventDefault();
          void commit();
        } else if (e.key === "Escape") {
          e.preventDefault();
          out();
        }
      }}
      onBlur={() => !done.current && out()}
    />
  );
}
