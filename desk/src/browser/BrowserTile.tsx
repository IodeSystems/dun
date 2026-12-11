// A browser window: a page in a headless browser on a host, shown as its
// screencast and used with the mouse, the wheel, the keyboard and touch.
// Everyone with the desk open sees the same page. A session's window says
// who drives it: the agent (the person watches, and can Take over) or the
// person (their input reaches the page; Give back returns it). Questions
// from the agent's tools (running script, posting a form to a new site)
// show here, with the narrowest allow as the primary action on the right.

import { useEffect, useRef, useState } from "react";
import { hostPath, wsURL } from "../hosts";
import * as store from "../store";
import { keyDown, leaveToField, modifiers, mouseButton, toPage, typedURL, type FrameMeta } from "./input";
import { ClaimAsk, DriverStrip } from "./Driver";
import { pageTitles, reopen, type BrowserInfo, type BrowserWin } from "./open";
import { noteInfo } from "./owners";
import "./browser.css";

export function BrowserTile({ win, focused }: { win: BrowserWin; focused: boolean }) {
  const phone = store.useStore((s) => s.phone);
  const dialog = store.useStore((s) => s.switcher || s.mode !== null);
  const [info, setInfo] = useState<BrowserInfo | null>(null);
  const [conn, setConn] = useState<"connecting" | "open" | "closed">("connecting");
  const [gone, setGone] = useState("");
  const [note, setNote] = useState("");
  const [typed, setTyped] = useState<string | null>(null); // the URL bar while it is edited
  const [framed, setFramed] = useState(false);
  const ws = useRef<WebSocket | null>(null);
  const img = useRef<HTMLImageElement>(null);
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

  // The page's size is the tile's.
  const sendSize = () => {
    const el = screen.current;
    if (!el || el.clientWidth < 10 || el.clientHeight < 10) return;
    send({ t: "resize", w: Math.floor(el.clientWidth), h: Math.floor(el.clientHeight), dpr: Math.min(window.devicePixelRatio || 1, 2), mobile: store.get().phone });
  };

  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let backoff = 500;
    setGone("");
    setInfo(null);
    setFramed(false);
    meta.current = null;
    const connect = () => {
      const w = new WebSocket(wsURL(hostPath(win.host, `browser/windows/${encodeURIComponent(win.browser)}/ws`)));
      ws.current = w;
      setConn("connecting");
      w.onopen = () => {
        backoff = 500;
        setConn("open");
        sendSize();
      };
      w.onmessage = (ev) => {
        const m = JSON.parse(ev.data);
        if (m.t === "state") {
          setInfo(m);
          noteInfo(win.host, m);
          // Given to another session, or released: the window follows its owner.
          const cur = store.get().wins[win.id];
          if (cur?.kind === "browser" && !m.gone && ((m.agent || undefined) !== cur.agent || (m.sessionId || undefined) !== cur.sessionId))
            store.set((s) => ({ wins: { ...s.wins, [win.id]: { ...cur, agent: m.agent || undefined, sessionId: m.sessionId || undefined } } }));
          pageTitles.set(win.id, m.title || m.url);
          if (m.gone) setGone(m.gone);
        } else if (m.t === "frame") {
          meta.current = m.meta;
          if (img.current) img.current.src = "data:image/jpeg;base64," + m.data;
          setFramed(true);
        } else if (m.t === "error") flash(m.message);
      };
      w.onclose = async () => {
        if (!live || ws.current !== w) return;
        setConn("closed");
        try {
          const r = await fetch(hostPath(win.host, `browser/windows/${encodeURIComponent(win.browser)}`), { credentials: "same-origin" });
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

  const at = (e: { clientX: number; clientY: number }) => (img.current ? toPage(e.clientX, e.clientY, img.current.getBoundingClientRect(), meta.current) : null);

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
    const el = img.current;
    if (!el) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      if (!drivingRef.current) return;
      const p = at(e);
      if (!p) return;
      const k = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? el.clientHeight : 1;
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
        const scale = meta.current && img.current ? meta.current.deviceWidth / Math.max(1, img.current.getBoundingClientRect().width) : 1;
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
    el.addEventListener("wheel", wheel, { passive: false });
    el.addEventListener("touchstart", ts, { passive: false });
    el.addEventListener("touchmove", tm, { passive: false });
    el.addEventListener("touchend", te, { passive: false });
    return () => {
      el.removeEventListener("wheel", wheel);
      el.removeEventListener("touchstart", ts);
      el.removeEventListener("touchmove", tm);
      el.removeEventListener("touchend", te);
    };
  }, [gone]);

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
      </div>
      {info && <DriverStrip host={win.host} info={info} send={send} />}
      <div ref={screen} className={"bScreen" + (driving ? " driving" : "")}>
        <img
          ref={img}
          alt={info ? `The page: ${info.title || info.url}` : ""}
          className={framed ? "" : "bNoFrame"}
          draggable={false}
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
          ) : (
            <div key={a.id} className="bAsk" role="alertdialog" aria-label="The agent asks">
              <strong>{a.kind === "script" ? `${agent ?? "The agent"} wants to run script on ${a.origin}` : `${agent ?? "The agent"} is posting a form to ${a.origin}, a site this window has not visited`}</strong>
              <pre className="mono">{a.detail}</pre>
              <div className="bAskBtns">
                <button onClick={() => send({ t: "answer", id: a.id, choice: "refuse" })}>Refuse</button>
                <span className="grow" />
                <button onClick={() => send({ t: "answer", id: a.id, choice: "site" })}>Allow for this site</button>
                <button className="primary" onClick={() => send({ t: "answer", id: a.id, choice: "once" })}>
                  Allow once
                </button>
              </div>
            </div>
          ),
        )}
      </div>
    </div>
  );
}

export default BrowserTile;
