// A thought in a session's log (docs/dun-acp.md, "Thinking"): one quiet
// line, its title (think.ts, the TUI's rules) and how long and how much:
//
//   ▾ Reading updates.go · 4s · 120 words          (live: its text below)
//   ▸ Checked the release flow · thought for 8s · 312 words
//
// While its turn runs the text shows under the line, as Markdown, in a box
// of at most about 2/5 of the screen that follows its bottom (hold.ts);
// after the turn it folds to its line once it is out of view. A click (or
// Enter, Space) opens or folds it; the person's choice is kept (fold.ts).

import { memo, useEffect, useRef, useState, type ReactNode } from "react";
import { Markdown } from "../markdown/Markdown";
import * as fold from "./fold";
import { useFollow, useHold } from "./hold";
import { thinkHeadline, thoughtMeta } from "./think";

export interface ThinkProps {
  skey: string;
  at: number; // its place in the log: its fold id
  text: string;
  started?: number;
  ended?: number;
  live: boolean; // streaming now: the log's last item, the agent working
  active: boolean; // its turn runs: held, and shown open unless shut
  cwd: string;
  host: string;
  hold?: boolean; // false: a row in a run, whose block holds it
  openByDefault?: boolean; // with hold false: open unless the person shut it
}

/** A second's tick while on. */
export function useTick(on: boolean) {
  const [, set] = useState(0);
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => set((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, [on]);
}

/** Long content: a box of at most about 2/5 of the screen that scrolls in
 *  place, following its bottom while it grows (hold.ts useFollow). */
export function ScrollBox({ className, children }: { className?: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useFollow(ref);
  return (
    <div ref={ref} className={"sbox" + (className ? " " + className : "")}>
      {children}
    </div>
  );
}

export const Think = memo(function Think(p: ThinkProps) {
  fold.useFolds();
  useTick(p.live);
  const ref = useRef<HTMLDivElement>(null);
  const id = "thought:" + p.at;
  const said = fold.said(p.skey, id);
  const held = useHold(ref, p.hold !== false && p.active, said);
  const open = said ?? (p.hold === false ? !!p.openByDefault : held);
  const head = thinkHeadline(p.text, p.live) || (p.live ? "Thinking…" : "Thought");
  const meta = thoughtMeta(p.text, p.started, p.ended, p.live);
  return (
    <div ref={ref} className={"think" + (p.live ? " live" : "") + (open ? " open" : "")} data-thought={p.at}>
      <button type="button" className="thinkLine" aria-expanded={open} title={open ? "Fold the thought" : "Show the thought"} onClick={() => fold.setOpen(p.skey, id, !open)}>
        <span className="tchev" aria-hidden="true">
          {open ? "▾" : "▸"}
        </span>
        <span className="thinkHead">{head}</span>
        {meta && <span className="thinkMeta">· {meta}</span>}
      </button>
      {open && p.text.trim() && (
        <ScrollBox className="thinkBody">
          <Markdown text={p.text} cwd={p.cwd} host={p.host} />
        </ScrollBox>
      )}
    </div>
  );
});
