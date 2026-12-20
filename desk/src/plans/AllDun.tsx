// Waiting on you's empty state (Carl 2026-12-17: "the message should be a
// cutesy all dun! And then a list of sessions that are actively working,
// or by last activity", "With a search loaded so I can just type to
// search"; and no sentence under it: '"Nothing waits on you" is dumb,
// very llm-ese'): the heading, then the sessions as the side bar
// rows them (nav/SessRows.tsx), the working ones first, then the rest by
// their last activity; a search above them, the switcher's own match
// (Switcher.tsx rowMatches: name, folder, agent, host, the last message),
// Enter opening the top one. On the desktop the search has the focus when
// the view opens, unless the person is typing somewhere else; on a phone
// it waits for a tap (the keyboard would cover the list).

import { useEffect, useRef, useState } from "react";
import { navModel, type NavSession } from "../nav/model";
import { SessRow, useUi } from "../nav/SessRows";
import { openAll, openNav } from "../nav/SideNav";
import { useFavorites } from "../nav/favorites";
import { useHostLoops, useLogged } from "../recent";
import * as store from "../store";
import { rowMatches } from "../Switcher";
import "../nav/nav.css";

/** How many sessions show before More. */
export const ALL_DUN_ROWS = 8;

/** A session works now: a turn running, a sub-agent or a background job. */
const working = (n: NavSession) => n.status === "working" || n.subagents > 0 || !!n.s.jobs?.some((j) => j.state === "running");

/** The sessions as the empty state lists them: the working first, then by last activity, newest first. */
export function allDunRows(every: NavSession[], q = ""): NavSession[] {
  const t = q.trim().toLowerCase();
  const rows = t ? every.filter((n) => rowMatches(t, { kind: "session", label: n.title, detail: n.snippet, find: `${n.s.cwd} ${n.s.agent} ${n.s.host}` })) : every;
  return [...rows].sort((a, b) => Number(working(b)) - Number(working(a)) || (b.at ?? 0) - (a.at ?? 0));
}

/** Whether the person is typing somewhere (a composer, a field): the search does not take the focus then. */
function typingElsewhere(): boolean {
  const el = document.activeElement as HTMLElement | null;
  return !!el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.isContentEditable);
}

export function AllDun({ back }: { /** The chat whose ask was answered last here: a way back to it. */ back?: { name: string; open: () => void } } = {}) {
  const st = store.useStore((s) => s);
  const logged = useLogged(st);
  const loops = useHostLoops();
  const favs = useFavorites();
  const ui = useUi();
  const [q, setQ] = useState("");
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!store.get().phone && !typingElsewhere()) field.current?.focus({ preventScroll: true });
  }, []);
  const m = navModel(st, logged, favs, loops);
  const all = allDunRows(m.every, q);
  const rows = all.slice(0, ALL_DUN_ROWS);
  const how = st.phone ? "tab" : "new";
  return (
    <div className="allDun">
      <h2 className="plHead allDunHead">All dun!</h2>
      {back && (
        <p className="allDunBack">
          <button type="button" className="linkish" onClick={back.open}>
            Back to {back.name}
          </button>
        </p>
      )}
      <label className="sr" htmlFor="allDunSearch">
        Search the sessions
      </label>
      <input
        id="allDunSearch"
        ref={field}
        className="allDunSearch"
        type="search"
        placeholder="Search the sessions…"
        value={q}
        onChange={(e) => setQ(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && all[0]) {
            e.preventDefault();
            openNav(all[0], how);
          }
        }}
      />
      {rows.length === 0 ? (
        <p className="navNone">{q.trim() ? "No session matches." : "No sessions yet."}</p>
      ) : (
        <ul className="navList allDunRows">
          {rows.map((n) => (
            <SessRow key={n.key} n={n} onOpen={() => openNav(n, how)} ask={ui.ask} />
          ))}
        </ul>
      )}
      {all.length > rows.length && (
        <button type="button" className="navMore" onClick={openAll}>
          More · {all.length}
        </button>
      )}
    </div>
  );
}
