// An image full size, over the desk (the whole screen on a phone): fit to
// the window or at its own size, zoomed with + and − (or Ctrl and the
// wheel), dragged when larger than the window, downloaded. Esc, Back, a
// click beside it or × close it.
//
// It pages through a set (set.ts): the images of the card or message it was
// opened from, or with "All images in this session" every image in the
// session in log order, rendered or not. ← and →, Home and End, the buttons
// beside the image, a swipe, or the filmstrip below move; the image shown
// and its neighbours are loaded, the filmstrip's cells as they scroll into
// it. A web image not yet allowed (policy.ts) is its placeholder here too.
// "Compare with…" then a pick in the filmstrip shows two side by side, with
// one zoom and pan, or one over the other (a slider, or onion skin); Esc
// and Back return to the one image.

import { useContext, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useBackLayer } from "../back";
import { ImageScope, SessionImages } from "./ctx";
import { acquire, ImageError, knownSize, type Loaded } from "./load";
import { remoteAllowed, usePolicy } from "./policy";
import { refName, type ImageRef } from "./ref";
import { back, clampIndex, entryKey, navigate, neighbours, pick, rescope, type CompareView, type Mode, type Nav, type SetEntry } from "./set";
import { RemoteGate, useNear } from "./Thumb";

const ZOOMS = [0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4, 6, 8];
type Zoom = number | "fit";
const SWIPE = 50; // px a touch moves sideways to turn the page

const later = (f: () => void) => setTimeout(f, 0); // let go after the next image is held: a shared entry is not dropped between

/** The next zoom from cur (the fit's scale when fit) in dir. */
function stepZoom(z: Zoom, dir: 1 | -1, fitScale: number): Zoom {
  const cur = z === "fit" ? fitScale : z;
  const next = dir > 0 ? ZOOMS.find((x) => x > cur + 1e-3) : [...ZOOMS].reverse().find((x) => x < cur - 1e-3);
  return next ?? cur;
}

const allowedIn = (e: SetEntry | undefined, scope: string) => !!e && (e.img.kind !== "url" || remoteAllowed(e.img.url, scope));

/** An entry whole, held while shown: its URL, or why not. A web image not allowed is not asked for. */
function useFull(e: SetEntry | undefined, scope: string): { got?: Loaded; err?: string; gated: boolean } {
  const k = e ? entryKey(e) : "";
  const ok = allowedIn(e, scope);
  const [st, setSt] = useState<{ k: string; got?: Loaded; err?: string }>({ k: "" });
  useEffect(() => {
    if (!e || !ok) return;
    let live = true;
    let held: Loaded | null = null;
    acquire(e.img, e.host, "full").then(
      (l) => {
        if (live) setSt({ k, got: (held = l) });
        else l.release();
      },
      (x) => live && setSt({ k, err: x instanceof ImageError ? x.message : String(x?.message ?? x) }),
    );
    return () => {
      live = false;
      const h = held;
      if (h) later(() => h.release());
    };
  }, [k, ok]);
  const mine = st.k === k ? st : {};
  return { ...mine, gated: !!e && !ok };
}

/** Dragging a zoomed image pans its scroller. */
function useDragPan(el: React.RefObject<HTMLDivElement | null>, on: boolean) {
  const drag = useRef<{ x: number; y: number; l: number; t: number; moved: boolean } | null>(null);
  return {
    moved: () => !!drag.current?.moved,
    handlers: {
      onPointerDown: (e: React.PointerEvent) => {
        const s = el.current;
        if (!s || !on || e.button !== 0 || e.pointerType === "touch") return;
        drag.current = { x: e.clientX, y: e.clientY, l: s.scrollLeft, t: s.scrollTop, moved: false };
      },
      onPointerMove: (e: React.PointerEvent) => {
        const d = drag.current;
        const s = el.current;
        if (!d || !s) return;
        if (Math.abs(e.clientX - d.x) + Math.abs(e.clientY - d.y) > 3) d.moved = true;
        s.scrollLeft = d.l - (e.clientX - d.x);
        s.scrollTop = d.t - (e.clientY - d.y);
      },
      onPointerUp: () => setTimeout(() => (drag.current = null)),
    },
  };
}

const sizeText = (w?: number, h?: number, bytes?: number) =>
  [w && h ? `${w}×${h}` : "", bytes ? (bytes / 1024 < 1024 ? `${Math.round(bytes / 1024)} KB` : `${(bytes / (1 << 20)).toFixed(1)} MB`) : ""].filter(Boolean).join(" · ");

const titleOf = (img: ImageRef) => (img.kind === "path" ? img.path : img.kind === "url" ? img.url : refName(img));

export function Viewer({ set, start, onClose }: { set: SetEntry[]; start: number; onClose: () => void }) {
  const scope = useContext(ImageScope);
  const session = useContext(SessionImages);
  usePolicy();
  const [all, setAll] = useState<SetEntry[] | null>(null); // the session's images, while shown
  const list = all ?? set;
  const n = list.length;
  const [at, setAt] = useState(start);
  const i = clampIndex(at, n);
  const cur = list[i];
  const ck = cur ? entryKey(cur) : "";
  const [mode, setMode] = useState<Mode>({ kind: "view" });
  const close = useRef(onClose);
  close.current = onClose;
  useBackLayer(true, () => close.current());
  useBackLayer(mode.kind !== "view", () => setMode((m) => back(m) ?? m));

  // Zoom and the image's own size belong to the image shown: a new one starts at Fit.
  const [zs, setZs] = useState<{ k: string; z: Zoom }>({ k: ck, z: "fit" });
  const zoom: Zoom = zs.k === ck ? zs.z : "fit";
  const setZoom = (f: (z: Zoom) => Zoom) => setZs((p) => ({ k: ck, z: f(p.k === ck ? p.z : "fit") }));
  useEffect(() => setZs({ k: ck, z: "fit" }), [ck]); // and coming back to one starts at Fit again
  const [ns, setNs] = useState<{ k: string; w: number; h: number } | null>(null);
  const nat = ns?.k === ck ? ns : null;
  const [cz, setCz] = useState<Zoom>("fit"); // the comparison's one zoom
  const [mix, setMix] = useState(50); // the slider's place, the onion skin's opacity (%)

  const stage = useRef<HTMLDivElement>(null);
  const full = useFull(cur, scope);

  // The neighbours, loaded ahead (not the web's: that is the <img>'s to ask).
  useEffect(() => {
    let live = true;
    const held: Loaded[] = [];
    for (const j of neighbours(i, n)) {
      const e = list[j];
      if (e.img.kind === "url") continue;
      acquire(e.img, e.host, "full").then(
        (l) => (live ? held.push(l) : l.release()),
        () => {},
      );
    }
    return () => {
      live = false;
      later(() => held.forEach((l) => l.release()));
    };
  }, [i, list]);

  const go = (how: Nav) => setAt((j) => navigate(clampIndex(j, n), n, how));
  const jump = (j: number) => {
    if (mode.kind === "pick") {
      setMode((m) => pick(m, i, j, n));
      setCz("fit");
      setMix(50);
    } else setAt(j);
  };
  const toggleAll = () => {
    if (!session) return;
    if (all) {
      setAt(rescope(all, i, set, start));
      setAll(null);
    } else {
      const s = session();
      if (s.length === 0) return;
      setAt(rescope(set, i, s, 0));
      setAll(s);
    }
  };

  const fitScale = () => {
    const s = stage.current;
    if (!s || !nat) return 1;
    return Math.min(1, s.clientWidth / nat.w, s.clientHeight / nat.h);
  };
  const comparing = mode.kind === "compare";
  const zoomBy = (dir: 1 | -1) => (comparing ? setCz((z) => stepZoom(z, dir, 1)) : setZoom((z) => stepZoom(z, dir, fitScale())));

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      let used = true;
      if (e.key === "Escape") {
        const b = back(mode);
        if (b) setMode(b);
        else close.current();
      } else if (e.key === "+" || e.key === "=") zoomBy(1);
      else if (e.key === "-" || e.key === "_") zoomBy(-1);
      else if (e.key === "0") (comparing ? setCz : setZoom)(() => "fit");
      else if (e.key === "1") (comparing ? setCz : setZoom)(() => 1);
      else if (comparing) used = false;
      else if (e.key === "ArrowLeft") go("prev");
      else if (e.key === "ArrowRight") go("next");
      else if (e.key === "Home") go("first");
      else if (e.key === "End") go("last");
      else used = false;
      if (used) {
        e.preventDefault();
        e.stopPropagation();
      }
    };
    addEventListener("keydown", onKey, true);
    return () => removeEventListener("keydown", onKey, true);
  });

  const fit = zoom === "fit";
  const pan = useDragPan(stage, !fit);
  const swipe = useRef<{ x: number; y: number; id: number } | null>(null);
  if (!cur) return null;
  const name = refName(cur.img);
  const size = knownSize(cur.img, cur.host);
  const w = nat?.w ?? size.w;
  const h = nat?.h ?? size.h;
  const scale = fit ? null : zoom;
  const caption = sizeText(w, h, size.bytes);
  const b = comparing ? list[clampIndex(mode.b, n)] : null;
  const a = comparing ? list[clampIndex(mode.a, n)] : null;

  return createPortal(
    <div className={"imgViewer" + (mode.kind === "pick" ? " picking" : "")} role="dialog" aria-modal="true" aria-label={"Image: " + name}>
      {comparing && a && b ? (
        <Compare
          a={a}
          b={b}
          view={mode.view}
          setView={(v) => setMode({ ...mode, view: v })}
          zoom={cz}
          setZoom={setCz}
          zoomBy={zoomBy}
          mix={mix}
          setMix={setMix}
          scope={scope}
          onBack={() => setMode({ kind: "view" })}
        />
      ) : (
        <>
          <div className="ivBar">
            <span className="ivName" title={titleOf(cur.img)}>
              {name}
            </span>
            {caption && <span className="ivSize mono">{caption}</span>}
            <span className="grow" />
            <button type="button" onClick={() => zoomBy(-1)} aria-label="Zoom out" title="Zoom out (−)">
              −
            </button>
            <button type="button" className="ivZoom mono" onClick={() => setZoom(() => (fit ? 1 : "fit"))} title={fit ? "Its own size (1)" : "Fit the window (0)"}>
              {fit ? "Fit" : Math.round((zoom as number) * 100) + "%"}
            </button>
            <button type="button" onClick={() => zoomBy(1)} aria-label="Zoom in" title="Zoom in (+)">
              +
            </button>
            {full.got && (
              <a className="ivDl" href={full.got.url} download={name} target={cur.img.kind === "url" ? "_blank" : undefined} rel="noopener noreferrer" title="Download">
                Download
              </a>
            )}
            <button type="button" className="ivClose" onClick={() => close.current()} aria-label="Close" title="Close (Esc)">
              ×
            </button>
          </div>
          <div className="ivMain">
            <div
              ref={stage}
              className={"ivStage" + (fit ? " fit" : "")}
              onClick={(e) => {
                if (e.target === e.currentTarget && !pan.moved() && !swipe.current) close.current();
              }}
              onWheel={(e) => {
                if (!e.ctrlKey && !e.metaKey) return;
                e.preventDefault();
                zoomBy(e.deltaY < 0 ? 1 : -1);
              }}
              {...pan.handlers}
              onPointerDown={(e) => {
                if (e.pointerType === "touch" && fit) swipe.current = { x: e.clientX, y: e.clientY, id: e.pointerId };
                else pan.handlers.onPointerDown(e);
              }}
              onPointerUp={(e) => {
                const s = swipe.current;
                if (s && s.id === e.pointerId) {
                  const dx = e.clientX - s.x;
                  const dy = e.clientY - s.y;
                  if (Math.abs(dx) > SWIPE && Math.abs(dx) > 1.5 * Math.abs(dy)) go(dx < 0 ? "next" : "prev");
                  else swipe.current = null;
                  setTimeout(() => (swipe.current = null));
                  return;
                }
                pan.handlers.onPointerUp();
              }}
              onPointerCancel={() => (swipe.current = null)}
            >
              {full.gated && cur.img.kind === "url" ? (
                <div className="ivErr">
                  <RemoteGate url={cur.img.url} name={cur.img.name} scope={scope} />
                </div>
              ) : full.err ? (
                <div className="ivErr">
                  {name}: {full.err}
                </div>
              ) : full.got ? (
                <img
                  key={ck}
                  src={full.got.url}
                  alt={name}
                  draggable={false}
                  referrerPolicy="no-referrer"
                  onLoad={(e) => setNs({ k: ck, w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })}
                  style={scale && w && h ? { width: w * scale, height: h * scale, maxWidth: "none", maxHeight: "none" } : undefined}
                />
              ) : (
                <div className="ivErr">Loading…</div>
              )}
            </div>
            {n > 1 && (
              <>
                <button type="button" className="ivNav prev" onClick={() => go("prev")} disabled={i === 0} aria-label="Previous image" title="Previous (←)">
                  ‹
                </button>
                <button type="button" className="ivNav next" onClick={() => go("next")} disabled={i === n - 1} aria-label="Next image" title="Next (→)">
                  ›
                </button>
              </>
            )}
          </div>
          {(n > 1 || session) && (
            <div className="ivSet">
              <div className="ivSetBar">
                <span className="ivCount mono" aria-live="polite">
                  {i + 1} of {n}
                </span>
                {mode.kind === "pick" ? (
                  <>
                    <span className="ivPickHint">Pick the image to compare with this one</span>
                    <span className="grow" />
                    <button type="button" onClick={() => setMode({ kind: "view" })}>
                      Cancel
                    </button>
                  </>
                ) : (
                  <>
                    <span className="grow" />
                    {session && (
                      <button type="button" className={"ivAll" + (all ? " on" : "")} aria-pressed={!!all} onClick={toggleAll} title="Page through every image in this session, in order">
                        All images in this session
                      </button>
                    )}
                    {n > 1 && (
                      <button type="button" className="ivCmp" onClick={() => setMode({ kind: "pick" })} title="Pick a second image from the strip below">
                        Compare with…
                      </button>
                    )}
                  </>
                )}
              </div>
              {n > 1 && <Film list={list} cur={i} scope={scope} onPick={jump} picking={mode.kind === "pick"} />}
            </div>
          )}
        </>
      )}
    </div>,
    document.body,
  );
}

/** The set along the bottom: a click goes there (or picks the second of a comparison). */
function Film({ list, cur, scope, onPick, picking }: { list: SetEntry[]; cur: number; scope: string; onPick: (j: number) => void; picking: boolean }) {
  const strip = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const s = strip.current;
    const c = s?.children[cur] as HTMLElement | undefined;
    if (!s || !c) return;
    // Keep the current cell in view, with the strip's padding beside it; the strip only (not the page).
    const pad = parseFloat(getComputedStyle(s).paddingLeft) || 0;
    const cr = c.getBoundingClientRect();
    const sr = s.getBoundingClientRect();
    if (cr.left < sr.left + pad) s.scrollLeft += cr.left - sr.left - pad;
    else if (cr.right > sr.right - pad) s.scrollLeft += cr.right - sr.right + pad;
  }, [cur, list]);
  return (
    <div ref={strip} className="ivFilm" role="listbox" aria-label="Images">
      {list.map((e, j) => (
        <FilmCell key={entryKey(e) + "\0" + j} e={e} on={j === cur} root={() => strip.current} scope={scope} onClick={() => onPick(j)} picking={picking} n={j + 1} />
      ))}
    </div>
  );
}

function FilmCell({ e, on, root, scope, onClick, picking, n }: { e: SetEntry; on: boolean; root: () => Element | null; scope: string; onClick: () => void; picking: boolean; n: number }) {
  const [box, near] = useNear<HTMLButtonElement>(root, "0px 300px");
  const ok = allowedIn(e, scope);
  const [got, setGot] = useState<Loaded | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    if (!near || !ok) return;
    let live = true;
    let held: Loaded | null = null;
    acquire(e.img, e.host, "thumb").then(
      (l) => {
        if (live) setGot((held = l));
        else l.release();
      },
      (x) => live && setErr(String(x?.message ?? x)),
    );
    return () => {
      live = false;
      setGot(null);
      const h = held;
      if (h) later(() => h.release());
    };
  }, [near, ok, e]);
  const name = refName(e.img);
  return (
    <button
      ref={box}
      type="button"
      role="option"
      aria-selected={on}
      className={"ivCell" + (on ? " on" : "") + (picking && !on ? " pickable" : "")}
      onClick={onClick}
      title={`${n}: ${name}` + (err ? ` (${err})` : !ok ? " (from the web, not loaded)" : "")}
    >
      {got && !err ? <img src={got.url} alt={name} referrerPolicy="no-referrer" draggable={false} /> : <span className="ivCellNote">{!ok ? "web" : err ? "?" : "…"}</span>}
    </button>
  );
}

/** Two images: side by side with one zoom and pan, or one over the other. */
function Compare(p: {
  a: SetEntry;
  b: SetEntry;
  view: CompareView;
  setView: (v: CompareView) => void;
  zoom: Zoom;
  setZoom: (f: (z: Zoom) => Zoom) => void;
  zoomBy: (dir: 1 | -1) => void;
  mix: number;
  setMix: (n: number) => void;
  scope: string;
  onBack: () => void;
}) {
  const fa = useFull(p.a, p.scope);
  const fb = useFull(p.b, p.scope);
  const fit = p.zoom === "fit";
  const views: [CompareView, string][] = [
    ["side", "Side by side"],
    ["slider", "Slider"],
    ["onion", "Onion skin"],
  ];
  return (
    <>
      <div className="ivBar cmpBar">
        <button type="button" className="cmpBack" onClick={p.onBack} title="Back to the one image (Esc)">
          ← Back
        </button>
        <span className="ivName cmpNames" title={titleOf(p.a.img) + "\n" + titleOf(p.b.img)}>
          {refName(p.a.img)} <span className="muted">vs</span> {refName(p.b.img)}
        </span>
        <span className="grow" />
        <span className="cmpViews" role="group" aria-label="How to compare">
          {views.map(([v, label]) => (
            <button key={v} type="button" className={p.view === v ? "on" : ""} aria-pressed={p.view === v} onClick={() => p.setView(v)}>
              {label}
            </button>
          ))}
        </span>
        {p.view === "side" && (
          <>
            <button type="button" onClick={() => p.zoomBy(-1)} aria-label="Zoom out" title="Zoom out (−)">
              −
            </button>
            <button type="button" className="ivZoom mono" onClick={() => p.setZoom(() => (fit ? 1 : "fit"))} title={fit ? "Their own size (1)" : "Fit (0)"}>
              {fit ? "Fit" : Math.round((p.zoom as number) * 100) + "%"}
            </button>
            <button type="button" onClick={() => p.zoomBy(1)} aria-label="Zoom in" title="Zoom in (+)">
              +
            </button>
          </>
        )}
      </div>
      {p.view === "side" ? <Side {...p} fa={fa} fb={fb} /> : <Over {...p} fa={fa} fb={fb} />}
    </>
  );
}

type Full = ReturnType<typeof useFull>;

function Shown({ e, f, scope, style, className, onLoad }: { e: SetEntry; f: Full; scope: string; style?: React.CSSProperties; className?: string; onLoad?: (w: number, h: number) => void }) {
  const name = refName(e.img);
  if (f.gated && e.img.kind === "url")
    return (
      <div className="ivErr">
        <RemoteGate url={e.img.url} name={e.img.name} scope={scope} />
      </div>
    );
  if (f.err)
    return (
      <div className="ivErr">
        {name}: {f.err}
      </div>
    );
  if (!f.got) return <div className="ivErr">Loading…</div>;
  return (
    <img
      className={className}
      src={f.got.url}
      alt={name}
      draggable={false}
      referrerPolicy="no-referrer"
      style={style}
      onLoad={(x) => onLoad?.(x.currentTarget.naturalWidth, x.currentTarget.naturalHeight)}
    />
  );
}

function Side(p: { a: SetEntry; b: SetEntry; fa: Full; fb: Full; zoom: Zoom; zoomBy: (d: 1 | -1) => void; scope: string }) {
  const panes = [useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null)];
  const [nat, setNat] = useState<({ w: number; h: number } | null)[]>([null, null]);
  const fit = p.zoom === "fit";
  const pans = [useDragPan(panes[0], !fit), useDragPan(panes[1], !fit)];
  // One pan: the other pane follows, at the same place in its own range.
  const sync = (from: number) => {
    const s = panes[from].current;
    const o = panes[1 - from].current;
    if (!s || !o) return;
    const rx = s.scrollWidth > s.clientWidth ? s.scrollLeft / (s.scrollWidth - s.clientWidth) : 0;
    const ry = s.scrollHeight > s.clientHeight ? s.scrollTop / (s.scrollHeight - s.clientHeight) : 0;
    const x = Math.round(rx * (o.scrollWidth - o.clientWidth));
    const y = Math.round(ry * (o.scrollHeight - o.clientHeight));
    if (Math.abs(o.scrollLeft - x) > 1) o.scrollLeft = x;
    if (Math.abs(o.scrollTop - y) > 1) o.scrollTop = y;
  };
  return (
    <div className="cmpSide">
      {[p.a, p.b].map((e, j) => {
        const f = j === 0 ? p.fa : p.fb;
        const n = nat[j];
        const style = !fit && n ? { width: n.w * (p.zoom as number), height: n.h * (p.zoom as number), maxWidth: "none", maxHeight: "none" } : undefined;
        return (
          <div key={j} className="cmpCol">
            <span className="cmpTag">{j === 0 ? "A" : "B"}</span>
            <div
              ref={panes[j]}
              className={"ivStage cmpPane" + (fit ? " fit" : "")}
              onScroll={() => sync(j)}
              onWheel={(ev) => {
                if (!ev.ctrlKey && !ev.metaKey) return;
                ev.preventDefault();
                p.zoomBy(ev.deltaY < 0 ? 1 : -1);
              }}
              {...pans[j].handlers}
            >
              <Shown e={e} f={f} scope={p.scope} style={style} onLoad={(w, h) => setNat((x) => (j === 0 ? [{ w, h }, x[1]] : [x[0], { w, h }]))} />
            </div>
          </div>
        );
      })}
    </div>
  );
}

function Over(p: { a: SetEntry; b: SetEntry; fa: Full; fb: Full; view: CompareView; mix: number; setMix: (n: number) => void; scope: string }) {
  const box = useRef<HTMLDivElement>(null);
  const dragging = useRef(false);
  const slider = p.view === "slider";
  const place = (x: number) => {
    const r = box.current?.getBoundingClientRect();
    if (r && r.width) p.setMix(Math.max(0, Math.min(100, Math.round(((x - r.left) / r.width) * 100))));
  };
  const both = p.fa.got && p.fb.got;
  return (
    <>
      <div
        ref={box}
        className={"cmpOver" + (slider ? " slider" : "")}
        onPointerDown={(e) => {
          if (!slider) return;
          dragging.current = true;
          (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
          place(e.clientX);
        }}
        onPointerMove={(e) => dragging.current && place(e.clientX)}
        onPointerUp={() => (dragging.current = false)}
        onPointerCancel={() => (dragging.current = false)}
      >
        {both ? (
          <>
            <Shown e={p.a} f={p.fa} scope={p.scope} className="cmpA" />
            <Shown e={p.b} f={p.fb} scope={p.scope} className="cmpB" style={slider ? { clipPath: `inset(0 0 0 ${p.mix}%)` } : { opacity: p.mix / 100 }} />
            {slider && <span className="cmpLine" style={{ left: p.mix + "%" }} />}
            <span className="cmpTag">A</span>
            <span className="cmpTag right">B</span>
          </>
        ) : (
          <Shown e={p.fa.got ? p.b : p.a} f={p.fa.got ? p.fb : p.fa} scope={p.scope} />
        )}
      </div>
      <label className="cmpMix">
        <span>A</span>
        <input type="range" min={0} max={100} value={p.mix} onChange={(e) => p.setMix(Number(e.target.value))} aria-label={slider ? "Where B begins" : "B's opacity"} />
        <span>B</span>
      </label>
    </>
  );
}
