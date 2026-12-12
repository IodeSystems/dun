// What the debug panel (docs/dun-acp.md "The debug panel") may keep of a
// URL or a message: the shape, never a secret. Everything the recorder
// keeps goes through here first, so a report holds no token, cookie,
// Authorization, invite key or capability, whoever reads it. Pure, so it
// is tested (redact.test.ts).

import { WORDS as WORDS_LIST } from "../relay/words";

export const R = "‹redacted›";

// Path segments that are a credential by position: what follows them.
//   /preview/c/<cap>/…   a preview's capability (internal/acpgw/preview.go)
//   /tunnel/<nonce>      a host's loopback address (relay/app.ts)
//   /relay/dev/<mailbox> a host's relay mailbox
//   /relay/redeem…, /invite/<code>
const AFTER: string[][] = [["preview", "c"], ["tunnel"], ["relay", "dev"], ["relay", "host"], ["invite"], ["invites"], ["pair"], ["login"], ["token"], ["oauth"], ["callback"]];

/**
 * A segment that looks like a key or token: long, letters and digits
 * mixed as random bytes mix them (base64url: both cases; hex: many
 * digits), not words and a number ("session-tile-123").
 */
export function looksSecret(s: string): boolean {
  if (s.length < 16) return false;
  if (!/^[A-Za-z0-9_\-+/=.~%]+$/.test(s)) return false;
  if (!/[0-9]/.test(s) || !/[A-Za-z]/.test(s)) return false;
  const digits = s.replace(/[^0-9]/g, "").length;
  const mixedCase = /[a-z]/.test(s) && /[A-Z]/.test(s);
  return (mixedCase && digits >= 2) || digits >= 6;
}

/**
 * A URL or path as the recorder keeps it: no user or password, no
 * fragment, every query value replaced, a capability's segment and any
 * token-like segment replaced. Same-origin URLs become their path.
 */
export function redactURL(u: string, base = typeof location !== "undefined" ? location.href : "http://desk.invalid/"): string {
  let url: URL;
  try {
    url = new URL(u, base);
  } catch {
    return redactText(u.split(/[?#]/)[0]);
  }
  const segs = url.pathname.split("/");
  const out: string[] = [];
  for (let i = 0; i < segs.length; i++) {
    let s = segs[i];
    let dec = s;
    try {
      dec = decodeURIComponent(s);
    } catch {
      /* kept as it is */
    }
    const prev = segs.slice(0, i);
    const after = AFTER.some((pat) => pat.length <= prev.length && pat.every((p, j) => prev[prev.length - pat.length + j] === p));
    if (after && s !== "" && s !== "open" && s !== "stats" && s !== "info") s = R;
    else if (looksSecret(dec)) s = R;
    out.push(s);
  }
  const keys = [...url.searchParams.keys()];
  const q = keys.length ? "?" + [...new Set(keys)].map((k) => `${encodeURIComponent(k)}=${R}`).join("&") : "";
  let origin = "";
  try {
    const b = new URL(base);
    if (url.origin !== b.origin) origin = `${url.protocol}//${url.host}`;
  } catch {
    origin = `${url.protocol}//${url.host}`;
  }
  return origin + out.join("/") + q;
}

const URL_RE = /\b(?:https?|wss?):\/\/[^\s"'<>)]+|(?<![\w/])\/(?:h|preview|tunnel|relay|invite|a|fs)\/[^\s"'<>)]*/g;

/**
 * Free text (a console message, an error) as the recorder keeps it: URLs
 * through redactURL, credentials named as such, and long token-like words
 * replaced. Capped at max characters.
 */
export function redactText(s: string, max = 2000): string {
  let t = String(s ?? "");
  t = t.replace(URL_RE, (m) => redactURL(m));
  // Authorization: Bearer x, Cookie: a=b; c=d, Set-Cookie, X-…-Token: x
  t = t.replace(/\b(authorization|proxy-authorization)\s*[:=]\s*(?:(?:bearer|basic|token)\s+)?[^\s,;"']+/gi, `$1: ${R}`);
  t = t.replace(/\b(set-cookie|cookie)\s*[:=]\s*[^\n"]*/gi, `$1: ${R}`);
  t = t.replace(/\bbearer\s+[^\s,;"']+/gi, `Bearer ${R}`);
  // key=value and "key": "value" for names that hold secrets
  const names = "(?:[a-z_-]*(?:token|secret|password|passwd|cookie|session|apikey|api_key|api-key|invite|cap|capability|nonce|key|auth))";
  t = t.replace(new RegExp(`(\\b${names}\\b\\s*[=:]\\s*)("?)[^\\s,;&"'}]+\\2`, "gi"), `$1$2${R}$2`);
  t = t.replace(new RegExp(`("${names}"\\s*:\\s*)"[^"]*"`, "gi"), `$1"${R}"`);
  // A dash- or space-joined run of four or more pairing words is a code.
  t = t.replace(/\b[A-Za-z]{2,9}(?:[- ][A-Za-z]{2,9}){3,}\b/g, codeRuns);
  // Anything still shaped like a token.
  t = t.replace(/[A-Za-z0-9_\-+/=]{24,}/g, (m) => (looksSecret(m) ? R : m));
  return t.length > max ? t.slice(0, max) + "…" : t;
}

let words: Set<string> | null = null;
/** A run of words with each run of four or more pairing words in it (relay/words.ts) replaced. */
function codeRuns(m: string): string {
  if (!words) words = new Set(WORDS_LIST);
  const parts = m.split(/([- ])/); // words at even places, separators between
  const out: string[] = [];
  let i = 0;
  while (i < parts.length) {
    let j = i;
    while (j < parts.length && words.has(parts[j].toLowerCase())) j += 2;
    if ((j - i) / 2 >= 4) {
      out.push(R);
      i = j - 1; // the separator after the run, if any
      if (i < parts.length) out.push(parts[i]);
      i++;
      continue;
    }
    out.push(parts[i]);
    if (i + 1 < parts.length) out.push(parts[i + 1]);
    i += 2;
  }
  return out.join("");
}


/**
 * Any value as the report may carry it: strings through redactText, keys
 * that name a secret dropped, depth and size bounded. For the context a
 * report carries; the recorder's own entries are built redacted.
 */
export function redactValue(v: unknown, depth = 0): unknown {
  if (v == null || typeof v === "number" || typeof v === "boolean") return v;
  if (typeof v === "string") return redactText(v, 4000);
  if (depth > 8) return "…";
  if (Array.isArray(v)) return v.slice(0, 500).map((x) => redactValue(x, depth + 1));
  if (typeof v === "object") {
    const out: Record<string, unknown> = {};
    for (const [k, x] of Object.entries(v as Record<string, unknown>)) {
      if (/token|secret|password|cookie|authorization|invite|^cap$|capability|nonce|apikey|api_key/i.test(k)) {
        out[k] = R;
        continue;
      }
      out[k] = redactValue(x, depth + 1);
    }
    return out;
  }
  return String(v);
}
