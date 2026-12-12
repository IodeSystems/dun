// The debug panel's window (Ctrl K "Debug panel"): a tile like any other, so it
// docks, tabs, zooms and pops out. Its panel (Panel.tsx) renders in a
// React root of its own, outside the desk's root and its Profiler, so the
// panel's renders are not among the commits it counts. Popped out, it
// shows the desk's recorder over a channel (share.ts), not its own page's.

import { useEffect, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import * as store from "../store";
import { Panel, type PanelProps } from "./Panel";
import { buildReport, reportJSON, type DebugReport } from "./report";
import { rec } from "./recorder";
import { watchDesk } from "./share";
import { redactValue } from "./redact";
import { openBug } from "./BugDialog";
import "./debug.css";

// What leaves the page is redacted once more, whatever it came from.
const final = (r: DebugReport) => redactValue(r) as DebugReport;

function download(r: DebugReport) {
  const blob = new Blob([reportJSON(final(r))], { type: "application/json" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `dun-desk-debug-${new Date().toISOString().replace(/[:.]/g, "-")}.json`;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
}

async function copy(r: DebugReport) {
  await navigator.clipboard.writeText(reportJSON(final(r)));
}

/** The panel's props for this page: its own recorder, or the desk's when popped out. */
export function panelProps(popped: boolean): PanelProps & { stop?: () => void } {
  const common = { copy, download, bug: (r: DebugReport | null) => openBug(r ? final(r) : undefined) };
  if (!popped)
    return {
      ...common,
      // The panel's view skips the final redaction pass; Copy, Download and a bug report get it.
      snap: () => buildReport(rec, false),
      clear: () => rec.clear(),
      copy: () => copy(buildReport()),
      download: () => download(buildReport()),
      bug: () => openBug(),
    };
  let last: DebugReport | null = null;
  const subs = new Set<() => void>();
  const w = watchDesk((r) => {
    last = r;
    for (const f of subs) f();
  });
  return {
    ...common,
    snap: () => last,
    watch: (f) => {
      subs.add(f);
      return () => subs.delete(f);
    },
    clear: w.clear,
    stop: w.stop,
  };
}

export function DebugTile() {
  const el = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const host = el.current;
    if (!host) return;
    const p = panelProps(store.get().popout === store.DEBUG_WIN);
    const root: Root = createRoot(host);
    root.render(<Panel {...p} />);
    return () => {
      p.stop?.();
      // Not during the desk's own commit: React warns about unmounting a root then.
      queueMicrotask(() => root.unmount());
    };
  }, []);
  return <div ref={el} className="dbgHost" />;
}
