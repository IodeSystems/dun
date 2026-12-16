// An editor tile: one open file, CodeMirror 6. Loaded lazily, with
// CodeMirror, when the first editor window shows.

import { useEffect, useRef } from "react";
import { EditorView } from "@codemirror/view";
import * as store from "../store";
import { buffer, release } from "./buffers";
import type { EditorWin } from "./open";
import { isMarkdown } from "./markdown";
import { setVim, useFinder, useTick, vimOn } from "./state";

export default function EditorTile({ win, focused }: { win: EditorWin; focused: boolean }) {
  useTick();
  const mode = store.useStore((s) => s.mode);
  const switcher = store.useStore((s) => s.switcher);
  const finder = useFinder();
  const host = useRef<HTMLDivElement>(null);
  const b = buffer(win.host, win.path);
  const focusedRef = useRef(focused);
  focusedRef.current = focused;

  useEffect(() => {
    let alive = true;
    let view: EditorView | null = null;
    void b.loaded.then(() => {
      if (!alive || !host.current || !b.state || b.view) return;
      view = new EditorView({
        state: b.state,
        parent: host.current,
        dispatchTransactions: (trs, v) => {
          v.update(trs);
          b.updated(trs);
        },
      });
      b.view = view;
      b.gotoPending();
      if (focusedRef.current) view.focus();
    });
    return () => {
      alive = false;
      if (view) {
        b.state = view.state;
        if (b.view === view) b.view = null;
        view.destroy();
      }
      // After the store settles: a tab switch keeps the window, a close does not.
      setTimeout(() => release(win.host, win.path), 0);
    };
  }, [b, win.host, win.path]);

  // The focused tile's editor takes the keys, once window mode and the
  // switcher are done with them.
  useEffect(() => {
    if (focused && !mode && !switcher && !finder) b.view?.focus();
  }, [focused, mode, switcher, finder, b]);

  const status = b.status();
  return (
    <div className="pane editor">
      {b.conflict && (
        <div className="mergeBar" role="group" aria-label="Merge">
          <span className="grow">
            <strong>{b.conflict}</strong> changed this file where you have unsaved changes. Each difference: <em>Keep mine</em> or <em>Take theirs</em>.
          </span>
          <button onClick={() => b.takeTheirs()}>Take all theirs</button>
          <button className="primary" onClick={() => b.endMerge()}>
            Done
          </button>
        </div>
      )}
      {b.error ? <div className="pane muted editorErr">{b.error}</div> : <div ref={host} className="cmHost" />}
      <div className="estatus small">
        <span className="mono path" title={win.path}>
          {win.path}
        </span>
        <span className={"estate " + status}>{statusText(status, b.saving)}</span>
        {b.note && <span className="muted note" title={b.note}>{b.note}</span>}
        <span className="grow" />
        {isMarkdown(win.path) && (
          <label className="vim">
            <input
              type="checkbox"
              checked={b.mode() === "rendered"}
              onChange={(e) => b.setMode(e.target.checked ? "rendered" : "raw")}
            /> Rendered
          </label>
        )}
        <label className="vim">
          <input type="checkbox" checked={vimOn()} onChange={(e) => setVim(e.target.checked)} /> Vim
        </label>
        <button className="tbtn" disabled={status !== "dirty" || b.saving} onClick={() => void b.save()}>
          Save <kbd>{navigator.platform.startsWith("Mac") ? "⌘S" : "Ctrl S"}</kbd>
        </button>
      </div>
    </div>
  );
}

function statusText(s: string, saving: boolean): string {
  if (saving) return "saving…";
  return s === "dirty" ? "unsaved" : s === "clean" ? "saved" : s;
}
