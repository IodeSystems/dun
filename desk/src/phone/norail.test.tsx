// @vitest-environment happy-dom
// The phone has no gutter rail (docs/decisions.md "The phone's gutter rail
// goes", Carl 2026-12-26): a chat with an ask waiting and a job running
// draws its window alone in the body, which takes the full width. What
// the rail's pips stood for is said in the drawer, the title bar's ask
// line, Background and Recent. happy-dom applies no stylesheet, so the
// width is proved structurally: .pWin is .pBody's only child, and
// phone.css has no rail rule and gives .pWin the row.

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock("../tiles/SessionTile", () => ({
  SessionTile: () => <div className="pComposerProbe">composer</div>,
}));

const store = await import("../store");
const { newSession } = await import("../session");
const { Phone } = await import("./Phone");

const css = readFileSync("src/phone/phone.css", "utf8"); // vitest runs in desk/

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("the phone's chat has no rail", () => {
  it("with an ask waiting and a job running, the chat's window is the body's only child, at full width", () => {
    const cur = {
      ...newSession("s1", "dun", "/w", "hz"),
      items: [{ kind: "agent" as const, text: "hi" }],
      ask: { method: "elicitation/create", params: { message: "Pick one" }, answer: () => {} },
      jobs: [{ id: 1, cmd: "make test", state: "running" as const, started: "2026-12-26T00:00:00Z", owner: "main" }],
    };
    const parked = { ...newSession("s2", "dun", "/w2", "hz"), items: [{ kind: "agent" as const, text: "parked" }] };
    store.set({
      host: "hz",
      hosts: [],
      conns: {},
      sessions: { [cur.key]: cur, [parked.key]: parked } as any,
      wins: { w1: { id: "w1", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "s1", cwd: "/w" } } as any,
      mru: ["w1"],
      phone: true,
      switcher: false,
    });
    act(() => root.render(<Phone />));
    expect(host.querySelector(".pComposerProbe")).toBeTruthy();
    expect(host.querySelector(".rail, [data-pip], .railGrip, [aria-label='Rail']")).toBeNull();
    const body = host.querySelector(".pBody")!;
    expect([...body.children].map((c) => c.className.trim())).toEqual(["pWin"]);
    expect(css).not.toMatch(/\.rail\b|--pip|--rw/);
    const i = css.indexOf(".pWin {");
    expect(css.slice(i, css.indexOf("}", i))).toContain("flex: 1 1 auto");
  });
});
