// A section's Recent window (docs/product.md principle 12, "Pinned,
// active, recent"; Carl 2026-12-27: "a "Recent (count)" and you could
// click on it which would open a tab window with the recent in a
// searchable manner under that section"). Opened by the side bar's
// "Recent (N)" under Needs you, Working or Waiting on others
// (store.openRecent, one window per section). Its title line: the
// section's name and Recent, its search at the right. Its rows: the
// section's Recent (grouped.ts recentOf, from the bar's own model,
// bar.ts useBar), newest first, whole, each the bar's row with Pin and
// Pull back at its right. A click opens the row; Pin puts it in Pinned;
// Pull back puts it in Active as the newest (tiers.ts touch), in its
// state's section, and the oldest of Active's count goes to Recent.
// The window and the bar share one in-use: under the pointer here, no
// row moves on either.

import { useState } from "react";
import { barMatch, type NavSession } from "./model";
import { sectionName, touch, useInUse, type RecentSection } from "./tiers";
import { useBar } from "./bar";
import { SessRow, useUi, type RowShow } from "./SessRows";
import { addFavorite, isFavorite, removeFavorite, useFavorites } from "./favorites";
import * as store from "../store";
import { openNav } from "./SideNav";
import "./nav.css";

/** Pin: n into Pinned, in the person's order (favorites.ts); it leaves this list, unless closed (a closed pinned row is in Recent). Unpin: off Pinned. */
const pin = (n: NavSession) => void (isFavorite(n.key) ? removeFavorite(n.key) : addFavorite({ host: n.s.host, agent: n.s.agent, sessionId: n.s.id, cwd: n.s.cwd, title: n.s.title }));

export function RecentWin({ section }: { section: RecentSection }) {
  const use = useInUse();
  const { now, gr, recentShow, lineOf } = useBar(use.inUse);
  const ui = useUi();
  useFavorites(); // Pin or Unpin follows the list
  const [q, setQ] = useState("");
  const all = gr.recentOf[section];
  const shown = q.trim() ? all.filter((n) => barMatch(n, q, lineOf(n))) : all;
  const name = sectionName[section] + " · Recent";
  const show = (n: NavSession): RowShow => ({
    ...recentShow(n),
    act: (
      <>
        <button type="button" className="navLink navActBtn" title={isFavorite(n.key) ? "Unpin: off the Pinned section" : "Pin: keep it in Pinned, in your order"} onClick={() => pin(n)}>
          {isFavorite(n.key) ? "Unpin" : "Pin"}
        </button>
        <button type="button" className="navLink navActBtn" title="Pull back: into Active as the newest" onClick={() => touch(n.key)}>
          Pull back
        </button>
      </>
    ),
  });
  return (
    <div className="pane recentWin" data-sec={"recent-" + section} onPointerEnter={use.onPointerEnter} onPointerDown={use.onPointerDown} onPointerLeave={use.onPointerLeave}>
      <div className="recentHead">
        <span className="recentName">{name}</span>
        <div className="navSearchLine">
          <input
            type="search"
            className="navSearch"
            placeholder="Search"
            aria-label={`Search ${name}: title, line or folder`}
            value={q}
            onChange={(e) => setQ(e.currentTarget.value)}
            onKeyDown={(e) => {
              if (e.key !== "Escape" || !q) return;
              e.preventDefault();
              e.stopPropagation(); // Escape cleared the search, nothing else
              setQ("");
            }}
          />
          {q && (
            <button type="button" className="navSearchClear" aria-label="Clear the search" title="Clear (Esc)" onClick={() => setQ("")}>
              ×
            </button>
          )}
        </div>
      </div>
      {all.length === 0 ? (
        <p className="navNone">Nothing recent here yet.</p>
      ) : shown.length === 0 ? (
        <p className="navNone">None match.</p>
      ) : (
        <ul className="navList">
          {shown.map((n) => (
            <SessRow key={n.key} n={n} onOpen={() => openNav(n, store.get().phone ? "tab" : "new")} ask={ui.ask} now={now} show={show(n)} />
          ))}
        </ul>
      )}
    </div>
  );
}
