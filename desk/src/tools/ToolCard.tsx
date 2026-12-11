// Tool calls in a session's log, and the content of a permission question:
// the call's kind and status, the command it ran, the files it touched
// (each opens in an editor), its edits as diffs and its output, long output
// folded to its first lines.

import { useState } from "react";
import { absolute, openFile } from "../editor/open";
import type { ToolCall, ToolPart } from "../session";
import { AgentTerm } from "../term/AgentTerm";
import { editRows } from "./diff";

const FOLD_LINES = 12; // output longer than this shows its first lines
const FOLD_ROWS = 40; // a diff longer than this, its first rows

const kindLabel: Record<string, string> = {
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

function statusLabel(s: string) {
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

export function ToolCard({ t, cwd, host }: { t: ToolCall; cwd: string; host: string }) {
  const cmd = commandOf(t);
  // An edit's file is named by its diff; its location would say it twice.
  const diffPaths = new Set(t.content.filter((p) => p.type === "diff").map((p) => (p as { path: string }).path));
  const locs = t.locations.filter((l) => !diffPaths.has(absolute(l.path, cwd)) && !diffPaths.has(l.path));
  return (
    <div className={"tool " + t.status}>
      <div className="toolHead">
        <span className={"tkind " + (t.kind ?? "other")}>{kindLabel[t.kind ?? "other"] ?? t.kind}</span>
        <span className="ttitle">{t.title}</span>
        <span className={"tstat " + t.status}>{statusLabel(t.status)}</span>
      </div>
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
      <ToolParts parts={t.content} cwd={cwd} host={host} shown={[t.title, cmd ?? ""]} />
    </div>
  );
}

export function ToolParts({ parts, cwd, host, shown = [] }: { parts: ToolPart[]; cwd: string; host: string; shown?: string[] }) {
  return (
    <>
      {parts.map((p, i) =>
        p.type === "diff" ? <Diff key={i} part={p} cwd={cwd} host={host} /> : p.type === "text" ? <Output key={i} text={p.text} /> : <AgentTerm key={i} host={host} id={p.terminalId} shown={shown} />,
      )}
    </>
  );
}

function Output({ text }: { text: string }) {
  const [all, setAll] = useState(false);
  const ls = text.replace(/\n+$/, "").split("\n");
  const fold = !all && ls.length > FOLD_LINES + 2;
  return (
    <div className="toolBody mono">
      {fold ? ls.slice(0, FOLD_LINES).join("\n") : text.replace(/\n+$/, "")}
      {fold && (
        <button type="button" className="tmore" onClick={() => setAll(true)}>
          Show all {ls.length} lines
        </button>
      )}
    </div>
  );
}

function Diff({ part, cwd, host }: { part: Extract<ToolPart, { type: "diff" }>; cwd: string; host: string }) {
  const [all, setAll] = useState(false);
  const e = editRows(part.oldText, part.newText);
  const fold = !all && e.rows.length > FOLD_ROWS + 5;
  const rows = fold ? e.rows.slice(0, FOLD_ROWS) : e.rows;
  const path = absolute(part.path, cwd);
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
      <div className="tdiffBody mono" role="table" aria-label={"Changes to " + rel(path, cwd)}>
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
              <span className="dtext">{r.text}</span>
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
