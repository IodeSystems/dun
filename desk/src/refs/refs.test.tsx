import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { candKey, parseCand, scanOutput, scanProse, splitText, type Cand } from "./scan";

(globalThis as any).location ??= { host: "test", href: "http://test/", hostname: "test" };
const mem = new Map<string, string>();
(globalThis as any).localStorage ??= {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
};
const { Markdown } = await import("../markdown/Markdown");
const { putAnswer, resetAnswers, answerOf, want } = await import("./resolve");
const { resetGql } = await import("../gql/client");
const { RefStrip, settled } = await import("./RefStrip");
const { act, rootFor } = await import("./act");
const store = await import("../store");
const { allowPort, portAllowed, resetPorts } = await import("../preview/allow");
const { openPreview } = await import("../preview/open");

const paths = (cs: Cand[]) => cs.map((c) => (c.kind === "url" ? c.url : c.path + (c.line ? ":" + c.line : "")));

describe("detection in prose", () => {
  it("takes inline code that is a whole path, relative or absolute", () => {
    expect(paths(scanProse("Saved to `/tmp/shot.png`; the page is `out/index.html` and `shot.png`."))).toEqual(["/tmp/shot.png", "out/index.html", "shot.png"]);
  });
  it("takes bare paths with a slash, and strips a sentence's punctuation", () => {
    expect(paths(scanProse("I wrote /tmp/a.png, then ./out/b.png. See (docs/notes.md) and ~/x/y.txt!"))).toEqual(["/tmp/a.png", "./out/b.png", "docs/notes.md", "~/x/y.txt"]);
  });
  it("reads path:line and #L", () => {
    expect(paths(scanProse("The bug is at `src/app.ts:42` and internal/acpgw/preview.go:120:5, also [here](lib/x.go#L7)."))).toEqual(["lib/x.go:7", "src/app.ts:42", "internal/acpgw/preview.go:120"]);
  });
  it("takes a Markdown link's target, an image's too", () => {
    expect(paths(scanProse("[the page](./site/index.html) and ![shot](/tmp/s.png) and [web](https://example.com/a.png)"))).toEqual(["./site/index.html", "/tmp/s.png"]);
  });
  it("takes loopback URLs in every spelling", () => {
    const t = "Open http://localhost:5173/app?x=1 or localhost:3000, http://127.0.0.1:8080/, http://[::1]:9000/a, 0.0.0.0:4000 and http://app.localhost:5173.";
    expect(paths(scanProse(t))).toEqual(["http://localhost:5173/app?x=1", "http://localhost:3000/", "http://127.0.0.1:8080/", "http://[::1]:9000/a", "http://0.0.0.0:4000/", "http://app.localhost:5173/"]);
  });
  it("leaves fenced code, the web and words alone", () => {
    const t = "```\n/tmp/in-code.png\n```\nUse Node.js, e.g. and/or 1/2 w/o 3.14 v1.2.3, https://example.com/x.png, example.com:80, /, /s, /24 and the file README.";
    expect(paths(scanProse(t))).toEqual([]);
  });
  it("a bare name with a line is a file, but not a web host and port", () => {
    expect(paths(scanProse("see notes.txt:3 and example.com:80 or api.dev:443"))).toEqual(["notes.txt:3"]);
  });
  it("TestScanBareNameInProse", () => {
    // The perf fixture's sentence: a bare name in prose is a candidate;
    // whether it is a file is the host's answer, not the scan's. The
    // guards that keep host names and versions out are TestScanBareNameGuards.
    const t = "I wrote friday-summary.md from what the sub-agent found";
    expect(paths(scanProse(t))).toEqual(["friday-summary.md"]);
    expect(paths(scanProse(t + "."))).toEqual(["friday-summary.md"]);
    expect(parseCand("friday-summary.md")).toMatchObject({ kind: "path", path: "friday-summary.md" });
    expect(parseCand("friday-summary.md", true)).toMatchObject({ kind: "path", path: "friday-summary.md" });
    expect(paths(scanProse("see friday-summary.md, please"))).toEqual(["friday-summary.md"]);
    expect(parseCand("shot.png")).toMatchObject({ kind: "path", path: "shot.png" });
    expect(parseCand("notes.txt:3")).toMatchObject({ kind: "path", path: "notes.txt", line: 3 });
    const parts = splitText("I wrote friday-summary.md from what the sub-agent found");
    expect(parts.map((p) => (typeof p === "string" ? p : "<" + p.raw + ">"))).toEqual([
      "I wrote ",
      "<friday-summary.md>",
      " from what the sub-agent found",
    ]);
  });
  it("TestScanBareNameGuards", () => {
    // Web host names stay out of prose, with or without a port.
    expect(parseCand("example.com")).toBeNull();
    expect(parseCand("api.dev")).toBeNull();
    expect(parseCand("example.com:80")).toBeNull();
    expect(parseCand("api.dev:443")).toBeNull();
    expect(parseCand("example.com", true)).toMatchObject({ kind: "path", path: "example.com" });
    // Versions are not file names.
    expect(parseCand("1.2.3")).toBeNull();
    expect(parseCand("3.14")).toBeNull();
    expect(parseCand("v1.2.3")).toBeNull();
    expect(paths(scanProse("pinned 1.2.3 and 3.14 and v1.2.3"))).toEqual([]);
    // Dotted words are not file names.
    expect(parseCand("Node.js")).toBeNull();
    expect(parseCand("e.g")).toBeNull();
    expect(paths(scanProse("Use Node.js, e.g. and i.e. only"))).toEqual([]);
    // Characters outside a path keep a token out.
    expect(parseCand("shot$.png")).toBeNull();
    expect(parseCand("a;b.png")).toBeNull();
    expect(parseCand("bad name.png")).toBeNull();
    // A bare name with a number for an extension is a numbered entry, not a file.
    expect(parseCand("u.1")).toBeNull();
    expect(parseCand("a.600")).toBeNull();
    expect(paths(scanProse("u.1. a.600."))).toEqual([]);
    // A bare name without an extension is still not a candidate.
    expect(parseCand("README")).toBeNull();
    expect(parseCand("README", true)).toBeNull();
    expect(paths(scanProse("the file README and Makefile"))).toEqual([]);
  });
  it("is capped and each candidate once", () => {
    const many = Array.from({ length: 40 }, (_, i) => `/tmp/f${i}.png`).join(" ");
    expect(scanProse(many + " /tmp/f0.png")).toHaveLength(24);
    expect(paths(scanProse("/a/b.png and /a/b.png"))).toEqual(["/a/b.png"]);
  });
  it("splits a text run around its candidates", () => {
    const parts = splitText("see /tmp/a.png, ok");
    expect(parts.map((p) => (typeof p === "string" ? p : "<" + p.raw + ">"))).toEqual(["see ", "</tmp/a.png>", ", ok"]);
  });
  it("parses one token strictly or loosely", () => {
    expect(parseCand("shot.png")).toMatchObject({ kind: "path", path: "shot.png" });
    expect(parseCand("shot.png", true)).toMatchObject({ kind: "path", path: "shot.png" });
    expect(parseCand("file:///tmp/a.html")).toMatchObject({ kind: "path", path: "/tmp/a.html" });
    expect(parseCand("https://example.com/")).toBeNull();
    expect(parseCand("http://localhost")).toMatchObject({ kind: "url", url: "http://localhost/" });
    expect(parseCand("localhost")).toBeNull(); // a word, without a port
    expect(candKey(parseCand("localhost:80/x")!)).toBe("u:http://localhost/x");
  });
  it("drops a last word still being written", () => {
    const t = "saved to /tmp/sh";
    expect(paths(settled(scanProse(t), t))).toEqual([]);
    expect(paths(settled(scanProse(t + "ot.png "), t + "ot.png "))).toEqual(["/tmp/shot.png"]);
  });
});

describe("detection in a tool's output", () => {
  it("takes loopback URLs anywhere and paths alone on a line", () => {
    const t = "  VITE v5  ready in 300 ms\n  ➜  Local:   http://localhost:5173/\n  ➜  Network: http://192.168.1.5:5173/\n/tmp/out/report.html\nsrc/a.ts:12:4: error TS2304\nwrote 3 files to /tmp/x (done)";
    expect(paths(scanOutput(t))).toEqual(["http://localhost:5173/", "/tmp/out/report.html"]);
  });
});

describe("resolution", () => {
  beforeEach(() => resetAnswers());
  afterEach(() => {
    vi.unstubAllGlobals();
    resetGql();
  });
  it("asks the mutation resolveRefs where the path serves /api/: the route's answer, a Long a number", async () => {
    const calls: any[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      calls.push({ url, body: JSON.parse(String(init.body)) });
      return new Response(JSON.stringify({ data: { dun: { v1: { resolveRefs: { items: [{ ok: true, kind: "app", port: "5173", urlPath: "/", size: null }] } } } } }));
    });
    const c = parseCand("localhost:5173")!;
    want("box", "/w/p", [c]);
    await new Promise((r) => setTimeout(r, 60));
    expect(calls.map((x) => x.url)).toEqual(["/h/box/api/graphql"]);
    expect(calls[0].body.query).toContain("resolveRefs(body: $body)");
    expect(calls[0].body.variables).toEqual({ body: { cwd: "/w/p", items: [{ url: "http://localhost:5173/" }] } });
    expect(answerOf("box", "/w/p", c)).toEqual({ ok: true, kind: "app", port: 5173, urlPath: "/" });
  });
  it("asks the host once per batch and keeps the answers; an older host (404) POST /resolve", async () => {
    const calls: any[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url.endsWith("/api/graphql")) return new Response("404 page not found", { status: 404 });
      calls.push({ url, body: JSON.parse(String(init.body)) });
      return new Response(JSON.stringify({ items: [{ ok: true, kind: "image", path: "/w/p/a.png" }, { ok: false, why: "not found" }, { ok: true, kind: "app", port: 5173, urlPath: "/" }] }));
    });
    const cs = [parseCand("a.png", true)!, parseCand("/nope/x.png")!, parseCand("localhost:5173")!];
    want("box", "/w/p", cs);
    want("box", "/w/p", cs); // asked already: not again
    await new Promise((r) => setTimeout(r, 60));
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/h/box/resolve");
    expect(calls[0].body).toEqual({ cwd: "/w/p", items: [{ path: "a.png" }, { path: "/nope/x.png" }, { url: "http://localhost:5173/" }] });
    expect(answerOf("box", "/w/p", cs[0])?.kind).toBe("image");
    expect(answerOf("box", "/w/p", cs[1])?.ok).toBe(false);
    expect(answerOf("other", "/w/p", cs[0])).toBeUndefined(); // per host
    // A no is forgotten soon: the file may be written next.
    expect(answerOf("box", "/w/p", cs[1], Date.now() + 20_000)).toBeUndefined();
    expect(answerOf("box", "/w/p", cs[0], Date.now() + 20_000)?.ok).toBe(true);
  });
  it("an unreachable host is a no", async () => {
    vi.stubGlobal("fetch", async () => {
      throw new Error("down");
    });
    const c = parseCand("/tmp/a.png")!;
    want("box", "/", [c]);
    await new Promise((r) => setTimeout(r, 60));
    expect(answerOf("box", "/", c)?.ok).toBe(false);
  });
});

describe("rendering", () => {
  beforeEach(() => {
    resetAnswers();
    vi.stubGlobal("fetch", async () => new Promise(() => {})); // never answers: what is not put stays unknown
  });
  afterEach(() => vi.unstubAllGlobals());
  const md = (t: string) => renderToStaticMarkup(<Markdown text={t} cwd="/w/p" host="h" />);
  it("keeps an unresolved candidate as text", () => {
    const h = md("Saved to `/tmp/shot.png` and /tmp/x.png.");
    expect(h).not.toContain("refLink");
    expect(h).toContain("<code>/tmp/shot.png</code>");
  });
  it("makes a resolved one a link, by its kind", () => {
    putAnswer("h", "/w/p", parseCand("/tmp/shot.png", true)!, { ok: true, kind: "image", path: "/tmp/shot.png" });
    putAnswer("h", "/w/p", parseCand("src/a.ts:3")!, { ok: true, kind: "text", path: "/w/p/src/a.ts" });
    putAnswer("h", "/w/p", parseCand("localhost:5173")!, { ok: true, kind: "app", port: 5173, urlPath: "/" });
    const h = md("Saved to `/tmp/shot.png`; see src/a.ts:3 and localhost:5173.");
    expect(h).toContain('class="refLink" data-kind="image"');
    expect(h).toContain("<code>/tmp/shot.png</code></a>");
    expect(h).toContain('data-kind="text" title="Edit /w/p/src/a.ts:3 on h"');
    expect(h).toContain('data-kind="app"');
  });
  it("keeps a path the host will not open as quiet text, with the host's reason", () => {
    putAnswer("h", "/w/p", parseCand("/gone/a.go:3")!, { ok: false, why: "not found", path: "/gone/a.go" });
    putAnswer("h", "/w/p", parseCand("/etc/x.conf")!, { ok: false, why: "outside the session's folders", path: "/etc/x.conf" });
    const h = md("See `/gone/a.go:3` and /etc/x.conf.");
    expect(h).not.toContain("refLink");
    expect(h).toContain('class="refNo"');
    expect(h).toContain("Not found on h</span>");
    expect(h).toContain("Outside this chat&#x27;s folders</span>");
    // An explicit link the host refused is quiet text too: nothing opens it.
    expect(md("[x](/etc/x.conf)")).not.toContain("mdFile");
    // One the host did not answer (an older host) keeps the editor.
    putAnswer("h", "/w/p", parseCand("/w/p/b.go")!, { ok: false, why: "not answered" });
    expect(md("[b](/w/p/b.go)")).toContain("mdFile");
  });
  it("routes an explicit link to localhost through the host, falling back to a new tab", () => {
    expect(md("[app](http://localhost:3000/)")).toContain('target="_blank"');
    putAnswer("h", "/w/p", parseCand("http://localhost:3000/")!, { ok: true, kind: "app", port: 3000, urlPath: "/" });
    expect(md("[app](http://localhost:3000/)")).toContain('data-kind="app"');
  });
  it("shows thumbnails and cards under a message", () => {
    putAnswer("h", "/w/p", parseCand("/tmp/shot.png", true)!, { ok: true, kind: "image", path: "/tmp/shot.png" });
    putAnswer("h", "/w/p", parseCand("out/index.html", true)!, { ok: true, kind: "html", path: "/w/p/out/index.html", size: 2048, proxied: true });
    putAnswer("h", "/w/p", parseCand("localhost:5173")!, { ok: true, kind: "app", port: 5173, urlPath: "/" });
    const t = "Saved `/tmp/shot.png`, `out/index.html` and localhost:5173 ";
    const h = renderToStaticMarkup(<RefStrip text={t} host="h" cwd="/w/p" />);
    expect(h).toContain("imgThumb");
    expect(h).toContain("index.html");
    expect(h).toContain("/w/p/out/index.html · 2.0 KB · open on h");
    expect(h).toContain("localhost:5173");
    // An image the message's ![](…) shows already is not repeated.
    expect(renderToStaticMarkup(<RefStrip text={t} host="h" cwd="/w/p" shown={["/tmp/shot.png"]} />)).not.toContain("imgThumb");
    // In a tool's output: cards only (its images are the card's own grid).
    expect(renderToStaticMarkup(<RefStrip text={"/tmp/shot.png\nhttp://localhost:5173/\n"} host="h" cwd="/w/p" output />)).not.toContain("imgThumb");
  });
});

describe("opening", () => {
  beforeEach(() => {
    resetPorts();
    store.set({ wins: {}, layout: store.get().layout });
  });
  it("opens each kind where it belongs", () => {
    const wins = () => Object.values(store.get().wins);
    act("h", "/w/p", parseCand("out/index.html", true)!, { ok: true, kind: "html", path: "/w/p/out/index.html" });
    expect(wins().find((w) => w.kind === "preview")).toMatchObject({ host: "h", path: "/w/p/out/index.html" });
    act("h", "/w/p", parseCand("localhost:5173/a")!, { ok: true, kind: "app", port: 5173, urlPath: "/a" });
    expect(wins().find((w) => w.kind === "preview" && w.port)).toMatchObject({ port: 5173, urlPath: "/a" });
    act("h", "/w/p", parseCand("src/a.ts:3")!, { ok: true, kind: "text", path: "/w/p/src/a.ts" });
    expect(wins().find((w) => w.kind === "editor")).toMatchObject({ path: "/w/p/src/a.ts" });
    act("h", "/w/p", parseCand("/w/p/bin/x.dat")!, { ok: true, kind: "other", path: "/w/p/bin/x.dat" });
    expect(wins().find((w) => w.kind === "files")).toMatchObject({ root: "/w/p", path: "/w/p/bin" });
    expect(act("h", "/w/p", parseCand("/a.png")!, { ok: true, kind: "image", path: "/a.png" })).toBe(false); // the caller's viewer
    // Opening the same preview again shows the one open.
    const n = wins().length;
    openPreview("h", { port: 5173, urlPath: "/a" });
    expect(wins().length).toBe(n);
  });
  it("roots the files window in the session's folder when it holds the path", () => {
    expect(rootFor("/w/p", "/w/p/a")).toBe("/w/p");
    expect(rootFor("/w/p", "/tmp")).toBe("/tmp");
    expect(rootFor("/w/p/", "/w/pp")).toBe("/w/pp");
  });
  it("remembers a port per host", () => {
    expect(portAllowed("h", 5173)).toBe(false);
    allowPort("h", 5173);
    expect(portAllowed("h", 5173)).toBe(true);
    expect(portAllowed("other", 5173)).toBe(false);
    expect(portAllowed("h", 5174)).toBe(false);
  });
});
