// @vitest-environment happy-dom
// An ask kept from Done by work it started, at any depth, says so in one
// line naming the path to the deepest open node, its Open on the right
// going to that node's chat (docs/notes/stream-children.md, phase e; the
// host's AskView.waits).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { AskPanel } from "./AskPane";
import { go, routeNow } from "./data";
import type { Context } from "./model";
import { chatRec, asksOfRecs } from "../model/testrecs";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

const H = "hz";
const api: Context = { host: H, path: "/w/api", title: "api" };
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  const main = applyNotes(newSession("r1", "dun", api.path, H), [], 0);
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  act(() => go({ ask: "", open: "" }));
});

const ship = (waits: string[] | undefined) =>
  asksOfRecs(
    [api],
    [
      chatRec("r1", api.path, { title: "Fix the signup bug", ask: { state: waits ? "working" : "done", signal: "waiting on fix-signup › add-tests", tree: ["r1", "o1", "o2"], waits } }),
      chatRec("o1", "/w/api/fix-signup", { title: "Fix signup", parent: { id: "r1" }, spawned: true }),
      chatRec("o2", "/w/api/fix-signup/add-tests", { title: "Add tests", parent: { id: "o1" }, spawned: true, light: { run: "working" } }),
    ],
  )[0];

describe("Waiting on", () => {
  it("names the path to the deepest open node; Open goes to it", async () => {
    await act(async () => root.render(<AskPanel a={ship(["o1", "o2"])} />));
    const sec = host.querySelector('section[aria-label="Waiting on"]')!;
    expect(sec).not.toBeNull();
    expect(sec.querySelector(".asksLineText")!.textContent).toBe("Waiting on fix-signup › add-tests · working"); // how the deepest stands: working, or idle with nothing told
    const btns = [...sec.querySelectorAll("button")];
    expect(btns.at(-1)!.getAttribute("aria-label")).toBe("Open add-tests"); // the primary action on the right
    await act(async () => btns.at(-1)!.click());
    expect(routeNow()).toEqual(expect.objectContaining({ open: "item:child:o2" }));
    expect(sec.closest(".asksPanelBody")!.firstElementChild).toBe(sec); // the panel leads with it
  });

  it("is not there when nothing it started is open", async () => {
    await act(async () => root.render(<AskPanel a={ship(undefined)} />));
    expect(host.querySelector('section[aria-label="Waiting on"]')).toBeNull();
    expect(host.textContent).toContain("Done. Nothing needs you here.");
  });
});
