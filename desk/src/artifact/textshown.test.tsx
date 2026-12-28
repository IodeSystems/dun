// @vitest-environment happy-dom
// A proposed text shows by its type (kind.ts, TextShown.tsx; docs/decisions.md
// "Proposals show a text by its type", Carl 2026-12-27): a page drawn in the
// sandboxed frame with no network, Markdown rendered, an SVG as an image,
// anything else as it is; Source shows the text. The same in a proposal,
// a review's proposal and the artifact window.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import * as wm from "../wm";
import { ProposalDoc, resetSeenForTest } from "../plans/ProposalDoc";
import { resetPlansForTest, setPlansForTest, toAsk } from "../plans/plans";
import { PAGE_CSP, pageDoc } from "../preview/frame";
import { ArtifactWin } from "./ArtifactWin";
import { textKind } from "./kind";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

const PAGE = "<!DOCTYPE html><html><body><h1>Hello</h1></body></html>";
const SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>';
const arts = [
  { label: "page.html", name: "page.html", text: PAGE },
  { label: "notes.md", name: "notes.md", text: "# Notes\n\n<b>raw</b>" },
  { label: "logo.svg", name: "logo.svg", text: SVG },
  { label: "main.go", name: "main.go", text: "package main" },
];
const row = (more: object = {}) => ({ id: "pa_1", session: "d1", agent: "dun", sessionId: "d1", cwd: "/w/site", step: "5", goal: "Launch", kind: "approve", question: "Q", use: "the site", artifacts: arts, at: "2026-12-27T10:00:00Z", ...more });

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-27T10:01:00Z"));
  resetPlansForTest();
  resetSeenForTest();
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const btn = (el: Element, t: string) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t);

/** The four texts as el shows them: a frame, rendered Markdown, an image, a pre. */
function expectByType(el: Element) {
  const f = el.querySelector<HTMLIFrameElement>("iframe.pgFrame")!;
  expect(f).toBeTruthy();
  const sb = f.getAttribute("sandbox")!.split(" ");
  expect(sb).toContain("allow-scripts");
  expect(sb).not.toContain("allow-same-origin");
  const doc = f.getAttribute("srcdoc")!;
  expect(doc).toContain(`<meta http-equiv="Content-Security-Policy" content="${PAGE_CSP}">`);
  expect(doc.startsWith("<!DOCTYPE html><meta http-equiv")).toBe(true); // the policy before the page, after its doctype
  expect(doc).toContain("<h1>Hello</h1>");
  expect(el.querySelector("[aria-label='notes.md'] .md h1")!.textContent).toBe("Notes");
  expect(el.querySelector("[aria-label='notes.md'] b")).toBeNull(); // raw HTML is not drawn
  const img = el.querySelector<HTMLImageElement>("img.obImg")!;
  expect(img.getAttribute("src")).toBe("data:image/svg+xml;charset=utf-8," + encodeURIComponent(SVG));
  expect(el.querySelector("svg")).toBeNull(); // never inline
  expect(el.querySelector("pre[aria-label='main.go']")!.textContent).toBe("package main");
}

describe("a text's kind", () => {
  it("is by MIME type, else extension; else text", () => {
    expect(["a.html", "a.HTM", "a.md", "a.markdown", "a.svg", "a.go", "reply", "", undefined].map((n) => textKind(n))).toEqual(["html", "html", "markdown", "markdown", "svg", "text", "text", "text", "text"]);
    expect(textKind("a.txt", "text/html; charset=utf-8")).toBe("html");
    expect(textKind("a.html", "application/octet-stream")).toBe("html");
  });
  it("a page's srcdoc: the policy first, a page with no doctype too", () => {
    expect(pageDoc("<p>x</p>").startsWith('<meta http-equiv="Content-Security-Policy"')).toBe(true);
    expect(PAGE_CSP).toBe("default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; form-action 'none'; base-uri 'none'");
  });
});

describe("a proposal's texts", () => {
  it("show by their type; Source shows the text, and back", () => {
    act(() => root.render(<ProposalDoc a={toAsk("hz", row())!} />));
    expectByType(host);
    const page = host.querySelectorAll(".obTextArt")[0];
    act(() => btn(page, "Source")!.click());
    expect(page.querySelector("iframe")).toBeNull();
    expect(page.querySelector("pre.obText")!.textContent).toBe(PAGE);
    act(() => btn(page, "Page")!.click());
    expect(page.querySelector("iframe.pgFrame")).toBeTruthy();
    const svg = host.querySelectorAll(".obTextArt")[2];
    act(() => btn(svg, "Source")!.click());
    expect(svg.querySelector("pre.obText")!.textContent).toBe(SVG);
    expect(btn(host.querySelectorAll(".obTextArt")[3], "Source")).toBeUndefined(); // a .go file: as it is, nothing to toggle
  });

  it("the frame fits the page's height, from the page's own message only", () => {
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ artifacts: [arts[0]] }))!} />));
    const f = host.querySelector<HTMLIFrameElement>("iframe.pgFrame")!;
    const box = host.querySelector<HTMLElement>(".pgBox")!;
    act(() => void window.dispatchEvent(new MessageEvent("message", { data: { dunPageHeight: 321 } }))); // not from the frame
    expect(box.style.getPropertyValue("--pg-h")).toBe("");
    act(() => void window.dispatchEvent(new MessageEvent("message", { data: { dunPageHeight: 321 }, source: f.contentWindow })));
    expect(box.style.getPropertyValue("--pg-h")).toBe("321px");
  });

  it("a review's proposal: each text folded, by its type", () => {
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ review: { kind: "skills", session: "s", items: arts.map((x, i) => ({ n: i + 1, title: x.name })) } }))!} />));
    expect(host.querySelectorAll("details > summary")).toHaveLength(4); // the review's form: each text folded under its name
    expectByType(host);
  });
});

describe("the artifact window", () => {
  it("shows each text by its type", () => {
    setPlansForTest("hz", { asks: [row()] });
    const el = document.createElement("div");
    const r = createRoot(el);
    for (const [n, x] of arts.entries()) {
      act(() => r.render(<ArtifactWin win={{ id: "a" + n, kind: "artifact", host: "hz", ask: "pa_1", n, name: x.name } as any} />));
      if (n === 0) {
        const f = el.querySelector<HTMLIFrameElement>("iframe.pgFrame")!;
        expect(f.getAttribute("sandbox")).not.toContain("allow-same-origin");
        expect(f.getAttribute("srcdoc")).toContain(PAGE_CSP);
        act(() => btn(el, "Source")!.click());
        expect(el.querySelector(".docText")!.textContent).toBe(PAGE);
      }
      if (n === 1) expect(el.querySelector(".docBody .md h1")!.textContent).toBe("Notes");
      if (n === 2) expect(el.querySelector("img.obImg")).toBeTruthy();
      if (n === 3) expect(el.querySelector("pre.docText")!.textContent).toBe("package main");
    }
    act(() => r.unmount());
  });
});
