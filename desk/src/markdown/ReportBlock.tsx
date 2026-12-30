// A sub-agent report's closing block (docs/plan-format.md "Sub-agent
// report"): ```json {"files_changed": [...], "deviations": [...]}, drawn
// as two lists, never as raw JSON (Carl 2026-12-30). "Changed: N files",
// folded to the list; "Deviations:", one per line; "No deviations." when
// it names none. Markdown.tsx Fenced draws a json fence by it when the
// fence is that block; plans/ReportView.tsx draws a report with it.

import { useState } from "react";

export interface Closing {
  files: string[];
  deviations: string[];
}

const strs = (v: unknown): string[] | undefined => (Array.isArray(v) && v.every((x) => typeof x === "string") ? (v as string[]) : undefined);

/** A json fence's body as a closing block: an object with files_changed and deviations, string lists, and nothing else; else undefined. */
export function closingBlock(body: string): Closing | undefined {
  let v: unknown;
  try {
    v = JSON.parse(body);
  } catch {
    return undefined;
  }
  if (!v || typeof v !== "object" || Array.isArray(v)) return undefined;
  const o = v as Record<string, unknown>;
  const keys = Object.keys(o);
  if (!keys.length || keys.some((k) => k !== "files_changed" && k !== "deviations")) return undefined;
  const files = o.files_changed === undefined ? [] : strs(o.files_changed);
  const deviations = o.deviations === undefined ? [] : strs(o.deviations);
  if (!files || !deviations) return undefined;
  return { files, deviations };
}

const FENCE = /\n? {0,3}```json[^\n]*\n([\s\S]*?)\n {0,3}```\s*$/;

/** A report split at its closing block, the last thing in it: the words before, and the block; no block, the whole text. */
export function splitReport(text: string): { words: string; closing?: Closing } {
  const m = FENCE.exec(text);
  const closing = m ? closingBlock(m[1]) : undefined;
  if (!m || !closing) return { words: text };
  return { words: text.slice(0, m.index).trimEnd(), closing };
}

export function ReportBlock({ c }: { c: Closing }) {
  const [open, setOpen] = useState(false);
  const n = c.files.length;
  return (
    <div className="mdReport">
      {n > 0 ? (
        <button type="button" className="mdFold" aria-expanded={open} onClick={() => setOpen(!open)}>
          Changed: {n} file{n === 1 ? "" : "s"}
        </button>
      ) : (
        <p>Changed: no files</p>
      )}
      {open && (
        <ul>
          {c.files.map((f) => (
            <li key={f} className="mono">
              {f}
            </li>
          ))}
        </ul>
      )}
      {c.deviations.length ? (
        <>
          <p>Deviations:</p>
          <ul>
            {c.deviations.map((d, i) => (
              <li key={i}>{d}</li>
            ))}
          </ul>
        </>
      ) : (
        <p>No deviations.</p>
      )}
    </div>
  );
}
