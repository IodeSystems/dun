// Mermaid diagrams for ```mermaid blocks. The library is large, so it is
// loaded on the first diagram (its own chunks) and never before.
//
// An agent's text is untrusted: securityLevel "strict" (labels are text,
// no click callbacks or scripts; mermaid sanitises its SVG), no HTML
// labels, and those settings are "secure" so a diagram's own %%{init}%% or
// front matter cannot turn them back on. Strict still honours a
// `click <id> href "<url>"` as a live <a> in the SVG, so draw() strips
// href and xlink:href from the rendered SVG before it is cached or
// injected. A diagram that does not parse is
// an error to the caller, never mermaid's error picture.

export type Rendered = { svg: string } | { error: string };

type Mermaid = (typeof import("mermaid"))["default"];

let loading: Promise<Mermaid> | null = null;
let seq = 0;
let queue: Promise<unknown> = Promise.resolve(); // one render at a time: mermaid keeps state while it draws
const cache = new Map<string, Rendered>();
const MAX_CACHE = 50;

// The desk's colours (styles.css).
const themeVariables = {
  darkMode: true,
  background: "#15171c",
  fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", Inter, Roboto, "Noto Sans", Ubuntu, system-ui, sans-serif', // --font-ui
  fontSize: "14px", // --fs-md
  primaryColor: "#262b35",
  primaryTextColor: "#dcdfe4",
  primaryBorderColor: "#4a5262",
  secondaryColor: "#262d3b",
  tertiaryColor: "#1b1e24",
  lineColor: "#8a93a3",
  textColor: "#dcdfe4",
  mainBkg: "#262b35",
  nodeBorder: "#4a5262",
  clusterBkg: "#1b1e24",
  clusterBorder: "#3a404c",
  edgeLabelBackground: "#1b1e24",
  noteBkgColor: "#2d2a1d",
  noteTextColor: "#dcdfe4",
  noteBorderColor: "#6b5426",
};

function load(): Promise<Mermaid> {
  loading ??= import("mermaid").then(({ default: m }) => {
    m.initialize({
      startOnLoad: false,
      securityLevel: "strict",
      htmlLabels: false,
      suppressErrorRendering: true,
      theme: "dark",
      themeVariables,
      secure: ["secure", "securityLevel", "startOnLoad", "maxTextSize", "suppressErrorRendering", "maxEdges", "htmlLabels", "dompurifyConfig"],
    });
    return m;
  });
  return loading;
}

function message(e: unknown): string {
  const m = e instanceof Error ? e.message : typeof e === "string" ? e : (e as { message?: string })?.message;
  return (m || "the diagram didn't parse").split("\n")[0].slice(0, 200);
}

/**
 * Drop href and xlink:href from a rendered SVG, keeping the rest of each
 * tag (and each node) as drawn. An <a> loses its href whatever it points
 * at — strict still lets agent text name one. A non-<a> element keeps an
 * internal fragment reference (a <use href="#…"> pointing at a def in the
 * same SVG), which is not a navigation; any other href on it goes too.
 * A diagram with nothing to strip comes back byte-for-byte.
 */
function stripAnchorHrefs(svg: string): string {
  return svg.replace(/<[A-Za-z][^>]*>/g, (tag) => {
    const name = /^<([A-Za-z][\w:-]*)/.exec(tag)?.[1].toLowerCase();
    return tag.replace(/\s(?:xlink:)?href\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gi, (attr, dq, sq, bare) => {
      const value = dq ?? sq ?? bare ?? "";
      return name !== "a" && value.startsWith("#") ? attr : "";
    });
  });
}

/** A drawing already made of this text, without waiting. */
export function drawn(text: string): string | null {
  const r = cache.get(text);
  return r && "svg" in r ? r.svg : null;
}

/** The diagram drawn as SVG markup, or why it could not be. */
export function renderMermaid(text: string): Promise<Rendered> {
  const hit = cache.get(text);
  if (hit) return Promise.resolve(hit);
  const run = queue.then(() => draw(text));
  queue = run.catch(() => undefined);
  return run;
}

async function draw(text: string): Promise<Rendered> {
  let out: Rendered;
  const id = "dun-mermaid-" + ++seq;
  try {
    const m = await load();
    await m.parse(text); // throws on a bad diagram, before anything is drawn
    const { svg } = await m.render(id, text);
    out = { svg: stripAnchorHrefs(svg) };
  } catch (e) {
    out = { error: message(e) };
  } finally {
    // render draws in a scratch element on the page; a failed one can leave it.
    if (typeof document !== "undefined") for (const x of [id, "d" + id, "i" + id]) document.getElementById(x)?.remove();
  }
  if (cache.size >= MAX_CACHE) cache.delete(cache.keys().next().value!);
  cache.set(text, out);
  return out;
}
