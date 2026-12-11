// A thumbnail of an image in a session's log; a click shows it whole
// (Viewer.tsx). It loads when it comes near the screen and lets go of its
// image when it is far off it (load.ts keeps a bounded few), keeping its
// size so the log does not jump. An image from the web loads only as
// policy.ts allows: until then it is a placeholder that says from where.

import { createContext, useContext, useEffect, useRef, useState } from "react";
import { acquire, ImageError, type Loaded } from "./load";
import { allowDomain, allowSession, loadOnce, remoteAllowed, usePolicy } from "./policy";
import { domainOf, refName, type ImageRef } from "./ref";
import { Viewer } from "./Viewer";
import "./images.css";

/** The session whose log this is (its key): "always load in this session". */
export const ImageScope = createContext("");

const NEAR = "800px 0px"; // load this far ahead of the screen; let go beyond it

/** The nearest ancestor that scrolls vertically, or null (the viewport). */
function scroller(e: Element): Element | null {
  for (let p = e.parentElement; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if (o === "auto" || o === "scroll") return p;
  }
  return null;
}

function useNear<T extends Element>(): [React.RefObject<T | null>, boolean] {
  const el = useRef<T>(null);
  const [near, setNear] = useState(false);
  useEffect(() => {
    const e = el.current;
    if (!e) return;
    if (typeof IntersectionObserver === "undefined") {
      setNear(true);
      return;
    }
    // The margin counts on the root only: the log that scrolls, not the window.
    const io = new IntersectionObserver((es) => setNear(es[es.length - 1].isIntersecting), { root: scroller(e), rootMargin: NEAR });
    io.observe(e);
    return () => io.disconnect();
  }, []);
  return [el, near];
}

/** quiet: a path only found in a tool's text; when it is not an image there, nothing is shown. */
export function Thumb({ img, host, quiet = false }: { img: ImageRef; host: string; quiet?: boolean }) {
  const scope = useContext(ImageScope);
  usePolicy();
  if (img.kind === "url" && !remoteAllowed(img.url, scope)) return <RemoteGate url={img.url} name={img.name} scope={scope} />;
  return <Loaded img={img} host={host} quiet={quiet} />;
}

function Loaded({ img, host, quiet }: { img: ImageRef; host: string; quiet: boolean }) {
  const [box, near] = useNear<HTMLButtonElement>();
  const [open, setOpen] = useState(false);
  const [got, setGot] = useState<Loaded | null>(null);
  const [err, setErr] = useState<ImageError | null>(null);
  const [broken, setBroken] = useState(false);
  const size = useRef<{ w: number; h: number } | null>(null);
  const want = near || open;
  useEffect(() => {
    if (!want || err) return;
    let live = true;
    let held: Loaded | null = null;
    acquire(img, host, "thumb").then(
      (l) => {
        if (live) setGot((held = l));
        else l.release();
      },
      (e) => live && setErr(e instanceof ImageError ? e : new ImageError(String(e?.message ?? e))),
    );
    return () => {
      live = false;
      held?.release();
      setGot(null);
    };
  }, [want, img, host, err]);

  const name = refName(img);
  if (err || broken) {
    if (quiet && (broken || err?.quiet)) return null;
    return (
      <span className="imgNote" title={img.kind === "path" ? img.path : undefined}>
        🖼 {name}: {err ? err.message : "could not be shown"}
      </span>
    );
  }
  const keep = !got && size.current ? { width: size.current.w, height: size.current.h } : undefined;
  return (
    <>
      <button
        ref={box}
        type="button"
        className={"imgThumb" + (got ? "" : " waiting")}
        style={keep}
        title={(img.kind === "path" ? img.path : img.kind === "url" ? img.url : name) + " — click to view"}
        onClick={() => setOpen(true)}
      >
        {got ? (
          <img
            src={got.url}
            alt={name}
            referrerPolicy="no-referrer"
            decoding="async"
            onLoad={(e) => (size.current = { w: e.currentTarget.offsetWidth, h: e.currentTarget.offsetHeight })}
            onError={() => setBroken(true)}
          />
        ) : (
          <span className="imgWait">🖼 {name}</span>
        )}
      </button>
      {open && <Viewer img={img} host={host} onClose={() => setOpen(false)} />}
    </>
  );
}

/** After a link to a web image: its thumbnail where policy.ts allows, else
 *  a "preview" button that loads this one. */
export function LinkPreview({ url, host }: { url: string; host: string }) {
  const scope = useContext(ImageScope);
  usePolicy();
  if (remoteAllowed(url, scope)) return <Thumb img={{ kind: "url", url }} host={host} />;
  return (
    <button type="button" className="imgPeek" title={"Load the image from " + (domainOf(url) || "the web") + ": its site sees your address"} onClick={() => loadOnce(url)}>
      preview
    </button>
  );
}

/** A web image not loaded: where from, and the person's choices. */
export function RemoteGate({ url, name, scope }: { url: string; name?: string; scope: string }) {
  const d = domainOf(url);
  return (
    <span className="imgGate" title={url}>
      <span className="igText">
        🖼 {name ? <b>{name}</b> : "Image"} from <span className="mono">{d || "the web"}</span>
      </span>
      <span className="igActs">
        {d && (
          <button type="button" onClick={() => allowDomain(d)} title={"Load images from " + d + " without asking, in this browser"}>
            Always from {d}
          </button>
        )}
        {scope && (
          <button type="button" onClick={() => allowSession(scope)} title="Load every web image in this session without asking, in this browser">
            All in this session
          </button>
        )}
        <button type="button" className="primary" onClick={() => loadOnce(url)} title="Load this image: its site sees your address and that you read this">
          Load
        </button>
      </span>
    </span>
  );
}
