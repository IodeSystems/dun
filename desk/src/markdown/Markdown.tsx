// An agent's message rendered as Markdown (GFM: headings, lists, emphasis,
// links, code, tables, task lists). react-markdown builds React elements,
// so raw HTML in the text stays text and nothing is injected. Links: the
// web opens in a new tab, a path opens the file in an editor (relative to
// the session's directory), other schemes are not followed. Images
// (images/): a data: image or a file on the session's host is shown; one
// from the web waits for the person's leave (images/policy.ts), and so
// does the preview beside a link to one.
//
// Forms (docs/dun-acp.md, "Forms in Markdown"): an ```ask or ```quiz fence
// is drawn as a form (MdForm.tsx), and a message that writes Generative
// Markdown's tags (<form>, <input>, <state>, …) is drawn by flowdown
// (WidgetMarkdown.tsx) with this file's links, code and tables. Both load
// only when a message holds them.
//
// A sub-agent report's closing block (a json fence of files_changed and
// deviations, docs/plan-format.md "Sub-agent report") is drawn as its two
// lists (ReportBlock.tsx), never as raw JSON.
//
// Folded items (fold, a document the person approves line by line:
// artifact/DocumentPane): a list item with blocks under its first line
// (an act's brief, indented under its line: docs/notes/improve-process.md
// "What is trusted") shows the line, and "brief" opens the rest.

import { lazy, memo, Suspense, useEffect, useState, type ReactNode } from "react";
import ReactMarkdown, { defaultUrlTransform, type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { openFile } from "../editor/open";
import { DiagramBlock } from "./DiagramBlock";
import { FORM_FENCES, growing, hasWidgets } from "./fences";
import { closingBlock, ReportBlock } from "./ReportBlock";
import { guessLanguage, highlight, type Piece } from "./highlight";
import { LinkPreview, Thumb } from "../images/Thumb";
import { dataURLImage, IMAGE_EXT } from "../images/ref";
import { linkTarget } from "./links";
import { AddrLink } from "../refs/AddrLink";
import { RefLink } from "../refs/RefLink";
import { remarkRefs } from "../refs/remark";
import { parseCand } from "../refs/scan";

const plugins = [remarkGfm, remarkRefs];

const MdForm = lazy(() => import("./MdForm"));
const WidgetMarkdown = lazy(() => import("./WidgetMarkdown"));

function textOf(n: ReactNode): string {
  if (n === null || n === undefined || typeof n === "boolean") return "";
  if (typeof n === "string" || typeof n === "number") return String(n);
  if (Array.isArray(n)) return n.map(textOf).join("");
  if (typeof n === "object" && "props" in n) return textOf((n as { props: { children?: ReactNode } }).props.children);
  return "";
}

export function Copy({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      className="mdCopy"
      onClick={() => {
        void navigator.clipboard?.writeText(text).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1200);
        });
      }}
    >
      {copied ? "Copied" : "Copy"}
    </button>
  );
}

/** Pieces as React nodes, coloured by styles.css's .hl rules. */
export function colour(pieces: Piece[]): ReactNode[] {
  return pieces.map((p, i) => (p.cls === "\n" ? "\n" : p.cls ? <span key={i} className={p.cls}>{p.text}</span> : p.text));
}

function CodeBlock({ lang, text: raw }: { lang: string; text: string }) {
  const text = raw.replace(/\n$/, "");
  const [pieces, setPieces] = useState<Piece[] | null>(null);
  const diagram = lang === "mermaid";
  const as = diagram ? "" : lang || guessLanguage(text); // an untagged block: only a sure guess
  useEffect(() => {
    if (!as) return;
    let live = true;
    // While a reply streams the block grows: colour it once it rests.
    const t = setTimeout(() => void highlight(text, as).then((p) => live && setPieces(p)), 120);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [text, as]);
  if (diagram) return <DiagramBlock text={text} copy={<Copy text={text} />} />;
  const shown = pieces && pieces.map((p) => p.text).join("") === text ? pieces : null;
  return (
    <div className="mdCode hl">
      <div className="mdCodeHead">
        <span className="mono">{lang}</span>
        <Copy text={text} />
      </div>
      <pre>
        <code>{shown ? colour(shown) : text}</code>
      </pre>
    </div>
  );
}

/**
 * A fenced block: a form for ```ask and ```quiz (shown as its code until
 * the form's module is there, and if it holds no question), else code or
 * a diagram. `whole` is the message: a form waits for its fence to close.
 */
export function Fenced({ lang, meta, body, whole, cwd, host }: { lang: string; meta: string; body: string; whole: string; cwd: string; host: string }) {
  const code = <CodeBlock lang={lang} text={body} />;
  if (lang === "json" && !growing(whole, lang, body)) {
    // A sub-agent report's closing block: its two lists, not the JSON (ReportBlock.tsx).
    const c = closingBlock(body);
    if (c) return <ReportBlock c={c} />;
  }
  if (!FORM_FENCES.has(lang)) return code;
  return (
    <Suspense fallback={code}>
      <MdForm kind={lang as "ask" | "quiz"} body={body} meta={meta} growing={growing(whole, lang, body)} md={(t) => <Markdown text={t} cwd={cwd} host={host} />} fallback={code} />
    </Suspense>
  );
}

/** A link: the web in a new tab, a path in an editor, nothing else followed. */
export function Link({ href, children, cwd, host }: { href?: string; children?: ReactNode; cwd: string; host: string }) {
  const t = linkTarget(href, cwd);
  if (!t) return <span className="mdDead">{children}</span>;
  if (t.kind === "web") {
    const a = (
      <a href={t.href} target="_blank" rel="noopener noreferrer">
        {children}
      </a>
    );
    // A loopback URL is the session host's, not this browser's: shown through the host when it answers.
    const loop = parseCand(t.href);
    if (loop?.kind === "url")
      return (
        <RefLink cand={loop} host={host} cwd={cwd} fallback={a}>
          {children}
        </RefLink>
      );
    // A link to an image: a preview beside it, as images/policy.ts allows.
    if (!/^https?:/i.test(t.href) || !IMAGE_EXT.test(t.href.replace(/[?#].*$/, ""))) return a;
    return (
      <>
        {a} <LinkPreview url={t.href} host={host} />
      </>
    );
  }
  const file = (
    <a
      href={"#" + t.path}
      className="mdFile"
      title={"Open " + t.path + (t.line ? ":" + t.line : "")}
      onClick={(e) => {
        e.preventDefault();
        openFile(host, t.path, { line: t.line });
      }}
    >
      {children}
    </a>
  );
  // What the host says it is decides how it opens (refs/act.ts); until then, the editor.
  return (
    <RefLink cand={{ kind: "path", path: t.path, line: t.line, raw: href ?? t.path }} host={host} cwd={cwd} fallback={file}>
      {children}
    </RefLink>
  );
}

/**
 * An image (docs/dun-acp.md, "Images"): a data: image or a file on the
 * session's host is shown; one from the web only as images/policy.ts
 * allows (a placeholder that says from where until then). Anything else
 * is its name.
 */
export function Img({ src, alt, cwd, host }: { src?: unknown; alt?: string; cwd: string; host: string }) {
  const s = typeof src === "string" ? src : undefined;
  const label = "🖼 " + (alt || "image");
  const data = s ? dataURLImage(s) : null;
  if (data) return <Thumb img={{ ...data, name: alt || undefined }} host={host} />;
  const t = linkTarget(s, cwd);
  if (t?.kind === "web" && /^https?:/i.test(t.href)) return <Thumb img={{ kind: "url", url: t.href, name: alt || undefined }} host={host} />;
  if (t?.kind === "file" && IMAGE_EXT.test(t.path)) return <Thumb img={{ kind: "path", path: t.path, name: alt || undefined }} host={host} />;
  return <span className="mdDead">{label}</span>;
}

/** react-markdown's URL rule, keeping file: links and an image's data: URL of an image type. */
export function urlTransform(u: string, key: string): string {
  if (u.startsWith("file:")) return u;
  if (key === "src" && dataURLImage(u)) return u;
  return defaultUrlTransform(u);
}

export function Table({ children }: { children?: ReactNode }) {
  return (
    <div className="mdTable">
      <table>{children}</table>
    </div>
  );
}

/** A list item shown by its first block; "brief" opens the blocks under it. */
function FoldItem({ children, ...rest }: { children?: ReactNode } & Record<string, unknown>) {
  const [open, setOpen] = useState(false);
  const kids = (Array.isArray(children) ? children : [children]).filter((c) => !(typeof c === "string" && c.trim() === ""));
  const at = kids.findIndex((c) => typeof c === "object" && c !== null && (c as { type?: unknown }).type === "p");
  if (at < 0 || at === kids.length - 1) return <li {...rest}>{children}</li>;
  return (
    <li {...rest}>
      {kids.slice(0, at)}
      <div className="mdFoldHead">
        {kids[at]}
        <button type="button" className="mdFold" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? "hide brief" : "brief"}
        </button>
      </div>
      {open && <div className="mdFoldBody">{kids.slice(at + 1)}</div>}
    </li>
  );
}

function components(host: string, cwd: string, whole: string, fold = false): Components {
  return {
    ...(fold ? { li: ({ children, node: _node, ...rest }) => <FoldItem {...rest}>{children}</FoldItem> } : {}),
    a: ({ href, children, ...rest }) => {
      // An ask or a step refs/remark.ts marked: a link that opens it.
      const addr = (rest as Record<string, unknown>)["data-addr"];
      if (typeof addr === "string") {
        return (
          <AddrLink raw={addr} host={host}>
            {children}
          </AddrLink>
        );
      }
      // A word or inline code refs/remark.ts marked: shown as text until the host answers.
      const ref = (rest as Record<string, unknown>)["data-ref"];
      if (typeof ref === "string") {
        const c = parseCand(ref, (rest as Record<string, unknown>)["data-loose"] === "1");
        return c ? (
          <RefLink cand={c} host={host} cwd={cwd}>
            {children}
          </RefLink>
        ) : (
          <>{children}</>
        );
      }
      return (
        <Link href={href} cwd={cwd} host={host}>
          {children}
        </Link>
      );
    },
    img: ({ src, alt }) => <Img src={src} alt={alt} cwd={cwd} host={host} />,
    pre({ children, node }) {
      // The fenced block's <code> carries the language as a class, the rest of its line as data.
      const code = (Array.isArray(children) ? children[0] : children) as { props?: { className?: string; children?: ReactNode } };
      const lang = /language-(\S+)/.exec(code?.props?.className ?? "")?.[1] ?? "";
      const first = node?.children[0];
      const meta = (first && "data" in first ? (first.data as { meta?: string } | undefined)?.meta : undefined) ?? "";
      return <Fenced lang={lang} meta={meta} body={textOf(code?.props?.children ?? children)} whole={whole} cwd={cwd} host={host} />;
    },
    table: ({ children }) => <Table>{children}</Table>,
  };
}

export const Markdown = memo(function Markdown({ text, cwd, host, fold }: { text: string; cwd: string; host: string; fold?: boolean }) {
  const plain = (
    <div className="md">
      <ReactMarkdown remarkPlugins={plugins} components={components(host, cwd, text, fold)} urlTransform={urlTransform} skipHtml={false}>
        {text}
      </ReactMarkdown>
    </div>
  );
  if (fold || !hasWidgets(text)) return plain;
  // Generative Markdown: flowdown draws the message once its module is here.
  return (
    <Suspense fallback={plain}>
      <WidgetMarkdown text={text} cwd={cwd} host={host} />
    </Suspense>
  );
});
