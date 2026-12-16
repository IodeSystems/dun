// A markdown file edited as it reads (Milkdown: ProseMirror, parsed and
// written by remark, as the desk's markdown is rendered). The buffer's
// CodeMirror document stays the file: an edit here goes into it as the
// smallest change, so undo, Save, the merge view and an agent's edits work
// as in the raw view; a change from elsewhere (the raw view, an agent, the
// disk) is shown here. Opening a file rendered never rewrites it: Milkdown
// writes markdown its own way (a list's marker, a table's padding), and
// only a person's edit counts as a change.

import { useEffect, useRef } from "react";
import { Editor, defaultValueCtx, editorViewCtx, editorViewOptionsCtx, rootCtx } from "@milkdown/kit/core";
import { commonmark } from "@milkdown/kit/preset/commonmark";
import { gfm } from "@milkdown/kit/preset/gfm";
import { history } from "@milkdown/kit/plugin/history";
import { listener, listenerCtx } from "@milkdown/kit/plugin/listener";
import { getMarkdown, replaceAll } from "@milkdown/kit/utils";
import "@milkdown/kit/prose/tables/style/tables.css";
import "./editor.css";
import type { Buffer } from "./buffers";
import { imageView } from "./mdimage";
import { mermaidView } from "./mdmermaid";

/** The smallest replacement that turns a into b: common prefix and suffix kept (exported for tests). */
export function minimalChange(a: string, b: string): { from: number; to: number; insert: string } | null {
  if (a === b) return null;
  let p = 0;
  const n = Math.min(a.length, b.length);
  while (p < n && a.charCodeAt(p) === b.charCodeAt(p)) p++;
  let s = 0;
  while (s < n - p && a.charCodeAt(a.length - 1 - s) === b.charCodeAt(b.length - 1 - s)) s++;
  return { from: p, to: a.length - s, insert: b.slice(p, b.length - s) };
}

export default function RenderedMd({ b, focused, onEditor }: { b: Buffer; focused: boolean; onEditor?: (e: Editor) => void }) {
  const host = useRef<HTMLDivElement>(null);
  const ed = useRef<Editor | null>(null);
  // The file's text the editor shows, and the editor's own writing of it:
  // an update that writes the same is not a person's edit.
  const shown = useRef("");
  const written = useRef("");

  const ready = !!b.state;
  useEffect(() => {
    if (!host.current || !b.state) return;
    let alive = true;
    const doc = b.state.doc.toString();
    shown.current = doc;
    void Editor.make()
      .config((ctx) => {
        ctx.set(rootCtx, host.current!);
        ctx.set(defaultValueCtx, doc);
        if (b.readOnly) ctx.update(editorViewOptionsCtx, (o) => ({ ...o, editable: () => false }));
        ctx.get(listenerCtx).markdownUpdated((_ctx, md) => {
          if (!alive || md === written.current || !b.state) return;
          const ch = minimalChange(b.state.doc.toString(), md);
          written.current = md;
          shown.current = md;
          if (ch) b.dispatch({ changes: ch, userEvent: "input" });
        });
      })
      .use(commonmark)
      .use(gfm)
      .use(imageView(b.host, b.path))
      .use(mermaidView())
      .use(history)
      .use(listener)
      .create()
      .then((e) => {
        if (!alive) return void e.destroy();
        ed.current = e;
        written.current = e.action(getMarkdown());
        onEditor?.(e);
        if (focused) e.action((ctx) => ctx.get(editorViewCtx).focus());
      });
    return () => {
      alive = false;
      void ed.current?.destroy();
      ed.current = null;
    };
    // The editor is made once per buffer, when it has loaded; the file's
    // later changes come below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [b, ready]);

  // A change from elsewhere: shown here, and its writing taken as the editor's.
  const doc = b.state?.doc.toString() ?? "";
  useEffect(() => {
    const e = ed.current;
    if (!e || doc === shown.current) return;
    shown.current = doc;
    e.action(replaceAll(doc, true));
    written.current = e.action(getMarkdown());
  }, [doc]);

  useEffect(() => {
    if (focused) ed.current?.action((ctx) => ctx.get(editorViewCtx).focus());
  }, [focused]);

  return <div ref={host} className="mdHost md" />;
}
