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
import { AskRow } from "./AsksView";
import { go, routeNow } from "./data";
import type { Context } from "./model";
import { chatRec, asksOfRecs } from "../model/testrecs";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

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

  it("is not there when the ask started none", async () => {
    const [a] = asksOfRecs([greet], [chatRec("r1", greet.path, { title: "Alone", ask: { state: "working", tree: ["r1"] } })]);
    await act(async () => root.render(<AskPanel a={a} />));
    expect(host.querySelector('section[aria-label="Started here"]')).toBeNull();
  });
});
