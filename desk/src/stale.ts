// A host's list marked stale by a model push, read again at most once per
// gap (Carl 2026-12-30: opening anything was slow while he reviewed; a busy
// model pushes many times a second, and each push forced a read, so reads
// ran back to back: stale.test.ts). One owner of the rule: GET
// /plans (plans.ts), /asks/yours (yourasks.ts), /sessions (recent.ts) and
// /projects (projects/api.ts).
// A mark while one read is owed adds nothing; the owed read waits for the
// read under way, then for the gap since the last one started. A person's
// forced read (the list's own refresh) does not go through here and does
// not wait.

/** The least time from one stale read's start to the next. */
export const STALE_GAP_MS = 1000;

export interface Stale {
  /** Host's list is stale: read it again within the rule. */
  mark(host: string): void;
  /** Drops every owed read (a test's reset). */
  reset(): void;
}

/**
 * A stale marker over one list. started: when host's last read started
 * (ms; 0 for never); busy: the read under way, if any; read: a forced read.
 */
export function staleReads(o: { started: (host: string) => number; busy: (host: string) => Promise<unknown> | undefined; read: (host: string) => unknown; gap?: number }): Stale {
  const gap = o.gap ?? STALE_GAP_MS;
  let owed: Record<string, ReturnType<typeof setTimeout> | true> = {};
  return {
    mark(host) {
      if (owed[host]) return;
      const busy = o.busy(host);
      if (!busy && Date.now() - o.started(host) >= gap) return void o.read(host);
      owed[host] = true;
      void (busy ?? Promise.resolve()).then(() => {
        if (owed[host] !== true) return; // reset meanwhile
        const left = Math.max(0, gap - (Date.now() - o.started(host)));
        owed[host] = setTimeout(() => {
          delete owed[host];
          void o.read(host);
        }, left); // the gap since the last read started: the rate limit, not a wait on an event
      });
    },
    reset() {
      for (const t of Object.values(owed)) if (t !== true) clearTimeout(t);
      owed = {};
    },
  };
}
