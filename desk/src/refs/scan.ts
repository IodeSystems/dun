// Links resolve to previews (docs/dun-acp.md "Links resolve to previews"):
// what in a session's text might name something its host can show. Carl
// 2026-12-11: "We want to scan the output, and ask the session host if
// they can/or do proxy the resource." This file scans; resolve.ts asks.
// A candidate is a file path (absolute, ~/, or relative to the session's
// folder; path:line) or a URL on loopback (localhost, 127.0.0.1, [::1],
// 0.0.0.0, with or without http://). Nothing here decides that a
// candidate is real: the host does, and an unresolved one stays text.
// Pure, so it can be tested.

export type Cand = { kind: "path"; path: string; line?: number; raw: string } | { kind: "url"; url: string; raw: string };

/** At most this many candidates from one message or output. */
export const MAX_CANDS = 24;

const LOOP_HOST = String.raw`(?:localhost|[\w-]+\.localhost|127(?:\.\d{1,3}){3}|\[::1\]|0\.0\.0\.0)`;
const LOOP_URL = new RegExp(String.raw`^(?:https?://)?${LOOP_HOST}(?::\d{1,5})?(?:[/?#][^\s]*)?$`, "i");
const SCHEME_LOOP = new RegExp(String.raw`^https?://${LOOP_HOST}`, "i");
// A bare host:port ("localhost:5173") needs its port; with a scheme it may go without.
const BARE_LOOP = new RegExp(String.raw`^${LOOP_HOST}:\d{1,5}(?:[/?#]|$)`, "i");

const PATH_CHARS = /^[\w.\-/@+~%=,]+$/;
const EXT = /\.[A-Za-z0-9]{1,10}$/;
/** A name ending like a web host (example.com, api.dev): in prose with a ":N", a host and port. */
const WEB_TLD = /\.(?:com|org|net|io|dev|ai|co|app|edu|gov|us|uk|de|me|sh|xyz|cloud|tech)$/i;
const LINE = /^(.*?)(?::(\d+)(?::\d+)?|#L(\d+)(?:-L?\d+)?)$/;
const WORDS_WITH_DOTS = /^(?:e\.g|i\.e|etc|vs|a\.m|p\.m|U\.S|Node\.js|Vue\.js|Next\.js|Nuxt\.js|Three\.js|D3\.js|Chart\.js|Express\.js|React\.js|Socket\.io)\.?$/i;

/** Wrapping a token may carry that is not its: quotes, brackets, a sentence's end. */
function trim(t: string): string {
  let s = t;
  for (;;) {
    const before = s;
    s = s.replace(/^[("'`<[{*_]+/, "").replace(/[)"'`>\]}*_,;!?.:]+$/, "");
    if (s === before) return s;
  }
}

/**
 * One token as a candidate, or null. strict (prose): a path must have a
 * slash (absolute, ~/, ./, or dir/file.ext); loose (inline code, a link's
 * target): a file name with an extension is one too.
 */
export function parseCand(token: string, loose = false): Cand | null {
  const raw = token;
  let t = token.trim();
  if (!t || t.length > 1024 || /\s/.test(t)) return null;
  if (SCHEME_LOOP.test(t) || BARE_LOOP.test(t)) {
    if (!LOOP_URL.test(t)) return null;
    const url = /^https?:\/\//i.test(t) ? t : "http://" + t;
    try {
      const u = new URL(url);
      return { kind: "url", url: u.toString(), raw };
    } catch {
      return null;
    }
  }
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(t)) {
    if (!/^file:\/\//i.test(t)) return null; // the web, or another scheme: not ours
    t = t.slice("file://".length);
  }
  let line: number | undefined;
  const m = LINE.exec(t);
  if (m && m[1]) {
    t = m[1];
    line = Number(m[2] ?? m[3]);
  }
  if (!PATH_CHARS.test(t) || t.includes("//") || WORDS_WITH_DOTS.test(t)) return null;
  const abs = t.startsWith("/") || t.startsWith("~/");
  const dotted = t.startsWith("./") || t.startsWith("../");
  const slash = t.includes("/");
  const ext = EXT.test(t) && !/^\.\w+$/.test(t);
  if (abs) {
    // "/" alone, "/s" or "/24": not a path; a path has a second part or a name with an extension.
    const parts = t.split("/").filter(Boolean);
    if (parts.length === 0 || (parts.length === 1 && !ext && !line)) return null;
    if (/^\/\d+$/.test(t)) return null;
  } else if (dotted) {
    if (t === "./" || t === "../") return null;
  } else if (slash) {
    if (!ext || /^\d/.test(t)) return null; // "and/or", "1/2", "w/o": no
  } else if (!(ext && (loose || line !== undefined))) { // a bare name: in code, or with a line (notes.txt:3)
    return null;
  } else if (!loose && WEB_TLD.test(t)) {
    return null; // example.com:80 is a host and port, not a file and line
  }
  if (/^\d+(\.\d+)+$/.test(t)) return null; // a version
  return { kind: "path", path: t, line, raw };
}

/** A candidate's name for caches: the path or URL as it would be asked. */
export function candKey(c: Cand): string {
  return c.kind === "url" ? "u:" + c.url : "p:" + c.path;
}

/** A bare file name: a word, a dot, an extension (friday-summary.md). */
export const BARE_NAME = /^[A-Za-z0-9_][\w.-]*\.[A-Za-z][A-Za-z0-9]{0,7}$/;

/** The pieces of a run of prose: text, and candidates where a word is one. bare: a bare file name is one too, marked loose (the Asks view's chats, refs/adder.ts: the host says whether it is in the folder). */
export function splitText(s: string, bare = false): Array<string | Cand & { loose?: boolean }> {
  const out: Array<string | Cand> = [];
  let last = 0;
  for (const m of s.matchAll(/\S+/g)) {
    const word = m[0];
    const core = trim(word);
    if (!core || (core.length < 3 && !core.startsWith("/"))) continue;
    let c: (Cand & { loose?: boolean }) | null = parseCand(core);
    if (!c && bare && BARE_NAME.test(core)) {
      const l = parseCand(core, true);
      c = l && { ...l, loose: true };
    }
    if (!c) continue;
    const at = m.index! + word.indexOf(core);
    if (at > last) out.push(s.slice(last, at));
    out.push({ ...c, raw: core });
    last = at + core.length;
  }
  if (last < s.length) out.push(s.slice(last));
  return out;
}

const FENCE = /```[\s\S]*?(?:```|$)|~~~[\s\S]*?(?:~~~|$)/g;
const INLINE_CODE = /`([^`\n]+)`/g;
const MD_LINK = /(!?)\[([^\]\n]*)\]\(\s*(?:<([^>\n]*)>|([^)\s]+))(?:\s+(?:"[^"\n]*"|'[^'\n]*'))?\s*\)/g;

function add(out: Cand[], seen: Set<string>, c: Cand | null) {
  if (!c || out.length >= MAX_CANDS) return;
  const k = candKey(c);
  if (seen.has(k)) return;
  seen.add(k);
  out.push(c);
}

/**
 * The candidates an agent's message names, in order, once each: inline
 * code that is one whole path or URL, a Markdown link's target (an
 * image's ![](…) too), and words of the prose. Fenced code is not read.
 */
export function scanProse(text: string): Cand[] {
  const out: Cand[] = [];
  const seen = new Set<string>();
  let rest = text.replace(FENCE, " ");
  rest = rest.replace(MD_LINK, (_all, _bang, _label, a, b) => {
    add(out, seen, parseCand(a ?? b ?? "", true));
    return " ";
  });
  rest = rest.replace(INLINE_CODE, (_all, code: string) => {
    add(out, seen, parseCand(code.trim(), true));
    return " ";
  });
  for (const p of splitText(rest)) if (typeof p !== "string") add(out, seen, p);
  return out;
}

/**
 * The candidates a tool's output names: a loopback URL anywhere (a dev
 * server's "Local: http://localhost:5173/"), and a path alone on its line
 * (a command that printed where it wrote). A path inside other text (a
 * grep's file:line: text, a listing) is not taken: the output would be all
 * links.
 */
export function scanOutput(text: string): Cand[] {
  const out: Cand[] = [];
  const seen = new Set<string>();
  for (const line of text.split("\n")) {
    if (out.length >= MAX_CANDS) break;
    for (const m of line.matchAll(/(?:https?:\/\/)?(?:localhost|127(?:\.\d{1,3}){3}|\[::1\]|0\.0\.0\.0)(?::\d{1,5})(?:\/[^\s"'<>`)\]]*)?|https?:\/\/(?:localhost|127(?:\.\d{1,3}){3}|\[::1\]|0\.0\.0\.0)(?:\/[^\s"'<>`)\]]*)?/gi)) {
      add(out, seen, parseCand(trim(m[0])));
    }
    const alone = trim(line.trim());
    if (alone && (alone.startsWith("/") || alone.startsWith("~/") || alone.startsWith("./")) && !/\s/.test(alone)) {
      const c = parseCand(alone);
      if (c?.kind === "path") add(out, seen, c);
    }
  }
  return out;
}
