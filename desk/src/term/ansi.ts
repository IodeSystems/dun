// An agent's command output as plain text for a tool card: escape
// sequences (colours, cursor moves, titles) dropped, a carriage return
// starting its line again (a progress bar shows its last state) and a
// backspace taking back a character, as a terminal would show them.

// CSI (ESC [ … final), OSC (ESC ] … BEL or ESC \), other two-byte escapes,
// and C1's CSI (\x9b).
const ESC = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[P^_][^\x1b]*(?:\x1b\\)?|\x1b[@-Z\\-_]|\x9b[0-?]*[ -/]*[@-~]/g;

export function plainText(s: string): string {
  s = s.replace(ESC, "").replace(/\r\n/g, "\n");
  if (!s.includes("\r") && !s.includes("\b")) return s.replace(/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/g, "");
  const out: string[] = [];
  for (const line of s.split("\n")) {
    let cur: string[] = [];
    let col = 0;
    for (const ch of line) {
      if (ch === "\r") col = 0;
      else if (ch === "\b") col = Math.max(0, col - 1);
      else if (ch < " " && ch !== "\t") continue;
      else {
        cur[col++] = ch;
      }
    }
    // A line written over keeps what the longer, older text left past the new.
    cur = Array.from(cur, (c) => c ?? " ");
    out.push(cur.join(""));
  }
  return out.join("\n");
}

/** How a command ended, for a card's status. */
export function exitLabel(e: { exitCode?: number | null; signal?: string | null } | undefined): string {
  if (!e) return "running";
  if (e.signal) return e.signal;
  return `exit ${e.exitCode ?? "?"}`;
}
