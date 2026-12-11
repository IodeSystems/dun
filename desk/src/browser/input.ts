// The browser window's input, pure: where a point on the shown screencast
// is on the page, and what a key press is in CDP's terms. The gateway
// passes these to Input.dispatch* (internal/acpgw/browserhttp.go).

/** A screencast frame's metadata (CDP's Page.ScreencastFrameMetadata). */
export interface FrameMeta {
  deviceWidth: number;
  deviceHeight: number;
  offsetTop?: number;
  pageScaleFactor?: number;
}

export interface Box {
  left: number;
  top: number;
  width: number;
  height: number;
}

/**
 * The frame's place in box, shown as object-fit: contain does it: scaled
 * to fit, centred.
 */
export function fitted(box: Box, meta: FrameMeta): Box & { scale: number } {
  const scale = Math.min(box.width / meta.deviceWidth, box.height / meta.deviceHeight) || 1;
  const width = meta.deviceWidth * scale;
  const height = meta.deviceHeight * scale;
  return { left: box.left + (box.width - width) / 2, top: box.top + (box.height - height) / 2, width, height, scale };
}

/**
 * The page's point under client (x, y), or null off the page: in the CSS
 * pixels Input.dispatchMouseEvent takes, which are the page's own, so a
 * page a phone shows zoomed out (no viewport meta: 980px across a 390px
 * screen, pageScaleFactor 0.4) is unzoomed.
 */
export function toPage(x: number, y: number, box: Box, meta: FrameMeta | null): { x: number; y: number } | null {
  if (!meta || !meta.deviceWidth || !meta.deviceHeight) return null;
  const f = fitted(box, meta);
  const vx = (x - f.left) / f.scale;
  const vy = (y - f.top) / f.scale;
  if (vx < 0 || vy < 0 || vx > meta.deviceWidth || vy > meta.deviceHeight) return null;
  const zoom = meta.pageScaleFactor || 1;
  const px = vx / zoom;
  const py = (vy - (meta.offsetTop ?? 0)) / zoom;
  return { x: Math.round(px * 10) / 10, y: Math.round(py * 10) / 10 };
}

/** CDP's modifier bits: Alt 1, Ctrl 2, Meta 4, Shift 8. */
export function modifiers(e: { altKey: boolean; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }): number {
  return (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);
}

export const mouseButton = (b: number) => (["left", "middle", "right", "back", "forward"][b] ?? "none");

export interface KeyEventLike {
  key: string;
  code: string;
  keyCode: number;
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
  isComposing?: boolean;
}

/** What a keydown sends, or null when the IME's input event carries it instead. */
export function keyDown(e: KeyEventLike): { t: "key"; type: string; key: string; code: string; keyCode: number; text?: string; modifiers: number } | null {
  if (e.isComposing || e.key === "Process" || e.key === "Unidentified" || e.key === "Dead") return null;
  const mods = modifiers(e);
  const shortcut = e.ctrlKey || e.metaKey || e.altKey;
  if (e.key.length === 1 && !shortcut) return { t: "key", type: "keyDown", key: e.key, code: e.code, keyCode: e.keyCode, text: e.key, modifiers: mods };
  if (e.key === "Enter" && !shortcut) return { t: "key", type: "keyDown", key: e.key, code: e.code, keyCode: 13, text: "\r", modifiers: mods };
  return { t: "key", type: "rawKeyDown", key: e.key, code: e.code, keyCode: e.keyCode, modifiers: mods };
}

/**
 * Keys left to the desk's own field: pasting (its text arrives as input)
 * and copying from it. Everything else typed goes to the page.
 */
export function leaveToField(e: KeyEventLike): boolean {
  const k = e.key.toLowerCase();
  return (e.ctrlKey || e.metaKey) && !e.altKey && (k === "v" || k === "c" || k === "x");
}

/** A URL bar's text as the gateway will load it (it checks it again). */
export function typedURL(s: string): string {
  const t = s.trim();
  if (!t || /^[a-z][a-z0-9+.-]*:\/\//i.test(t) || /^(about|data|javascript|file|blob|mailto):/i.test(t)) return t; // the gateway refuses all but http(s) and about:blank
  return (/^(localhost|127\.|\[::1\]|0\.0\.0\.0)/i.test(t) ? "http://" : "https://") + t;
}
