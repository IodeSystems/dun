// The sandboxed frame the desk shows a page in: a preview (PreviewTile.tsx)
// and a proposed HTML text (artifact/TextShown.tsx). Its sandbox has no
// allow-same-origin, so the page is an opaque origin: it cannot read the
// desk's storage or cookies, and its requests carry none.

import { useEffect, useRef, useState, type CSSProperties } from "react";

/** What the frame may do: scripts, forms, popups; never the desk's origin, never the top window. */
export const SANDBOX = "allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads";

/**
 * A proposed page's policy: no network. Its own inline scripts and styles
 * run; images, fonts and media load from data: and blob: only; a form
 * posts nowhere; no <base>. It does not stop the page navigating its own
 * frame or a link the person clicks opening a window (the sandbox's
 * allow-popups).
 */
export const PAGE_CSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; form-action 'none'; base-uri 'none'";

// Sent by the page to its parent: its height (the root element's box, not
// scrollHeight, which is at least the frame's), so the frame fits it.
const MEASURE = `<script>(function(){function s(){parent.postMessage({dunPageHeight:document.documentElement.getBoundingClientRect().height},"*")}addEventListener("load",s);if(window.ResizeObserver)new ResizeObserver(s).observe(document.documentElement)})()</script>`;

/** A proposed page as srcdoc: the policy first (after a doctype), the page, then the height script. */
export function pageDoc(html: string): string {
  const meta = `<meta http-equiv="Content-Security-Policy" content="${PAGE_CSP}">`;
  const dt = /^\s*<!doctype[^>]*>/i.exec(html);
  const head = dt ? dt[0] : "";
  return head + meta + html.slice(head.length) + MEASURE;
}

/** A frame showing a page, by url or as srcdoc, in the sandbox. */
export function SandboxFrame({ title, url, doc, className = "pvFrame" }: { title: string; url?: string; doc?: string; className?: string }) {
  return url !== undefined ? (
    <iframe className={className} title={title} src={url} sandbox={SANDBOX} referrerPolicy="no-referrer" />
  ) : (
    <iframe className={className} title={title} srcDoc={doc} sandbox={SANDBOX} referrerPolicy="no-referrer" />
  );
}

/** The heights the person dragged frames to, by title and page: kept until the desk reloads. */
const dragged = new Map<string, number>();

/** The lowest a drag takes a frame: 8rem. */
function lowest(): number {
  return 8 * (parseFloat(getComputedStyle(document.documentElement).fontSize) || 16);
}

/**
 * A proposed HTML text, drawn (preview.css .pgFrame). Inline in a message
 * the frame starts at the page's measured height, up to 70vh, then the
 * page scrolls inside it. Its bottom edge drags it taller or shorter (the
 * grip; arrows step it), no higher cap, down to 8rem; the dragged height
 * wins over every later measurement, for this page until the desk reloads.
 * On a phone the frame is 60dvh; on a touch screen the grip is hidden
 * (preview.css): a drag there fights the chat's scroll. In a window whose content is the page (artifact.css
 * fillPage) the frame fills the free height.
 */
export function PageFrame({ title, html }: { title: string; html: string }) {
  const box = useRef<HTMLDivElement>(null);
  const key = title + "\0" + html;
  const [h, setH] = useState(0);
  const [drag, setDrag] = useState<number | undefined>(() => dragged.get(key));
  const [dragging, setDragging] = useState(false);
  const from = useRef({ y: 0, h: 0 });
  useEffect(() => {
    const on = (e: MessageEvent) => {
      const f = box.current?.querySelector("iframe");
      if (!f || e.source !== f.contentWindow) return;
      const v = (e.data as { dunPageHeight?: unknown } | null)?.dunPageHeight;
      if (typeof v === "number" && Number.isFinite(v) && v > 0) setH(Math.ceil(v));
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, []);
  const frameH = () => box.current?.querySelector("iframe")?.getBoundingClientRect().height ?? 0;
  const put = (v: number) => {
    const n = Math.round(Math.max(lowest(), v));
    dragged.set(key, n);
    setDrag(n);
  };
  const style: Record<string, string> = {};
  if (h > 0) style["--pg-h"] = h + "px";
  if (drag !== undefined) style["--pg-drag"] = drag + "px";
  return (
    <div ref={box} className={"pgBox" + (drag !== undefined ? " dragged" : "") + (dragging ? " dragging" : "")} style={style as CSSProperties}>
      <SandboxFrame className="pgFrame" title={title} doc={pageDoc(html)} />
      <div
        className="pgGrip"
        role="separator"
        aria-orientation="horizontal"
        aria-label={"Drag to resize " + title}
        tabIndex={0}
        onPointerDown={(e) => {
          e.preventDefault();
          e.currentTarget.setPointerCapture?.(e.pointerId);
          from.current = { y: e.clientY, h: frameH() };
          setDragging(true);
        }}
        onPointerMove={(e) => dragging && put(from.current.h + e.clientY - from.current.y)}
        onPointerUp={() => setDragging(false)}
        onPointerCancel={() => setDragging(false)}
        onKeyDown={(e) => {
          if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
          e.preventDefault();
          put((drag ?? frameH()) + (e.key === "ArrowDown" ? 32 : -32));
        }}
      />
    </div>
  );
}
