// Which windows draw through the frame (frame.tsx; docs/dun-acp.md "The
// phone shell"): one entry for every window kind, so a kind added to Win
// with none fails tsc. A kind moves to the frame in its own step (the
// shell's phases); until then it is false and draws as before, under
// Phone's old bar.

import type { Win } from "../store";

type Of<K extends Win["kind"]> = Extract<Win, { kind: K }>;

export const framed: { [K in Win["kind"]]: false | ((w: Of<K>) => boolean) } = {
  // Phase a: a chat's resource that is a file. A proposal or a question: phase b.
  artifact: (w) => !!w.of && !!w.path,
  session: false,
  agent: false,
  browser: false,
  debug: false,
  devices: false,
  editor: false,
  files: false,
  host: false,
  hostsec: false,
  newhost: false,
  overview: false,
  plans: false,
  preview: false,
  recent: false,
  terminal: false,
  tool: false,
  usage: false,
};

/** Whether window w draws through the frame. */
export function isFramed(w: Win | undefined): boolean {
  if (!w) return false;
  const f = framed[w.kind] as false | ((w: Win) => boolean);
  return !!f && f(w);
}
