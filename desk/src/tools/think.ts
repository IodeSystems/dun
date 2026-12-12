// A thought's title, as the TUI reads it (internal/tui/thinking.go:
// thinkTitle, boldTitle, headingValue, thinkHeadline; render.go:
// demoteStepHeads), so the terminal and the desk say the same line. Ported
// rule for rule; thinktitle.json holds the cases (the TUI's, and the
// plain-heading rule's), and think.test.ts also runs the TUI's own
// internal/tui/testdata/thinktitle.json when it is there.
//
// A title is a line that is only a bold span, `**<what>**` (`__…__` too, a
// colon allowed), or a plain Markdown heading, `# <what>` at levels 1 to 3
// (USER 2026-12-11: "we don't want to prefix it, it can just be '# I
// should check the logs'"), outside a code fence. Older logs have
// `# Thinking: <what>` step headings (the title is what follows the
// prefix) and a `# Summary: <what>`, matched without regard to case,
// leading spaces or extra #s. Live, the line is the latest title;
// finished, the last Summary, else the latest title, else the first line.
// A line still arriving counts as it stands, and a bold span counts once
// it is closed.

const oneLine = (s: string) => s.split(/\s+/).filter(Boolean).join(" ");

/** What the thought says it is doing, "" when it says nothing. */
export function thinkTitle(text: string, live: boolean): string {
  let title = "";
  let summary = "";
  let fence = "";
  for (let ln of text.split("\n")) {
    ln = ln.trim();
    const v = boldTitle(ln);
    if (v) {
      title = v;
      continue;
    }
    // A code fence: its # lines are comments, not titles (the keyword
    // headings still count, as they always did).
    if (fence ? ln.startsWith(fence) : ln.startsWith("```") || ln.startsWith("~~~")) {
      fence = fence ? "" : ln.slice(0, 3);
      continue;
    }
    if (!ln.startsWith("#")) continue;
    const h = ln.slice(1).replace(/^#+/, "").trim();
    const think = h.length >= 8 && h.slice(0, 8).toLowerCase() === "thinking" ? headingValue(h.slice(8)) : "";
    const sum = h.length >= 7 && h.slice(0, 7).toLowerCase() === "summary" ? headingValue(h.slice(7)) : "";
    if (think) title = think;
    else if (sum) summary = sum;
    else if (/^(thinking|summary)\s*:?$/i.test(h)) continue; // a bare marker is no title
    else if (!fence) {
      // A plain heading, levels 1 to 3 (USER 2026-12-11: "it can just be
      // '# I should check the logs'"): the title as it is.
      const m = /^#{1,3}\s+(\S.*)$/.exec(ln);
      if (m) title = oneLine(m[1]).replace(/\s+#+$/, "");
    }
  }
  if (!live && summary) return summary;
  return title;
}

/** The text of a line that is only a bold span (`**what**`, `__what__`,
 *  `**what**:`, `**what:**`), else "". */
export function boldTitle(ln: string): string {
  if (ln.endsWith(":")) ln = ln.slice(0, -1);
  for (const m of ["**", "__"]) {
    if (!ln.startsWith(m)) continue;
    let inner = ln.slice(m.length);
    if (!inner.endsWith(m)) return "";
    inner = inner.slice(0, -m.length);
    if (inner.includes(m)) return "";
    inner = inner.trim();
    if (inner.endsWith(":")) inner = inner.slice(0, -1);
    return oneLine(inner.trim());
  }
  return "";
}

/** What follows a heading's keyword: ": text", else "". */
export function headingValue(rest: string): string {
  rest = rest.trim();
  if (!rest.startsWith(":")) return "";
  return oneLine(rest.slice(1)).trim();
}

/** The line a folded thought shows: its title, else its first non-blank
 *  line (a Markdown heading's #s dropped); "" for a thought with no text. */
export function thinkHeadline(text: string, live: boolean): string {
  const t = thinkTitle(text, live);
  if (t) return t;
  for (let ln of text.split("\n")) {
    ln = ln.trim();
    if (ln) return ln.replace(/^#+/, "").trim();
  }
  return "";
}

/** The rest of a thought's line: how long and how much (the TUI's
 *  thinkDur). Live "4s · 120 words"; finished "thought for 8s · 120
 *  words"; a replayed one (not timed) its words only. */
export function thoughtMeta(text: string, started: number | undefined, ended: number | undefined, live: boolean, now = Date.now()): string {
  const out: string[] = [];
  if (live) {
    if (started !== undefined) out.push(secs(now - started));
  } else if (started !== undefined && ended !== undefined) out.push("thought for " + secs(ended - started));
  const n = text.split(/\s+/).filter(Boolean).length;
  if (n > 0) out.push(`${n} word${n === 1 ? "" : "s"}`);
  return out.join(" · ");
}

function secs(ms: number): string {
  if (ms < 1000) return "<1s";
  const s = Math.floor(ms / 1000);
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m${String(s % 60).padStart(2, "0")}s`;
}

/** `#… Thinking: rest` or `#… Summary: rest` (any level up to six, any
 *  case) as its label and rest. */
function stepHead(t: string): { label: string; rest: string } | null {
  const h0 = t.replace(/^#+/, "");
  if (h0.length === t.length || t.length - h0.length > 6) return null;
  const h = h0.trim();
  for (const l of ["Thinking", "Summary"]) {
    if (h.length > l.length && h.slice(0, l.length).toLowerCase() === l.toLowerCase()) {
      const r = h.slice(l.length).trim();
      if (r.startsWith(":")) return { label: l, rest: r.slice(1).trim() };
    }
  }
  return null;
}

/**
 * A reply that leaks a thinking step heading (`# Thinking: …`, `# Summary:
 * …`, asked for in private thinking only) gets it as a plain italic line of
 * its own, not a heading. Fenced code is left as written.
 */
export function demoteStepHeads(text: string): string {
  if (!text.includes("#")) return text;
  const lines = text.split("\n");
  let fence = "";
  let changed = false;
  for (let i = 0; i < lines.length; i++) {
    const t = lines[i].trim();
    if (fence) {
      if (t.startsWith(fence)) fence = "";
      continue;
    }
    if (t.startsWith("```") || t.startsWith("~~~")) {
      fence = t.slice(0, 3);
      continue;
    }
    const s = stepHead(t);
    if (!s) continue;
    // Blank lines around it: a heading ends its line, a paragraph does not.
    lines[i] = "\n*" + s.label + ":*" + (s.rest ? " " + s.rest : "") + "\n";
    changed = true;
  }
  return changed ? lines.join("\n") : text;
}
