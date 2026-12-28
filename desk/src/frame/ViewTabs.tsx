// Two or three views of the one thing on screen (docs/dun-acp.md "The
// phone shell": Page · Chat; later Model · Thinking · Sandbox): the tabs
// and the views, apart, so a frame puts the tabs in its tabs region and
// the views in its content. ← → (Home, End) move between the tabs and
// show each, as WeightTabs does (tiles/Composer.tsx). Every view stays
// mounted, the hidden ones in the same cell, unseen: a draft, a page's
// frame and each view's scroll stay as they were. Never window switching.

import { useState } from "react";
import type { View } from "./frame";

const domId = (id: string) => id.replace(/[^\w-]/g, "_");

/** The view shown, first or the first given. */
export function useViewTab(views: View[] | undefined, first?: string): [string, (id: string) => void] {
  const [at, setAt] = useState(first ?? views?.[0]?.id ?? "");
  const cur = views?.some((v) => v.id === at) ? at : (views?.[0]?.id ?? "");
  return [cur, setAt];
}

/** The tabs: one per view, the one shown in text colour and 600, its note after its label. */
export function ViewTabs({ id, label, views, cur, onPick }: { id: string; label: string; views: View[]; cur: string; onPick: (id: string) => void }) {
  const base = domId(id);
  const go = (to: string, el: HTMLElement) => {
    onPick(to);
    el.querySelector<HTMLElement>(`#${base}-${domId(to)}`)?.focus();
  };
  return (
    <div
      className="viewTabs"
      role="tablist"
      aria-label={label}
      onKeyDown={(e) => {
        const ids = views.map((v) => v.id);
        const n = ids.indexOf(cur), k = ids.length;
        const to = e.key === "ArrowRight" ? ids[(n + 1) % k] : e.key === "ArrowLeft" ? ids[(n + k - 1) % k] : e.key === "Home" ? ids[0] : e.key === "End" ? ids[k - 1] : null;
        if (!to) return;
        e.preventDefault();
        go(to, e.currentTarget);
      }}
    >
      {views.map((v) => (
        <button
          key={v.id}
          type="button"
          role="tab"
          id={`${base}-${domId(v.id)}`}
          aria-selected={v.id === cur}
          aria-controls={`${base}-${domId(v.id)}-panel`}
          tabIndex={v.id === cur ? 0 : -1}
          className={"viewTab" + (v.id === cur ? " on" : "")}
          onClick={() => onPick(v.id)}
        >
          {v.label}
          {v.note && <span className="viewNote">{v.note}</span>}
        </button>
      ))}
    </div>
  );
}

/** The views, every one mounted in one cell, the one shown visible. */
export function ViewPanels({ id, views, cur }: { id: string; views: View[]; cur: string }) {
  const base = domId(id);
  return (
    <div className="viewPanels">
      {views.map((v) => (
        <div key={v.id} className="viewPanel" role="tabpanel" id={`${base}-${domId(v.id)}-panel`} aria-labelledby={`${base}-${domId(v.id)}`} hidden={v.id !== cur} data-view={v.id}>
          {v.body}
        </div>
      ))}
    </div>
  );
}
