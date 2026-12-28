// A browser window: a page in a headless browser on a host, shown as its
// screencast and used with the mouse, the wheel, the keyboard and touch.
// Everyone with the desk open sees the same page. A session's window says
// who drives it: the agent (the person watches, and can Take over) or the
// person (their input reaches the page; Give back returns it). Questions
// from the agent's tools (running script, posting a form to a new site)
// show here, with the narrowest allow as the primary action on the right.
// The page comes as screencast frames (JPEG, binary) or, where the window
// and this browser have it, as video decoded with WebCodecs onto a canvas
// (stream.ts). A window not opened yet offers throwaway or a named browser
// (Browsers.tsx).

import { mineHow, openMine } from "../preview/forward";
import { ChoiceList } from "../forms/ChoiceList";
import { useEffect, useRef, useState } from "react";
import { useBackLayer } from "../back";
import { hostPath, wsURL } from "../hosts";
import * as store from "../store";
import { keyDown, leaveToField, modifiers, mouseButton, toPage, typedURL, type FrameMeta } from "./input";
import { ClaimAsk, DriverStrip } from "./Driver";
import { namedOf, namedWin, openIn, pageTitles, reopen, type BrowserInfo, type BrowserWin } from "./open";
import { noteInfo } from "./owners";
import { BrowserChooser, BrowserAsk } from "./Browsers";
import { parseFrame, VideoSink, videoFamilies, videoMeta } from "./stream";
import { sessionName } from "./Driver";
import "./browser.css";
import { gwFetch, gwSocket } from "../net";

export function BrowserTile({ win, focused }: { win: BrowserWin; focused: boolean }) {
  const [why, setWhy] = useState("");
  const phone = store.useStore((s) => s.phone);
  const dialog = store.useStore((s) => s.switcher || s.mode !== null);
  const [info, setInfo] = useState<BrowserInfo | null>(null);
  const [conn, setConn] = useState<"connecting" | "open" | "closed">("connecting");
  const [gone, setGone] = useState("");
  const [note, setNote] = useState("");
  const [typed, setTyped] = useState<string | null>(null); // the URL bar while it is edited
  const [framed, setFramed] = useState(false);
  const [mode, setMode] = useState<"img" | "video">("img"); // what shows the page
  const modeRef = useRef(mode);
  modeRef.current = mode;
  const infoRef = useRef<BrowserInfo | null>(null);
  infoRef.current = info;
  const ws = useRef<WebSocket | null>(null);
  const img = useRef<HTMLImageElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const sink = useRef<VideoSink | null>(null);
  const jpegURL = useRef<string[]>([]);
  const screen = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  const meta = useRef<FrameMeta | null>(null);
  const noteTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const send = (m: object) => {
    const w = ws.current;
    if (w && w.readyState === WebSocket.OPEN) w.send(JSON.stringify(m));
  };
  const flash = (text: string) => {
    setNote(text);
    clearTimeout(noteTimer.current);
    noteTimer.current = setTimeout(() => setNote(""), 3500);
  };
  const driving = !!info && (!info.agent || info.driver === "person");
  const drivingRef = useRef(driving);
  drivingRef.current = driving;

  // The focused browser pane intercepts Back while its page can go back:
  // Back navigates the page; at zero it falls through to the window-level
  // rule (close a peek, else the previous window) — back.ts.
  useBackLayer(
    focused && !!info?.canGoBack,
    () => send({ t: "back" })
  );

  // The page's size is the tile's.
  const sendSize = () => {
    const el = screen.current;
    if (!el || el.clientWidth < 10 || el.clientHeight < 10) return;
    send({ t: "resize", w: Math.floor(el.clientWidth), h: Math.floor(el.clientHeight), dpr: Math.min(window.devicePixelRatio || 1, 2), mobile: store.get().phone });
  };

  // The picture the img holds, as assigned: a frame whose picture is the
  // same one is not assigned again, so a still page that keeps producing
  // frames (caret blink, compositor churn) does not repaint and flicker.
  // The metadata still updates; only the picture is held back.
  const lastFrame = useRef<{ text?: string; jpeg?: Uint8Array } | null>(null);

  const sameJpeg = (a: Uint8Array | undefined, b: Uint8Array) => {
    if (!a || a.length !== b.length) return false;
    for (let i = 0; i < b.length; i++) if (a[i] !== b[i]) return false;
    return true;
  };

  // A screencast frame, shown in the img; each frame's URL is let go once
  // the next has loaded.
  const showJpeg = (jpeg: Uint8Array) => {
    const el = img.current;
    if (!el) return;
    if (lastFrame.current?.jpeg && sameJpeg(lastFrame.current.jpeg, jpeg)) return;
    lastFrame.current = { jpeg: jpeg.slice() };
    const u = URL.createObjectURL(new Blob([jpeg as BlobPart], { type: "image/jpeg" }));
    jpegURL.current.push(u);
    el.onload = () => {
      while (jpegURL.current.length > 1) URL.revokeObjectURL(jpegURL.current.shift()!);
    };
    el.src = u;
    setFramed(true);
    if (modeRef.current !== "img") setMode("img");
  };

  // The video's decoder, onto the canvas.
  const videoSink = () => {
    sink.current ??= new VideoSink({
      decoder: (output, error) => {
        const d = new VideoDecoder({ output: output as (f: VideoFrame) => void, error: error as (e: DOMException) => void });
        return {
          get state() {
            return d.state;
          },
          configure: (c) => d.configure(c),
          decode: (c) => d.decode(new EncodedVideoChunk(c)),
          reset: () => d.reset(),
          close: () => d.close(),
        };
      },
      draw: (fr) => {
        const f = fr as VideoFrame;
        const c = canvas.current;
        if (c) {
          if (c.width !== f.displayWidth || c.height !== f.displayHeight) {
            c.width = f.displayWidth;
            c.height = f.displayHeight;
          }
          c.getContext("2d")?.drawImage(f, 0, 0);
          setFramed(true);
          if (modeRef.current !== "video") setMode("video");
        }
        f.close();
      },
      keyframe: () => send({ t: "keyframe" }),
      giveUp: (why) => {
        flash(why);
        send({ t: "hello", binary: true, video: [] }); // the screencast, then
      },
    });
    return sink.current;
  };

  useEffect(() => {
    if (!win.browser) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let backoff = 500;
    setGone("");
    setInfo(null);
    setFramed(false);
    setMode("img");
    meta.current = null;
    lastFrame.current = null; // a reconnected window shows its first frame again
    const connect = () => {
      const w = gwSocket(wsURL(hostPath(win.host, `browser/windows/${encodeURIComponent(win.browser)}/ws`)));
      w.binaryType = "arraybuffer";
      ws.current = w;
      setConn("connecting");
      w.onopen = () => {
        backoff = 500;
        setConn("open");
        // Binary frames, and video in what this browser decodes.
        void videoFamilies().then((video) => {
          if (w.readyState === WebSocket.OPEN) w.send(JSON.stringify({ t: "hello", binary: true, video }));
        });
        sendSize();
      };
      w.onmessage = (ev) => {
        if (typeof ev.data !== "string") {
          const f = parseFrame(ev.data as ArrayBuffer);
          if (f?.kind === "jpeg") {
            if (f.meta) meta.current = f.meta;
            showJpeg(f.jpeg);
          } else if (f?.kind === "chunk") sink.current?.chunk(f.key, f.timestamp, f.data);
          return;
        }
        const m = JSON.parse(ev.data);
        if (m.t === "video") {
          videoSink().configure(m.codec, m.width, m.height);
          return;
        }
        if (m.t === "state") {
          setInfo(m);
          noteInfo(win.host, m);
          // Given to another session, or released: the window follows its
          // owner; and it reopens in the named browser (and engine) it is in.
          const cur = store.get().wins[win.id];
          if (
            cur?.kind === "browser" &&
            !m.gone &&
            ((m.agent || undefined) !== cur.agent || (m.sessionId || undefined) !== cur.sessionId || namedOf(m) !== namedWin(cur) || (m.engine || undefined) !== cur.engine)
          )
            store.set((s) => ({ wins: { ...s.wins, [win.id]: { ...cur, agent: m.agent || undefined, sessionId: m.sessionId || undefined, named: namedOf(m), engine: m.engine || undefined } } }));
          pageTitles.set(win.id, m.title || m.url);
          if (m.gone) setGone(m.gone);
        } else if (m.t === "frame") {
          meta.current = m.meta;
          // The same picture twice is not assigned twice: a still page
          // that keeps sending frames does not repaint.
          if (img.current && m.data !== lastFrame.current?.text) {
            lastFrame.current = { text: m.data };
            img.current.src = "data:image/jpeg;base64," + m.data;
            setFramed(true);
          }
        } else if (m.t === "error") flash(m.message);
      };
      w.onclose = async () => {
        if (!live || ws.current !== w) return;
        setConn("closed");
        try {
          const r = await gwFetch(hostPath(win.host, `browser/windows/${encodeURIComponent(win.browser)}`), { credentials: "same-origin" });
          if (r.status === 404) {
            if (live) setGone((g) => g || "it closed, or its gateway restarted");
            return;
          }
        } catch {
          /* the gateway is down: try again */
        }
        if (live) timer = setTimeout(connect, backoff);
        backoff = Math.min(backoff * 2, 10_000);
      };
    };
    connect();
    return () => {
      live = false;
      clearTimeout(timer);
      ws.current?.close();
      ws.current = null;
      sink.current?.close();
      sink.current = null;
      for (const u of jpegURL.current.splice(0)) URL.revokeObjectURL(u);
    };
  }, [win.host, win.browser]);

  useEffect(() => {
    const el = screen.current;
    if (!el) return;
    let t: ReturnType<typeof setTimeout> | undefined;
    const ro = new ResizeObserver(() => {
      clearTimeout(t);
      t = setTimeout(sendSize, 120);
    });
    ro.observe(el);
    return () => {
      clearTimeout(t);
      ro.disconnect();
    };
  }, [phone]);

  // The keys go to the page while the tile is focused and the person
  // drives (not on the phone, where focusing would raise the keyboard).
  useEffect(() => {
    if (focused && driving && !dialog && !phone && document.activeElement?.tagName !== "INPUT") field.current?.focus({ preventScroll: true });
  }, [focused, driving, dialog, phone]);

  // What shows the page now, and how its points map to the page's.
  const shown = () => (modeRef.current === "video" ? canvas.current : img.current);
  const curMeta = () => (modeRef.current === "video" ? videoMeta(infoRef.current) : meta.current);
  const at = (e: { clientX: number; clientY: number }) => {
    const el = shown();
    return el ? toPage(e.clientX, e.clientY, el.getBoundingClientRect(), curMeta()) : null;
  };

  const mouse = (type: string, e: React.MouseEvent) => {
    if (!drivingRef.current) {
      if (type === "mousePressed") flash(info?.agent ? "The agent is driving: Take over to use the page." : "Not connected yet.");
      return;
    }
    const p = at(e);
    if (!p) return;
    e.preventDefault();
    if (type === "mousePressed") field.current?.focus({ preventScroll: true });
    send({ t: "mouse", type, ...p, button: type === "mouseMoved" ? undefined : mouseButton(e.button), buttons: e.buttons, clickCount: type === "mouseMoved" ? 0 : e.detail || 1, modifiers: modifiers(e) });
  };

  // Moves, at most once a frame.
  const moveRef = useRef<{ e: React.MouseEvent; raf: number } | null>(null);
  const onMove = (e: React.MouseEvent) => {
    if (!drivingRef.current) return;
    e.persist?.();
    if (moveRef.current) {
      moveRef.current.e = e;
      return;
    }
    moveRef.current = {
      e,
      raf: requestAnimationFrame(() => {
        const m = moveRef.current;
        moveRef.current = null;
        if (m) mouse("mouseMoved", m.e);
      }),
    };
  };

  // The wheel and touch need listeners that may preventDefault.
  useEffect(() => {
    const els: HTMLElement[] = [];
    if (img.current) els.push(img.current);
    if (canvas.current) els.push(canvas.current);
    if (!els.length) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      if (!drivingRef.current) return;
      const p = at(e);
      if (!p) return;
      const k = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? (shown()?.clientHeight ?? 1) : 1;
      send({ t: "wheel", ...p, dx: e.deltaX * k, dy: e.deltaY * k, modifiers: modifiers(e) });
    };
    // Touch: a tap is a click (and raises the keyboard), a drag scrolls.
    let start: { x: number; y: number; lx: number; ly: number; t: number; moved: boolean } | null = null;
    const ts = (e: TouchEvent) => {
      if (e.touches.length !== 1) return;
      e.preventDefault();
      const t = e.touches[0];
      start = { x: t.clientX, y: t.clientY, lx: t.clientX, ly: t.clientY, t: performance.now(), moved: false };
    };
    const tm = (e: TouchEvent) => {
      if (!start || e.touches.length !== 1) return;
      e.preventDefault();
      const t = e.touches[0];
      if (Math.hypot(t.clientX - start.x, t.clientY - start.y) > 8) start.moved = true;
      if (start.moved && drivingRef.current) {
        const p = at(t);
        const m = curMeta();
        const el = shown();
        const scale = m && el ? m.deviceWidth / Math.max(1, el.getBoundingClientRect().width) : 1;
        if (p) send({ t: "wheel", ...p, dx: (start.lx - t.clientX) * scale, dy: (start.ly - t.clientY) * scale, modifiers: 0 });
      }
      start.lx = t.clientX;
      start.ly = t.clientY;
    };
    const te = (e: TouchEvent) => {
      if (!start) return;
      e.preventDefault();
      const s = start;
      start = null;
      if (s.moved || performance.now() - s.t > 600) return;
      if (!drivingRef.current) {
        flash("The agent is driving: Take over to use the page.");
        return;
      }
      const p = at({ clientX: s.x, clientY: s.y });
      if (!p) return;
      field.current?.focus({ preventScroll: true });
      send({ t: "mouse", type: "mousePressed", ...p, button: "left", buttons: 1, clickCount: 1, modifiers: 0 });
      send({ t: "mouse", type: "mouseReleased", ...p, button: "left", buttons: 0, clickCount: 1, modifiers: 0 });
    };
    for (const el of els) {
      el.addEventListener("wheel", wheel, { passive: false });
      el.addEventListener("touchstart", ts, { passive: false });
      el.addEventListener("touchmove", tm, { passive: false });
      el.addEventListener("touchend", te, { passive: false });
    }
    return () => {
      for (const el of els) {
        el.removeEventListener("wheel", wheel);
        el.removeEventListener("touchstart", ts);
        el.removeEventListener("touchmove", tm);
        el.removeEventListener("touchend", te);
      }
    };
  }, [gone, win.browser]);

  // Keys, from a hidden field that also takes IME composition and pastes.
  const composing = useRef(false);
  const onKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.defaultPrevented || !driving || leaveToField(e.nativeEvent)) return;
    const k = keyDown(e.nativeEvent);
    if (!k) return;
    e.preventDefault();
    send(k);
  };
  const onKeyUp = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (!driving || leaveToField(e.nativeEvent) || composing.current || e.key === "Process" || e.key === "Unidentified") return;
    send({ t: "key", type: "keyUp", key: e.key, code: e.code, keyCode: e.keyCode, modifiers: modifiers(e) });
  };
  const flushField = () => {
    const f = field.current;
    if (!f || composing.current) return;
    if (f.value && driving) send({ t: "text", text: f.value });
    f.value = "";
  };

  const go = () => {
    if (typed === null) return;
    const u = typedURL(typed);
    setTyped(null);
    if (u) send({ t: "nav", url: u });
    (document.activeElement as HTMLElement | null)?.blur?.();
  };

  const agent = info?.agent || win.agent;
  if (!win.browser) {
    return (
      <div className="pane browser">
        <BrowserChooser host={win.host} onPick={(spec) => void openIn(win, spec)} />
      </div>
    );
  }
  if (gone) {
    return (
      <div className="pane browser">
        <div className="center muted bGone">
          <span>This browser window closed: {gone}.</span>
          <button className="primary" onClick={() => void reopen(win)}>
            {agent ? "Open the session's browser again" : "Open a new one"}
          </button>
        </div>
      </div>
    );
  }
  return (
    <div className="pane browser" aria-label={info?.title || "Browser"}>
      <div className="bBar">
        <button className="tbtn" aria-label="Back" title="Back" disabled={!driving || !info?.canGoBack} onClick={() => send({ t: "back" })}>
          ←
        </button>
        <button className="tbtn" aria-label="Forward" title="Forward" disabled={!driving || !info?.canGoForward} onClick={() => send({ t: "forward" })}>
          →
        </button>
        <button className="tbtn" aria-label={info?.loading ? "Stop" : "Reload"} title={info?.loading ? "Stop" : "Reload"} disabled={!driving} onClick={() => send({ t: info?.loading ? "stop" : "reload" })}>
          {info?.loading ? "✕" : "↻"}
        </button>
        <span
          className={"bNamed" + (info && namedOf(info) ? " kept" : "")}
          title={info && namedOf(info) ? `Browser ${namedOf(info)}: its logins are kept on ${win.host}` : "Throwaway: nothing is kept when it closes"}
        >
          {info ? (namedOf(info) ?? "Throwaway") : (namedWin(win) ?? "…")}
        </span>
        <form
          className="bUrl"
          onSubmit={(e) => {
            e.preventDefault();
            go();
          }}
        >
          <input
            aria-label="Address"
            className="mono"
            value={typed ?? info?.url ?? ""}
            title={info?.title}
            disabled={!driving}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            inputMode="url"
            enterKeyHint="go"
            onFocus={(e) => {
              setTyped(info?.url ?? "");
              requestAnimationFrame(() => e.target.select());
            }}
            onBlur={() => setTyped(null)}
            onChange={(e) => setTyped(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") (e.target as HTMLInputElement).blur();
            }}
          />
        </form>
        {info?.url && mineHow(win.host, info.url) && (
          <button
            className="tbtn"
            aria-label="Open in this browser"
            title={why || `Open this page in a tab of your own browser${mineHow(win.host, info.url) === "forward" ? ", forwarded from " + win.host : ""}: the agent does not see it there`}
            onClick={() => {
              setWhy("");
              openMine(win.host, info.url).catch((e) => setWhy(String(e?.message ?? e)));
            }}
          >
            ↗
          </button>
        )}
      </div>
      {info && <DriverStrip host={win.host} info={info} send={send} />}
      <div ref={screen} className={"bScreen" + (driving ? " driving" : "")}>
        <img
          ref={img}
          alt={info ? `The page: ${info.title || info.url}` : ""}
          className={framed && mode === "img" ? "" : "bNoFrame"}
          draggable={false}
          onMouseDown={(e) => mouse("mousePressed", e)}
          onMouseUp={(e) => mouse("mouseReleased", e)}
          onMouseMove={onMove}
          onContextMenu={(e) => e.preventDefault()}
        />
        <canvas
          ref={canvas}
          aria-label={info && mode === "video" ? `The page, as video: ${info.title || info.url}` : undefined}
          className={"bVideo" + (framed && mode === "video" ? "" : " bNoFrame")}
          data-mode={mode}
          onMouseDown={(e) => mouse("mousePressed", e)}
          onMouseUp={(e) => mouse("mouseReleased", e)}
          onMouseMove={onMove}
          onContextMenu={(e) => e.preventDefault()}
        />
        {!framed && <div className="bWait muted">{conn === "closed" ? "Reconnecting to the browser…" : "Starting the browser…"}</div>}
        <textarea
          ref={field}
          className="bField"
          aria-label="Keys to the page"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          onKeyDown={onKeyDown}
          onKeyUp={onKeyUp}
          onInput={flushField}
          onCompositionStart={() => (composing.current = true)}
          onCompositionEnd={() => {
            composing.current = false;
            flushField();
          }}
        />
        {note && (
          <div className="bNote" role="status">
            {note}
          </div>
        )}
        {info?.asks.map((a) =>
          a.kind === "claim" ? (
            <ClaimAsk key={a.id} host={win.host} ask={a} send={send} />
          ) : a.kind === "browser" || a.kind === "profile" ? (
            <BrowserAsk
              key={a.id}
              ask={a}
              browser={namedOf(info)}
              send={send}
              who={
                <span>
                  {a.agent ?? "An agent"}
                  {a.agent && a.sessionId && <span className="muted"> · {sessionName(win.host, a.agent, a.sessionId)}</span>}
                </span>
              }
            />
          ) : (
            <div key={a.id} className="bAsk" role="alertdialog" aria-label="The agent asks">
              <ChoiceList
                question={a.kind === "script" ? `${agent ?? "The agent"} wants to run script on ${a.origin}` : `${agent ?? "The agent"} is posting a form to ${a.origin}, a site this window has not visited`}
                context={<pre className="mono">{a.detail}</pre>}
                choices={askChoices(a.kind)}
                onPick={(choice) => send({ t: "answer", id: a.id, choice })}
                autoFocus={false}
              />
            </div>
          ),
        )}
      </div>
    </div>
  );
}

/**
 * A script or post ask's answers, primary first, Refuse last (ChoiceList).
 * Script also has "window": every site in this window, for the session
 * asking, until it closes (docs/dun-acp.md "Asking first").
 */
export function askChoices(kind: string) {
  return [
    { id: "once", label: "Allow once" },
    { id: "site", label: "Allow for this site" },
    ...(kind === "script" ? [{ id: "window", label: "Allow all sites in this window" }] : []),
    { id: "refuse", label: "Refuse", muted: true },
  ];
}

export default BrowserTile;
