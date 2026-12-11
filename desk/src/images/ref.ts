// Images in a session (docs/dun-acp.md, "Images"): where one comes from,
// as the desk keeps it. An ACP block's bytes (data), a file on the
// session's host (path, read through the gateway's /fs/image), or the web
// (url, loaded only as policy.ts allows). Pure, so it can be tested.

export type ImageRef =
  | { kind: "data"; mime: string; data: string; name?: string } // base64
  | { kind: "path"; path: string; name?: string }
  | { kind: "url"; url: string; name?: string };

/** Image types the desk shows. An SVG only ever as an <img>, from a blob. */
export const IMAGE_MIMES = new Set(["image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml", "image/avif", "image/bmp"]);

const EXT = "png|jpe?g|gif|webp|svg|avif|bmp";
export const IMAGE_EXT = new RegExp(`\\.(?:${EXT})$`, "i");

export const isImageMime = (m: unknown): m is string => typeof m === "string" && IMAGE_MIMES.has(m.toLowerCase());

const base = (p: string) => p.slice(p.replace(/[?#].*$/, "").replace(/\/+$/, "").lastIndexOf("/") + 1).replace(/[?#].*$/, "") || p;

/** What to call an image: its file's name, else "image". */
export function refName(r: ImageRef): string {
  if (r.name) return r.name;
  if (r.kind === "path") return base(r.path);
  if (r.kind === "url") {
    try {
      return decodeURIComponent(base(new URL(r.url).pathname)) || "image";
    } catch {
      return "image";
    }
  }
  return "image";
}

/** A uri as an image ref: file:// is a path, http(s) the web; else null. */
function fromURI(uri: unknown, name?: string): ImageRef | null {
  if (typeof uri !== "string" || !uri) return null;
  if (/^file:\/\//i.test(uri)) {
    let p = uri.slice("file://".length);
    try {
      p = decodeURIComponent(p);
    } catch {
      /* as written */
    }
    return p.startsWith("/") ? { kind: "path", path: p, name } : null;
  }
  if (/^https?:\/\//i.test(uri)) return { kind: "url", url: uri, name };
  return null;
}

/**
 * An ACP content block as an image, or null when it is not one: an image
 * block (its data, or its uri), a resource whose blob is an image, a
 * resource or resource_link that points at an image file or URL.
 */
export function blockImage(b: any): ImageRef | null {
  if (!b || typeof b !== "object") return null;
  const named = (n: unknown) => (typeof n === "string" && n ? n : undefined);
  switch (b.type) {
    case "image":
      if (typeof b.data === "string" && b.data && isImageMime(b.mimeType)) return { kind: "data", mime: b.mimeType.toLowerCase(), data: b.data };
      return fromURI(b.uri);
    case "resource": {
      const r = b.resource;
      if (!r || typeof r.uri !== "string" || r.uri.startsWith("attachment:///")) return null;
      const img = isImageMime(r.mimeType) || (r.mimeType === undefined && IMAGE_EXT.test(r.uri));
      if (!img) return null;
      const name = named(base(r.uri));
      if (typeof r.blob === "string" && r.blob && isImageMime(r.mimeType)) return { kind: "data", mime: r.mimeType.toLowerCase(), data: r.blob, name };
      if (typeof r.text === "string" && r.text) return null; // an SVG's text: shown as text
      return fromURI(r.uri, name);
    }
    case "resource_link": {
      const img = isImageMime(b.mimeType) || (!b.mimeType && typeof b.uri === "string" && IMAGE_EXT.test(b.uri.replace(/[?#].*$/, "")));
      return img ? fromURI(b.uri, named(b.name) ?? named(b.title)) : null;
    }
  }
  return null;
}

/** A data: URL of an image type as a ref; null for anything else. */
export function dataURLImage(u: string): ImageRef | null {
  const m = /^data:([\w.+/-]+);base64,([A-Za-z0-9+/=\s]+)$/i.exec(u.trim());
  if (!m || !isImageMime(m[1])) return null;
  return { kind: "data", mime: m[1].toLowerCase(), data: m[2].replace(/\s+/g, "") };
}

// Paths to images in a tool's output: dun's label for a file mcp.call wrote
// ("[image image/png 4.4MB → /path]", internal/mcpx/render), dun's
// readfile line ("/path.png: image/png, 3324×1528, 4.4MB → …"), and an
// absolute path alone on its line. A path inside other text (code naming
// "logo.png", a quoted string) is not one.
const LABEL = /\[\w+ image\/[\w.+-]+ [^\]\n→]*→ ([^\]\n]+)\]/g;
const READLINE = new RegExp(`^\\s*(/[^\\n]*?\\.(?:${EXT})): image/[\\w.+-]+,`, "i");
const ALONE = new RegExp(`^(?:file://)?(/[^\\s"'\`<>()\\[\\]{}|;,]*\\.(?:${EXT}))$`, "i");

/** At most this many paths are taken from one text. */
export const MAX_PATHS = 50;

/** The absolute image paths a tool's output names, in order, once each. */
export function imagePaths(text: string): string[] {
  const out: string[] = [];
  const add = (p: string) => {
    p = p.trim();
    if (p.startsWith("/") && !p.includes("\0") && IMAGE_EXT.test(p) && !out.includes(p) && out.length < MAX_PATHS) out.push(p);
  };
  for (const line of text.split("\n")) {
    if (out.length >= MAX_PATHS) break;
    let hit = false;
    for (const m of line.matchAll(LABEL)) {
      add(m[1]);
      hit = true;
    }
    if (hit) continue;
    const r = READLINE.exec(line);
    if (r) {
      add(r[1]);
      continue;
    }
    const a = ALONE.exec(line.trim());
    if (a) add(a[1]);
  }
  return out;
}

/** A key that names an image's bytes, for the cache (load.ts). */
const keys = new WeakMap<object, string>();
export function refKey(r: ImageRef, host: string): string {
  if (r.kind === "path") return "p\0" + host + "\0" + r.path;
  if (r.kind === "url") return "u\0" + r.url;
  let k = keys.get(r);
  if (!k) {
    // FNV-1a over the base64, sampled for a long one, with its length.
    let h = 0x811c9dc5;
    const step = Math.max(1, Math.floor(r.data.length / 65536));
    for (let i = 0; i < r.data.length; i += step) h = Math.imul(h ^ r.data.charCodeAt(i), 0x01000193);
    k = "d\0" + r.mime + "\0" + r.data.length + "\0" + (h >>> 0).toString(36) + "\0" + r.data.slice(-32);
    keys.set(r, k);
  }
  return k;
}

/** The host name of a URL, for "Image from …". */
export function domainOf(url: string): string {
  try {
    return new URL(url).hostname;
  } catch {
    return "";
  }
}
