// An image's bytes as an object URL, loaded when a thumbnail comes into
// view (Thumb.tsx). Two caches, each bounded: the images whole (for the
// viewer, and a thumbnail that needs no shrinking) and thumbnails, an
// image over THUMB_EDGE drawn smaller. An entry no one holds is let go,
// oldest first, once its cache is over budget, and its URL revoked: a long
// session does not keep hundreds of images decoded or in memory.

import { fsPath } from "../editor/open";
import { gwFetch } from "../net";
import * as store from "../store";
import { refKey, type ImageRef } from "./ref";

/** The largest image shown; the gateway's cap too (internal/acpgw/images.go). */
export const MAX_BYTES = 20 << 20;
const FULL_BUDGET = 96 << 20;
const THUMB_BUDGET = 24 << 20;
const THUMB_EDGE = 720; // a thumbnail's longer side, in pixels (twice its shown size)

export class ImageError extends Error {
  // quiet: the image is likely not there at all (a path that only looked
  // like one), so a thumbnail of a detected path says nothing.
  constructor(
    message: string,
    readonly quiet = false,
  ) {
    super(message);
  }
}

interface Entry {
  blob: Blob;
  url: string;
  bytes: number;
  refs: number;
  used: number;
  w?: number;
  h?: number;
}

class Cache {
  map = new Map<string, Entry>();
  total = 0;
  constructor(public budget: number) {}
  put(k: string, blob: Blob, w?: number, h?: number): Entry {
    const e: Entry = { blob, url: URL.createObjectURL(blob), bytes: blob.size, refs: 0, used: 0, w, h };
    this.map.set(k, e);
    this.total += e.bytes;
    return e;
  }
  hold(k: string): Entry | undefined {
    const e = this.map.get(k);
    if (e) {
      e.refs++;
      e.used = ++clock;
    }
    return e;
  }
  release(k: string, e: Entry) {
    e.refs = Math.max(0, e.refs - 1);
    if (this.map.get(k) === e) this.evict();
  }
  evict() {
    if (this.total <= this.budget) return;
    const idle = [...this.map].filter(([, e]) => e.refs === 0).sort((a, b) => a[1].used - b[1].used);
    for (const [k, e] of idle) {
      if (this.total <= this.budget) break;
      this.map.delete(k);
      this.total -= e.bytes;
      URL.revokeObjectURL(e.url);
    }
  }
  clear() {
    for (const e of this.map.values()) URL.revokeObjectURL(e.url);
    this.map.clear();
    this.total = 0;
  }
}

let clock = 0;
const full = new Cache(FULL_BUDGET);
const thumbs = new Cache(THUMB_BUDGET);
const pending = new Map<string, Promise<void>>();

export interface Loaded {
  url: string;
  w?: number; // the image's own size, when known
  h?: number;
  bytes: number;
  release: () => void;
}

const mb = (n: number) => (n / (1 << 20)).toFixed(1) + " MB";

function decode(r: Extract<ImageRef, { kind: "data" }>): Blob {
  if ((r.data.length * 3) / 4 > MAX_BYTES + 3) throw new ImageError(`too large (${mb((r.data.length * 3) / 4)})`);
  let bin: string;
  try {
    bin = atob(r.data);
  } catch {
    throw new ImageError("not readable (bad base64)");
  }
  const b = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) b[i] = bin.charCodeAt(i);
  return new Blob([b], { type: r.mime });
}

/** The image route on host: /h/<host>/fs/image?path=… (editor/open.ts fsPath). */
export const imageURL = (host: string, path: string) => fsPath(host, "image?path=" + encodeURIComponent(path));

async function fetchPath(host: string, path: string): Promise<Blob> {
  let r: Response;
  try {
    r = await gwFetch(imageURL(host, path), { credentials: "same-origin" }); // through the relay when hostless (net.ts)
  } catch {
    throw new ImageError("the host could not be reached");
  }
  if (!r.ok) {
    const why = (await r.text().catch(() => "")).trim();
    switch (r.status) {
      case 401:
        store.set({ authed: false });
        throw new ImageError("signed out");
      case 403:
        throw new ImageError("not in the session's folders or dun's output");
      case 404:
        throw new ImageError("not found", true);
      case 413: {
        const n = Number(r.headers.get("X-Size"));
        throw new ImageError(n ? `too large (${mb(n)})` : "too large");
      }
      case 415:
        throw new ImageError("not an image", true);
      default:
        throw new ImageError(why || `the host answered ${r.status}`);
    }
  }
  const b = await r.blob();
  if (b.size > MAX_BYTES) throw new ImageError(`too large (${mb(b.size)})`);
  if (!b.type.startsWith("image/")) throw new ImageError("not an image", true);
  return b;
}

/** A smaller copy of an image over THUMB_EDGE, and its own size; no copy
 *  when it is small already, or a GIF (it would stop) or SVG (it scales). */
async function shrink(b: Blob): Promise<{ blob: Blob | null; w?: number; h?: number }> {
  if (typeof createImageBitmap !== "function" || typeof document === "undefined" || /gif|svg/.test(b.type)) return { blob: null };
  let bm: ImageBitmap;
  try {
    bm = await createImageBitmap(b);
  } catch {
    return { blob: null };
  }
  const { width: w, height: h } = bm;
  try {
    const s = THUMB_EDGE / Math.max(w, h);
    if (s >= 1) return { blob: null, w, h };
    const c = document.createElement("canvas");
    c.width = Math.max(1, Math.round(w * s));
    c.height = Math.max(1, Math.round(h * s));
    const g = c.getContext("2d");
    if (!g) return { blob: null, w, h };
    g.imageSmoothingQuality = "high";
    g.drawImage(bm, 0, 0, c.width, c.height);
    const out = await new Promise<Blob | null>((res) => c.toBlob(res, "image/webp", 0.86));
    return { blob: out, w, h };
  } finally {
    bm.close();
  }
}

function hand(c: Cache, k: string): Loaded {
  const e = c.hold(k)!;
  let done = false;
  return {
    url: e.url,
    w: e.w,
    h: e.h,
    bytes: e.bytes,
    release: () => {
      if (!done) {
        done = true;
        c.release(k, e);
      }
    },
  };
}

async function once(k: string, f: () => Promise<void>) {
  let p = pending.get(k);
  if (!p) {
    p = f().finally(() => pending.delete(k));
    pending.set(k, p);
  }
  await p;
}

/**
 * The image ref names on host, whole (the viewer) or as a thumbnail, held
 * until release. A web image (kind url) is its URL: it is not fetched here
 * (that would need its site's leave), the <img> loads it as policy.ts allows.
 */
export async function acquire(ref: ImageRef, host: string, as: "thumb" | "full"): Promise<Loaded> {
  if (ref.kind === "url") return { url: ref.url, bytes: 0, release: () => {} };
  const k = refKey(ref, host);
  const whole = () => load(full, "f", k, async () => ({ blob: ref.kind === "data" ? decode(ref) : await fetchPath(host, ref.path) }));
  if (as === "full") return whole();
  if (thumbs.map.has(k)) return hand(thumbs, k);
  const f = await whole(); // held while its thumbnail is drawn
  try {
    return await load(thumbs, "t", k, async () => {
      const fe = full.map.get(k)!;
      const s = await shrink(fe.blob);
      if (s.w) {
        fe.w = s.w;
        fe.h = s.h;
      }
      return { blob: s.blob ?? fe.blob, w: s.w, h: s.h };
    });
  } finally {
    f.release();
  }
}

/** k from cache c, made once when it is not there, held. An entry is put
 *  unheld and others' releases may let it go before this caller resumes:
 *  then it is made again. */
async function load(c: Cache, tag: string, k: string, make: () => Promise<{ blob: Blob; w?: number; h?: number }>): Promise<Loaded> {
  for (let i = 0; i < 3; i++) {
    if (c.map.has(k)) {
      const l = hand(c, k);
      c.evict();
      return l;
    }
    await once(tag + k, async () => {
      if (c.map.has(k)) return;
      const r = await make();
      c.put(k, r.blob, r.w, r.h);
    });
  }
  throw new ImageError("let go before it was shown");
}

/** The size known of an image, for the viewer's caption. */
export function knownSize(ref: ImageRef, host: string): { w?: number; h?: number; bytes?: number } {
  if (ref.kind === "url") return {};
  const k = refKey(ref, host);
  const f = full.map.get(k);
  const t = thumbs.map.get(k);
  return { w: f?.w ?? t?.w, h: f?.h ?? t?.h, bytes: f?.bytes };
}

/** For tests: what is held, and a clean slate. */
export function stats() {
  return { full: full.map.size, fullBytes: full.total, thumbs: thumbs.map.size, thumbBytes: thumbs.total };
}
export function resetCaches() {
  full.clear();
  thumbs.clear();
}

/** For tests: the caches' budgets, in bytes. */
export function setBudgets(fullBytes = FULL_BUDGET, thumbBytes = THUMB_BUDGET) {
  full.budget = fullBytes;
  thumbs.budget = thumbBytes;
}
