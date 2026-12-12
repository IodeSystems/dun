// React's Profiler around the desk's root and its main panes (the session,
// its transcript and tool groups, the side bar, the hosts window): each
// commit of a profiled tree is counted, with its render time, by the
// recorder (recorder.ts). A counter bump per commit; nothing renders.
//
// Profiler reports only in development and in React's profiling build: the
// release build uses react-dom/profiling (vite.config.ts), so app.dun's
// signed desk counts too.

import { Profiler, useEffect, type ProfilerOnRenderCallback, type ReactNode, type RefObject } from "react";
import { rec } from "./recorder";
import { transcriptCommitted } from "./timings";

const onRender: ProfilerOnRenderCallback = (id, _phase, actualDuration) => {
  rec.commit(id, actualDuration);
  if (id === "transcript") transcriptCommitted();
};

/** Counts the commits of children's tree under id. */
export function Prof({ id, children }: { id: string; children: ReactNode }) {
  return (
    <Profiler id={id} onRender={onRender}>
      {children}
    </Profiler>
  );
}

/** Counts DOM mutations under ref's element (the transcript): mutations a second in the panel. */
export function useMutations(ref: RefObject<HTMLElement | null>, shown: boolean) {
  useEffect(() => {
    const el = ref.current;
    if (!shown || !el || typeof MutationObserver === "undefined") return;
    const mo = new MutationObserver((rs) => rec.mutations(rs.length));
    mo.observe(el, { childList: true, subtree: true, characterData: true, attributes: true });
    return () => mo.disconnect();
  }, [ref, shown]);
}
