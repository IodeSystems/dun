// A run of tool calls in a session's log, as one line that grows (docs/
// dun-acp.md, "Tool call groups"); groups.ts says what a run is.
//
//   ▸ ▮▮▯ 32 tool calls  12 reads · 8 edits · 10 runs · 2 searches   3 images  2 failed  1m 12s
//     current: RUN go test ./...  ⟳
//     │ ok  pkg/a  0.01s                       (the running call's last lines)
//     ✗ RUN Run lint  failed                   (failed calls stay shown)
//
// Open, it lists a line per call (and per thought between them); a call's
// line opens to its full card. A run of one call is that call's line alone.

import { memo, useEffect, useMemo, useState } from "react";
import { ImageSet } from "../images/ctx";
import { itemImages, type SetEntry } from "../images/set";
import { Viewer } from "../images/Viewer";
import type { Item, ToolCall } from "../session";
import { editRows } from "./diff";
import { breakdown, countText, durText, editCount, failLines, isRunning, kindOf, peek, summarize, summaryText, type RunSummary } from "./groups";
import * as fold from "./fold";
import { commandOf, kindLabel, statusLabel, ToolCard } from "./ToolCard";

/** A run's entries: its calls, and the thoughts among them (thoughts are items). */
export type Entry = { at: number; t: ToolCall } | { at: number; thought: string };

export interface RunProps {
  skey: string;
  entries: Entry[];
  cwd: string;
  host: string;
  live: boolean; // the run is the log's last block and the agent is working
  askId?: string; // the call a permission question is about
}

const same = (a: RunProps, b: RunProps) =>
  a.skey === b.skey &&
  a.cwd === b.cwd &&
  a.host === b.host &&
  a.live === b.live &&
  a.askId === b.askId &&
  a.entries.length === b.entries.length &&
  a.entries.every((e, i) => {
    const f = b.entries[i];
    return e.at === f.at && ("t" in e ? "t" in f && e.t === f.t : "thought" in f && e.thought === f.thought);
  });

/** The images of a run's calls, in order (the set its chip's viewer pages through). */
function runImages(entries: Entry[], cwd: string, host: string): SetEntry[] {
  const out: SetEntry[] = [];
  for (const e of entries) if ("t" in e) out.push(...itemImages({ kind: "tool", id: e.t.id } as Item, e.t, cwd, host, e.at));
  return out;
}

/** A second's tick while something runs: the time so far moves. */
function useTick(on: boolean) {
  const [, set] = useState(0);
  useEffect(() => {
    if (!on) return;
    const t = setInterval(() => set((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, [on]);
}

export const ToolRun = memo(function ToolRun(p: RunProps) {
  fold.useFolds();
  const calls = p.entries.filter((e): e is { at: number; t: ToolCall } => "t" in e);
  const imgs = useMemo(() => runImages(p.entries, p.cwd, p.host), [p.entries, p.cwd, p.host]);
  const running = p.live && calls.some((c) => isRunning(c.t));
  useTick(running);
  if (calls.length === 1) {
    // One call: its own line, the thoughts after it as they are.
    return (
      <>
        <CallLine {...p} e={calls[0]} />
        {p.entries.slice(1).map((e) => ("thought" in e ? <div key={e.at} className="msg thought">{e.thought}</div> : null))}
      </>
    );
  }
  const s = summarize(
    calls.map((c) => c.t),
    imgs.length,
  );
  return <Group {...p} calls={calls} s={s} imgs={imgs} />;
}, same);

function Group({ skey, entries, cwd, host, live, askId, calls, s, imgs }: RunProps & { calls: { at: number; t: ToolCall }[]; s: RunSummary; imgs: SetEntry[] }) {
  const id = "run:" + calls[0].t.id;
  const open = fold.isOpen(skey, id);
  const [viewing, setViewing] = useState(false);
  const cur = live ? s.running : undefined;
  const last = entries[entries.length - 1];
  const b = breakdown(s);
  // Shut, the run still shows what needs the person: failed calls and the
  // one waiting on a permission question.
  const shown = open ? entries : entries.filter((e) => "t" in e && (e.t.status === "failed" || e.t.id === askId));
  return (
    <div className={"trun" + (cur ? " live" : "") + (s.failed ? " hasFailed" : "") + (open ? " open" : "")} data-run={calls[0].t.id}>
      <div className="trunHead">
        <button type="button" className="trunMain" aria-expanded={open} title={summaryText(s) + (open ? " — fold" : " — show each call")} onClick={() => fold.setOpen(skey, id, !open)}>
          <span className="tchev" aria-hidden="true">
            {open ? "▾" : "▸"}
          </span>
          <KindBar s={s} />
          <span className="trunCount">{countText(s.calls)}</span>
          {b && <span className="trunKinds">{b}</span>}
        </button>
        {imgs.length > 0 && (
          <button type="button" className="tchip" title="View the images of these calls" onClick={() => setViewing(true)}>
            {imgs.length} image{imgs.length === 1 ? "" : "s"}
          </button>
        )}
        {s.failed > 0 && <span className="tchip bad">{s.failed} failed</span>}
        {s.ms !== undefined && <span className="tdur">{durText(s.ms)}</span>}
        {cur && <span className="tspin" aria-label="running" />}
      </div>
      {cur ? (
        <Current t={cur} skey={skey} />
      ) : (
        live && last && "thought" in last && <div className="trunNow muted">thinking…</div>
      )}
      {shown.length > 0 && (
        <div className="trunRows">
          {shown.map((e) => ("t" in e ? <CallLine key={e.at} skey={skey} e={e} cwd={cwd} host={host} live={live} askId={askId} entries={entries} inRun /> : <ThoughtLine key={e.at} skey={skey} at={e.at} text={e.thought} />))}
        </div>
      )}
      {viewing && <Viewer set={imgs} start={0} onClose={() => setViewing(false)} />}
    </div>
  );
}

/** The run's kinds as a small stacked bar, each kind its colour. */
function KindBar({ s }: { s: RunSummary }) {
  return (
    <span className="kbar" aria-hidden="true">
      {s.kinds.map((k) => (
        <span key={k.kind} className={"kseg " + k.kind} style={{ flexGrow: k.n }} />
      ))}
    </span>
  );
}

/** The call running now, and its output's last lines. */
function Current({ t, skey }: { t: ToolCall; skey: string }) {
  const cmd = commandOf(t);
  const lines = peek(t);
  return (
    <>
      <div className="trunNow" data-skey={skey}>
        <span className="muted">current:</span> <span className={"tkind " + kindOf(t)}>{kindLabel[kindOf(t)]}</span> <span className="tnowTitle">{t.title}</span>
        {cmd && cmd !== t.title && <span className="tcmdInline mono"> $ {cmd}</span>}
      </div>
      {lines.length > 0 && (
        <div className="tpeek mono" aria-live="polite">
          {lines.map((l, i) => (
            <div key={i}>{l}</div>
          ))}
        </div>
      )}
    </>
  );
}

function ThoughtLine({ skey, at, text }: { skey: string; at: number; text: string }) {
  const id = "thought:" + at;
  const open = fold.isOpen(skey, id);
  return (
    <button type="button" className={"tthought" + (open ? " open" : "")} aria-expanded={open} onClick={() => fold.setOpen(skey, id, !open)}>
      <span className="tchev" aria-hidden="true">
        {open ? "▾" : "▸"}
      </span>
      <span className="tkind think">thought</span> <span className="tthoughtText">{open ? text : text.replace(/\s+/g, " ").trim()}</span>
    </button>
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
  const lines = run && live && !inRun ? peek(t) : [];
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
      {lines.length > 0 && (
        <div className="tpeek mono" aria-live="polite">
          {lines.map((l, i) => (
            <div key={i}>{l}</div>
          ))}
        </div>
      )}
      {viewing && <Viewer set={imgs} start={0} onClose={() => setViewing(false)} />}
    </div>
  );
}
