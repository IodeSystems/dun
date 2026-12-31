// Scan its code (docs/relay.md "Either side shows the code", reverse step
// 3): an in-page camera scan for the QR a new device shows. The browser's
// BarcodeDetector where it has one, else jsQR (docs/dependencies.md),
// loaded only when a scan starts. Nothing leaves the page: frames are read
// here and dropped.

/** A frame's pixels, RGBA, as a canvas gives them. */
export interface Pixels {
  data: Uint8ClampedArray;
  width: number;
  height: number;
}

/** The text of the QR in px, or null (jsQR). */
export async function decodePixels(px: Pixels): Promise<string | null> {
  const { default: jsQR } = await import("jsqr");
  return jsQR(px.data, px.width, px.height, { inversionAttempts: "dontInvert" })?.data ?? null;
}

type Detector = { detect(src: CanvasImageSource): Promise<{ rawValue: string }[]> };

function nativeDetector(): Detector | null {
  const BD = (globalThis as any).BarcodeDetector;
  if (!BD) return null;
  try {
    return new BD({ formats: ["qr_code"] }) as Detector;
  } catch {
    return null;
  }
}

/**
 * Starts the camera into video and reads each frame until onText takes a
 * code (returns true). The stop it resolves with turns the camera off.
 * Throws when there is no camera or the person refused it.
 */
export async function startScan(video: HTMLVideoElement, onText: (text: string) => boolean): Promise<() => void> {
  const stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: "environment" }, audio: false });
  video.srcObject = stream;
  video.muted = true;
  video.setAttribute("playsinline", "");
  await video.play().catch(() => {});
  let on = true;
  const stop = () => {
    on = false;
    for (const t of stream.getTracks()) t.stop();
    video.srcObject = null;
  };
  const native = nativeDetector();
  const canvas = document.createElement("canvas");
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  const read = async (): Promise<string | null> => {
    if (!video.videoWidth) return null;
    if (native) {
      // BarcodeDetector found nothing in this frame: the next one, not jsQR on top of it.
      const r = await native.detect(video).catch(() => []);
      return r.length ? r[0].rawValue : null;
    }
    if (!ctx) return null;
    canvas.width = video.videoWidth;
    canvas.height = video.videoHeight;
    ctx.drawImage(video, 0, 0);
    return decodePixels(ctx.getImageData(0, 0, canvas.width, canvas.height));
  };
  void (async () => {
    while (on) {
      const t = await read().catch(() => null);
      if (!on) return;
      if (t && onText(t)) return stop();
      // The next frame (requestVideoFrameCallback where there is one): a scan reads frames as they come.
      await new Promise<void>((r) => ((video as any).requestVideoFrameCallback ? (video as any).requestVideoFrameCallback(() => r()) : requestAnimationFrame(() => r())));
    }
  })();
  return stop;
}

/** Why the camera did not start, in plain words. */
export function cameraWords(e: unknown): string {
  const n = (e as { name?: string })?.name;
  if (n === "NotAllowedError") return "The camera is not allowed for this page. Allow it in the browser's site settings, then Scan again.";
  if (n === "NotFoundError" || !navigator.mediaDevices) return "This device has no camera this page can use.";
  return `The camera did not start: ${e instanceof Error ? e.message : String(e)}`;
}
