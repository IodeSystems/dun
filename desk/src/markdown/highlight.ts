// Syntax colouring for code in messages and tool calls, with the editor's
// own parsers: @codemirror/language-data finds the language by its fence
// name (go, ts, python, sh, …) or a file's name (a.go, Dockerfile) and
// loads it on first use; @lezer/highlight's classHighlighter names each
// token (tok-keyword, tok-string, …), which styles.css colours under .hl.
// All of it loads only when there is code to colour.

import type { LanguageDescription } from "@codemirror/language";

export interface Piece {
  text: string;
  cls: string; // "" for plain text; "\n" pieces end lines
}

const cache = new Map<string, Piece[] | null>(); // by language and code
const MAX_CACHE = 200;
/** Code larger than this (characters or lines) stays plain. */
export const MAX_CODE = 200_000;
export const MAX_LINES = 5_000;

/** Whether code is small enough to colour. */
export function colourable(code: string): boolean {
  if (code.length > MAX_CODE) return false;
  let n = 0;
  for (let i = code.indexOf("\n"); i >= 0; i = code.indexOf("\n", i + 1)) if (++n >= MAX_LINES) return false;
  return true;
}

const deps = () =>
  Promise.all([import("@codemirror/language-data"), import("@codemirror/language"), import("@lezer/highlight")]).then(
    ([{ languages }, { LanguageDescription }, hl]) => ({ languages, LanguageDescription, hl }),
  );

// File names language-data does not know, as the name of one it does.
const byName: [RegExp, string][] = [
  [/^(Containerfile|Dockerfile\..+|.+\.Dockerfile)$/i, "Dockerfile"],
  [/^\.(bashrc|bash_profile|zshrc|zprofile|profile|envrc)$/, "Shell"],
  [/^(tsconfig|jsconfig)(\..+)?\.json$|\.jsonc$/i, "JSON"],
];

/** The language of a file, by its name (Dockerfile) or extension (.go); null when unknown. */
export async function languageOfPath(path: string): Promise<string | null> {
  const name = path.split(/[/\\]/).pop() ?? "";
  if (!name) return null;
  const { languages, LanguageDescription } = await deps();
  const alias = byName.find(([re]) => re.test(name));
  const d = alias ? LanguageDescription.matchLanguageName(languages, alias[1], false) : LanguageDescription.matchFilename(languages, name);
  return d?.name ?? null;
}

/** The block coloured, or null when its language is unknown. */
export async function highlight(code: string, lang: string): Promise<Piece[] | null> {
  if (!lang || !colourable(code)) return null;
  const key = lang + "\0" + code;
  if (cache.has(key)) return cache.get(key)!;
  const { languages, LanguageDescription, hl } = await deps();
  const desc: LanguageDescription | null = LanguageDescription.matchLanguageName(languages, lang, true);
  let out: Piece[] | null = null;
  if (desc) {
    try {
      const support = desc.support ?? (await desc.load());
      const tree = support.language.parser.parse(code);
      const pieces: Piece[] = [];
      hl.highlightCode(
        code,
        tree,
        hl.classHighlighter,
        (text, cls) => pieces.push({ text, cls }),
        () => pieces.push({ text: "\n", cls: "\n" }),
      );
      out = pieces;
    } catch {
      out = null;
    }
  }
  if (cache.size >= MAX_CACHE) cache.delete(cache.keys().next().value!);
  cache.set(key, out);
  return out;
}

/** A file's text coloured by its path's language, as one list of pieces per line; null when plain. */
export async function highlightLines(code: string, path: string): Promise<Piece[][] | null> {
  if (!colourable(code)) return null;
  const lang = await languageOfPath(path);
  const p = lang ? await highlight(code, lang) : null;
  return p && splitLines(p);
}

/** Pieces as lines (the "\n" pieces dropped). */
export function splitLines(pieces: Piece[]): Piece[][] {
  const out: Piece[][] = [[]];
  for (const p of pieces) {
    if (p.cls === "\n") out.push([]);
    else out[out.length - 1].push(p);
  }
  return out;
}

/**
 * A guess at an untagged block's language, only where it is cheap and
 * sure: a shebang line names its interpreter, and an object or array that
 * parses is JSON. Otherwise "" (left plain).
 */
export function guessLanguage(code: string): string {
  const first = /^[^\n]*/.exec(code)![0];
  const bang = /^#!\s*(?:\/usr\/bin\/env\s+(?:-\S+\s+)*)?(?:\S*\/)?([A-Za-z]+)/.exec(first);
  if (bang) {
    const b = bang[1];
    if (/^(ba|z|k|da)?sh$/.test(b)) return "sh";
    if (/^python/.test(b)) return "python";
    if (b === "node" || b === "deno" || b === "bun") return "javascript";
    if (b === "ruby" || b === "perl" || b === "lua") return b;
    return "";
  }
  const t = code.trim();
  if (t.length > 1 && t.length <= MAX_CODE && /^[[{]/.test(t)) {
    try {
      JSON.parse(t);
      return "json";
    } catch {
      return "";
    }
  }
  return "";
}
