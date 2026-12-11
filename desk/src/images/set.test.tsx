import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it } from "vitest";
import { applyUpdate, newSession, type Session } from "../session";
import { resetPolicy } from "./policy";
import { back, clampIndex, entryKey, findIn, gridCols, itemImages, markdownImages, navigate, neighbours, pick, rescope, sessionImages, type Mode, type SetEntry } from "./set";

// The components import the store (through openFile), which wants a browser.
(globalThis as any).location ??= { host: "test", href: "http://test/" };
const mem = new Map<string, string>();
(globalThis as any).localStorage ??= {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
};
const { ImageStrip } = await import("./ImageStrip");

const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";
const img = (data: string) => ({ type: "image", mimeType: "image/png", data });
const names = (set: SetEntry[]) => set.map((e) => (e.img.kind === "path" ? e.img.path : e.img.kind === "url" ? e.img.url : "data:" + e.img.data.slice(-6)));

/** A session: a card with two image blocks and a path; a message with a
 *  Markdown image, a link to a web image and an image block; a card with
 *  none; the person's image; a card with a remote resource_link. */
function session(): Session {
  let s = newSession("s", "a", "/w", "h");
  s = applyUpdate(s, {
    sessionUpdate: "tool_call",
    toolCallId: "t1",
    title: "shots",
    status: "completed",
    content: [
      { type: "content", content: img(PNG + "A1") },
      { type: "content", content: img(PNG + "A2") },
      { type: "content", content: { type: "text", text: "[image image/png 4KB → /tmp/dun-x/mcp-out/p.png]\n" } },
    ],
  });
  s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "See ![plan](plan.png) and [photo](https://u.org/a.jpg), not `![x](/no.png)`:\n\n```\n![y](/no2.png)\n```\n" } });
  s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: img(PNG + "M1") });
  s = applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "t2", title: "ls", status: "completed", content: [{ type: "content", content: { type: "text", text: "a.txt" } }] });
  s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: img(PNG + "U1") });
  s = applyUpdate(s, {
    sessionUpdate: "tool_call",
    toolCallId: "t3",
    title: "fetch",
    status: "completed",
    content: [{ type: "content", content: { type: "resource_link", uri: "https://u.org/r.png", name: "r.png" } }],
  });
  return s;
}

describe("the set of a card or message", () => {
  it("reads a message's Markdown images and links to web images, not code", () => {
    const r = markdownImages("![a](x.png) [b](https://u.org/b.webp?s=1) [c](https://u.org/page) `![d](/d.png)` ![e](<sp ace.png> \"t\") ![f](data:image/png;base64," + PNG + ")", "/w");
    expect(r).toEqual([
      { kind: "path", path: "/w/x.png", name: "a" },
      { kind: "url", url: "https://u.org/b.webp?s=1" },
      { kind: "path", path: "/w/sp ace.png", name: "e" },
      { kind: "data", mime: "image/png", data: PNG, name: "f" },
    ]);
    expect(markdownImages("no images here", "/w")).toEqual([]);
  });
  it("is a card's blocks then its guessed paths (quiet); a message's text then its blocks", () => {
    const s = session();
    const t1 = itemImages(s.items[0], s.tools.t1, s.cwd, "h", 0);
    expect(names(t1)).toEqual(["data:" + PNG.slice(-4) + "A1", "data:" + PNG.slice(-4) + "A2", "/tmp/dun-x/mcp-out/p.png"]);
    expect(t1.map((e) => !!e.quiet)).toEqual([false, false, true]);
    const m = itemImages(s.items[1], undefined, s.cwd, "h", 1);
    expect(names(m)).toEqual(["/w/plan.png", "https://u.org/a.jpg", "data:" + PNG.slice(-4) + "M1"]);
    expect(itemImages(s.items[2], s.tools.t2, s.cwd, "h", 2)).toEqual([]);
    // The same item asks again: the same array (rows are memoized on it).
    expect(itemImages(s.items[0], s.tools.t1, s.cwd, "h", 0)).toBe(t1);
  });
});

describe("every image in the session", () => {
  it("is in log order, across cards and messages, rendered or not", () => {
    const s = session();
    const all = sessionImages(s);
    expect(all.map((e) => e.at)).toEqual([0, 0, 0, 1, 1, 1, 3, 4]);
    expect(names(all).slice(-2)).toEqual(["data:" + PNG.slice(-4) + "U1", "https://u.org/r.png"]);
    expect(all.every((e) => e.host === "h")).toBe(true);
  });
  it("keeps the image shown when the set changes, and finds it by place first", () => {
    const s = session();
    const all = sessionImages(s);
    const msg = itemImages(s.items[1], undefined, s.cwd, "h", 1);
    // The message's 3rd image is the session's 6th; and back.
    expect(rescope(msg, 2, all)).toBe(5);
    expect(rescope(all, 5, msg)).toBe(2);
    // One not in the card: the fallback.
    expect(rescope(all, 7, msg, 1)).toBe(1);
    // A thumbnail outside a log (at -1) is found by its bytes.
    expect(rescope([{ img: all[6].img, host: "h", at: -1 }], 0, all)).toBe(6);
    // The same image twice: the one at its own place.
    const twice: SetEntry[] = [
      { img: { kind: "path", path: "/a.png" }, host: "h", at: 1 },
      { img: { kind: "path", path: "/a.png" }, host: "h", at: 5 },
    ];
    expect(findIn(twice, { kind: "path", path: "/a.png" }, "h", 5)).toBe(1);
    expect(findIn(twice, { kind: "path", path: "/a.png" }, "h")).toBe(0);
    expect(findIn(twice, { kind: "path", path: "/a.png" }, "other")).toBe(-1);
    expect(entryKey(twice[0])).not.toBe(entryKey(twice[1]));
  });
});

describe("navigation", () => {
  it("stops at the ends", () => {
    expect(navigate(0, 5, "prev")).toBe(0);
    expect(navigate(4, 5, "next")).toBe(4);
    expect(navigate(2, 5, "next")).toBe(3);
    expect(navigate(2, 5, "first")).toBe(0);
    expect(navigate(2, 5, "last")).toBe(4);
    expect(navigate(0, 0, "last")).toBe(0);
    expect(clampIndex(9, 3)).toBe(2);
    expect(clampIndex(-1, 3)).toBe(0);
  });
  it("loads the neighbours ahead, inside the set", () => {
    expect(neighbours(0, 3)).toEqual([1]);
    expect(neighbours(1, 3)).toEqual([0, 2]);
    expect(neighbours(0, 1)).toEqual([]);
  });
});

describe("comparing", () => {
  it("picks the second image, not the first; Esc returns to the one image, then closes", () => {
    const view: Mode = { kind: "view" };
    expect(pick(view, 0, 2, 5)).toBe(view); // not picking
    const p: Mode = { kind: "pick" };
    expect(pick(p, 1, 1, 5)).toBe(p); // itself
    expect(pick(p, 1, 9, 5)).toBe(p); // past the end
    const c = pick(p, 1, 3, 5);
    expect(c).toEqual({ kind: "compare", a: 1, b: 3, view: "side" });
    expect(back(c)).toEqual({ kind: "view" });
    expect(back(p)).toEqual({ kind: "view" });
    expect(back(view)).toBeNull();
  });
});

describe("the grid", () => {
  beforeEach(() => resetPolicy());
  const data = (n: number) => Array.from({ length: n }, (_, i) => ({ kind: "data" as const, mime: "image/png", data: PNG + i }));
  it("has one image a thumbnail, two or more a grid", () => {
    expect(gridCols(1)).toBe(1);
    expect(gridCols(2)).toBe(2);
    expect(gridCols(4)).toBe(2);
    expect(gridCols(7)).toBe(3);
    expect(gridCols(7, true)).toBe(2);
    const one = renderToStaticMarkup(<ImageStrip imgs={data(1)} host="h" />);
    expect(one).toContain('class="imgStrip"');
    expect(one).toContain('class="imgThumb waiting"');
    const two = renderToStaticMarkup(<ImageStrip imgs={data(2)} host="h" />);
    expect(two).toContain('class="imgGrid" style="--cols:2"');
    expect((two.match(/class="imgThumb cell waiting"/g) ?? []).length).toBe(2);
    const many = renderToStaticMarkup(<ImageStrip imgs={data(7)} host="h" />);
    expect((many.match(/class="imgThumb cell/g) ?? []).length).toBe(4);
    expect(many).toContain('style="--cols:2"'); // four shown, two by two
    expect(many).toContain("Show 3 more");
  });
  it("shows a web image not allowed as its placeholder cell, nothing loaded", () => {
    const h = renderToStaticMarkup(<ImageStrip imgs={[...data(1), { kind: "url", url: "https://u.org/a.png" }]} host="h" />);
    expect(h).toContain('class="imgGate cell"');
    expect(h).toContain("from <span class=\"mono\">u.org</span>");
    expect(h).not.toContain("<img");
  });
});
