// Screenshots for a filed report (BugDialog): the browser asks which
// screen to share (getDisplayMedia), one frame is drawn to a canvas and
// sent as a JPEG's base64. The person picks what of it goes: the whole
// window, or a part — a drag on the overlay over the live page, mapped
// onto the shared frame and cropped. Declining the browser's picker, or
// a drag too small to be a part, sends nothing.

/** A rectangle in CSS pixels (overlay coordinates). */
export interface Rect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export type ShotMode = "part" | "window";

const MAX_W = 1600; // a whole window is downscaled to this width at most

/** The rectangle from a drag's two corners, in either direction. */
export function normalizeSelection(start: { x: number; y: number }, end: { x: number; y: number }): Rect {
  return {
    x: Math.min(start.x, end.x),
    y: Math.min(start.y, end.y),
    width: Math.abs(end.x - start.x),
    height: Math.abs(end.y - start.y),
  };
}

/** A viewport rect onto the shared frame's pixels, clamped to the frame; null when it covers nothing of it. */
export function frameRegion(
  rect: Rect,
  viewport: { width: number; height: number },
  frame: { width: number; height: number },
): { x: number; y: number; width: number; height: number } | null {
  if (!viewport.width || !viewport.height || !frame.width || !frame.height) return null;
  const sx = Math.max(0, Math.round((rect.x / viewport.width) * frame.width));
  const sy = Math.max(0, Math.round((rect.y / viewport.height) * frame.height));
  const ex = Math.min(frame.width, Math.round(((rect.x + rect.width) / viewport.width) * frame.width));
  const ey = Math.min(frame.height, Math.round(((rect.y + rect.height) / viewport.height) * frame.height));
  if (ex <= sx || ey <= sy) return null;
  return { x: sx, y: sy, width: ex - sx, height: ey - sy };
}

/**
 * One frame of the screen the person picks, as a JPEG's base64; null if
 * they decline. With a rect, only that part of the shared frame (in
 * viewport CSS pixels, against the viewport when the caller does not
 * give one); without one, the whole window.
 */
export async function captureScreenshot(region?: Rect | null, viewport?: { width: number; height: number }): Promise<string | null> {
  const md = navigator.mediaDevices as MediaDevices | undefined;
  if (!md?.getDisplayMedia) return null;
  let stream: MediaStream | null = null;
  try {
    stream = await md.getDisplayMedia({ video: true, audio: false, preferCurrentTab: true } as DisplayMediaStreamOptions);
    const v = document.createElement("video");
    v.srcObject = stream;
    v.muted = true;
    await v.play();
    const vw = v.videoWidth || 1280;
    const vh = v.videoHeight || 800;
    const src = region ? frameRegion(region, viewport ?? { width: window.innerWidth, height: window.innerHeight }, { width: vw, height: vh }) : null;
    if (region && !src) return null;
    const sx = src?.x ?? 0;
    const sy = src?.y ?? 0;
    const sw = src?.width ?? vw;
    const sh = src?.height ?? vh;
    const scale = Math.min(1, MAX_W / sw);
    const c = document.createElement("canvas");
    c.width = Math.max(1, Math.round(sw * scale));
    c.height = Math.max(1, Math.round(sh * scale));
    c.getContext("2d")!.drawImage(v, sx, sy, sw, sh, 0, 0, c.width, c.height);
    return c.toDataURL("image/jpeg", 0.75).replace(/^data:image\/jpeg;base64,/, "");
  } catch {
    return null;
  } finally {
    stream?.getTracks?.().forEach((t) => t.stop());
  }
}

/** The smallest drag (px) that counts as a part rather than a click; BugDialog's overlay enforces it. */
export const MIN_PICK = 4;
