// The person is here. The engine delays a settle (its review of work left
// open, dun harness settle.go) while they are, and only a client can tell:
// typing, scrolling and focus send control "presence", at most every PING
// ms, as the TUI does (internal/tui/presence.go). Not while a turn runs or
// a question waits: no settle is pending then.

export const PING = 10_000;

/** A pinger: call it on each sign of the person, with whether the session is idle. */
export function presence(send: () => Promise<unknown>, now: () => number = Date.now): (idle: boolean) => void {
  let last = -Infinity;
  return (idle) => {
    if (!idle) return;
    const t = now();
    if (t - last < PING) return;
    last = t;
    // A failed send is not a ping: the next sign tries again.
    send().catch(() => {
      if (last === t) last = -Infinity;
    });
  };
}
