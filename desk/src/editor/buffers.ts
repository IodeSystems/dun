// Open files: a CodeMirror state per file, which outlives its tile (a tab
// that is not shown keeps its text, unsaved changes and undo history), and
// the gateway's /fs/ws, which says when an open file changes and asks for a
// buffer with unsaved changes when an agent reads the file.

import { Compartment, EditorState, StateEffect, StateField, Text, Transaction, type Extension, type TransactionSpec } from "@codemirror/state";
import { Decoration, EditorView, keymap, type DecorationSet } from "@codemirror/view";
import { basicSetup } from "codemirror";
import { LanguageDescription } from "@codemirror/language";
import { languages } from "@codemirror/language-data";
import { getChunks, unifiedMergeView } from "@codemirror/merge";
import { oneDark } from "@codemirror/theme-one-dark";
import { vim } from "@replit/codemirror-vim";
import { fileKey } from "../hosts";
import * as store from "../store";
import { isMarkdown, markdownDecorations } from "./markdown";
import { incoming, insertedRanges, textOf } from "./merge";
import { basename, filesURL, readFile, takeLine, writeFile, type FileText } from "./open";
import { bump, hooks, vimOn, type BufferStatus } from "./state";

// ---- showing what an outside change changed

const flash = StateEffect.define<{ from: number; to: number }[] | null>();

const flashField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(deco, tr) {
    deco = deco.map(tr.changes);
    for (const e of tr.effects) {
      if (!e.is(flash)) continue;
      if (!e.value) return Decoration.none;
      const marks = e.value
        .filter((r) => r.to > r.from)
        .map((r) => Decoration.mark({ class: "cm-dunacp-changed" }).range(r.from, r.to));
      deco = Decoration.set(marks, true);
    }
    if (tr.docChanged && tr.isUserEvent("input")) return Decoration.none; // the person typed: the marks have served
    return deco;
  },
  provide: (f) => EditorView.decorations.from(f),
});

// ---- a buffer

export interface Change {
  by: string; // "agent", "desk" or "disk"
  agent?: string;
  sessionId?: string;
}

/** How an editor shows its text. "rendered" hides markdown's syntax markers
 * and styles the elements; "raw" is plain text. Both modes edit the same
 * document — the switch is display-only, so edits survive it. Only markdown
 * files (isMarkdown) have a mode; every other file is "raw" and offers none. */
export type EditorMode = "rendered" | "raw";

export class Buffer {
  state: EditorState | null = null;
  view: EditorView | null = null;
  base = "";
  baseDoc: Text = Text.empty;
  version = "";
  exists = true;
  dirty = false;
  saving = false;
  error?: string;
  /** Who last changed the file under the buffer, shown in its status line. */
  note?: string;
  /** Set while a clash is shown as a merge view: the other side's author. */
  conflict: string | null = null;
  /** Counts the new bases taken from changed(), so a save's late answer
   * does not set back a base a newer change (its own echo included) set. */
  private taken = 0;
  readonly loaded: Promise<void>;
  private lang = new Compartment();
  private vimC = new Compartment();
  private merge = new Compartment();
  private mdC = new Compartment();
  private mode_: EditorMode;

  constructor(
    readonly host: string,
    readonly path: string,
  ) {
    this.mode_ = isMarkdown(path) ? "rendered" : "raw";
    this.loaded = this.load();
  }

  /** The buffer's mode: markdown files open rendered, others raw. */
  mode(): EditorMode {
    return this.mode_;
  }

  /** Switches a markdown buffer between rendered and raw. Display-only: the
   * document is untouched, so edits survive the switch. Not markdown: does
   * nothing — there is no mode to offer. */
  setMode(m: EditorMode) {
    if (!isMarkdown(this.path) || m === this.mode_) return;
    this.mode_ = m;
    if (this.state) this.dispatch({ effects: this.mdC.reconfigure(m === "rendered" ? markdownDecorations() : []) });
    bump();
  }

  status(): BufferStatus {
    if (this.error) return "error";
    if (!this.state) return "loading";
    if (this.conflict) return "conflict";
    return this.dirty ? "dirty" : "clean";
  }

  private async load() {
    let f: FileText;
    try {
      f = await readFile(this.host, this.path);
    } catch (e) {
      this.error = (e as Error).message;
      bump();
      return;
    }
    this.base = f.content;
    this.baseDoc = textOf(f.content);
    this.version = f.version;
    this.exists = f.exists;
    if (!f.exists) this.note = "A new file: saving makes it.";
    this.state = EditorState.create({ doc: f.content, extensions: this.extensions() });
    fsConn(this.host).open(this);
    bump();
    const desc = LanguageDescription.matchFilename(languages, basename(this.path));
    if (desc) {
      try {
        const support = await desc.load();
        this.dispatch({ effects: this.lang.reconfigure(support) });
      } catch {
        /* plain text */
      }
    }
  }

  private extensions(): Extension[] {
    return [
      this.vimC.of(vimOn() ? vim() : []), // before the other keymaps, as Vim asks
      basicSetup,
      oneDark,
      this.lang.of([]),
      this.merge.of([]),
      this.mdC.of(this.mode_ === "rendered" ? markdownDecorations() : []),
      flashField,
      keymap.of([{ key: "Mod-s", preventDefault: true, run: () => (void this.save(), true) }]),
      EditorView.theme({ "&": { height: "100%" }, ".cm-scroller": { fontFamily: "var(--mono, ui-monospace, monospace)" } }),
    ];
  }

  setVim(on: boolean) {
    this.dispatch({ effects: this.vimC.reconfigure(on ? vim() : []) });
  }

  /** Applies a transaction, through the view when the buffer is shown. */
  dispatch(spec: TransactionSpec) {
    if (!this.state) return;
    if (this.view) this.view.dispatch(spec);
    else this.updated([this.state.update(spec)]);
  }

  /** Takes the transactions a view or dispatch applied. */
  updated(trs: readonly Transaction[]) {
    const last = trs[trs.length - 1];
    if (!last) return;
    this.state = last.state;
    if (!trs.some((t) => t.docChanged || t.effects.length)) return;
    const dirty = !this.state.doc.eq(this.baseDoc) || !this.exists;
    if (dirty !== this.dirty) {
      this.dirty = dirty;
      fsConn(this.host).dirty(this);
    }
    if (this.conflict && trs.some((t) => t.docChanged || t.effects.length) && (getChunks(this.state)?.chunks.length ?? 1) === 0) {
      this.endMerge(); // every difference resolved
      return;
    }
    bump();
  }

  /** The file changed under the buffer: an agent, another desk, or the disk. */
  async changed(p: { version: string; exists: boolean; content?: string } & Change) {
    if (!this.state) return;
    if (p.exists && p.version === this.version) return; // what the buffer was loaded or saved from
    if (!p.exists) {
      if (!this.exists) return;
      this.exists = false;
      this.version = "";
      this.note = "Deleted on disk; saving makes it again.";
      this.dirty = true;
      fsConn(this.host).dirty(this);
      bump();
      return;
    }
    let theirs = p.content;
    if (theirs === undefined) {
      try {
        const f = await readFile(this.host, this.path);
        if (f.version !== p.version) return; // changed again; that change's message follows
        theirs = f.content;
      } catch {
        return;
      }
    }
    const who = p.by === "agent" ? (p.agent ?? "An agent") : p.by === "desk" ? "Another desk" : "A program outside the desk";
    const mine = this.state.doc.toString();
    const r = this.conflict ? ({ kind: "clash" } as const) : incoming(this.base, mine, theirs);
    this.base = theirs;
    this.baseDoc = textOf(theirs);
    this.version = p.version;
    this.exists = true;
    this.taken++;
    if (r.kind === "same") {
      this.note = undefined;
      this.dirty = !this.state.doc.eq(this.baseDoc);
      fsConn(this.host).dirty(this);
      bump();
      return;
    }
    if (r.kind === "apply") {
      this.note = (p.by === "disk" ? "Changed on disk" : `Changed by ${who}`) + (r.dirtyAfter ? ", merged into your unsaved changes" : "") + ". Undo takes it back.";
      this.dispatch({
        changes: r.changes,
        effects: flash.of(insertedRanges(r.changes)),
        annotations: [Transaction.userEvent.of("dunacp.remote"), Transaction.remote.of(true)],
      });
      return;
    }
    this.conflict = who;
    this.note = undefined;
    this.dispatch({
      effects: this.merge.reconfigure(
        unifiedMergeView({ original: theirs, gutter: true, mergeControls: mergeButton, collapseUnchanged: { margin: 3, minSize: 8 } }),
      ),
    });
  }

  /** Ends the merge view, keeping the buffer as it is. */
  endMerge() {
    this.conflict = null;
    this.note = "Merged. Save to write it.";
    this.dispatch({ effects: this.merge.reconfigure([]) });
    bump();
  }

  /** Ends the merge view taking the other side's text whole. */
  takeTheirs() {
    if (!this.state) return;
    this.conflict = null;
    this.dispatch({ changes: { from: 0, to: this.state.doc.length, insert: this.base }, effects: this.merge.reconfigure([]) });
    this.note = undefined;
    bump();
  }

  async save() {
    if (!this.state || this.saving) return;
    if (this.conflict) {
      store.toast("Resolve the merge first: keep or take each difference, or Done.");
      return;
    }
    const doc = this.state.doc;
    const content = doc.toString();
    this.saving = true;
    const taken = this.taken;
    bump();
    try {
      const r = await writeFile(this.host, this.path, content, this.exists ? this.version : "");
      if (r.ok) {
        // The gateway also tells /fs/ws of the save, and that can come
        // first; then the base is already this save's, or a later one's.
        if (this.taken === taken) {
          this.base = content;
          this.baseDoc = doc;
          this.version = r.version;
          this.exists = true;
          this.note = undefined;
        }
        this.dirty = !this.state.doc.eq(this.baseDoc);
        fsConn(this.host).dirty(this);
        store.toast(`Saved ${basename(this.path)}`);
      } else {
        store.toast(`${basename(this.path)} changed on disk since it was loaded`);
        await this.changed({ ...r.conflict, by: "disk" });
      }
    } catch (e) {
      store.toast(`Saving ${basename(this.path)}: ${(e as Error).message}`);
    } finally {
      this.saving = false;
      bump();
    }
  }

  /** Moves the cursor to the line the opener asked for, if any. */
  gotoPending() {
    const line = takeLine(this.host, this.path);
    if (!line || !this.state) return;
    const l = this.state.doc.line(Math.max(1, Math.min(line, this.state.doc.lines)));
    this.dispatch({ selection: { anchor: l.from }, effects: EditorView.scrollIntoView(l.from, { y: "center" }) });
  }
}

/** In the merge view, the editor holds your text and the other side's
 * differences are shown deleted: Keep is yours, Take is theirs. */
function mergeButton(type: "accept" | "reject", action: (e: MouseEvent) => void): HTMLElement {
  const b = document.createElement("button");
  b.className = "cm-dunacp-merge " + type;
  b.textContent = type === "accept" ? "Keep mine" : "Take theirs";
  b.onmousedown = action;
  return b;
}

// ---- every open file, by host and path (hosts.ts fileKey)

const buffers = new Map<string, Buffer>();

export function buffer(host: string, path: string): Buffer {
  const k = fileKey(host, path);
  let b = buffers.get(k);
  if (!b) {
    b = new Buffer(host, path);
    buffers.set(k, b);
  }
  return b;
}

/** Forgets a buffer whose windows closed, unless it holds unsaved changes. */
export function release(host: string, path: string) {
  const k = fileKey(host, path);
  const b = buffers.get(k);
  if (!b || b.view) return;
  if (Object.values(store.get().wins).some((w) => w.kind === "editor" && w.host === host && w.path === path)) return;
  if (b.dirty || b.conflict) {
    store.toast(`${basename(path)} keeps its unsaved changes; open it again to save them.`);
    return;
  }
  buffers.delete(k);
  fsConn(host).close(b);
}

hooks.save = (host, path) => void buffers.get(fileKey(host, path))?.save();
hooks.status = (host, path) => buffers.get(fileKey(host, path))?.status();
hooks.gotoLine = (host, path) => buffers.get(fileKey(host, path))?.gotoPending();
hooks.vimChanged = () => {
  for (const b of buffers.values()) b.setVim(vimOn());
};

// ---- /fs/ws, one per host: that host's gateway asks this desk for its
// buffers of that host's files (an agent there reading one) and tells it
// of their changes.

class FsConn {
  private ws: WebSocket | null = null;
  private retry = 500;

  constructor(readonly host: string) {
    this.connect();
  }

  private connect() {
    const ws = new WebSocket(filesURL(this.host));
    this.ws = ws;
    ws.onopen = () => {
      this.retry = 500;
      for (const b of buffers.values()) {
        if (!b.state || b.host !== this.host) continue;
        this.open(b);
        if (b.dirty) this.dirty(b);
      }
    };
    ws.onmessage = (ev) => this.onMessage(String(ev.data));
    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.ws = null;
      setTimeout(() => this.connect(), this.retry);
      this.retry = Math.min(this.retry * 2, 15000);
    };
  }

  private send(m: object) {
    if (this.ws?.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ jsonrpc: "2.0", ...m }));
  }

  open(b: Buffer) {
    this.send({ method: "open", params: { path: b.path, version: b.version } });
  }

  close(b: Buffer) {
    this.send({ method: "close", params: { path: b.path } });
  }

  dirty(b: Buffer) {
    this.send({ method: "dirty", params: { path: b.path, dirty: b.dirty } });
  }

  private onMessage(text: string) {
    let m: any;
    try {
      m = JSON.parse(text);
    } catch {
      return;
    }
    const b = m.params?.path ? buffers.get(fileKey(this.host, m.params.path)) : undefined;
    if (m.method === "buffer" && m.id != null) {
      // An agent reads the file: the buffer's text, unsaved changes and all.
      const result = b?.state ? { content: b.state.doc.toString(), dirty: b.dirty } : { content: null, dirty: false };
      this.send({ id: m.id, result });
      return;
    }
    if (!b) return;
    if (m.method === "changed") void b.changed(m.params);
    else if (m.method === "error") {
      b.error = m.params.message;
      bump();
    }
  }
}

const conns = new Map<string, FsConn>();
function fsConn(host: string): FsConn {
  let c = conns.get(host);
  if (!c) {
    c = new FsConn(host);
    conns.set(host, c);
  }
  return c;
}
