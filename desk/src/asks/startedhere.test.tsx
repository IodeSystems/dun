// @vitest-environment happy-dom
// The ask's panel lists the streams it started that no step names
// (docs/notes/stream-children.md, phase a): "Started here", a line each
// with its folder's name first (the name its ask's chat used), its title,
// its folder and how it stands, its Open going to its chat.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { AskPanel } from "./AskPane";
import { AskMain, AskRow, resetChatTabs } from "./AsksView";
import { go, routeNow } from "./data";
import type { Context } from "./model";
import { chatRec, asksOfRecs, planRec } from "../model/testrecs";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

const H = "hz";
const greet: Context = { host: H, path: "/w/greet", title: "greet" };
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  const main = applyNotes(newSession("r1", "dun", greet.path, H), [], 0);
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Started here", () => {
  it("lists a stream the ask started, with its folder and how it stands", async () => {
    const [a] = asksOfRecs(
      [greet],
      [
        chatRec("r1", greet.path, { title: "Fix the login bug", ask: { state: "working", tree: ["r1", "s1"] } }),
        chatRec("s1", "/w/greet/api/fix-login", { title: "Fix the login bug in api: sign-in fails", parent: { id: "r1" }, spawned: true, light: { run: "working" } }),
      ],
    );
    await act(async () => root.render(<AskPanel a={a} />));
    const sec = host.querySelector('section[aria-label="Started here"]')!;
    expect(sec).not.toBeNull();
    expect([...sec.querySelectorAll(".asksLineText")].map((l) => l.textContent)).toEqual(["fix-login: Fix the login bug in api: sign-in fails · /w/greet/api/fix-login · working"]);
    // Named first as its ask's chat names it, by its folder ("I started fix-login"); its Open by that name.
    expect(sec.querySelector('button[aria-label="Open fix-login"]')).not.toBeNull();
  });

  // The ask's row names the stream in its signal ("I started fix-login");
  // that name opens it beside the ask's chat, as a resource named in a
  // chat opens; the rest of the row opens the ask, as before.
  it("is a link in the ask's row, where its signal names it", async () => {
    const said = "I started fix-login, a stream of its own in api/fix-login: it works on the bug there.";
    const [a] = asksOfRecs(
      [greet],
      [
        chatRec("r1", greet.path, { title: "Fix the login bug", ask: { state: "done", signal: said, tree: ["r1", "s1"] } }),
        chatRec("s1", "/w/greet/api/fix-login", { title: "Fix the login bug in api: sign-in fails", parent: { id: "r1" }, spawned: true }),
      ],
    );
    act(() => go({ ask: "", open: "" }));
    await act(async () => root.render(<ul><AskRow a={a} now={Date.now()} /></ul>));
    const refs = [...host.querySelectorAll<HTMLElement>('.asksRowSignal [role="link"]')];
    expect(refs.map((r) => r.textContent)).toEqual(["fix-login"]); // the first time it is named, not inside its path
    expect(host.querySelector(".asksRowSignal")!.textContent).toBe(said);
    await act(async () => refs[0].click());
    expect(routeNow()).toEqual(expect.objectContaining({ ask: a.key, open: "item:child:s1" }));
    act(() => go({ ask: "", open: "" }));
    await act(async () => host.querySelector<HTMLButtonElement>("button.asksRow")!.click());
    expect(routeNow()).toEqual(expect.objectContaining({ ask: a.key, open: "" }));
    // A signal that names no stream is its words, no link.
    const [b] = asksOfRecs([greet], [chatRec("r1", greet.path, { title: "Alone", ask: { state: "done", signal: "I fixed the login myself.", tree: ["r1"] } })]);
    await act(async () => root.render(<ul><AskRow a={b} now={Date.now()} /></ul>));
    expect(host.querySelector('.asksRowSignal [role="link"]')).toBeNull();
  });

  // On a laptop the stream opens as a tab beside the ask's chat, the
  // resource tabs' way (phase d, from phase c's blind trial: the panel
  // alone changing was hard to see): the main pane shows it, the ask's
  // chat a tab away; the tab stays when the person goes back, × closes it.
  it("opens as a tab beside the ask's chat on a laptop", async () => {
    resetChatTabs();
    const [a] = asksOfRecs(
      [greet],
      [
        chatRec("r1", greet.path, { title: "Fix the login bug", ask: { state: "working", tree: ["r1", "s1"] } }),
        chatRec("s1", "/w/greet/api/fix-login", { title: "Fix the login bug in api: sign-in fails", parent: { id: "r1" }, spawned: true }),
      ],
    );
    act(() => go({ ask: a.key, open: "item:child:s1", discuss: "" }));
    await act(async () => root.render(<AskMain a={a} beside />));
    const tabs = () => [...host.querySelectorAll<HTMLElement>('[role="tablist"][aria-label="This ask\'s chats"] [role="tab"]')];
    expect(tabs().map((t) => [t.textContent, t.getAttribute("aria-selected")])).toEqual([["Fix the login bug", "false"], ["fix-login", "true"]]);
    expect(host.querySelector(".asksFocusTitle")?.textContent).toBe("fix-login: Fix the login bug in api: sign-in fails"); // the stream in the main pane
    await act(async () => tabs()[0].click());
    expect(routeNow()).toEqual(expect.objectContaining({ open: "" }));
    expect(tabs().map((t) => [t.textContent, t.getAttribute("aria-selected")])).toEqual([["Fix the login bug", "true"], ["fix-login", "false"]]);
    expect(host.querySelector(".asksFocusTitle")).toBeNull(); // the ask's chat again
    await act(async () => tabs()[1].click());
    expect(routeNow()).toEqual(expect.objectContaining({ open: "item:child:s1" }));
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="Close fix-login"]')!.click());
    expect(routeNow()).toEqual(expect.objectContaining({ open: "" }));
    expect(host.querySelector('[role="tablist"]')).toBeNull(); // no chat opened: the ask's head, as before
    // A file is no chat: it opens beside, not as a tab (AsksDesk's panel), so no tab is made.
    act(() => go({ open: "item:nothing" }));
    expect(host.querySelector('[role="tablist"]')).toBeNull();
    act(() => go({ ask: "", open: "" }));
  });

  // A stream that owns a delegated step (phase d) is on its step: a line
  // under it with its folder's name, its folder and how it stands, its
  // Open going to its chat; not under Started here, which is for the
  // streams no step names. A helper in the ask's own folder has no line.
  it("a delegated step's owner in its folder is on its step", async () => {
    const [a] = asksOfRecs(
      [greet],
      [
        chatRec("r1", greet.path, { title: "Fix the signup bug", plan: "plan:r1", ask: { state: "working", tree: ["r1", "o1", "o2"] } }),
        chatRec("o1", "/w/greet/fix-signup", { title: "[dun] your plan step 1: delegated to you", parent: { id: "r1" }, spawned: true, light: { run: "working" } }),
        chatRec("o2", greet.path, { parent: { id: "r1" }, spawned: true }),
        planRec("r1", greet.path, [
          { id: "1", title: "Fix signup", status: "doing" },
          { id: "2", title: "Note it", status: "todo" },
        ], { tracked: [{ step: "1", title: "Fix signup", status: "doing", worker: "o1" }, { step: "2", title: "Note it", status: "todo", worker: "o2" }] }),
      ],
    );
    await act(async () => root.render(<AskPanel a={a} />));
    const plan = host.querySelector('section[aria-label="Plan"]')!;
    expect([...plan.querySelectorAll(".asksLineText")].map((l) => l.textContent)).toEqual(["Fix signup", "fix-signup · /w/greet/fix-signup · working", "Note it"]);
    expect(host.querySelector('section[aria-label="Started here"]')).toBeNull();
    await act(async () => plan.querySelector<HTMLButtonElement>('button[aria-label="Open fix-signup"]')!.click());
    expect(routeNow()).toEqual(expect.objectContaining({ open: "item:owner:o1" }));
    act(() => go({ ask: "", open: "" }));
  });

  it("is not there when the ask started none", async () => {
    const [a] = asksOfRecs([greet], [chatRec("r1", greet.path, { title: "Alone", ask: { state: "working", tree: ["r1"] } })]);
    await act(async () => root.render(<AskPanel a={a} />));
    expect(host.querySelector('section[aria-label="Started here"]')).toBeNull();
  });
});
