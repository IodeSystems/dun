// A run of tool calls in a session's log, as one quiet line (docs/
// dun-acp.md, "Tool call groups"); groups.ts says what a run is.
//
//   ▸ 32 tool calls · RUN Run the tests $ go test ./... — ok pkg/a   ⟳ 1m 12s
//     ✗ RUN Run lint  failed                   (failed calls stay shown)
//
// Its "✕ 2 failed" is a button: it opens the run, scrolls its box to the
// last failed call and opens that call; while one is shown so, "failed 2
// of 3 ‹ ›" (and [ ], Alt+↑ ↓ in the run) step through the others.
//     ▾ Reading the config · 4s · 80 words     (the run's thought, while its turn runs)
//
// No box, no bar: a line in the transcript. While the run is live, the
// line says what runs now (or the thought streaming); after, the kinds it
// made. Open, a line per call and thought, in a box of at most about 2/5
// of the screen that scrolls (hold.ts); a call's line opens to its full
// card. A run of one call and nothing else is that call's line.
//
// No bounce (hold.ts): the run's block never gets shorter while its turn
// runs, and lets go only out of view after it.

import { memo, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { ImageSet } from "../images/ctx";
import { itemImages, type SetEntry } from "../images/set";
import { Viewer } from "../images/Viewer";
import type { Item, ToolCall } from "../session";
import { editRows } from "./diff";
import { isTextTarget } from "../keymap/emacsdom";
import { breakdown, countText, durText, editCount, failedIds, failLines, failStep, failText, isFailed, isRunning, kindOf, peek, summarize, summaryText, type RunSummary } from "./groups";
import * as fold from "./fold";
import { nearestTop, showIn, useHold } from "./hold";
import { thinkHeadline } from "./think";
import { ScrollBox, Think, useTick } from "./Think";
import { commandOf, kindLabel, statusLabel, ToolCard } from "./ToolCard";

/** A run's entries: its calls, and the thoughts among them (thoughts are items). */
export type Thought = { at: number; thought: string; started?: number; ended?: number };
export type Entry = { at: number; t: ToolCall } | Thought;

export interface RunProps {
  skey: string;
  entries: Entry[];
  cwd: string;
  host: string;
  live: boolean; // the run is the log's last block and the agent is working
  active?: boolean; // the run is in the turn that runs now: held (hold.ts)
  askId?: string; // the call a permission question is about
}

const same = (a: RunProps, b: RunProps) =>
  a.skey === b.skey &&
  a.cwd === b.cwd &&
  a.host === b.host &&
  a.live === b.live &&
  a.active === b.active &&
  a.askId === b.askId &&
  a.entries.length === b.entries.length &&
  a.entries.every((e, i) => {
    const f = b.entries[i];
    return e.at === f.at && ("t" in e ? "t" in f && e.t === f.t : "thought" in f && e.thought === f.thought && e.ended === f.ended);
  });

/** The images of a run's calls, in order (the set its chip's viewer pages through). */
function runImages(entries: Entry[], cwd: string, host: string): SetEntry[] {
  const out: SetEntry[] = [];
  for (const e of entries) if ("t" in e) out.push(...itemImages({ kind: "tool", id: e.t.id } as Item, e.t, cwd, host, e.at));
  return out;
}

export const ToolRun = memo(function ToolRun(p: RunProps) {
  fold.useFolds();
  const calls = p.entries.filter((e): e is { at: number; t: ToolCall } => "t" in e);
  const imgs = useMemo(() => runImages(p.entries, p.cwd, p.host), [p.entries, p.cwd, p.host]);
  const running = p.live && calls.some((c) => isRunning(c.t));
  useTick(running);
  const ref = useRef<HTMLDivElement>(null);
  // One call and nothing else: its own line. The same block either way, so
  // its hold lasts as the run grows.
  const lone = calls.length === 1 && p.entries.length === 1;
  const said = calls.length ? fold.said(p.skey, (lone ? "call:" : "run:") + calls[0].t.id) : undefined;
  const held = useHold(ref, !!p.active, said);
  if (!calls.length) return null;
  const s = summarize(
    calls.map((c) => c.t),
    imgs.length,
  );
  return (
    <div ref={ref} className="trunBlock">
      {lone ? <CallLine {...p} e={calls[0]} /> : <Group {...p} calls={calls} s={s} imgs={imgs} held={held} />}
    </div>
  );
}, same);

/** What the run's line says after its count: live, what runs now (or the
 *  thought streaming); after, the kinds it made (or its last call). */
function Now({ entries, live, s }: { entries: Entry[]; live: boolean; s: RunSummary }) {
  const last = entries[entries.length - 1];
  if (live && "thought" in last) return <span className="trunWhat thinking">{thinkHeadline(last.thought, true) || "thinking…"}</span>;
  const b = breakdown(s);
  if (!live && b) return <span className="trunWhat">{b}</span>;
  const t = live && s.running ? s.running : [...entries].reverse().find((e): e is { at: number; t: ToolCall } => "t" in e)?.t;
  if (!t) return null;
  const cmd = commandOf(t);
  const out = live && isRunning(t) ? peek(t, 1)[0] : undefined;
  return (
    <span className="trunWhat">
      <span className={"tkind " + kindOf(t)}>{kindLabel[kindOf(t)]}</span> {t.title}
      {cmd && cmd !== t.title && <span className="tcmdInline mono"> $ {cmd}</span>}
      {out && <span className="tlast mono"> — {out}</span>}
    </span>
  );
}

/** Where the failure marker took the person: the failed call shown, and
 *  how many times (each jump, even to the same call, scrolls and flashes). */
interface FailNav {
  id: string;
  seq: number;
}

/**
 * The failure marker's jumps, in the run's box: the call into the box's
 * view (its top at the box's top when it is not wholly in view), the box
 * held where it is (no following its bottom, never shorter: a card folded
 * on a step does not shrink it), the run into the log's view (nearest),
 * and a brief flash on the call.
 */
function useFailJump(ref: RefObject<HTMLDivElement | null>, nav: FailNav | null, before: number) {
  useLayoutEffect(() => {
    const root = ref.current;
    const box = root?.querySelector<HTMLElement>(".trunRows");
    if (!root) return;
    if (!nav) {
      root.style.minHeight = "";
      if (box) {
        delete box.dataset.nofollow;
        box.style.minHeight = "";
      }
      return;
    }
    // The run never shorter than it was shut (its failed rows, a card open
    // among them, can be taller than the box): opening it moves nothing.
    root.style.minHeight = Math.max(before, parseFloat(root.style.minHeight) || 0) + "px";
    if (!box) return;
    box.dataset.nofollow = "1";
    box.style.minHeight = Math.max(box.offsetHeight, parseFloat(box.style.minHeight) || 0) + "px";
    const el = box.querySelector<HTMLElement>(`[data-call="${CSS.escape(nav.id)}"]`);
    if (!el) return;
    box.scrollTop = showIn(box.scrollTop, box.getBoundingClientRect(), el.getBoundingClientRect());
    const log = root.closest<HTMLElement>(".log");
    if (log) {
      const to = nearestTop(log.scrollTop, log.getBoundingClientRect(), root.getBoundingClientRect());
      if (to !== log.scrollTop) log.scrollTop = to;
    }
    // A step that reached an end disables its button: the keys stay in the run.
    const a = document.activeElement;
    if (a instanceof HTMLButtonElement && a.disabled && root.contains(a)) root.querySelector<HTMLElement>(".tfailMark")?.focus({ preventScroll: true });
    el.classList.remove("tflash");
    void el.offsetWidth; // the flash again on a second jump to it
    el.classList.add("tflash");
    const done = () => el.classList.remove("tflash");
    el.addEventListener("animationend", done, { once: true });
  }, [nav?.seq, nav === null, ref, before]);
}

function Group({ skey, entries, cwd, host, live, askId, calls, s, imgs, held }: RunProps & { calls: { at: number; t: ToolCall }[]; s: RunSummary; imgs: SetEntry[]; held: boolean }) {
  const id = "run:" + calls[0].t.id;
  const open = fold.isOpen(skey, id);
  const [viewing, setViewing] = useState(false);
  // The failure marker (docs/dun-acp.md, "Tool call groups"): which failed
  // call it took the person to, and the cards it opened to get there (one
  // left is folded again; one the person had opened stays open).
  const fails = failedIds(calls.map((c) => c.t));
  const [nav, setNav] = useState<FailNav | null>(null);
  const opened = useRef(new Set<string>());
  const ref = useRef<HTMLDivElement>(null);
  const [before, setBefore] = useState(0); // the run's height when the walk began
  if (nav && (!open || !fails.includes(nav.id))) setNav(null); // the run folded: the walk is over
  useFailJump(ref, nav, before);
  const go = (to: string | undefined) => {
    if (!to) return;
    const was = nav?.id;
    if (!nav) {
      opened.current.clear(); // a new walk: what an old one left open is the person's now
      setBefore(ref.current?.offsetHeight ?? 0);
    }
    if (was && was !== to && opened.current.delete(was)) fold.setOpen(skey, "call:" + was, false);
    if (!fold.isOpen(skey, "call:" + to)) {
      fold.setOpen(skey, "call:" + to, true);
      opened.current.add(to);
    }
    if (!open) fold.setOpen(skey, id, true);
    setNav({ id: to, seq: (nav?.seq ?? 0) + 1 });
  };
  const step = (d: -1 | 1) => go(failStep(fails, nav?.id ?? null, d));
  const at = nav ? fails.indexOf(nav.id) : -1;
  const onKey = (e: KeyboardEvent) => {
    if (!fails.length || e.ctrlKey || e.metaKey || isTextTarget(e.target)) return;
    const d = !e.altKey && e.key === "[" ? -1 : !e.altKey && e.key === "]" ? 1 : e.altKey && e.key === "ArrowUp" ? -1 : e.altKey && e.key === "ArrowDown" ? 1 : 0;
    if (d) {
      e.preventDefault();
      e.stopPropagation();
      step(d);
    } else if (e.key === "Escape" && nav) {
      e.stopPropagation();
      setNav(null);
    }
  };
  const cur = live ? s.running : undefined;
  // Shut, the run still shows what needs the person: failed calls and the
  // one waiting on a permission question; and while its turn runs (held),
  // its latest thought, open, so thinking is read as it streams.
  const needs = entries.filter((e) => "t" in e && (isFailed(e.t) || e.t.id === askId));
  const lastThought = held ? [...entries].reverse().find((e): e is Thought => "thought" in e) : undefined;
  const row = (e: Entry, i: number) =>
    "t" in e ? (
      <CallLine key={e.at} skey={skey} e={e} cwd={cwd} host={host} live={live} askId={askId} entries={entries} inRun focused={nav?.id === e.t.id} />
    ) : (
      <Think key={e.at} skey={skey} at={e.at} text={e.thought} started={e.started} ended={e.ended} live={live && i === entries.length - 1} active={false} hold={false} cwd={cwd} host={host} />
    );
  return (
    <div ref={ref} className={"trun" + (cur ? " live" : "") + (s.failed ? " hasFailed" : "") + (open ? " open" : "")} data-run={calls[0].t.id} onKeyDown={onKey}>
      <div className="trunHead">
        <button type="button" className="trunMain" aria-expanded={open} title={summaryText(s) + (open ? " — fold" : " — show each call")} onClick={() => fold.setOpen(skey, id, !open)}>
          <span className="tchev" aria-hidden="true">
            {open ? "▾" : "▸"}
          </span>
          <span className="trunCount">{countText(s.calls)}</span>
          <span className="trunSep" aria-hidden="true">
            ·
          </span>
          <Now entries={entries} live={live} s={s} />
        </button>
        {imgs.length > 0 && (
          <button type="button" className="tchip" title="View the images of these calls" onClick={() => setViewing(true)}>
            {imgs.length} image{imgs.length === 1 ? "" : "s"}
          </button>
        )}
        {s.failed > 0 && (
          <span className="tfailNav">
            <button type="button" className="tbad tfailMark" title={`Show the last failed call${s.failed > 1 ? " ([ ] or Alt+↑ ↓ for the others)" : ""}`} onClick={() => go(fails[fails.length - 1])}>
              ✕ {at >= 0 && fails.length > 1 ? `failed ${at + 1} of ${fails.length}` : `${s.failed} failed`}
            </button>
            {at >= 0 && fails.length > 1 && (
              <>
                <button type="button" className="tfailStep" aria-label="Previous failed call" title="Previous failed call ([ or Alt+↑)" disabled={at === 0} onClick={() => step(-1)}>
                  ‹
                </button>
                <button type="button" className="tfailStep" aria-label="Next failed call" title="Next failed call (] or Alt+↓)" disabled={at === fails.length - 1} onClick={() => step(1)}>
                  ›
                </button>
              </>
            )}
          </span>
        )}
        {cur && <span className="tspin" aria-label="running" />}
        {s.ms !== undefined && <span className="tdur">{durText(s.ms)}</span>}
      </div>
      {open ? (
        <ScrollBox className="trunRows">{entries.map(row)}</ScrollBox>
      ) : (
        (needs.length > 0 || lastThought) && (
          <div className="trunShown">
            {needs.map((e) => row(e, -1))}
            {lastThought && <Think key={lastThought.at} skey={skey} at={lastThought.at} text={lastThought.thought} started={lastThought.started} ended={lastThought.ended} live={live && lastThought === entries[entries.length - 1]} active={held} hold={false} openByDefault cwd={cwd} host={host} />}
          </div>
        )
      )}
      {viewing && <Viewer set={imgs} start={0} onClose={() => setViewing(false)} />}
    </div>
  );
}

/** One call as a line: kind, title, what it changed or showed, its time and
 *  status; a click opens its full card (folded back from the card's head). */
function CallLine({ skey, e, cwd, host, live, askId, inRun, focused }: RunProps & { e: { at: number; t: ToolCall }; inRun?: boolean; focused?: boolean }) {
  const t = e.t;
  const waiting = t.id === askId;
  const open = waiting || fold.isOpen(skey, "call:" + t.id);
  const imgs = itemImages({ kind: "tool", id: t.id } as Item, t, cwd, host, e.at);
  const [viewing, setViewing] = useState(false);
  const toggle = () => fold.setOpen(skey, "call:" + t.id, !open);
  if (open) {
    const card = <ToolCard t={t} cwd={cwd} host={host} onFold={waiting ? undefined : toggle} waiting={waiting} focused={focused} />;
    return imgs.length ? <ImageSet.Provider value={imgs}>{card}</ImageSet.Provider> : card;
  }
  const k = kindOf(t);
  const cmd = commandOf(t);
  const ed = k === "edit" || k === "delete" || k === "move" ? editCount(t, editRows) : null;
  const ms = t.started !== undefined && t.ended !== undefined ? t.ended - t.started : undefined;
  const run = isRunning(t);
  const bad = isFailed(t);
  // What went wrong: a failed call's first lines; a command that exited
  // non-zero, its last (where a test run or a build says it).
  const fails = !bad ? [] : t.status === "failed" ? failLines(t) : peek(t, 2);
  // Its output's last line, on the line, while it runs alone (no lines
  // under it that would go when it ends).
  const out = run && live && !inRun ? peek(t, 1)[0] : undefined;
  return (
    <div className={"tline " + t.status + (bad && t.status !== "failed" ? " failed" : "") + (inRun ? "" : " alone") + (focused ? " tfocus" : "")} data-call={t.id}>
      <div className="tlineHead">
        <button type="button" className="tlineMain" aria-expanded="false" title={(cmd ? "$ " + cmd : t.title) + " — show the call"} onClick={toggle}>
          <span className="tchev" aria-hidden="true">
            ▸
          </span>
          <span className={"tkind " + k}>{kindLabel[k]}</span>
          <span className="ttitle">
            {t.title}
            {cmd && cmd !== t.title && <span className="tcmdInline mono"> $ {cmd}</span>}
            {out && <span className="tlast mono"> — {out}</span>}
          </span>
        </button>
        {ed && (
          <span className="tcount mono">
            {ed.added > 0 && <span className="tadd">+{ed.added}</span>} {ed.removed > 0 && <span className="tdel">−{ed.removed}</span>}
          </span>
        )}
        {imgs.length > 0 && (
          <button type="button" className="tchip" title="View its images" onClick={() => setViewing(true)}>
            {imgs.length} image{imgs.length === 1 ? "" : "s"}
          </button>
        )}
        {ms !== undefined && <span className="tdur">{durText(ms)}</span>}
        {run && live ? (
          <span className="tspin" aria-label="running" />
        ) : bad ? (
          // The run's marker, the same on a call alone and a call in a run.
          <span className="tbad">✕ {failText(t)}</span>
        ) : (
          <span className={"tstat " + t.status}>{t.status === "completed" ? "✓" : statusLabel(t.status)}</span>
        )}
      </div>
      {fails.length > 0 && (
        <div className="tfail mono">
          {fails.map((l, i) => (
            <div key={i}>{l}</div>
          ))}
        </div>
      )}
      {viewing && <Viewer set={imgs} start={0} onClose={() => setViewing(false)} />}
    </div>
  );
}
