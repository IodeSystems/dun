// The composer's message history, as a shell's (fish): Up in the message
// box brings back an earlier message, Down a later one, and what was typed
// before the first Up narrows it to the messages that start with it. One
// history for every session, newest last, kept in localStorage, a message
// once (sent again, it moves to the end).

const KEY = "dun.composer.history";
const MAX = 500;

function load(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) ?? "[]");
    return Array.isArray(v) ? v.filter((x) => typeof x === "string") : [];
  } catch {
    return [];
  }
}

/** Remember a sent message. */
export function remember(text: string) {
  const t = text.trim();
  if (!t) return;
  const h = load().filter((x) => x !== t);
  h.push(t);
  try {
    localStorage.setItem(KEY, JSON.stringify(h.slice(-MAX)));
  } catch {
    // full or off: this tab's history is lost, the message is not
  }
}

/**
 * A walk through the history from one message box: up and down step
 * through the messages starting with the prefix typed when it began, and
 * down past the newest gives back what was typed.
 */
export class Walk {
  private h: string[];
  private at: number; // index into the matches; matches.length is "what was typed"
  private matches: string[];
  constructor(readonly typed: string) {
    this.h = load();
    const p = typed.trim();
    this.matches = this.h.filter((x) => x.startsWith(p) && x !== p);
    this.at = this.matches.length;
  }
  /** The earlier message, or null at the oldest. */
  up(): string | null {
    if (this.at === 0) return null;
    return this.matches[--this.at];
  }
  /** At what was typed: the walk is over. */
  get home() {
    return this.at >= this.matches.length;
  }
  /** The later message, what was typed past the newest, or null there. */
  down(): string | null {
    if (this.at >= this.matches.length) return null;
    this.at++;
    return this.at === this.matches.length ? this.typed : this.matches[this.at];
  }
}
