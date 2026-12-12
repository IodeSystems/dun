// The session's tool calls menu, in its message bar: Expand all, Collapse
// all (also Ctrl/Cmd+Shift+E, which turns between them), and the browser's
// setting: grouped (runs as one line) or every call drawn whole.

import { useEffect, useRef, useState } from "react";
import * as fold from "./fold";
import type { Row } from "../tiles/cbar";

const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
export const foldKeys = mac ? "⌘⇧E" : "Ctrl+Shift+E";

/** Ctrl/Cmd+Shift+E: Expand all, or Collapse all after an Expand all. */
export function foldKey(e: React.KeyboardEvent, skey: string): boolean {
  if (!(e.ctrlKey || e.metaKey) || !e.shiftKey || e.altKey || e.key.toLowerCase() !== "e") return false;
  e.preventDefault();
  e.stopPropagation();
  fold.setAll(skey, fold.allOf(skey) !== true);
  return true;
}

export function ToolsMenu({ skey }: { skey: string }) {
  fold.useFolds();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && (e.stopPropagation(), setOpen(false));
    document.addEventListener("pointerdown", away, true);
    document.addEventListener("keydown", esc, true);
    return () => {
      document.removeEventListener("pointerdown", away, true);
      document.removeEventListener("keydown", esc, true);
    };
  }, [open]);
  const view = fold.getView();
  const pick = (f: () => void) => () => {
    f();
    setOpen(false);
  };
  return (
    <div className="tmenuBox" ref={box}>
      <button type="button" className="cIcon" aria-label="Tool calls" aria-haspopup="menu" aria-expanded={open} title={`Tool calls: expand or collapse all (${foldKeys}), grouped or expanded`} onClick={() => setOpen(!open)}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="M5 7h14M5 12h14M5 17h9" />
        </svg>
      </button>
      {open && (
        <div className="tmenu" role="menu" aria-label="Tool calls">
          <button type="button" role="menuitem" disabled={view === "expanded"} onClick={pick(() => fold.setAll(skey, true))}>
            Expand all <kbd>{foldKeys}</kbd>
          </button>
          <button type="button" role="menuitem" disabled={view === "expanded"} onClick={pick(() => fold.setAll(skey, false))}>
            Collapse all
          </button>
          <div className="tmenuSep" />
          <div className="tmenuHead">Tool calls</div>
          <button type="button" role="menuitemradio" aria-checked={view === "grouped"} onClick={pick(() => fold.setView("grouped"))}>
            <span className="tmenuMark">{view === "grouped" ? "●" : "○"}</span> Grouped
          </button>
          <button type="button" role="menuitemradio" aria-checked={view === "expanded"} onClick={pick(() => fold.setView("expanded"))}>
            <span className="tmenuMark">{view === "expanded" ? "●" : "○"}</span> Always expanded
          </button>
        </div>
      )}
    </div>
  );
}

/** The menu as a row of the message bar's "⋮" menu (tiles/cbar.ts): the
 *  same four choices, as a sub-list. */
export function toolRows(skey: string): Row {
  const view = fold.getView();
  return {
    kind: "sub",
    label: "Tool calls",
    value: view === "grouped" ? "grouped" : "always expanded",
    rows: [
      { kind: "action", label: `Expand all (${foldKeys})`, disabled: view === "expanded", onSelect: () => fold.setAll(skey, true) },
      { kind: "action", label: "Collapse all", disabled: view === "expanded", onSelect: () => fold.setAll(skey, false) },
      { kind: "sep" },
      { kind: "head", label: "Tool calls" },
      { kind: "check", radio: true, label: "Grouped", checked: view === "grouped", onSelect: () => fold.setView("grouped") },
      { kind: "check", radio: true, label: "Always expanded", checked: view === "expanded", onSelect: () => fold.setView("expanded") },
    ],
  };
}
