// An agent's message rendered as Markdown (GFM: headings, lists, emphasis,
// links, code, tables, task lists). react-markdown builds React elements,
// so raw HTML in the text stays text and nothing is injected. Links: the
// web opens in a new tab, a path opens the file in an editor (relative to
// the session's directory), other schemes are not followed. Images are
// shown as links: a message does not fetch from other hosts.

import { memo, useEffect, useState, type ReactNode } from "react";
import ReactMarkdown, { defaultUrlTransform, type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { openFile } from "../editor/open";
import { DiagramBlock } from "./DiagramBlock";
import { guessLanguage, highlight, type Piece } from "./highlight";
import { linkTarget } from "./links";

const plugins = [remarkGfm];

function textOf(n: ReactNode): string {
  if (n === null || n === undefined || typeof n === "boolean") return "";
  if (typeof n === "string" || typeof n === "number") return String(n);
  if (Array.isArray(n)) return n.map(textOf).join("");
  if (typeof n === "object" && "props" in n) return textOf((n as { props: { children?: ReactNode } }).props.children);
  return "";
}

function Copy({ text }: { text: string }) {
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

function CodeBlock({ lang, children }: { lang: string; children: ReactNode }) {
  const text = textOf(children).replace(/\n$/, "");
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

function components(host: string, cwd: string): Components {
  return {
    a({ href, children }) {
      const t = linkTarget(href, cwd);
      if (!t) return <span className="mdDead">{children}</span>;
      if (t.kind === "web") {
        return (
          <a href={t.href} target="_blank" rel="noopener noreferrer">
            {children}
          </a>
        );
      }
      return (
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
    },
    img({ src, alt }) {
      const t = linkTarget(typeof src === "string" ? src : undefined, cwd);
      const label = "🖼 " + (alt || "image");
      if (t?.kind === "web") {
        return (
          <a href={t.href} target="_blank" rel="noopener noreferrer">
            {label}
          </a>
        );
      }
      return <span className="mdDead">{label}</span>;
    },
    pre({ children }) {
      // The fenced block's <code> carries the language as a class.
      const code = Array.isArray(children) ? children[0] : children;
      const cls = (code as { props?: { className?: string } })?.props?.className ?? "";
      const lang = /language-(\S+)/.exec(cls)?.[1] ?? "";
      return <CodeBlock lang={lang}>{(code as { props?: { children?: ReactNode } })?.props?.children ?? children}</CodeBlock>;
    },
    table({ children }) {
      return (
        <div className="mdTable">
          <table>{children}</table>
        </div>
      );
    },
  };
}

export const Markdown = memo(function Markdown({ text, cwd, host }: { text: string; cwd: string; host: string }) {
  return (
    <div className="md">
      <ReactMarkdown remarkPlugins={plugins} components={components(host, cwd)} urlTransform={(u) => (u.startsWith("file:") ? u : defaultUrlTransform(u))} skipHtml={false}>
        {text}
      </ReactMarkdown>
    </div>
  );
});
