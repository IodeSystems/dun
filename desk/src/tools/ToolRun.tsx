// A run of tool calls in a session's log, as one quiet line (docs/
// dun-acp.md, "Tool call groups"); groups.ts says what a run is.
//
//   ▸ 32 tool calls · RUN Run the tests $ go test ./... — ok pkg/a   ⟳ 1m 12s
//     ✗ RUN Run lint  failed                   (failed calls stay shown)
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

import { memo, useMemo, useRef, useState } from "react";
import { ImageSet } from "../images/ctx";
import { itemImages, type SetEntry } from "../images/set";
import { Viewer } from "../images/Viewer";
import type { Item, ToolCall } from "../session";
import { editRows } from "./diff";
import { breakdown, countText, durText, editCount, failLines, isRunning, kindOf, peek, summarize, summaryText, type RunSummary } from "./groups";
import * as fold from "./fold";
import { useHold } from "./hold";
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

function Group({ skey, entries, cwd, host, live, askId, calls, s, imgs, held }: RunProps & { calls: { at: number; t: ToolCall }[]; s: RunSummary; imgs: SetEntry[]; held: boolean }) {
  const id = "run:" + calls[0].t.id;
  const open = fold.isOpen(skey, id);
  const [viewing, setViewing] = useState(false);
  const cur = live ? s.running : undefined;
  // Shut, the run still shows what needs the person: failed calls and the
  // one waiting on a permission question; and while its turn runs (held),
  // its latest thought, open, so thinking is read as it streams.
  const needs = entries.filter((e) => "t" in e && (e.t.status === "failed" || e.t.id === askId));
  const lastThought = held ? [...entries].reverse().find((e): e is Thought => "thought" in e) : undefined;
  const row = (e: Entry, i: number) =>
    "t" in e ? (
      <CallLine key={e.at} skey={skey} e={e} cwd={cwd} host={host} live={live} askId={askId} entries={entries} inRun />
    ) : (
      <Think key={e.at} skey={skey} at={e.at} text={e.thought} started={e.started} ended={e.ended} live={live && i === entries.length - 1} active={false} hold={false} cwd={cwd} host={host} />
    );
  return (
    <div className={"trun" + (cur ? " live" : "") + (s.failed ? " hasFailed" : "") + (open ? " open" : "")} data-run={calls[0].t.id}>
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
        {s.failed > 0 && <span className="tbad">{s.failed} failed</span>}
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
function CallLine({ skey, e, cwd, host, live, askId, inRun }: RunProps & { e: { at: number; t: ToolCall }; inRun?: boolean }) {
  const t = e.t;
  const waiting = t.id === askId;
  const open = waiting || fold.isOpen(skey, "call:" + t.id);
  const imgs = itemImages({ kind: "tool", id: t.id } as Item, t, cwd, host, e.at);
  const [viewing, setViewing] = useState(false);
  const toggle = () => fold.setOpen(skey, "call:" + t.id, !open);
  if (open) {
    const card = <ToolCard t={t} cwd={cwd} host={host} onFold={waiting ? undefined : toggle} waiting={waiting} />;
    return imgs.length ? <ImageSet.Provider value={imgs}>{card}</ImageSet.Provider> : card;
  }
  const k = kindOf(t);
  const cmd = commandOf(t);
  const ed = k === "edit" || k === "delete" || k === "move" ? editCount(t, editRows) : null;
  const ms = t.started !== undefined && t.ended !== undefined ? t.ended - t.started : undefined;
  const run = isRunning(t);
  const fails = t.status === "failed" ? failLines(t) : [];
  // Its output's last line, on the line, while it runs alone (no lines
  // under it that would go when it ends).
  const out = run && live && !inRun ? peek(t, 1)[0] : undefined;
  return (
    <div className={"tline " + t.status + (inRun ? "" : " alone")} data-call={t.id}>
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
        {run && live ? <span className="tspin" aria-label="running" /> : <span className={"tstat " + t.status}>{t.status === "completed" ? "✓" : statusLabel(t.status)}</span>}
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
