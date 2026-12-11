// Syntax colouring for code blocks in messages, with the editor's own
// parsers: @codemirror/language-data finds the language by its fence name
// (go, ts, python, sh, …) and loads it on first use; @lezer/highlight's
// classHighlighter names each token (tok-keyword, tok-string, …), which
// styles.css colours. All of it loads only when a message has code.

export interface Piece {
  text: string;
  cls: string; // "" for plain text; "\n" pieces end lines
}

const cache = new Map<string, Piece[] | null>(); // by language and code
const MAX_CACHE = 200;
const MAX_CODE = 200_000; // a block larger than this stays plain

/** The block coloured, or null when its language is unknown. */
export async function highlight(code: string, lang: string): Promise<Piece[] | null> {
  if (!lang || code.length > MAX_CODE) return null;
  const key = lang + "\0" + code;
  if (cache.has(key)) return cache.get(key)!;
  const [{ languages }, { LanguageDescription }, { highlightCode, classHighlighter }] = await Promise.all([
    import("@codemirror/language-data"),
    import("@codemirror/language"),
    import("@lezer/highlight"),
  ]);
  const desc = LanguageDescription.matchLanguageName(languages, lang, true);
  let out: Piece[] | null = null;
  if (desc) {
    try {
      const support = desc.support ?? (await desc.load());
      const tree = support.language.parser.parse(code);
      const pieces: Piece[] = [];
      highlightCode(
        code,
        tree,
        classHighlighter,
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
