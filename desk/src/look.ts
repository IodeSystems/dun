// The look's variables (styles.css :root, docs/dun-acp.md "Look") for the
// parts that draw their own text and cannot use CSS: xterm and mermaid.

/** A CSS custom property's value where it applies (the phone sets its own), or the fallback. */
export function cssVar(name: string, fallback: string, at?: Element | null): string {
  if (typeof document === "undefined") return fallback;
  const el = at ?? document.querySelector(".phone") ?? document.documentElement;
  const v = getComputedStyle(el).getPropertyValue(name).trim();
  return v || fallback;
}

/** The mono face and size, for a terminal. */
export function monoFont(): { family: string; size: number } {
  const size = parseFloat(cssVar("--fs-mono", "13.5px"));
  return { family: cssVar("--font-mono", "ui-monospace, Menlo, Consolas, monospace"), size: Number.isFinite(size) ? size : 13.5 };
}
