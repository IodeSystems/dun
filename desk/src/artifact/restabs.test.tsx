// @vitest-environment happy-dom
// Every resource is a node with its own chat, opened as a tab (Carl
// 2026-12-24; docs/product.md "Every resource is a node with its own chat,
// opened as a tab"; the resource-tabs mockup): a reference in a message or
// in the chat's details (ChatDetails.tsx; details.test.tsx) opens it as a
// tab beside the chat, never inline and never in place of
// the chat; one already open is focused; the tab is the resource, its
// version line and its own chat, whose composer ("Ask about <name>…")
// talks to that chat and never to the main one; the tabs carry a status
// dot and "1 new"; closing one closes only the view; the phone shows one
// screen: a file through the shell (phone/Shell.tsx), the main chat's
// panel its tabs; a proposal or a question, on the desk and the phone, is
// its chat's first entry, in the chat's one scroll (Carl 2026-12-28), the
// phone's tabs a strip under the title bar.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { SessionTile } from "../tiles/SessionTile";
import { Tile } from "../App";
import { ArtifactWin } from "./ArtifactWin";
import { resetChatAsksForTest } from "../plans/ChatAsks";
import { resetPlansForTest, setPlansForTest } from "../plans/plans";
import { resetFolds } from "../nav/fold";
import { putAnswer, resetAnswers } from "../refs/resolve";
import { parseCand } from "../refs/scan";
import { fileVersion, newText, saidCount } from "./res";
import { ChatDetails } from "./ChatDetails";
import { setOpenedForTest } from "./opened";
import { askVersion, fileVersionLine, resDot, resNew } from "./ResourceWin";
import { FrameProvider } from "../frame/frame";
import { Shell, ShellPartsProvider } from "../phone/Shell";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let files: Record<string, string> = {};
globalThis.fetch = (async (url: string) => {
  const u = new URL(String(url), "http://x");
  const p = u.searchParams.get("path");
  if (u.pathname.endsWith("/file") && p && p in files) return new Response(JSON.stringify({ content: files[p], version: "1" }), { status: 200 });
  return new Response("", { status: 404 });
}) as any;

const proposal = {
  id: "pa1",
  session: "d0",
  agent: "dun",
  sessionId: "d0",
  cwd: "/w/site",
  step: "2",
  stepTitle: "Post to #team",
  goal: "",
  kind: "approve",
  question: "Post the note to #team",
  use: "post it to #team",
  artifacts: [{ label: "the post", text: "Lumen is live" }],
  options: [],
  at: "2026-12-24T09:00:00Z",
};

const MAIN = "hz/dun/d0";
let host: HTMLDivElement;
let root: Root;
let reqs: [string, any][];
let has: Record<string, number>; // a discussion's step → its sub-agent

/** The main chat: it wrote announce.md, named links.json, runs a job. */
function mainChat(): Session {
  const s = newSession("d0", "dun", "/w/site", "hz");
  s.title = "Release note";
  s.items = [
    { kind: "user", text: "tighten the note, then watch the build" },
    { kind: "tool", id: "t1" },
    { kind: "agent", text: "Draft is `/w/site/announce.md`; the links are in `/w/site/links.json`." },
  ];
  s.tools = { t1: { id: "t1", title: "Write announce.md", kind: "edit", status: "completed", content: [], locations: [{ path: "/w/site/announce.md" }], ended: Date.parse("2026-12-24T09:58:00Z") } };
  s.jobs = [{ id: 14, cmd: "make build", state: "running", started: "2026-12-24T09:57:00Z", owner: "main" }];
  return s;
}

beforeEach(() => {
  setOpenedForTest([]);
  resetPlansForTest();
  resetChatAsksForTest();
  resetFolds();
  resetAnswers();
  reqs = [];
  has = {};
  files = { "/w/site/announce.md": "# Lumen is live", "/w/site/links.json": "{}" };
  const main = mainChat();
  const chatWin: store.Win = { id: "w0", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "d0", cwd: "/w/site" };
  store.set({
    host: "hz",
    hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any],
    conns: {},
    sessions: { [main.key]: main },
    wins: { w0: chatWin },
    layout: wm.open(wm.empty, "w0"),
    phone: false,
    popout: null,
    sidenav: true,
    switcher: false,
    mru: [],
  });
  store.setConnForTest("hz", "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: async (m: string, p: any) => {
      reqs.push([m, p]);
      if (m !== "_dun/discuss") return {};
      if (!has[p.step] && p.start) has[p.step] = 2 + Object.keys(has).length;
      return { agent: has[p.step] ?? 0, started: false };
    },
    notify: () => {},
  } as any);
  setPlansForTest("hz", { asks: [proposal] });
  // The host said both paths are files (refs/resolve.ts).
  for (const p of ["/w/site/announce.md", "/w/site/links.json"]) putAnswer("hz", "/w/site", parseCand(p, true)!, { ok: true, kind: "text", path: p });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("hz", "dun", null);
});

const resWins = () => Object.values(store.get().wins).filter((w) => w.kind === "artifact" || w.kind === "tool");
const rowItems = () => [...host.querySelectorAll<HTMLButtonElement>(".chatDetails .cdOpen")];
const item = (name: string) => rowItems().find((b) => b.querySelector(".cdText")?.textContent === name)!;
/** The chat with its details beside it, as a desktop's tile draws them. */
const withDetails = () => (
  <>
    <SessionTile skey={MAIN} />
    <ChatDetails skey={MAIN} />
  </>
);
const leafOf = (id: string) => wm.leafOf(store.get().layout, id);
const shown = (id: string) => {
  const l = leafOf(id);
  return !!l && l.tabs[l.active] === id;
};
/** Window w as the phone draws a framed one: through the shell, its parts Phone's. */
const framed = (w: store.Win) => (
  <div className="phone">
    <ShellPartsProvider parts={{ menu: <button aria-label="Menu" />, search: <button aria-label="Search" />, panel: (k) => <button aria-label={"Panel " + k} /> }}>
      <FrameProvider frame={Shell}>
        <ArtifactWin win={w as any} />
      </FrameProvider>
    </ShellPartsProvider>
  </div>
);
const type = (el: HTMLTextAreaElement, v: string) => {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, v);
  el.dispatchEvent(new Event("input", { bubbles: true }));
};

describe("a reference opens as a tab", () => {
  it("from the details: beside the chat, the chat left where it is; opened again, its tab is focused", () => {
    setOpenedForTest([
      { chat: MAIN, key: "file:/w/site/announce.md", kind: "file", name: "announce.md", made: "wrote", at: "2026-12-24T09:59:00Z" },
      { chat: MAIN, key: "ask:pa1", kind: "proposal", name: "the post", host: "hz", at: "2026-12-24T09:58:00Z" },
    ]);
    act(() => root.render(withDetails()));
    act(() => item("announce.md").click());
    const [w] = resWins();
    expect(w).toMatchObject({ kind: "artifact", of: MAIN, path: "/w/site/announce.md", made: "wrote", name: "announce.md" });
    expect(leafOf(w.id)!.id).not.toBe(leafOf("w0")!.id); // its own tile, beside
    expect(shown("w0")).toBe(true); // the chat stays on screen
    // A second resource joins the first's tile.
    act(() => item("the post").click());
    expect(resWins()).toHaveLength(2);
    const post = resWins().find((x) => x.kind === "artifact" && x.ask === "pa1")!;
    expect(leafOf(post.id)!.id).toBe(leafOf(w.id)!.id);
    expect(shown(post.id)).toBe(true);
    // Opened again: no second tab, the first is focused.
    act(() => item("announce.md").click());
    expect(resWins()).toHaveLength(2);
    expect(shown(w.id)).toBe(true);
    expect(store.get().layout.focus).toBe(leafOf(w.id)!.id);
  });

  it("from a message: a file the chat names opens as its tab, not the editor", () => {
    act(() => root.render(<SessionTile skey={MAIN} />));
    const link = [...host.querySelectorAll<HTMLAnchorElement>(".log a.refLink")].find((a) => a.textContent?.includes("links.json"))!;
    expect(link).toBeTruthy();
    act(() => link.click());
    expect(resWins()).toEqual([expect.objectContaining({ kind: "artifact", of: MAIN, path: "/w/site/links.json", made: "refers to" })]);
    expect(Object.values(store.get().wins).some((x) => x.kind === "editor")).toBe(false);
    act(() => link.click());
    expect(resWins()).toHaveLength(1);
  });

  it("a job opens in its tool window, placed the same way", () => {
    act(() => root.render(withDetails()));
    act(() => item("make build").click());
    expect(resWins()).toEqual([expect.objectContaining({ kind: "tool", call: "job:main:14", job: { id: 14, owner: "main" } })]);
    expect(leafOf(resWins()[0].id)!.id).not.toBe(leafOf("w0")!.id);
  });

  it("closing the tab closes only the view: the chat and the resource stay", () => {
    store.openResource(MAIN, { key: "file:/w/site/announce.md", kind: "file", name: "announce.md", path: "/w/site/announce.md", made: "wrote" });
    const [w] = resWins();
    act(() => store.closeWin(w.id));
    expect(resWins()).toEqual([]);
    expect(store.get().sessions[MAIN]).toBeTruthy();
    expect(store.get().wins.w0).toBeTruthy();
  });
});

describe("the resource tab", () => {
  const openFile = async () => {
    store.openResource(MAIN, { key: "file:/w/site/links.json", kind: "file", name: "links.json", path: "/w/site/links.json", made: "refers to" });
    const w = resWins()[0] as Extract<store.Win, { kind: "artifact" }>;
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    return w;
  };

  it("is the resource read-only, its version line, and its composer ready; the first message starts its own chat and goes there, never to the main chat", async () => {
    const w = await openFile();
    expect(host.querySelector(".resName")!.textContent).toBe("links.json");
    expect(host.querySelector(".resUp")!.textContent).toBe("Release note");
    expect(host.querySelector(".resTop .docPane")).toBeTruthy();
    expect(host.querySelector(".resVer")!.textContent).toBe("named in the main chat · read-only until you ask about it");
    // Looked up, not started.
    expect(reqs.filter(([m]) => m === "_dun/discuss").map(([, p]) => p)).toEqual([{ sessionId: "d0", step: "item:/w/site/links.json", item: JSON.stringify({ kind: "refers", step: "" }), start: false }]);
    // One composer: the chat's own (SessionTile's), before the chat exists too; no box or Send button of the tab's.
    expect(host.querySelectorAll(".resChat textarea")).toHaveLength(1);
    const box = host.querySelector<HTMLTextAreaElement>(".resChat form.composer textarea")!;
    expect(box.placeholder).toBe("Ask about links.json…");
    expect([...host.querySelectorAll(".resChat button")].map((b) => b.textContent)).not.toContain("Send");
    expect(host.querySelector(".resChat .composer .cSend")).toBeTruthy(); // the send arrow
    expect(host.querySelector(".resChat")!.textContent).not.toContain("A new session"); // no chat yet: nothing said of one
    await act(async () => type(box, "is any link dead?"));
    await act(async () => box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    expect(reqs.filter(([m]) => m === "_dun/discuss").at(-1)![1]).toMatchObject({ step: "item:/w/site/links.json", start: true });
    const child = store.get().sessions["hz/dun/d0.2"];
    // Once: in its queue (not connected yet) or its log, never both, never twice.
    expect([...child.queued.map((q) => q.text), ...child.items.flatMap((i) => (i.kind === "user" ? [i.text] : []))]).toEqual(["is any link dead?"]);
    expect(store.get().sessions[MAIN].queued).toEqual([]); // nothing to the main chat
    expect(store.get().sessions[MAIN].items).toHaveLength(3);
    // The tab knows its chat, whose composer names it.
    expect((store.get().wins[w.id] as any).chat).toBe("hz/dun/d0.2");
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    expect(host.querySelector<HTMLTextAreaElement>(".resChat .composer textarea")!.placeholder).toBe("Ask about links.json…");
    // While it replies, the composer still says whose it is.
    await act(async () => store.set((st) => ({ sessions: { ...st.sessions, ["hz/dun/d0.2"]: { ...st.sessions["hz/dun/d0.2"], connected: true, working: true } } })));
    expect(host.querySelector<HTMLTextAreaElement>(".resChat .composer textarea")!.placeholder).toBe("Ask about links.json… (queued while it replies)");
  });

  it("on the desk an HTML file is its page, the window's main content: it fills the free height over its chat (fillPage); a text file does not", async () => {
    store.openResource(MAIN, { key: "file:/w/site/page.html", kind: "file", name: "page.html", path: "/w/site/page.html", made: "refers to" });
    await act(async () => root.render(<ArtifactWin win={store.get().wins[resWins()[0].id] as any} />));
    expect(host.querySelector(".resWin.fillPage > .resTop > .pane.preview")).toBeTruthy();
    await act(async () => root.render(<></>));
    store.closeWin(resWins()[0].id);
    await openFile();
    expect(host.querySelector(".resWin")).toBeTruthy();
    expect(host.querySelector(".fillPage")).toBeNull();
  });

  it("on the desk beside its main chat: its composer's Send is the window's own, by role and name; a click starts its chat with the words, never the main chat's; each field its own id", async () => {
    store.openResource(MAIN, { key: "file:/w/site/links.json", kind: "file", name: "links.json", path: "/w/site/links.json", made: "refers to" });
    const w = resWins()[0];
    await act(async () =>
      root.render(
        <>
          <SessionTile skey={MAIN} />
          <ArtifactWin win={store.get().wins[w.id] as any} />
        </>,
      ),
    );
    expect(store.get().phone).toBe(false);
    const ids = [...host.querySelectorAll("textarea")].map((t) => t.id);
    expect(ids).toHaveLength(2);
    expect(new Set(ids).size).toBe(2); // unique per mount
    for (const id of ids) expect(host.querySelector(`label[for="${CSS.escape(id)}"]`)).toBeTruthy();
    // The window by its name (role region's name: aria-label), its field and its Send by their names.
    const win = host.querySelector<HTMLElement>('[aria-label="links.json"]')!;
    const box = [...win.querySelectorAll<HTMLTextAreaElement>("textarea")].find((t) => win.querySelector(`label[for="${CSS.escape(t.id)}"]`)?.textContent === "Ask about links.json")!;
    expect(box).toBeTruthy();
    const send = () => [...win.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.getAttribute("aria-label") === "Send (hold to attach files)");
    expect(send()).toBeTruthy();
    await act(async () => type(box, "make it dark"));
    expect(send()!.getAttribute("aria-disabled")).toBe("false");
    await act(async () => send()!.click());
    expect(reqs.filter(([m]) => m === "_dun/discuss").at(-1)![1]).toMatchObject({ step: "item:/w/site/links.json", start: true });
    const child = store.get().sessions["hz/dun/d0.2"];
    expect([...child.queued.map((q) => q.text), ...child.items.flatMap((i) => (i.kind === "user" ? [i.text] : []))]).toEqual(["make it dark"]);
    expect(store.get().sessions[MAIN].queued).toEqual([]);
    expect(store.get().sessions[MAIN].items).toHaveLength(3);
  });

  it("on a phone: the shell; the main chat in the bar, File · Chat, the version line first, the composer in the foot under both (Carl 2026-12-27)", async () => {
    store.set({ phone: true });
    store.openResource(MAIN, { key: "file:/w/site/links.json", kind: "file", name: "links.json", path: "/w/site/links.json", made: "refers to" });
    const w = resWins()[0];
    await act(async () => root.render(framed(store.get().wins[w.id])));
    expect(host.querySelector(".shUp")!.textContent).toBe("Release note");
    expect(host.querySelector(".shTitle")!.textContent).toBe("links.json");
    expect(host.querySelector("[data-region=bar] button[aria-label='Panel " + MAIN + "']")).toBeTruthy(); // the main chat's panel: its resources
    const tabs = [...host.querySelectorAll<HTMLButtonElement>(".shTabs [role=tab]")];
    expect(tabs.map((t) => [t.textContent, t.getAttribute("aria-selected")])).toEqual([["File", "true"], ["Chat", "false"]]);
    expect(host.querySelector("[data-view=page] .shScroll > .shMeta")!.textContent).toBe("named in the main chat · read-only until you ask about it");
    expect(host.querySelector("[data-view=page] .docPane")).toBeTruthy();
    expect(host.querySelector(".resLine, .resTabs, .artTabs, .resHead, .resVer")).toBeNull(); // the old screen's parts: none
    const box = host.querySelector<HTMLTextAreaElement>("[data-region=foot] textarea")!;
    expect(host.querySelectorAll("textarea")).toHaveLength(1); // one composer, outside both views
    expect(box.placeholder).toBe("Ask about links.json…");
    act(() => tabs[1].click());
    expect(host.querySelector<HTMLElement>("[data-view=page]")!.hidden).toBe(true);
    expect(host.querySelector<HTMLElement>("[data-view=chat]")!.hidden).toBe(false);
    expect(host.querySelector("[data-region=foot] textarea")).toBe(box);
    // Its first message starts its own chat, never the main one.
    act(() => type(box, "is any link dead?"));
    await act(async () => host.querySelector<HTMLButtonElement>("[data-region=foot] button.cSend, [data-region=foot] button[aria-label^=Send]")!.click());
    expect(reqs.filter(([m]) => m === "_dun/discuss").at(-1)![1]).toMatchObject({ step: "item:/w/site/links.json", start: true });
    expect(store.get().sessions[MAIN].queued).toEqual([]);
    expect((store.get().wins[w.id] as any).chat).toBe("hz/dun/d0.2");
    await act(async () => root.render(framed(store.get().wins[w.id])));
    expect(host.querySelector<HTMLTextAreaElement>("[data-region=foot] textarea")!.placeholder).toBe("Ask about links.json…");
    // Back on File, its chat's answer is "1 new" on Chat; shown, it is read.
    act(() => host.querySelectorAll<HTMLButtonElement>(".shTabs [role=tab]")[0].click());
    await act(async () => store.set((st) => ({ sessions: { ...st.sessions, ["hz/dun/d0.2"]: { ...st.sessions["hz/dun/d0.2"], items: [...st.sessions["hz/dun/d0.2"].items, { kind: "agent", text: "none are dead" }] } } })));
    await act(async () => root.render(framed(store.get().wins[w.id])));
    expect(host.querySelectorAll(".shTabs [role=tab]")[1].textContent).toBe("Chat1 new");
    act(() => host.querySelectorAll<HTMLButtonElement>(".shTabs [role=tab]")[1].click());
    await act(async () => root.render(framed(store.get().wins[w.id])));
    expect(host.querySelectorAll(".shTabs [role=tab]")[1].textContent).toBe("Chat");
  });

  it("on a phone an HTML file is Page, its preview with no bar of its own; Reload and the path are Info's", async () => {
    store.set({ phone: true });
    store.openResource(MAIN, { key: "file:/w/site/page.html", kind: "file", name: "page.html", path: "/w/site/page.html", made: "refers to" });
    const w = resWins()[0];
    await act(async () => root.render(framed(store.get().wins[w.id])));
    expect([...host.querySelectorAll(".shTabs [role=tab]")].map((t) => t.textContent)).toEqual(["Page", "Chat"]);
    expect(host.querySelector("[data-view=page] .shScroll > .pane.preview")).toBeTruthy();
    expect(host.querySelector(".pvBar, .pvNote")).toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-region=bar] button[aria-label^=Info]")!.click());
    const menu = document.querySelector("[role=menu]")!;
    expect(menu.textContent).toContain("/w/site/page.html");
    expect(menu.textContent).toContain("Reload");
  });

  it("an agent with no item chats: a word, never the main chat in its place", async () => {
    store.setConnForTest("hz", "dun", { state: "open", init: { agentCapabilities: {} }, request: async () => ({}) } as any);
    await openFile();
    expect(host.querySelector(".resNoChat")!.textContent).toContain("cannot hold a chat about links.json");
    expect(host.querySelector(".resChat .log")).toBeNull();
  });

  it("a proposal: its document and its answer, Approve on the right, the first entry of its own chat", async () => {
    store.openResource(MAIN, { key: "ask:pa1", kind: "proposal", name: "the post", ask: store.get() && ({ id: "pa1", host: "hz" } as any) });
    const w = resWins()[0];
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    expect(host.querySelector(".resTop")).toBeNull(); // no fixed block over the chat
    const item = host.querySelector(".resChat .log > .logHead > .resItem")!;
    expect(item.querySelector(".resVer")!.textContent).toMatch(/^v1 · proposed by its agent/);
    expect(item.textContent).toContain("Lumen is live");
    // Approve the one filled action, on the right; Withdraw quiet text; no Send back (the chat's composer is that).
    const acts = [...item.querySelectorAll<HTMLButtonElement>(".plActs button")];
    expect(acts.map((b) => b.textContent)).toEqual(["Withdraw", "Approve"]);
    expect(acts.map((b) => b.className)).toEqual(["plQuiet", "primary"]);
    expect(item.textContent).not.toMatch(/Send back|Reject/);
    expect(host.querySelectorAll(".resChat textarea")).toHaveLength(1);
    expect(reqs.filter(([m]) => m === "_dun/discuss").map(([, p]) => p)).toEqual([{ sessionId: "d0", step: "2", ask: "pa1", start: false }]);
    expect(host.querySelector<HTMLTextAreaElement>(".resChat textarea")!.placeholder).toBe("Ask about the post…");
  });

  it("a question is its chat's first entry: its options and Send in the chat's one scroll; a short chat reads top down, nothing between the item and the messages", async () => {
    const q = { ...proposal, id: "q1", kind: "choose", question: "Which greeting?", artifacts: [], options: [{ label: "Keep it" }, { label: "Friday" }], recommend: "Friday" };
    setPlansForTest("hz", { asks: [q] });
    store.openResource(MAIN, { key: "ask:q1", kind: "question", name: "Which greeting?", ask: { id: "q1", host: "hz" } as any });
    const w = resWins()[0];
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    const log = () => host.querySelector<HTMLElement>(".resChat .log")!;
    const item = log().querySelector(".logHead > .resItem")!;
    expect(item.querySelector(".resQ")!.textContent).toBe("Which greeting?");
    expect([...item.querySelectorAll("[role=option] .plOptLabel")].map((o) => o.textContent)).toEqual(["Keep it", "Friday (Recommended)", "Other…"]);
    const send = [...item.querySelectorAll<HTMLButtonElement>(".plActs button")].at(-1)!;
    expect(send.textContent).toBe("Send");
    expect(send.className).toBe("primary"); // on the right
    expect(log().lastElementChild!.className).toBe("logHead"); // column-reverse: the top
    expect(log().querySelector(":scope > .logEnd")).toBeTruthy(); // the short log's free space: under the last message
    // A message sent: right under the item, nothing between.
    const box = host.querySelector<HTMLTextAreaElement>(".resChat form.composer textarea")!;
    await act(async () => type(box, "what will the team see?"));
    await act(async () => box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    const under = log().querySelector(":scope > .logHead")!.previousElementSibling!;
    expect(under.textContent).toContain("what will the team see?");
    expect(log().querySelector(".logHead > .resItem .resQ")!.textContent).toBe("Which greeting?"); // still the chat's first entry
    const kids = [...log().children];
    expect(kids.indexOf(log().querySelector(":scope > .logEnd")!)).toBeLessThan(kids.indexOf(under)); // the gap under the messages, not over them
  });

  // docs/asks.md "Where an ask renders", increment b: the Full Ask View.
  it("in full (openAskFull): beside the chat that asked, its head the ask and its state, the card folds to its line, and back", async () => {
    act(() => store.openAskFull("hz", "pa1"));
    const w = resWins()[0];
    expect(w).toMatchObject({ kind: "artifact", host: "hz", ask: "pa1", of: MAIN }); // beside the chat, not the item pane
    expect(store.get().wins[store.PLANS_WIN]).toBeUndefined();
    expect(shown("w0")).toBe(true); // the chat stays in view
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    expect(host.querySelector(".resHead .resState")!.textContent).toBe("waiting on you");
    const fold = host.querySelector<HTMLButtonElement>(".resHead .resFold")!;
    expect(fold.textContent).toBe("Fold");
    act(() => fold.click());
    const item = () => host.querySelector(".logHead > .resItem")!;
    expect(item().className).toBe("resItem folded");
    expect(item().querySelector(".plActs")).toBeNull(); // only its version line
    expect(item().querySelector(".resVer")).toBeTruthy();
    act(() => host.querySelector<HTMLButtonElement>(".resHead .resBack")!.click()); // the head's name: back to it, unfolded
    expect(item().className).toBe("resItem");
    expect(item().querySelector(".plActs")).toBeTruthy();
  });

  it("in full once closed: how it ended in the head and the card, no answer", async () => {
    setPlansForTest("hz", { asks: [], closed: [{ ...proposal, status: "answered", answer: { by: "", at: "2026-12-24T09:30:00Z", words: "approved" } }] });
    act(() => store.openAskFull("hz", "pa1"));
    const w = resWins()[0];
    await act(async () => root.render(<ArtifactWin win={store.get().wins[w.id] as any} />));
    expect(host.querySelector(".resHead .resState")!.textContent).toBe("Answered: approved");
    expect(host.querySelector(".resItem .plActs")).toBeNull();
    expect(host.querySelector(".resItem")!.textContent).toContain("Answered by you"); // its record (AskFullView ClosedRecord)
  });

  // docs/asks.md increment f: its update history in the expanded card, how it ended last.
  it("in full, revised and then closed: each revision folded with what changed, then how it ended", async () => {
    const edits = [
      { kind: "revised", version: 2, by: "discussion", at: "2026-12-24T09:40:00Z", before: { title: "Post to #team", use: "post it" }, after: { title: "Post to #team", use: "post it to #team" } },
      { kind: "revised", version: 3, by: "agent", at: "2026-12-24T09:50:00Z", before: { title: "Post to #team", use: "post it to #team" }, after: { title: "Post the note", use: "post it to #team" } },
    ];
    setPlansForTest("hz", { asks: [], closed: [{ ...proposal, version: 3, edits, status: "answered", answer: { by: "", at: "2026-12-24T09:55:00Z", words: "approved" } }] });
    act(() => store.openAskFull("hz", "pa1"));
    await act(async () => root.render(<ArtifactWin win={store.get().wins[resWins()[0].id] as any} />));
    const item = host.querySelector(".resItem")!;
    const revs = [...item.querySelectorAll(".obEdit.revised")];
    expect(revs).toHaveLength(2);
    expect(revs.map((r) => r.querySelector("summary")!.textContent)).toEqual(["Revised in discussion, Dec 24 09:40: v1 → v2: use changed", "Revised by its agent, Dec 24 09:50: v2 → v3: “Post to #team” → “Post the note”"]);
    expect(revs.every((r) => !r.querySelector("details")!.open)).toBe(true); // folded
    const text = item.textContent!;
    expect(text.indexOf("Answered by you")).toBeGreaterThan(text.indexOf("v2 → v3")); // how it ended, last
    expect(host.querySelector(".resHead .resState")!.textContent).toBe("Answered: approved");
  });

  it("in full, its chat not held here: the one column in the item pane", () => {
    setPlansForTest("hz", { asks: [{ ...proposal, sessionId: "d7", session: "d7" }] });
    act(() => store.openAskFull("hz", "pa1"));
    expect(resWins()).toEqual([]);
    expect(store.get().wins[store.PLANS_WIN]).toMatchObject({ view: { host: "hz", ask: "pa1" } });
  });

  it("says each version: what changed, by whom, when", () => {
    const now = Date.parse("2026-12-24T10:00:00Z");
    const a = { ...proposal, host: "hz", version: 3, edits: [{ kind: "revised", version: 3, by: "discussion", at: "2026-12-24T09:58:00Z", before: { title: "a", use: "x" }, after: { title: "a", use: "y" } }] } as any;
    expect(askVersion(a, now)).toBe("v3 · use changed by this chat · 2 min ago");
    expect(askVersion({ ...proposal, host: "hz", kind: "choose", artifacts: [] } as any, now)).toBe("asked by its agent · 1 h ago");
    const v = fileVersion("/w/site/announce.md", [{ who: "the main chat", s: mainChat() }, { who: "its chat", s: undefined }]);
    expect(fileVersionLine(v, "wrote", now)).toBe("v1 · changed by the main chat · 2 min ago");
  });
});

describe("the tabs' status and unread", () => {
  const chatSays = (n: number, working = false) => {
    const c = newSession("d0.2", "dun", "/w/site", "hz");
    c.items = Array.from({ length: n }, (_, i) => ({ kind: "agent" as const, text: "reply " + i }));
    c.working = working;
    store.set((st) => ({ sessions: { ...st.sessions, [c.key]: c } }));
    return c.key;
  };

  it("a dot: working while its chat works, waits on you while its ask is open, done after", () => {
    store.openResource(MAIN, { key: "ask:pa1", kind: "proposal", name: "the post", ask: { id: "pa1", host: "hz" } as any });
    const w = resWins()[0] as any;
    const asks = [{ ...proposal, host: "hz" }] as any;
    expect(resDot(w, store.get(), asks)).toBe("waiting");
    expect(resDot(w, store.get(), [])).toBe("done");
    const k = chatSays(1, true);
    store.noteResource(w.id, { chat: k });
    expect(resDot(store.get().wins[w.id], store.get(), asks)).toBe("working");
  });

  it("\"1 new\" on a tab not shown when its chat said something since; shown, it is read", async () => {
    store.openResource(MAIN, { key: "file:/w/site/announce.md", kind: "file", name: "announce.md", path: "/w/site/announce.md", made: "wrote" });
    store.openResource(MAIN, { key: "file:/w/site/links.json", kind: "file", name: "links.json", path: "/w/site/links.json", made: "refers to" });
    const [a, b] = resWins();
    const k = chatSays(1);
    store.noteResource(a.id, { chat: k, seen: 1 });
    chatSays(2); // it said one more while links.json was shown
    expect(resNew(store.get().wins[a.id], store.get())).toBe("1 new");
    const leaf = leafOf(b.id)!;
    await act(async () => root.render(<Tile leaf={leaf} />));
    const tabs = [...host.querySelectorAll<HTMLButtonElement>(".tabs .tab")];
    const ta = tabs.find((t) => t.textContent?.startsWith("announce.md"))!;
    expect(ta.querySelector(".tabNew")!.textContent).toBe("1 new");
    expect(ta.querySelector(".dot")!.className).toBe("dot done");
    expect(tabs.find((t) => t.textContent?.startsWith("links.json"))!.querySelector(".tabNew")).toBeNull(); // the one shown
    // Shown: read.
    await act(async () => ta.click());
    await act(async () => root.render(<Tile leaf={leafOf(a.id)!} />));
    expect(resNew(store.get().wins[a.id], store.get())).toBe("");
    expect(host.querySelector(".tabNew")).toBeNull();
  });

  it("counts what its chat's agent said", () => {
    expect(saidCount({ items: [{ kind: "agent", text: "a" }, { kind: "agent", text: " " }, { kind: "user", text: "q" }, { kind: "agent", text: "b", nudge: true }] } as any)).toBe(1);
    expect(newText(3, 1)).toBe("2 new");
    expect(newText(3, undefined)).toBe("");
  });
});

describe("the phone", () => {
  it("one screen at a time: a resource is a tab of the one screen, the chat's tabs a strip under the title bar", async () => {
    store.set({ phone: true });
    store.openResource(MAIN, { key: "file:/w/site/announce.md", kind: "file", name: "announce.md", path: "/w/site/announce.md", made: "wrote" });
    store.openResource(MAIN, { key: "ask:pa1", kind: "proposal", name: "the post", ask: { id: "pa1", host: "hz" } as any });
    expect(wm.leaves(store.get().layout.root)).toHaveLength(1); // no split
    const [a, b] = resWins();
    store.noteResource(a.id, { chat: (() => {
      const c = newSession("d0.2", "dun", "/w/site", "hz");
      c.items = [{ kind: "agent", text: "done" }];
      store.set((st) => ({ sessions: { ...st.sessions, [c.key]: c } }));
      return c.key;
    })(), seen: 0 });
    await act(async () => root.render(<ArtifactWin win={store.get().wins[b.id] as any} />));
    const strip = host.querySelector(".resTabs")!;
    expect(host.querySelector(".resPhone .artTabs")).toBeNull(); // no tabs: the item is its chat's first entry
    expect(strip.compareDocumentPosition(host.querySelector(".resPhone .resChat .log .logHead .resItem")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy(); // first, under the title bar
    const tabs = [...strip.querySelectorAll<HTMLButtonElement>(".resTab")];
    expect(tabs.map((t) => t.textContent)).toEqual(["announce.md1 new", "the post"]);
    expect(tabs[1].getAttribute("aria-selected")).toBe("true");
    expect(tabs[1].querySelector(".dot")!.className).toBe("dot waiting");
    await act(async () => tabs[0].click());
    expect(shown(a.id)).toBe(true);
  });

  it("no strip on the desk: its tile's tabs are the strip", async () => {
    store.openResource(MAIN, { key: "file:/w/site/announce.md", kind: "file", name: "announce.md", path: "/w/site/announce.md", made: "wrote" });
    store.openResource(MAIN, { key: "ask:pa1", kind: "proposal", name: "the post", ask: { id: "pa1", host: "hz" } as any });
    await act(async () => root.render(<ArtifactWin win={resWins()[1] as any} />));
    expect(host.querySelector(".resTabs")).toBeNull();
  });
});
