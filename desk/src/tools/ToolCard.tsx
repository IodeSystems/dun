// Tool calls in a session's log, and the content of a permission question:
// the call's kind and status, the command it ran, the files it touched
// (each opens in an editor), its edits as diffs and its output, long output
// folded to its first lines.

import { useEffect, useMemo, useState, type ReactNode } from "react";
import { absolute, openFile } from "../editor/open";
import { ImageStrip } from "../images/ImageStrip";
import { RefStrip } from "../refs/RefStrip";
import { toolImages } from "../images/set";
import { highlightLines, type Piece } from "../markdown/highlight";
import { colour } from "../markdown/Markdown";
import type { ToolCall, ToolPart } from "../session";
import { AgentTerm } from "../term/AgentTerm";
import { editRows } from "./diff";
import { failText, isFailed } from "./groups";
import { readout } from "./readout";

const FOLD_LINES = 12; // output longer than this shows its first lines
const FOLD_ROWS = 40; // a diff longer than this, its first rows

export const kindLabel: Record<string, string> = {
  read: "read",
  edit: "edit",
  delete: "delete",
  move: "move",
  search: "search",
  execute: "run",
  think: "think",
  fetch: "fetch",
  switch_mode: "mode",
  other: "tool",
};

export function statusLabel(s: string) {
  return s === "completed" ? "done" : s === "in_progress" ? "running" : s;
}

/** The command an execute call ran, from its raw input, if it says one. */
export function commandOf(t: Pick<ToolCall, "kind" | "rawInput">): string | null {
  const r = t.rawInput;
  if (!r || typeof r !== "object") return null;
  const c = r.command ?? r.cmd;
  if (typeof c === "string" && c.trim()) return c;
  if (Array.isArray(c) && c.every((x) => typeof x === "string")) return c.join(" ");
  return null;
}

const rel = (p: string, cwd: string) => (p.startsWith(cwd.replace(/\/+$/, "") + "/") ? p.slice(cwd.replace(/\/+$/, "").length + 1) : p);

/** The file a read call read, when it names one: its output is that file's text. */
export function readPath(t: Pick<ToolCall, "kind" | "locations" | "rawInput">, cwd: string): string | null {
  if (t.kind !== "read") return null;
  const r = t.rawInput;
  const p = t.locations.length === 1 ? t.locations[0].path : r && typeof r === "object" ? (r.file_path ?? r.path ?? r.abs_path) : null;
  return typeof p === "string" && p ? absolute(p, cwd) : null;
}

/** onFold: the card was opened from its line in a run (ToolRun.tsx); its head folds it back. onOpen: opens the call in a window (ToolWin.tsx). */
export function ToolCard({ t, cwd, host, onFold, onOpen, waiting, focused }: { t: ToolCall; cwd: string; host: string; onFold?: () => void; onOpen?: () => void; waiting?: boolean; focused?: boolean }) {
  const cmd = commandOf(t);
  // An edit's file is named by its diff; its location would say it twice.
  const diffPaths = new Set(t.content.filter((p) => p.type === "diff").map((p) => (p as { path: string }).path));
  const locs = t.locations.filter((l) => !diffPaths.has(absolute(l.path, cwd)) && !diffPaths.has(l.path));
  const bad = isFailed(t);
  const stat = waiting ? "waiting for you" : bad ? "✕ " + failText(t) : statusLabel(t.status);
  const statCls = "tstat " + (bad ? "failed" : t.status);
  return (
    <div className={"tool " + t.status + (bad && t.status !== "failed" ? " failed" : "") + (waiting ? " waiting" : "") + (focused ? " tfocus" : "")} data-call={t.id}>
      {onFold ? (
        <div className="toolHeadWrap">
          <button type="button" className="toolHead foldable" aria-expanded="true" title="Fold to one line" onClick={onFold}>
            <span className="tchev" aria-hidden="true">▾</span>
            <span className={"tkind " + (t.kind ?? "other")}>{kindLabel[t.kind ?? "other"] ?? t.kind}</span>
            <span className="ttitle">{t.title}</span>
            <span className={statCls}>{stat}</span>
          </button>
          {onOpen && <OpenInWindow onOpen={onOpen} />}
        </div>
      ) : (
        <div className="toolHead">
          <span className={"tkind " + (t.kind ?? "other")}>{kindLabel[t.kind ?? "other"] ?? t.kind}</span>
          <span className="ttitle">{t.title}</span>
          <span className={statCls}>{stat}</span>
          {onOpen && <OpenInWindow onOpen={onOpen} />}
        </div>
      )}
      {cmd && cmd !== t.title && <div className="tcmd mono">$ {cmd}</div>}
      {locs.length > 0 && (
        <div className="locs">
          {locs.map((l, j) => (
            <button key={j} className="loc mono" title="Open in an editor" onClick={() => openFile(host, absolute(l.path, cwd), { line: l.line ?? undefined })}>
              {rel(l.path, cwd)}
              {l.line ? `:${l.line}` : ""}
            </button>
          ))}
        </div>
      )}
      <ToolParts parts={t.content} cwd={cwd} host={host} shown={[t.title, cmd ?? ""]} path={readPath(t, cwd)} />
    </div>
  );
}

/** A call's way to its own window (ToolWin.tsx): quiet until its line is pointed at. */
export function OpenInWindow({ onOpen }: { onOpen: () => void }) {
  return (
    <button type="button" className="topen" aria-label="Open in a window" title="Open this call in a window" onClick={onOpen}>
      ↗
    </button>
  );
}

export { toolImages } from "../images/set";

/** Text parts are a file's text when path is given (a read), coloured by its language; else plain. whole: shown unfolded (the tool window). */
export function ToolParts({ parts, cwd, host, shown = [], path = null, whole = false }: { parts: ToolPart[]; cwd: string; host: string; shown?: string[]; path?: string | null; whole?: boolean }) {
  const imgs = useMemo(() => {
    const t = toolImages(parts);
    return { blocks: t.blocks, all: [...t.blocks, ...t.paths] }; // one grid: the blocks, then the paths guessed (quiet)
  }, [parts]);
  // An HTML file or a loopback page the output names: a preview card (refs/). Not a file's own text (a read).
  const outText = useMemo(() => (path ? "" : parts.flatMap((p) => (p.type === "text" ? [p.text] : [])).join("\n")), [parts, path]);
  return (
    <>
      {parts.map((p, i) =>
        p.type === "diff" ? (
          <Diff key={i} part={p} cwd={cwd} host={host} whole={whole} />
        ) : p.type === "text" ? (
          <Output key={i} text={p.text} path={path} whole={whole} />
        ) : p.type === "image" ? null : (
          <AgentTerm key={i} host={host} id={p.terminalId} shown={shown} />
        ),
      )}
      <ImageStrip imgs={imgs.all} host={host} quietFrom={imgs.blocks.length} />
      {outText && <RefStrip text={outText} host={host} cwd={cwd} output />}
    </>
  );
}

/**
 * A file's text coloured by its path's language, a list of pieces per
 * line; null while it is worked out, when the language is unknown, or when
 * the text is too large (highlight.ts's MAX_CODE, MAX_LINES).
 */
function useColoured(code: string | null, path: string | null): Piece[][] | null {
  const [got, setGot] = useState<{ code: string; path: string; lines: Piece[][] | null } | null>(null);
  useEffect(() => {
    if (code === null || !path) return;
    let live = true;
    // A call's content can grow while it runs: colour it once it rests.
    const t = setTimeout(() => void highlightLines(code, path).then((lines) => live && setGot({ code, path, lines })), 120);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [code, path]);
  return got && got.code === code && got.path === path ? got.lines : null;
}

function Output({ text, path, whole }: { text: string; path: string | null; whole?: boolean }) {
  const [all, setAll] = useState(!!whole);
  const ls = text.replace(/\n+$/, "").split("\n");
  const r = useMemo(() => (path ? readout(text) : null), [text, path]);
  const coloured = useColoured(r?.code ?? null, path);
  // A file read: the header as it is, the code (coloured once that is
  // worked out) after its line number in a gutter; the agent's fence and
  // number separators ("→", tab) are not shown.
  let rows: ReactNode[] | null = null;
  if (r) {
    const plain = r.code.split("\n");
    const lines = coloured && coloured.length === plain.length ? coloured : null;
    const w = Math.max(0, ...r.nums.map((n) => n.length));
    rows = [
      ...r.head,
      ...plain.map((t, i) => (
        <span key={i}>
          {r.nums[i] && <span className="tgut">{r.nums[i].padStart(w)} </span>}
          {lines ? colour(lines[i]) : t}
        </span>
      )),
      ...r.tail,
    ];
  }
  const total = rows ? rows.length : ls.length;
  const fold = !all && total > FOLD_LINES + 2;
  const shownRows = rows && (fold ? rows.slice(0, FOLD_LINES) : rows);
  return (
    <div className={"toolBody mono" + (rows ? " hl" : "")}>
      {shownRows
        ? shownRows.map((n, i) => (
            <span key={i}>
              {i > 0 && "\n"}
              {n}
            </span>
          ))
        : fold
          ? ls.slice(0, FOLD_LINES).join("\n")
          : text.replace(/\n+$/, "")}
      {fold && (
        <button type="button" className="tmore" onClick={() => setAll(true)}>
          Show all {total} lines
        </button>
      )}
    </div>
  );
}

function Diff({ part, cwd, host, whole }: { part: Extract<ToolPart, { type: "diff" }>; cwd: string; host: string; whole?: boolean }) {
  const [all, setAll] = useState(!!whole);
  const e = editRows(part.oldText, part.newText);
  const fold = !all && e.rows.length > FOLD_ROWS + 5;
  const rows = fold ? e.rows.slice(0, FOLD_ROWS) : e.rows;
  const path = absolute(part.path, cwd);
  const before = useColoured(part.oldText ?? "", path);
  const after = useColoured(part.newText, path);
  // A row's text coloured from the side it is on; as it is when that is not to hand.
  const text = (r: (typeof rows)[number]) => {
    const l = r.kind === "-" ? before?.[r.oldNo! - 1] : r.newNo !== undefined ? after?.[r.newNo - 1] : undefined;
    return l && l.map((p) => p.text).join("") === r.text ? colour(l) : r.text;
  };
  return (
    <div className="tdiff">
      <div className="tdiffHead">
        <button className="loc mono" title="Open in an editor" onClick={() => openFile(host, path, { line: e.firstLine })}>
          {rel(path, cwd)}
        </button>
        {part.oldText === null && <span className="tnew">new file</span>}
        <span className="grow" />
        <span className="tcount mono">
          {e.added > 0 && <span className="tadd">+{e.added}</span>} {e.removed > 0 && <span className="tdel">−{e.removed}</span>}
          {e.added === 0 && e.removed === 0 && <span className="muted">no change</span>}
        </span>
      </div>
      <div className={"tdiffBody mono" + (before || after ? " hl" : "")} role="table" aria-label={"Changes to " + rel(path, cwd)}>
        {rows.map((r, i) =>
          r.kind === "gap" ? (
            <div key={i} className="drow gap" role="row">
              <span className="dtext">⋯ {r.text}</span>
            </div>
          ) : (
            <div key={i} className={"drow " + (r.kind === "+" ? "add" : r.kind === "-" ? "del" : "ctx")} role="row">
              <span className="dno">{r.oldNo ?? ""}</span>
              <span className="dno">{r.newNo ?? ""}</span>
              <span className="dmark">{r.kind === " " ? "" : r.kind === "-" ? "−" : "+"}</span>
              <span className="dtext">{text(r)}</span>
            </div>
          ),
        )}
        {fold && (
          <button type="button" className="tmore" onClick={() => setAll(true)}>
            Show all {e.rows.length} rows
          </button>
        )}
      </div>
    </div>
  );
}
