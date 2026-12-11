import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it } from "vitest";
import { applyUpdate, newSession, partText } from "../session";
import { allowDomain, allowSession, loadOnce, policy, remoteAllowed, resetPolicy } from "./policy";
import { blockImage, dataURLImage, imagePaths, MAX_PATHS, refName } from "./ref";

// The components import the store (through openFile), which wants a browser.
(globalThis as any).location ??= { host: "test", href: "http://test/" };
const mem = new Map<string, string>();
(globalThis as any).localStorage ??= {
  getItem: (k: string) => mem.get(k) ?? null,
  setItem: (k: string, v: string) => void mem.set(k, v),
  removeItem: (k: string) => void mem.delete(k),
};
const { Markdown } = await import("../markdown/Markdown");
const { ToolParts, toolImages } = await import("../tools/ToolCard");
const { ImageScope } = await import("./Thumb");
const md = (t: string, scope = "") =>
  renderToStaticMarkup(
    <ImageScope.Provider value={scope}>
      <Markdown text={t} cwd="/w/p" host="h" />
    </ImageScope.Provider>,
  );

const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";

describe("image paths in a tool's output", () => {
  it("reads dun's mcp.call label", () => {
    const t = "https://example.com/ — Example (3324x1528)\n[image image/png 4.4MB → /var/folders/x1/T/dun-abc/mcp-out/browser_screenshot-2.png]\n";
    expect(imagePaths(t)).toEqual(["/var/folders/x1/T/dun-abc/mcp-out/browser_screenshot-2.png"]);
    // Two on a line, and one that is not an image (audio) or not absolute.
    expect(imagePaths("[image image/jpeg 12KB → /a/b.jpg] and [image image/webp 3KB → /a/c.webp]")).toEqual(["/a/b.jpg", "/a/c.webp"]);
    expect(imagePaths("[audio audio/wav 1MB → /a/b.wav]")).toEqual([]);
    expect(imagePaths("[image image/png 1KB → rel/b.png]")).toEqual([]);
  });
  it("reads dun's readfile line", () => {
    const t = "/var/folders/x1/T/dun-abc/mcp-out/browser_screenshot-2.png: image/png, 3324×1528, 4.4MB → image/jpeg, 2048×941, 366.7KB (scaled to the model's edge)";
    expect(imagePaths(t)).toEqual(["/var/folders/x1/T/dun-abc/mcp-out/browser_screenshot-2.png"]);
  });
  it("takes an absolute path alone on its line, once", () => {
    expect(imagePaths("wrote\n/tmp/out/chart.svg\n  /tmp/out/a.GIF  \nfile:///tmp/x.jpeg\n/tmp/out/chart.svg")).toEqual(["/tmp/out/chart.svg", "/tmp/out/a.GIF", "/tmp/x.jpeg"]);
  });
  it("leaves a path inside other text alone", () => {
    for (const t of [
      'import logo from "/assets/logo.png";',
      "  src: '/static/a.png',",
      "see /tmp/a.png for the chart",
      "cp /tmp/a.png /tmp/b.png",
      "<img src=/x.png>",
      "logo.png",
      "./rel/a.png",
      "/tmp/a.png.bak",
      "/tmp/notes.txt",
      "     12→/tmp/a.png",
    ]) {
      expect(imagePaths(t), t).toEqual([]);
    }
  });
  it("takes at most MAX_PATHS", () => {
    const t = Array.from({ length: 80 }, (_, i) => `/tmp/i${i}.png`).join("\n");
    expect(imagePaths(t)).toHaveLength(MAX_PATHS);
  });
});

describe("image content blocks", () => {
  it("reads image blocks, resources and links", () => {
    expect(blockImage({ type: "image", mimeType: "image/png", data: PNG })).toEqual({ kind: "data", mime: "image/png", data: PNG });
    expect(blockImage({ type: "image", mimeType: "text/html", data: PNG })).toBeNull(); // not an image type
    expect(blockImage({ type: "image", mimeType: "image/png", uri: "file:///w/a.png" })).toEqual({ kind: "path", path: "/w/a.png", name: undefined });
    expect(blockImage({ type: "resource", resource: { uri: "file:///w/s.png", mimeType: "image/png", blob: PNG } })).toEqual({ kind: "data", mime: "image/png", data: PNG, name: "s.png" });
    expect(blockImage({ type: "resource", resource: { uri: "file:///w/s.png", mimeType: "image/png" } })).toEqual({ kind: "path", path: "/w/s.png", name: "s.png" });
    expect(blockImage({ type: "resource", resource: { uri: "file:///w/a.ts", mimeType: "text/plain", text: "x" } })).toBeNull();
    expect(blockImage({ type: "resource", resource: { uri: "attachment:///a.png", mimeType: "image/png", blob: PNG } })).toBeNull(); // the person's attachment: named
    expect(blockImage({ type: "resource_link", uri: "https://x.dev/a.jpg?s=1", name: "a" })).toEqual({ kind: "url", url: "https://x.dev/a.jpg?s=1", name: "a" });
    expect(blockImage({ type: "resource_link", uri: "file:///w/b.webp", name: "b.webp", mimeType: "image/webp" })).toEqual({ kind: "path", path: "/w/b.webp", name: "b.webp" });
    expect(blockImage({ type: "resource_link", uri: "https://x.dev/page", name: "p" })).toBeNull();
    expect(blockImage({ type: "resource_link", uri: "javascript:alert(1)//.png", name: "p" })).toBeNull();
    expect(blockImage({ type: "text", text: "/a.png" })).toBeNull();
  });
  it("takes data: URLs of image types only", () => {
    expect(dataURLImage("data:image/png;base64," + PNG)).toEqual({ kind: "data", mime: "image/png", data: PNG });
    expect(dataURLImage("data:text/html;base64,PHNjcmlwdD4=")).toBeNull();
    expect(dataURLImage("data:image/png,notbase64")).toBeNull();
  });
  it("names an image by its file", () => {
    expect(refName({ kind: "path", path: "/a/b/shot.png" })).toBe("shot.png");
    expect(refName({ kind: "url", url: "https://u.org/w/Mona%20Lisa.jpg?x=1" })).toBe("Mona Lisa.jpg");
    expect(refName({ kind: "data", mime: "image/png", data: PNG })).toBe("image");
  });
  it("keeps a tool call's image as a part, a message's on its item", () => {
    let s = newSession("s", "a", "/w");
    s = applyUpdate(s, {
      sessionUpdate: "tool_call",
      toolCallId: "t",
      title: "browser_screenshot",
      status: "completed",
      content: [
        { type: "content", content: { type: "image", mimeType: "image/png", data: PNG } },
        { type: "content", content: { type: "text", text: "https://x.dev — X" } },
      ],
    });
    expect(s.tools.t.content).toEqual([{ type: "image", img: { kind: "data", mime: "image/png", data: PNG } }, { type: "text", text: "https://x.dev — X" }]);
    expect(partText(s.tools.t.content[0])).toBe("🖼 image");
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "Here:\n" } });
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: { type: "image", mimeType: "image/png", data: PNG } });
    s = applyUpdate(s, { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "done" } });
    const last = s.items[s.items.length - 1];
    expect(last).toEqual({ kind: "agent", text: "Here:\ndone", images: [{ kind: "data", mime: "image/png", data: PNG }] });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: { type: "image", mimeType: "image/jpeg", data: PNG } });
    expect(s.items[s.items.length - 1]).toEqual({ kind: "user", text: "", images: [{ kind: "data", mime: "image/jpeg", data: PNG }] });
  });
});

describe("rendering", () => {
  beforeEach(() => resetPolicy());
  it("shows a tool call's image block and the paths its output names", () => {
    const parts = [
      { type: "image" as const, img: { kind: "data" as const, mime: "image/png", data: PNG } },
      { type: "text" as const, text: "[image image/png 4.4MB → /tmp/dun-a/mcp-out/s.png]\n/tmp/dun-a/mcp-out/s.png\nok" },
    ];
    const imgs = toolImages(parts);
    expect(imgs.blocks).toHaveLength(1);
    expect(imgs.paths).toEqual([{ kind: "path", path: "/tmp/dun-a/mcp-out/s.png" }]);
    const h = renderToStaticMarkup(<ToolParts parts={parts} cwd="/w" host="h" />);
    expect((h.match(/class="imgThumb cell waiting"/g) ?? []).length).toBe(2); // loaded when on screen; two are a grid
    expect(h).toContain('class="imgGrid" style="--cols:2"');
    expect(h).toContain("🖼 s.png");
  });
  it("folds many images behind Show more", () => {
    const text = Array.from({ length: 9 }, (_, i) => `/tmp/i${i}.png`).join("\n");
    const h = renderToStaticMarkup(<ToolParts parts={[{ type: "text", text }]} cwd="/w" host="h" />);
    expect((h.match(/class="imgThumb/g) ?? []).length).toBe(4);
    expect(h).toContain("Show 5 more");
  });
  it("shows data: and host images in a message, and gates the web's", () => {
    const h = md(`![dot](data:image/png;base64,${PNG}) ![plan](/w/p/plan.svg) ![m](https://upload.wikimedia.org/m.jpg) ![x](data:text/html;base64,PHA+)`);
    expect(h).toContain("🖼 dot");
    expect(h).toContain('title="/w/p/plan.svg — click to view"');
    expect(h).toMatch(/class="imgGate" title="https:\/\/upload.wikimedia.org\/m.jpg".*from <span class="mono">upload.wikimedia.org<\/span>/s);
    expect(h).not.toMatch(/<img/); // nothing loads before it is on screen; the web's not at all
    expect(h).toContain('<span class="mdDead">🖼 x</span>');
  });
  it("puts a preview beside a link to a web image", () => {
    const h = md("[photo](https://upload.wikimedia.org/a.jpg) and [page](https://upload.wikimedia.org/wiki)");
    expect((h.match(/class="imgPeek"/g) ?? []).length).toBe(1);
  });
});

describe("the web's images", () => {
  beforeEach(() => resetPolicy());
  it("loads none by itself", () => {
    expect(remoteAllowed("https://upload.wikimedia.org/a.jpg", "s1")).toBe(false);
  });
  it("loads one the person loaded, a site they allow, a session they allow", () => {
    loadOnce("https://a.dev/1.png");
    expect(remoteAllowed("https://a.dev/1.png", "")).toBe(true);
    expect(remoteAllowed("https://a.dev/2.png", "")).toBe(false);
    allowDomain("upload.wikimedia.org");
    expect(remoteAllowed("https://upload.wikimedia.org/b.jpg", "")).toBe(true);
    expect(remoteAllowed("https://evil.wikimedia.org.example/b.jpg", "")).toBe(false);
    allowSession("host/agent/s1");
    expect(remoteAllowed("https://other.dev/x.png", "host/agent/s1")).toBe(true);
    expect(remoteAllowed("https://other.dev/x.png", "host/agent/s2")).toBe(false);
    expect(JSON.parse(localStorage.getItem("dun-acp.images.remote")!)).toEqual(policy());
  });
  it("renders the image once its site is allowed", () => {
    allowDomain("upload.wikimedia.org");
    const h = md("![m](https://upload.wikimedia.org/m.jpg)");
    expect(h).not.toContain("imgGate");
    expect(h).toContain('class="imgThumb waiting"');
    const g = md("![m](https://x.dev/m.jpg)", "k1");
    expect(g).toContain("All in this session");
    allowSession("k1");
    expect(md("![m](https://x.dev/m.jpg)", "k1")).not.toContain("imgGate");
  });
});
