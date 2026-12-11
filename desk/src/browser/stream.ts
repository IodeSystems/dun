// A browser window's picture, as the gateway sends it on the window's
// socket (internal/acpgw/browserhttp.go, serveViewer): binary messages, a
// type byte then its body:
//
//   1, u32 n, n bytes of metadata (JSON), a JPEG: a screencast frame;
//   2, u8 flags (1: a keyframe), f64 timestamp (µs), an encoded chunk:
//      video, after a {"t":"video", codec, width, height} text message.
//
// The desk says what it takes in its hello: binary frames, and the video
// codec families it can decode (WebCodecs' VideoDecoder). Pure but for
// probing the decoder, so vitest checks the parsing and the decoder's
// keyframe rules.

import type { FrameMeta } from "./input";

/**
 * The codec families the desk offers, best first, as measured
 * (docs/dun-acp.md): H.264 (decoded in hardware nearly everywhere) and VP8
 * at about a tenth of the screencast's bytes while scrolling; VP9, from
 * Chrome's software encoder, several times theirs.
 */
export const FAMILIES = ["avc1", "vp8", "vp09"] as const;

/** A codec string per family to probe the decoder with. */
const PROBE: Record<string, string> = { avc1: "avc1.42E01F", vp09: "vp09.00.40.08", vp8: "vp8" };

type DecoderCtor = {
  isConfigSupported(c: { codec: string; codedWidth?: number; codedHeight?: number }): Promise<{ supported?: boolean }>;
};

/** The families this browser's VideoDecoder takes; none without WebCodecs. */
export async function decodable(dec: DecoderCtor | undefined = (globalThis as { VideoDecoder?: DecoderCtor }).VideoDecoder): Promise<string[]> {
  if (!dec) return [];
  const out: string[] = [];
  for (const f of FAMILIES) {
    try {
      if ((await dec.isConfigSupported({ codec: PROBE[f], codedWidth: 1280, codedHeight: 800 })).supported) out.push(f);
    } catch {
      /* not this one */
    }
  }
  return out;
}

let probed: Promise<string[]> | null = null;
/** decodable(), probed once per page. */
export function videoFamilies(): Promise<string[]> {
  probed ??= decodable();
  return probed;
}

export type Frame =
  | { kind: "jpeg"; meta: FrameMeta | null; jpeg: Uint8Array }
  | { kind: "chunk"; key: boolean; timestamp: number; data: Uint8Array };

/** A binary message from the window's socket; null for one this desk does not know. */
export function parseFrame(buf: ArrayBuffer): Frame | null {
  const b = new Uint8Array(buf);
  if (b.length < 1) return null;
  const dv = new DataView(buf);
  if (b[0] === 1) {
    if (b.length < 5) return null;
    const n = dv.getUint32(1);
    if (b.length < 5 + n) return null;
    let meta: FrameMeta | null = null;
    try {
      meta = JSON.parse(new TextDecoder().decode(b.subarray(5, 5 + n)));
    } catch {
      /* a frame without its metadata is still shown */
    }
    return { kind: "jpeg", meta, jpeg: b.subarray(5 + n) };
  }
  if (b[0] === 2) {
    if (b.length < 10) return null;
    return { kind: "chunk", key: (b[1] & 1) === 1, timestamp: dv.getFloat64(2), data: b.subarray(10) };
  }
  return null;
}

/** What VideoSink needs of a decoder (WebCodecs' VideoDecoder, or a test's). */
export interface Decoder {
  readonly state: string;
  configure(c: { codec: string; codedWidth: number; codedHeight: number; optimizeForLatency?: boolean }): void;
  decode(chunk: { type: "key" | "delta"; timestamp: number; data: Uint8Array }): void;
  reset(): void;
  close(): void;
  readonly decodeQueueSize?: number;
}

export interface SinkDeps {
  /** A decoder whose frames go to output and whose failures to error. */
  decoder(output: (frame: unknown) => void, error: (e: Error) => void): Decoder;
  /** Draws a decoded frame (and closes it). */
  draw(frame: unknown): void;
  /** Asks the gateway for a keyframe. */
  keyframe(): void;
  /** Gives up on video: the decoder fails again and again. */
  giveUp?(why: string): void;
}

/**
 * A window's video: the decoder configured from the gateway's {"t":"video"},
 * fed chunks from a keyframe on. After a configuration, a decoder error or
 * a chunk it could not take it waits for the next keyframe, asking the
 * gateway for one; delta chunks before it are dropped, as a decoder cannot
 * start from one.
 */
export class VideoSink {
  private dec: Decoder | null = null;
  private codec = "";
  private size: [number, number] = [0, 0];
  private waitKey = true;
  private errors = 0;
  private asked = -Infinity;
  decoded = 0;
  dropped = 0;

  constructor(private deps: SinkDeps, private now: () => number = () => performance.now()) {}

  configure(codec: string, width: number, height: number) {
    if (!this.dec || this.dec.state === "closed") {
      this.dec = this.deps.decoder(
        (f) => {
          this.decoded++;
          this.errors = 0;
          this.deps.draw(f);
        },
        (e) => this.failed(e),
      );
    } else if (this.dec.state === "configured") {
      this.dec.reset();
    }
    this.codec = codec;
    this.size = [width, height];
    this.dec.configure({ codec, codedWidth: width, codedHeight: height, optimizeForLatency: true });
    this.waitKey = true;
  }

  chunk(key: boolean, timestamp: number, data: Uint8Array) {
    const d = this.dec;
    if (!d || d.state !== "configured") {
      this.dropped++;
      return;
    }
    if (this.waitKey && !key) {
      this.dropped++;
      this.askKey();
      return;
    }
    this.waitKey = false; // (a failure, even one reported at once, sets it again)
    try {
      d.decode({ type: key ? "key" : "delta", timestamp, data });
    } catch (e) {
      this.failed(e as Error);
    }
  }

  private askKey() {
    const t = this.now();
    if (t - this.asked < 500) return;
    this.asked = t;
    this.deps.keyframe();
  }

  private failed(e: Error) {
    console.warn("video decoder:", e.message);
    this.errors++;
    this.waitKey = true;
    if (this.errors > 5) {
      this.deps.giveUp?.(`the video decoder keeps failing: ${e.message}`);
      this.close();
      return;
    }
    // A closed decoder (an error closes it) is made again, as configured.
    if (this.dec && this.dec.state === "closed") {
      this.dec = null;
      if (this.codec) this.configure(this.codec, this.size[0], this.size[1]);
    }
    this.askKey();
  }

  /** The codec the decoder was configured with, "" before. */
  get configured() {
    return this.codec;
  }

  close() {
    try {
      if (this.dec && this.dec.state !== "closed") this.dec.close();
    } catch {
      /* closed */
    }
    this.dec = null;
    this.codec = "";
  }
}

/** The metadata a video frame is mapped with: the page's size and zoom, from the window's state. */
export function videoMeta(info: { width: number; height: number; pageScale?: number } | null): FrameMeta | null {
  if (!info || !info.width || !info.height) return null;
  return { deviceWidth: info.width, deviceHeight: info.height, pageScaleFactor: info.pageScale || 1, offsetTop: 0 };
}
