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

  it("is not there when the ask started none", async () => {
    const [a] = asksOfRecs([greet], [chatRec("r1", greet.path, { title: "Alone", ask: { state: "working", tree: ["r1"] } })]);
    await act(async () => root.render(<AskPanel a={a} />));
    expect(host.querySelector('section[aria-label="Started here"]')).toBeNull();
  });
});
