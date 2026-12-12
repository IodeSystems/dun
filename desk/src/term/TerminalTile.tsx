// A terminal window: the person's own login shell on a host, over the
// gateway's /term/shell WebSocket (internal/acpgw/shell.go), shown with
// xterm.js. Loaded lazily, with xterm, when the first terminal shows.
//
// A window's client (its xterm and WebSocket) lives in this module, not in
// the tile, so hiding the window (another tab, the phone showing another
// window) keeps the shell's screen and its connection; showing it again
// moves the same xterm into the new tile. A reload starts a new client,
// which reattaches by the window's shell id and is sent the scrollback.

import { useEffect, useRef, useState } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { monoFont } from "../look";
import { wsURL } from "../hosts";
import * as store from "../store";
import { exitLabel } from "./ansi";
import { endShell, hooks, setShell, setTitle, tabKey, termPath, type TermWin } from "./open";
import { gwFetch, gwSocket } from "../net";

type Phase = "starting" | "open" | "reconnecting" | "exited" | "gone" | "failed";

class Client {
  readonly el = document.createElement("div");
  readonly term: Terminal;
  readonly fit = new FitAddon();
  phase: Phase = "starting";
  note = "";
  ctrl = false; // the phone's Ctrl key, held for the next key
  private opened = false;
  private ws: WebSocket | null = null;
  private retry: ReturnType<typeof setTimeout> | undefined;
  private tries = 0;
  private disposed = false;
  private subs = new Set<() => void>();

  constructor(private winId: string) {
    this.el.className = "xtermHost";
    this.term = new Terminal({
      cursorBlink: true,
      fontFamily: monoFont().family, // the desk's mono scale (look.ts)
      fontSize: monoFont().size,
      lineHeight: 1.15,
      scrollback: 5000,
      allowProposedApi: false,
      theme: { background: "#14161b", foreground: "#d9dce1", cursor: "#7aa5e6", selectionBackground: "#3268d266" },
    });
    this.term.loadAddon(this.fit);
    // The desk's keys stay the desk's: Ctrl/Cmd+K opens the switcher (keys.ts
    // takes it before xterm sees it; xterm must not send it on too).
    // The tab keys (open.ts tabKey) are the desk's too.
    this.term.attachCustomKeyEventHandler((e) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "k") return false;
      if (tabKey(e, this.winId)) return false;
      // Their keyups, after the keydown was taken.
      return !(e.type === "keyup" && ((e.ctrlKey && e.shiftKey && /^[tw]$/i.test(e.key)) || (e.ctrlKey && (e.key === "PageUp" || e.key === "PageDown"))));
    });
    // The tab's title: what the shell (or a program in it) calls itself.
    this.term.onTitleChange((t) => setTitle(this.winId, t));
    this.term.onData((d) => {
      if (this.phase === "exited") {
        if (d === "\r") void this.restart();
        return;
      }
      if (this.ctrl && d.length === 1) {
        const c = d.toLowerCase().charCodeAt(0);
        if (c >= 0x61 && c <= 0x7a) d = String.fromCharCode(c - 0x60);
        else if (d === "[") d = "\x1b";
        this.setCtrl(false);
      }
      this.send(0, new TextEncoder().encode(d));
    });
    this.term.onBinary((d) => this.send(0, Uint8Array.from(d, (c) => c.charCodeAt(0) & 0xff)));
    this.term.onResize(({ cols, rows }) => this.send(1, new Uint8Array([cols >> 8, cols & 0xff, rows >> 8, rows & 0xff])));
  }

  private get win(): TermWin | undefined {
    const w = store.get().wins[this.winId];
    return w?.kind === "terminal" ? w : undefined;
  }

  on(f: () => void): () => void {
    this.subs.add(f);
    return () => this.subs.delete(f);
  }
  private changed(phase: Phase, note = "") {
    this.phase = phase;
    this.note = note;
    for (const f of this.subs) f();
  }
  setCtrl(v: boolean) {
    this.ctrl = v;
    for (const f of this.subs) f();
  }

  /** Puts the xterm in container (moving it from where it was) and fits it. */
  mount(container: HTMLElement) {
    container.appendChild(this.el);
    if (!this.opened) {
      this.opened = true;
      this.term.open(this.el);
      this.fitNow();
      void this.start();
    } else this.fitNow();
  }

  fitNow() {
    if (!this.el.isConnected || this.el.clientWidth === 0 || this.el.clientHeight === 0) return;
    try {
      this.fit.fit();
    } catch {
      /* not laid out yet */
    }
  }

  send(tag: number, b: Uint8Array) {
    if (this.ws?.readyState !== WebSocket.OPEN) return;
    const m = new Uint8Array(b.length + 1);
    m[0] = tag;
    m.set(b, 1);
    this.ws.send(m);
  }

  /** Attaches to the window's shell, starting one first if it has none. */
  private async start() {
    const w = this.win;
    if (!w || this.disposed) return;
    let shell = w.shell;
    if (shell) {
      // Is it still there? A gateway that restarted has none.
      const r = await gwFetch(termPath(w.host, "shell?id=" + encodeURIComponent(shell)), { credentials: "same-origin" }).catch(() => null);
      if (r && r.status === 404) {
        this.term.write("\x1b[2mThe shell this window had is gone (the gateway restarted, or it ended long ago). Starting a new one…\x1b[0m\r\n");
        shell = undefined;
      } else if (!r || !r.ok) {
        this.changed("reconnecting", r ? `${r.status}` : "the gateway does not answer");
        this.retryLater();
        return;
      }
    }
    if (!shell) {
      const r = await gwFetch(termPath(w.host, "shell"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ cwd: w.cwd, cols: this.term.cols, rows: this.term.rows }),
      }).catch((e) => e as Error);
      if (this.disposed) return;
      if (r instanceof Error || !r.ok) {
        const why = r instanceof Error ? r.message : (await r.text()).trim() || `${r.status}`;
        this.changed("failed", why);
        this.term.write(`\x1b[31mCould not start a shell in ${w.cwd} on ${w.host}: ${why}\x1b[0m\r\n`);
        return;
      }
      shell = (await r.json()).id as string;
      if (this.disposed) {
        endShell(w.host, shell);
        return;
      }
      setShell(this.winId, shell);
    }
    this.connect(w.host, shell);
  }

  private connect(host: string, shell: string) {
    const ws = gwSocket(wsURL(termPath(host, "shell/ws?id=" + encodeURIComponent(shell))));
    ws.binaryType = "arraybuffer";
    this.ws = ws;
    ws.onmessage = (e) => {
      if (typeof e.data !== "string") {
        this.term.write(new Uint8Array(e.data as ArrayBuffer));
        return;
      }
      let m: any;
      try {
        m = JSON.parse(e.data);
      } catch {
        return;
      }
      if (m.method === "hello") {
        this.tries = 0;
        // The scrollback follows: it redraws the screen from the start.
        this.term.reset();
        this.changed(m.params?.running === false ? "exited" : "open");
        const { cols, rows } = this.term;
        this.send(1, new Uint8Array([cols >> 8, cols & 0xff, rows >> 8, rows & 0xff]));
      } else if (m.method === "exit") {
        const how = exitLabel(m.params);
        // A shell that ends cleanly (Ctrl+D, `exit`) closes its window, as a
        // terminal emulator does; one that failed stays, so its last words
        // and the exit status can be read, and Enter starts a new shell.
        if (!m.params?.signal && m.params?.exitCode === 0) {
          store.closeWin(this.winId);
          return;
        }
        this.changed("exited", how);
        this.term.write(`\r\n\x1b[2m[the shell ended: ${how}. Enter starts a new one]\x1b[0m\r\n`);
      }
    };
    ws.onclose = () => {
      if (this.ws !== ws || this.disposed || this.phase === "exited") return;
      this.ws = null;
      this.changed("reconnecting");
      this.retryLater();
    };
  }

  private retryLater() {
    clearTimeout(this.retry);
    this.retry = setTimeout(() => void this.start(), Math.min(10000, 500 * 2 ** this.tries++));
  }

  /** A new shell in the same directory, after the last one ended. */
  async restart() {
    const w = this.win;
    if (!w) return;
    if (w.shell) endShell(w.host, w.shell);
    this.ws?.close();
    this.ws = null;
    setShell(this.winId, undefined);
    this.term.reset();
    this.changed("starting");
    await this.start();
  }

  dispose() {
    this.disposed = true;
    clearTimeout(this.retry);
    this.ws?.close();
    this.term.dispose();
    this.el.remove();
  }
}

const clients = new Map<string, Client>();

function clientOf(id: string): Client {
  let c = clients.get(id);
  if (!c) {
    c = new Client(id);
    clients.set(id, c);
  }
  return c;
}

hooks.closed = (id) => {
  clients.get(id)?.dispose();
  clients.delete(id);
};

export default function TerminalTile({ win, focused }: { win: TermWin; focused: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  const c = clientOf(win.id);
  const [, tick] = useState(0);
  const mode = store.useStore((s) => s.mode);
  const switcher = store.useStore((s) => s.switcher);
  const phone = store.useStore((s) => s.phone);

  useEffect(() => c.on(() => tick((n) => n + 1)), [c]);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    c.mount(el);
    let frame = 0;
    const ro = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => c.fitNow());
    });
    ro.observe(el);
    const vv = window.visualViewport;
    const onVV = () => c.fitNow();
    vv?.addEventListener("resize", onVV);
    return () => {
      ro.disconnect();
      cancelAnimationFrame(frame);
      vv?.removeEventListener("resize", onVV);
    };
  }, [c]);

  // Keys go to the focused tile's shell once keyboard mode or a dialog ends.
  useEffect(() => {
    if (focused && !mode && !switcher) c.term.focus();
  }, [c, focused, mode, switcher]);

  const keys: [string, string, string][] = [
    ["Esc", "\x1b", "Escape"],
    ["Tab", "\t", "Tab"],
    ["←", "\x1b[D", "Left"],
    ["↑", "\x1b[A", "Up"],
    ["↓", "\x1b[B", "Down"],
    ["→", "\x1b[C", "Right"],
  ];
  const press = (seq: string) => {
    c.send(0, new TextEncoder().encode(seq));
    c.term.focus();
  };
  return (
    <div className="pane term">
      {c.phase !== "open" && c.phase !== "starting" && (
        <div className={"termBar small" + (c.phase === "failed" || c.phase === "gone" ? " bad" : "")} role="status">
          {c.phase === "reconnecting" && <span>Reconnecting to the shell{c.note ? ` (${c.note})` : ""}…</span>}
          {c.phase === "exited" && <span>The shell ended{c.note ? `: ${c.note}` : ""}.</span>}
          {c.phase === "failed" && <span>No shell: {c.note}</span>}
          <span className="grow" />
          {(c.phase === "exited" || c.phase === "failed") && (
            <button className="tbtn" onClick={() => void c.restart()}>
              New shell
            </button>
          )}
        </div>
      )}
      <div ref={box} className="termBox" />
      {phone && (
        // Keys the on-screen keyboard lacks. A press keeps the focus in
        // the terminal, so the keyboard stays up.
        <div className="termKeys" role="toolbar" aria-label="Terminal keys">
          <button type="button" aria-pressed={c.ctrl} className={c.ctrl ? "on" : ""} onPointerDown={(e) => e.preventDefault()} onClick={() => c.setCtrl(!c.ctrl)}>
            Ctrl
          </button>
          {keys.map(([label, seq, name]) => (
            <button key={name} type="button" aria-label={name} onPointerDown={(e) => e.preventDefault()} onClick={() => press(seq)}>
              {label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
