// An editor tile: one open file, CodeMirror 6. Loaded lazily, with
// CodeMirror, when the first editor window shows.

import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { EditorView } from "@codemirror/view";
import * as store from "../store";
import { buffer, release } from "./buffers";
import type { EditorWin } from "./open";
import { setVim, useFinder, useTick, vimOn } from "./state";

// Markdown opens as it reads (RenderedMd: Milkdown, loaded when first
// shown); Raw is the file's text. The choice is this browser's, for every
// markdown file.
const RenderedMd = lazy(() => import("./RenderedMd"));
const isMarkdown = (path: string) => /\.(md|markdown|mdx)$/i.test(path);
const RAW_KEY = "dun.editor.mdRaw";

export default function EditorTile({ win, focused }: { win: EditorWin; focused: boolean }) {
  useTick();
  const mode = store.useStore((s) => s.mode);
  const switcher = store.useStore((s) => s.switcher);
  const finder = useFinder();
  const host = useRef<HTMLDivElement>(null);
  const b = buffer(win.host, win.path);
  const focusedRef = useRef(focused);
  focusedRef.current = focused;
  const md = isMarkdown(win.path);
  const [raw, setRawState] = useState(() => localStorage.getItem(RAW_KEY) === "1");
  const rendered = md && !raw;
  const setRaw = (v: boolean) => {
    setRawState(v);
    localStorage.setItem(RAW_KEY, v ? "1" : "0");
  };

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

  // The focused tile's editor takes the keys, once keyboard mode and the
  // switcher are done with them.
  useEffect(() => {
    if (focused && !mode && !switcher && !finder && !rendered) b.view?.focus();
  }, [focused, mode, switcher, finder, b, rendered]);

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
      {b.error ? (
        <div className="pane muted editorErr">{b.error}</div>
      ) : (
        <>
          {/* The CodeMirror view stays, hidden: it is the file (RenderedMd edits through it). */}
          <div ref={host} className="cmHost" hidden={rendered} />
          {rendered && b.state && !b.conflict && (
            <Suspense fallback={null}>
              <RenderedMd b={b} focused={focused && !mode && !switcher && !finder} />
            </Suspense>
          )}
        </>
      )}
      <div className="estatus small">
        <span className="mono path" title={win.path}>
          {win.path}
        </span>
        <span className={"estate " + status}>{statusText(status, b.saving)}</span>
        {b.note && <span className="muted note" title={b.note}>{b.note}</span>}
        <span className="grow" />
        {md && (
          <button className="tbtn" onClick={() => setRaw(!raw)} title={raw ? "Edit it as it reads" : "Edit the markdown text"}>
            {raw ? "Rendered" : "Raw"}
          </button>
        )}
        <label className="vim" hidden={rendered}>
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
