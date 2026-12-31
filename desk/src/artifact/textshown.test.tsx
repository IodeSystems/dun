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
import { looksMarkdown, textKind } from "./kind";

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

  it("inline its frame fits the page, no fillPage; a drag of its grip sets the height, and a later measurement does not snap it back", () => {
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ artifacts: [{ label: "drag.html", name: "drag.html", text: PAGE }] }))!} />));
    const f = host.querySelector<HTMLIFrameElement>("iframe.pgFrame")!;
    const box = host.querySelector<HTMLElement>(".pgBox")!;
    expect(box.closest(".fillPage")).toBeNull();
    act(() => void window.dispatchEvent(new MessageEvent("message", { data: { dunPageHeight: 300 }, source: f.contentWindow })));
    f.getBoundingClientRect = () => ({ height: 300 }) as DOMRect;
    const grip = host.querySelector<HTMLElement>(".pgGrip")!;
    act(() => void grip.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, clientY: 100, pointerId: 1 })));
    act(() => void grip.dispatchEvent(new PointerEvent("pointermove", { bubbles: true, clientY: 350, pointerId: 1 })));
    act(() => void grip.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, clientY: 350, pointerId: 1 })));
    expect(box.classList.contains("dragged")).toBe(true);
    expect(box.style.getPropertyValue("--pg-drag")).toBe("550px");
    act(() => void window.dispatchEvent(new MessageEvent("message", { data: { dunPageHeight: 900 }, source: f.contentWindow })));
    expect(box.style.getPropertyValue("--pg-drag")).toBe("550px"); // the drag wins
    expect(box.classList.contains("dragged")).toBe(true);
    // No lower than 8rem.
    act(() => void grip.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, clientY: 500, pointerId: 1 })));
    act(() => void grip.dispatchEvent(new PointerEvent("pointermove", { bubbles: true, clientY: 0, pointerId: 1 })));
    expect(box.style.getPropertyValue("--pg-drag")).toBe("128px");
    act(() => void grip.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, pointerId: 1 })));
    // Drawn again (the chat scrolled it away and back): the drag is kept.
    act(() => root.render(<></>));
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ artifacts: [{ label: "drag.html", name: "drag.html", text: PAGE }] }))!} />));
    expect(host.querySelector<HTMLElement>(".pgBox")!.style.getPropertyValue("--pg-drag")).toBe("128px");
  });

  it("on a phone the page's name opens its window, which the page fills", () => {
    store.set({ phone: true });
    setPlansForTest("hz", { asks: [row({ artifacts: [arts[0]] })] });
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ artifacts: [arts[0]] }))!} />));
    act(() => btn(host, "page.html")!.click());
    const w = Object.values(store.get().wins).find((x) => x.kind === "artifact") as any;
    expect(w).toMatchObject({ kind: "artifact", host: "hz", ask: "pa_1", n: 0 });
    act(() => root.render(<ArtifactWin win={w} />));
    expect(host.querySelector(".artWin.fillPage .pgBox iframe.pgFrame")).toBeTruthy();
  });

  it("a review's proposal: each text folded, by its type", () => {
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ review: { kind: "skills", session: "s", items: arts.map((x, i) => ({ n: i + 1, title: x.name })) } }))!} />));
    expect(host.querySelectorAll("details > summary")).toHaveLength(4); // the review's form: each text folded under its name
    expectByType(host);
  });
});

// A proposed text's MIME type (docs/decisions.md "A proposed text carries
// its MIME type", Carl 2026-12-28): the mime wins, else the extension;
// with neither, Markdown structure is drawn as Markdown, with Source.
const PR = "## PR 12\n\nFixes the login redirect.\n\n- the cookie path\n- a test";
describe("a text's MIME type and the sniff", () => {
  it("the mime wins over the extension and the sniff", () => {
    expect(textKind("notes.md", "text/plain", "# x")).toBe("text");
    expect(textKind("PR description", "text/markdown", "plain words")).toBe("markdown");
    expect(textKind("Reply to Sam", "text/plain", PR)).toBe("text");
    expect(textKind("q.sql", undefined, "# x")).toBe("text"); // an extension says text: no sniff
    expect(textKind("Lumen 0.5", undefined, PR)).toBe("markdown"); // "0.5" is no extension
    expect(textKind("Makefile")).toBe("text"); // a file, no text given: never sniffed
  });
  it("sniffs Markdown structure", () => {
    for (const t of ["# Notes", "x\n## Plan\ny", "- a\n- b", "* a\n* b", "1. a\n2. b", "```\ncode\n```", "see [the PR](https://x/1)", "it is **done**"]) expect(looksMarkdown(t), t).toBe(true);
  });
  it("prose stays plain", () => {
    for (const t of [
      "The 5* hotel is booked; the *other* one is not.",
      "Thanks, see you Friday.\n\n-- \nCarl Taylor\niode systems",
      "Hi Sam,\n\n- one point only\n\nThanks",
      "#hashtag at the start, no space",
      "#!/bin/sh\n# build\nmake",
      "2 * 3 = 6 and 4 * 5 = 20",
    ])
      expect(looksMarkdown(t), t).toBe(false);
  });
  it("a proposal draws sniffed Markdown, with Source; the mime and plain prose as they say", () => {
    const sig = "Thanks, see you Friday.\n\n-- \nCarl";
    const a = [
      { label: "PR description", name: "PR description", text: PR },
      { label: "Reply to Sam", name: "Reply to Sam", text: sig },
      { label: "post", name: "post", text: "plain words", mime: "text/markdown" },
      { label: "draft", name: "draft", text: PR, mime: "text/plain" },
    ];
    act(() => root.render(<ProposalDoc a={toAsk("hz", row({ artifacts: a }))!} />));
    const [pr, reply, post, draft] = host.querySelectorAll(".obTextArt");
    expect(pr.querySelector(".md h2")!.textContent).toBe("PR 12");
    act(() => btn(pr, "Source")!.click());
    expect(pr.querySelector("pre.obText")!.textContent).toBe(PR);
    act(() => btn(pr, "Page")!.click());
    expect(pr.querySelector(".md li")).toBeTruthy();
    expect(reply.querySelector("pre.obText")!.textContent).toBe(sig);
    expect(btn(reply, "Source")).toBeUndefined();
    expect(post.querySelector("[aria-label='post'] .md")).toBeTruthy();
    expect(draft.querySelector("pre.obText")!.textContent).toBe(PR);
  });
  it("the artifact window shows it as the proposal does", () => {
    setPlansForTest("hz", { asks: [row({ artifacts: [{ label: "PR description", name: "PR description", text: PR }] })] });
    const el = document.createElement("div");
    const r = createRoot(el);
    act(() => r.render(<ArtifactWin win={{ id: "a0", kind: "artifact", host: "hz", ask: "pa_1", n: 0, name: "PR description" } as any} />));
    expect(el.querySelector(".docBody .md h2")!.textContent).toBe("PR 12");
    act(() => r.unmount());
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
