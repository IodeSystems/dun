// @vitest-environment happy-dom
// The phone shell's regions (docs/dun-acp.md "The phone shell"; Carl
// 2026-12-27): a framed screen is bar, tabs?, content, foot?, and nothing
// else; the bar's right icons are search, Info, the panel, in that order;
// one tablist of two or three views, none named the screen's title; the
// content has no header, no toolbar and one scroll owner a view. Rendered
// through Phone with a framed kind's window (frame/kinds.ts): a chat's
// file. happy-dom applies no stylesheet: sizes are shell.css's, read here
// as text.

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { Phone } from "./Phone";
import { Shell, ShellPartsProvider } from "./Shell";
import { framed, isFramed } from "../frame/kinds";
import { resetPlansForTest } from "../plans/plans";
import { resetChatAsksForTest } from "../plans/ChatAsks";
import { setOpenedForTest } from "../artifact/opened";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const files: Record<string, string> = { "/w/site/links.json": "{}" };
globalThis.fetch = (async (url: string) => {
  const u = new URL(String(url), "http://x");
  const p = u.searchParams.get("path");
  if (u.pathname.endsWith("/file") && p && p in files) return new Response(JSON.stringify({ content: files[p], version: "1" }), { status: 200 });
  return new Response("", { status: 404 });
}) as any;

const MAIN = "hz/dun/d0";
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  setOpenedForTest([]);
  resetPlansForTest();
  resetChatAsksForTest();
  const main = newSession("d0", "dun", "/w/site", "hz");
  main.title = "Release note";
  const chatWin: store.Win = { id: "w0", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "d0", cwd: "/w/site" };
  store.set({
    host: "hz",
    hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [main.key]: main },
    wins: { w0: chatWin },
    layout: wm.open(wm.empty, "w0"),
    phone: true,
    popout: null,
    switcher: false,
    mru: ["w0"],
  });
  store.setConnForTest("hz", "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: async (m: string) => (m === "_dun/discuss" ? { agent: 0, started: false } : {}),
    notify: () => {},
  } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});

const openFile = async () => {
  store.openResource(MAIN, { key: "file:/w/site/links.json", kind: "file", name: "links.json", path: "/w/site/links.json", made: "refers to" });
  await act(async () => root.render(<Phone />));
};
const shell = () => host.querySelector<HTMLElement>("[data-shell]")!;
const regions = () => [...shell().children].map((e) => e.getAttribute("data-region"));

describe("a framed screen", () => {
  it("is bar, tabs, content, foot, in that order, and nothing else; Phone draws no bar of its own over it", async () => {
    await openFile();
    expect(regions()).toEqual(["bar", "tabs", "content", "foot"]);
    expect(host.querySelectorAll(".pHead")).toHaveLength(1); // the shell's, not Phone's old one too
  });

  it("the bar: the menu; the parent's light and name, the title; then search, Info and the panel, in that order", async () => {
    await openFile();
    const bar = shell().querySelector("[data-region=bar]")!;
    const labels = [...bar.children].map((e) => e.getAttribute("aria-label") ?? e.querySelector("button")?.getAttribute("aria-label") ?? "");
    expect(labels[0]).toMatch(/^Menu/);
    expect(bar.children[1].className).toBe("shMid");
    expect(labels.slice(2).map((l) => l.replace(/:.*/, ""))).toEqual(["Search windows and sessions", "Info", "This chat's details"]);
    expect(bar.querySelector(".shUp")!.getAttribute("aria-label")).toBe("Up to Release note");
    expect(bar.querySelector(".shUp .dot")).toBeTruthy();
    expect(bar.querySelector(".shTitle")!.textContent).toBe("links.json");
    expect(bar.textContent).not.toContain("/w/site"); // the path is Info's
    expect([...bar.querySelectorAll("button")].map((b) => b.getAttribute("aria-label"))).not.toContain("New session"); // + is the menu's (Q2)
  });

  it("one tablist of two views, none named the title; the chat's composer in the foot under both", async () => {
    await openFile();
    const lists = shell().querySelectorAll("[role=tablist]");
    expect(lists).toHaveLength(1);
    const tabs = [...lists[0].querySelectorAll("[role=tab]")].map((t) => t.textContent);
    expect(tabs).toEqual(["File", "Chat"]);
    expect(tabs).not.toContain("links.json");
    const box = shell().querySelector<HTMLTextAreaElement>("[data-region=foot] form.composer textarea")!;
    expect(box.placeholder).toBe("Ask about links.json…");
    act(() => (lists[0].querySelectorAll<HTMLButtonElement>("[role=tab]")[1]).click());
    expect(shell().querySelector<HTMLTextAreaElement>("[data-region=foot] form.composer textarea")).toBe(box); // the same composer, the same draft
  });

  it("the content: no header, no toolbar, one scroll owner a view; the version line its first line; every view mounted", async () => {
    await openFile();
    const content = shell().querySelector("[data-region=content]")!;
    expect(content.querySelector("header, [role=toolbar], .resLine, .resTabs, .artTabs")).toBeNull();
    const panels = [...content.querySelectorAll<HTMLElement>("[role=tabpanel]")];
    expect(panels).toHaveLength(2);
    for (const p of panels) expect(p.querySelectorAll(".shScroll, .log").length).toBe(1);
    const page = panels[0].querySelector(".shScroll")!;
    expect(page.firstElementChild!.className).toBe("shMeta");
    expect(page.firstElementChild!.textContent).toBe("named in the main chat · read-only until you ask about it");
    expect(panels[1].hidden).toBe(true); // mounted, not shown
    expect(panels[1].querySelector(".log .logHead .shMeta")).toBeTruthy(); // the chat's log starts with the version line too
  });

  it("Info: the path and Reload; the relay's note only through the relay", async () => {
    await openFile();
    const info = shell().querySelector<HTMLButtonElement>("[data-region=bar] button[aria-label^=Info]")!;
    await act(async () => info.click());
    const menu = document.querySelector("[role=menu]")!;
    expect(menu.textContent).toContain("/w/site/links.json");
    expect([...menu.querySelectorAll("[role=menuitem]")].map((b) => b.textContent)).toContain("Reload" + "Read it again");
    expect(menu.textContent).not.toContain("snapshot");
  });

  it("a proposal is not framed yet: it keeps Phone's old bar (phase b)", async () => {
    store.openResource(MAIN, { key: "ask:pa1", kind: "proposal", name: "the post", ask: { id: "pa1", host: "hz" } as any });
    await act(async () => root.render(<Phone />));
    expect(host.querySelector("[data-shell]")).toBeNull();
    expect(host.querySelector(".pHead .pTitle")!.textContent).toBe("the post");
  });
});

describe("the shell", () => {
  it("a 120-character title is one line, its parent's name gives way first, and the icons stay", () => {
    const title = "x".repeat(120);
    act(() =>
      root.render(
        <div className="phone">
          <ShellPartsProvider parts={{ menu: <button aria-label="Menu" />, search: <button aria-label="Search" />, panel: () => <button aria-label="Panel" /> }}>
            <Shell title={title} parent={{ name: "the main chat", dot: "idle", up: () => {} }} panel="k" info={[{ kind: "info", label: "", node: "where" }]}>
              <p>body</p>
            </Shell>
          </ShellPartsProvider>
        </div>,
      ),
    );
    const bar = shell().querySelector("[data-region=bar]")!;
    expect(bar.querySelector(".shTitle")!.textContent).toBe(title);
    expect(bar.querySelectorAll("button[aria-label=Search], button[aria-label=Panel], button[aria-label^=Info]")).toHaveLength(3);
    expect(regions()).toEqual(["bar", "content"]); // no views, no foot: no tabs, no foot region
    const css = readFileSync("src/phone/shell.css", "utf8"); // vitest runs in desk/
    const rule = (sel: string) => css.slice(css.indexOf(sel + " {"), css.indexOf("}", css.indexOf(sel + " {")));
    expect(rule(".shTitle")).toContain("white-space: nowrap");
    expect(rule(".shTitle")).toContain("text-overflow: ellipsis");
    expect(rule(".shUp")).toContain("flex: 0 1000 auto"); // shrinks a thousand times faster than the title
    expect(rule(".shTitle")).toContain("flex: 0 1 auto");
  });

  it("the sizes are tokens: bar 44, tabs 40, the composer's row 44, the action bar 56, rows 28 and 40, a target 44; the keyboard up hides the tabs", () => {
    const css = readFileSync("src/phone/shell.css", "utf8");
    for (const t of ["--ph-bar: 44px", "--ph-tabs: 40px", "--ph-crow: 44px", "--ph-act: 56px", "--row-1: 28px", "--row-2: 40px", "--hit: 44px"]) expect(css).toContain(t);
    expect(css).toContain(".phone.kb .shTabs { display: none; }");
    expect(css).toMatch(/@media \(orientation: landscape\) and \(max-height: 500px\) \{\s*\.shTabs \{ display: none; \}/);
    expect(css).not.toMatch(/dashed|border(-\w+)?:\s*[^0n\s]/);
  });

  it("every window kind has an entry in framed; a chat's file is framed, a proposal and a chat are not", () => {
    expect(Object.keys(framed).sort()).toEqual(["agent", "artifact", "browser", "debug", "devices", "editor", "files", "host", "hostsec", "newhost", "overview", "plans", "preview", "recent", "session", "terminal", "tool", "usage"]);
    expect(isFramed({ id: "r", kind: "artifact", host: "hz", ask: "", n: -1, of: MAIN, path: "/w/a.md" } as any)).toBe(true);
    expect(isFramed({ id: "r", kind: "artifact", host: "hz", ask: "pa1", n: -1, of: MAIN } as any)).toBe(false);
    expect(isFramed({ id: "w0", kind: "session" } as any)).toBe(false);
  });
});
