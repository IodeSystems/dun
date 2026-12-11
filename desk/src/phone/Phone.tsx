// The phone view (docs/dun-acp.md "Phone"): one window at a time, full
// screen; an overview of the open windows as cards, as Android's recents;
// a bottom bar with Back, the overview and the switcher, along which a
// swipe flicks to the previous or next window. The windows are the desk's
// own; the tiles' tree is kept for the desktop.

import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState } from "react";
import { Finder } from "../editor/Finder";
import { basename } from "../editor/open";
import * as editor from "../editor/state";
import { status, type Session, type Status } from "../session";
import * as store from "../store";
import { Switcher } from "../Switcher";
import { HostsTile } from "../tiles/HostsTile";
import { SessionTile } from "../tiles/SessionTile";
import { canGoBack, closeOnPhone, go, goBack, visited } from "./actions";
import { cards, focusedOf, step } from "./model";
import "./phone.css";

const EditorTile = lazy(() => import("../editor/EditorTile"));

const QUICK_SWITCH_MS = 1000; // a pause this long ends a run of swipes along the bar
const SWIPE_START = 16; // px along the bar before it is a swipe, not a tap
const SWIPE_SWITCH = 48; // px along the bar that switch windows
const reduced = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

interface Look {
  title: string;
  sub: string;
  dot: Status | "none" | "dirty" | "conflict" | "clean" | "loading" | "error";
}

function look(st: store.State, id: string): Look {
  const w = st.wins[id];
  if (!w) return { title: "…", sub: "", dot: "none" };
  if (w.kind === "hosts") return { title: "Hosts & agents", sub: st.host, dot: "none" };
  if (w.kind === "editor") return { title: basename(w.path), sub: w.path, dot: editor.hooks.status?.(w.path) ?? "none" };
  const s = st.sessions[w.sessionId];
  return { title: `${w.agent} @ ${st.host}`, sub: s?.title ? `${s.title} · ${w.cwd}` : w.cwd, dot: s ? status(s) : "disconnected" };
}

function waitingOf(st: store.State): string[] {
  return st.mru.filter((id) => {
    const w = st.wins[id];
    const s = w?.kind === "session" ? st.sessions[w.sessionId] : undefined;
    return !!s && status(s) === "waiting";
  });
}

export function Phone() {
  const st = store.useStore((s) => s);
  editor.useTick(); // editors' unsaved marks
  const finder = editor.useFinder();
  const [overview, setOverview] = useState(false);
  const [streak, setStreak] = useState<{ order: string[]; at: number } | null>(null);
  const [anim, setAnim] = useState<"older" | "newer" | "fade" | "">("");
  const [pull, setPull] = useState(0);
  const root = useRef<HTMLDivElement>(null);
  const kb = useVisualViewport(root);

  const cur = streak ? streak.order[streak.at] : (focusedOf(st.layout) ?? st.mru[0]);
  const win = cur ? st.wins[cur] : undefined;
  const waiting = waitingOf(st);

  // The back stack follows the window shown; a run of swipes counts once,
  // when it settles.
  const shown = useRef(cur);
  useEffect(() => {
    if (streak || shown.current === cur) return;
    visited(shown.current, cur);
    shown.current = cur;
  }, [cur, streak]);
  const dialog = st.switcher || finder;

  // A run of swipes along the bar holds the order it started with; it ends
  // after a pause, or at any other touch, and the window shown becomes the
  // most recent.
  const streakRef = useRef(streak);
  streakRef.current = streak;
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const settle = () => {
    clearTimeout(timer.current);
    const s = streakRef.current;
    if (!s) return;
    streakRef.current = null;
    setStreak(null);
    if (s.at > 0 && store.get().wins[s.order[s.at]]) go(s.order[s.at]);
  };
  useEffect(() => () => clearTimeout(timer.current), []);

  const closeDialogs = () => {
    if (st.switcher) store.set({ switcher: false });
    if (finder) editor.setFinder(false);
  };
  const showOverview = (on: boolean) => {
    settle();
    closeDialogs();
    setOverview(on);
  };
  const pick = (id: string) => {
    settle();
    if (id !== cur) setAnim("fade");
    setOverview(false);
    go(id);
  };
  const back = () => {
    if (dialog) return closeDialogs();
    if (overview) return setOverview(false);
    settle();
    if (canGoBack(st)) {
      setAnim("older");
      goBack();
    }
  };
  const plus = () => {
    settle();
    setOverview(false);
    if (finder) editor.setFinder(false);
    store.set({ switcher: !st.switcher, mode: null });
  };
  const quick = (dir: 1 | -1) => {
    closeDialogs();
    setOverview(false);
    const s = streakRef.current ?? { order: store.get().mru, at: 0 };
    const at = step(s.at, s.order.length, dir);
    if (at === s.at) return;
    setAnim(dir > 0 ? "older" : "newer");
    const next = { order: s.order, at };
    streakRef.current = next;
    setStreak(next);
    clearTimeout(timer.current);
    timer.current = setTimeout(settle, QUICK_SWITCH_MS);
  };

  // The system's Back (Android's gesture or button) closes the overview or
  // a dialog, not the desk: each pushes a history entry while it is open.
  const layer = overview || dialog;
  useEffect(() => {
    if (!layer) return;
    history.pushState({ dunPhone: true }, "");
    let popped = false;
    const onPop = () => {
      if (history.state?.dunPhone) return; // a stale entry of ours, not the one under it
      popped = true;
      setOverview(false);
      store.set({ switcher: false });
      editor.setFinder(false);
    };
    addEventListener("popstate", onPop);
    return () => {
      removeEventListener("popstate", onPop);
      if (!popped && history.state?.dunPhone) history.back();
    };
  }, [layer]);

  // Swipes along the bottom bar; a tap still reaches its buttons.
  const drag = useRef<{ x: number; y: number; id: number; on: boolean } | null>(null);
  const swallow = useRef(false);
  const bar = {
    onPointerDown: (e: React.PointerEvent) => {
      drag.current = { x: e.clientX, y: e.clientY, id: e.pointerId, on: false };
      swallow.current = false;
    },
    onPointerMove: (e: React.PointerEvent) => {
      const d = drag.current;
      if (!d || d.id !== e.pointerId) return;
      const dx = e.clientX - d.x;
      if (!d.on && Math.abs(dx) > SWIPE_START && Math.abs(dx) > Math.abs(e.clientY - d.y)) {
        d.on = true;
        e.currentTarget.setPointerCapture(e.pointerId); // only now, so a tap's click stays on its button
      }
      if (d.on) setPull(dx);
    },
    onPointerUp: (e: React.PointerEvent) => {
      const d = drag.current;
      drag.current = null;
      if (!d?.on) return;
      swallow.current = true;
      setPull(0);
      const dx = e.clientX - d.x;
      if (Math.abs(dx) >= SWIPE_SWITCH) quick(dx > 0 ? 1 : -1);
    },
    onPointerCancel: () => {
      drag.current = null;
      setPull(0);
    },
    onClickCapture: (e: React.MouseEvent) => {
      if (!swallow.current) return;
      swallow.current = false;
      e.preventDefault();
      e.stopPropagation();
    },
  };

  const cl = look(st, cur ?? "");
  return (
    <div ref={root} className={"phone" + (kb ? " kb" : "")}>
      <header className="pHead">
        {win ? (
          <>
            <span className={"dot " + cl.dot} aria-label={cl.dot === "none" ? undefined : cl.dot} />
            <div className="pTitle">
              <strong>{cl.title}</strong>
              <span className="mono muted">{cl.sub}</span>
            </div>
          </>
        ) : (
          <strong className="pTitle">dun-acp</strong>
        )}
        <button className="pIcon pCount" aria-label={`Windows: ${st.mru.length}`} onClick={() => showOverview(!overview)}>
          <span>{st.mru.length}</span>
        </button>
      </header>
      <main className="pBody" onPointerDownCapture={() => streak && settle()}>
        {!win ? (
          <div className="pEmpty">
            <p className="muted">Nothing open.</p>
            <button onClick={() => store.openHosts("tab")}>Hosts &amp; agents</button>
            <button className="primary" onClick={plus}>
              New session…
            </button>
          </div>
        ) : (
          <div key={cur} className={"pWin " + (pull ? "" : anim)} style={pull ? { transform: `translateX(${pull / 4}px)` } : undefined} onAnimationEnd={() => setAnim("")}>
            {win.kind === "hosts" ? (
              <HostsTile />
            ) : win.kind === "editor" ? (
              <Suspense fallback={<div className="pane muted">Loading the editor…</div>}>
                <EditorTile key={win.id} win={win} focused={!overview && !dialog} />
              </Suspense>
            ) : (
              <SessionTile sessionId={win.sessionId} />
            )}
          </div>
        )}
      </main>
      {overview && <Overview st={st} cur={cur} onPick={pick} onClose={closeOnPhone} onDone={() => setOverview(false)} />}
      {st.switcher && <Switcher />}
      <Finder />
      {dialog && (
        <button className="pIcon pDialogClose" aria-label="Close" onClick={closeDialogs}>
          ×
        </button>
      )}
      <nav className="pNav" aria-label="Windows" {...bar}>
        <button className="pIcon" aria-label="Back" onClick={back} disabled={!dialog && !overview && !canGoBack(st)}>
          <IconBack />
        </button>
        <button className={"pIcon" + (overview ? " on" : "")} aria-label="Overview" aria-pressed={overview} onClick={() => showOverview(!overview)}>
          <IconOverview />
          {waiting.length > 0 && (
            <span className="pBadge" aria-label={`${waiting.length} waiting on you`}>
              {waiting.length}
            </span>
          )}
        </button>
        <button className={"pIcon" + (st.switcher ? " on" : "")} aria-label="Switch to or start…" aria-pressed={st.switcher} onClick={plus}>
          <IconPlus />
        </button>
      </nav>
      {st.toast && (
        <div className="toast" role="status">
          {st.toast}
        </div>
      )}
    </div>
  );
}

// ---- the overview

function Overview({ st, cur, onPick, onClose, onDone }: { st: store.State; cur?: string; onPick: (id: string) => void; onClose: (id: string) => void; onDone: () => void }) {
  const strip = useRef<HTMLDivElement>(null);
  const ids = cards(st.mru);
  useLayoutEffect(() => {
    const el = strip.current?.querySelector<HTMLElement>(`[data-win="${cur}"]`);
    el?.scrollIntoView({ inline: "center", block: "nearest", behavior: "instant" as ScrollBehavior });
    // Only on opening: closing a card keeps the strip where it is.
  }, []);
  return (
    <div className="pOverview" role="dialog" aria-label="Open windows">
      <div className="pOvHead">
        <strong>Windows</strong>
        <span className="muted">{ids.length}</span>
        <span className="grow" />
        <button onClick={onDone}>Done</button>
      </div>
      {ids.length === 0 ? (
        <div className="pEmpty">
          <p className="muted">Nothing open.</p>
          <button
            onClick={() => {
              onDone();
              store.openHosts("tab");
            }}
          >
            Hosts &amp; agents
          </button>
        </div>
      ) : (
        <div className="pStrip" ref={strip}>
          {ids.map((id) => (
            <Card key={id} st={st} id={id} current={id === cur} onPick={() => onPick(id)} onClose={() => onClose(id)} />
          ))}
        </div>
      )}
      <p className="pHint muted small">Swipe a card up to close it; its session keeps running.</p>
    </div>
  );
}

function Card({ st, id, current, onPick, onClose }: { st: store.State; id: string; current: boolean; onPick: () => void; onClose: () => void }) {
  const l = look(st, id);
  const w = st.wins[id];
  const s = w?.kind === "session" ? st.sessions[w.sessionId] : undefined;
  const [dy, setDy] = useState(0);
  const [gone, setGone] = useState(false);
  const drag = useRef<{ y: number; x: number; t: number; on: boolean } | null>(null);
  const moved = useRef(false);
  const close = () => {
    setGone(true);
    setTimeout(onClose, reduced() ? 0 : 160);
  };
  return (
    <div
      className={"pCard" + (current ? " cur" : "") + (gone ? " gone" : "") + (dy ? " dragging" : "")}
      data-win={id}
      style={dy && !gone ? { transform: `translateY(${dy}px)`, opacity: Math.max(0.3, 1 + dy / 400) } : undefined}
      onPointerDown={(e) => {
        drag.current = { y: e.clientY, x: e.clientX, t: e.timeStamp, on: false };
        moved.current = false;
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (!d) return;
        const ddy = e.clientY - d.y;
        if (!d.on && Math.abs(ddy) > 10 && Math.abs(ddy) > Math.abs(e.clientX - d.x)) {
          d.on = true;
          moved.current = true;
          e.currentTarget.setPointerCapture(e.pointerId);
        }
        if (d.on) setDy(Math.min(0, ddy));
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        drag.current = null;
        if (!d?.on) return;
        const ddy = e.clientY - d.y;
        const fast = ddy / Math.max(1, e.timeStamp - d.t) < -0.6; // a flick, px per ms
        if (ddy < -120 || (fast && ddy < -40)) close();
        else setDy(0);
      }}
      onPointerCancel={() => {
        drag.current = null;
        setDy(0);
      }}
    >
      <div className="pCardHead">
        <span className={"dot " + l.dot} />
        <span className="pCardTitle">{l.title}</span>
        <button className="pIcon pClose" aria-label={`Close ${l.title}`} onClick={close}>
          ×
        </button>
      </div>
      <button
        className="pCardBody"
        aria-label={`Show ${l.title}`}
        onClick={(e) => {
          if (moved.current) {
            e.preventDefault();
            return;
          }
          onPick();
        }}
      >
        <span className="mono muted small pCardSub">{l.sub}</span>
        {l.dot === "waiting" && <span className="pWait">Waiting on you</span>}
        {w?.kind === "session" && <SessionPreview s={s} />}
        {w?.kind === "hosts" && (
          <span className="pPrev">
            {st.agents.map((a) => (
              <span key={a.name} className="pLine">
                {a.name} <span className="muted">· {st.conns[a.name] ?? (a.running ? "running" : "not started")}</span>
              </span>
            ))}
          </span>
        )}
        {w?.kind === "editor" && (
          <span className="pPrev">
            <span className="pLine">{l.dot === "dirty" ? "Unsaved changes" : l.dot === "clean" ? "Saved" : ""}</span>
          </span>
        )}
      </button>
    </div>
  );
}

function SessionPreview({ s }: { s?: Session }) {
  if (!s) return <span className="pPrev muted">Reattaching…</span>;
  const lines = s.items.slice(-8).map((it, i) => {
    if (it.kind === "tool") {
      const t = s.tools[it.id];
      return t ? (
        <span key={i} className="pLine mono tool">
          {t.title}
        </span>
      ) : null;
    }
    return (
      <span key={i} className={"pLine " + it.kind}>
        {it.text}
      </span>
    );
  });
  return (
    <span className="pPrev">
      {lines.length === 0 && <span className="muted">A new session.</span>}
      {lines}
      {s.ask && <span className="pLine ask">{s.ask.params?.toolCall?.title ?? "The agent asks"}</span>}
    </span>
  );
}

// ---- the keyboard

/**
 * Fits the phone view to the visual viewport, so the on-screen keyboard
 * does not cover the prompt (Safari does not resize the page for it), and
 * says whether the keyboard is up: the view is much shorter than it was at
 * this width.
 */
function useVisualViewport(root: React.RefObject<HTMLDivElement | null>): boolean {
  const [kb, setKb] = useState(false);
  useEffect(() => {
    const vv = window.visualViewport;
    const el = root.current;
    if (!vv || !el) return;
    let width = vv.width;
    let full = vv.height;
    const f = () => {
      if (Math.abs(vv.width - width) > 1) {
        width = vv.width; // turned: start again
        full = vv.height;
      }
      full = Math.max(full, vv.height);
      el.style.setProperty("--vvh", `${vv.height}px`);
      el.style.setProperty("--vvtop", `${vv.offsetTop}px`);
      setKb(full - vv.height > 120);
    };
    f();
    vv.addEventListener("resize", f);
    vv.addEventListener("scroll", f);
    return () => {
      vv.removeEventListener("resize", f);
      vv.removeEventListener("scroll", f);
    };
  }, [root]);
  return kb;
}

// ---- icons

const svg = { width: 22, height: 22, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor", strokeWidth: 2, strokeLinecap: "round" as const, strokeLinejoin: "round" as const, "aria-hidden": true };

function IconBack() {
  return (
    <svg {...svg}>
      <path d="M16 4 7 12l9 8z" />
    </svg>
  );
}

function IconOverview() {
  return (
    <svg {...svg}>
      <rect x="5" y="5" width="14" height="14" rx="2.5" />
    </svg>
  );
}

function IconPlus() {
  return (
    <svg {...svg}>
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}
