import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { linkTarget, normalize } from "./links";

// Markdown.tsx imports the store (through openFile), which wants a browser;
// a stand-in for location is enough to render on the server.
(globalThis as any).location ??= { host: "test", href: "http://test/" };
const { Markdown } = await import("./Markdown");
const md = (t: string) => renderToStaticMarkup(<Markdown text={t} cwd="/w/p" host="h" />);

describe("linkTarget", () => {
  it("opens the web, files, and nothing else", () => {
    expect(linkTarget("https://x.dev/a", "/w")).toEqual({ kind: "web", href: "https://x.dev/a" });
    expect(linkTarget("mailto:a@b.c", "/w")).toEqual({ kind: "web", href: "mailto:a@b.c" });
    expect(linkTarget("javascript:alert(1)", "/w")).toBeNull();
    expect(linkTarget("data:text/html,x", "/w")).toBeNull();
    expect(linkTarget("//evil.example/x", "/w")).toBeNull();
    expect(linkTarget("#top", "/w")).toBeNull();
  });
  it("reads paths, lines and file: links", () => {
    expect(linkTarget("src/a.go:12", "/w/p")).toEqual({ kind: "file", path: "/w/p/src/a.go", line: 12 });
    expect(linkTarget("./a.go#L3-L9", "/w/p")).toEqual({ kind: "file", path: "/w/p/a.go", line: 3 });
    expect(linkTarget("../b%20c.md", "/w/p")).toEqual({ kind: "file", path: "/w/b c.md", line: undefined });
    expect(linkTarget("file:///etc/hosts:2:5", "/w")).toEqual({ kind: "file", path: "/etc/hosts", line: 2 });
    expect(normalize("/a/./b/../c")).toBe("/a/c");
  });
});

describe("Markdown", () => {
  it("folded: a list item shows its first line, its brief behind \"brief\"; an item of one line has none", () => {
    const text = "- [x] f1: the job runs twice | fix: drop a line | measure: `grep -c x f`\n\n  Fix f1 of ask:ya3.\n\n  Done when: `grep -c x f` passes.\n\n- [ ] f2: no test | fix: a test | measure: `true`\n";
    const h = renderToStaticMarkup(<Markdown text={text} cwd="/w/p" host="h" fold />);
    expect(h).toContain("f1: the job runs twice");
    expect(h).toContain('aria-expanded="false">brief</button>');
    expect(h).not.toContain("Done when:");
    expect(h.match(/>brief</g)).toHaveLength(1);
    const plain = md(text);
    expect(plain).toContain("Done when:");
    expect(plain).not.toContain(">brief<");
  });
  it("renders headings, lists, emphasis, code and tables", () => {
    const h = md("# Title\n\n- **bold** and *it* and `x()`\n- [ ] todo\n\n1. one\n\n```go\nfunc A() {}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n~~gone~~");
    expect(h).toContain("<h1>Title</h1>");
    expect(h).toContain("<strong>bold</strong>");
    expect(h).toContain("<em>it</em>");
    expect(h).toContain("<code>x()</code>");
    expect(h).toContain('type="checkbox"');
    expect(h).toContain("<ol>");
    expect(h).toMatch(/<span class="mono">go<\/span>.*<pre><code>func A\(\) \{\}<\/code><\/pre>/s);
    expect(h).toContain("<table>");
    expect(h).toContain("<del>gone</del>");
  });
  it("shows a mermaid block's source until it is drawn, with Copy and no diagram yet", () => {
    const h = md("```mermaid\ngraph TD\n  A-->B\n```");
    expect(h).toContain('class="mdCode mdDiagram"');
    expect(h).toMatch(/<span class="mono">mermaid<\/span>.*Copy.*<pre><code>graph TD\n {2}A--&gt;B<\/code><\/pre>/s);
    expect(h).not.toContain("<svg");
    expect(h).not.toContain("Source"); // the switch comes with a drawing
  });
  it("keeps raw HTML as text and follows no unsafe link", () => {
    const h = md('<img src=x onerror=alert(1)> <script>alert(1)</script> [x](javascript:alert(1))');
    expect(h).not.toMatch(/<img|<script|href="javascript/i); // no element, no handler
    expect(h).toContain("&lt;img src=x onerror=alert(1)&gt;"); // shown as the text it is
    expect(h).toContain('<span class="mdDead">x</span>');
  });
  it("links the web out and files to the editor; a web image waits to be loaded", () => {
    const h = md("[docs](https://x.dev) [a](src/a.go:3) ![pic](https://x.dev/p.png)");
    expect(h).toContain('href="https://x.dev" target="_blank" rel="noopener noreferrer"');
    expect(h).toContain('class="mdFile"');
    expect(h).toContain('title="Open /w/p/src/a.go:3"');
    expect(h).not.toContain("<img");
    expect(h).toMatch(/class="imgGate".*🖼 <b>pic<\/b> from <span class="mono">x.dev<\/span>.*Load/s);
  });
});
