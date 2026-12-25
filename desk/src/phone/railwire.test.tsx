// @vitest-environment happy-dom
// Wiring the rail into the phone view (Phone.tsx over Rail.tsx / rail.ts):
// with live things the rail is a flex sibling of the conversation column,
// so .pWin narrows by --rw and nothing is covered; with no live things no
// rail is mounted and the column keeps its full width. While the mobile
// keyboard is up (visualViewport shrunk past the .kb threshold) the rail
// is hidden and the composer keeps the full width; with the keyboard down
// the rail shows. happy-dom has no layout and applies no stylesheet, so
// the painted narrowing is proved structurally — DOM order, flex and
// --pip/--rw on the rail — against phone.css, as hostwindow.test.tsx
// proves the switch pill.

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
const rule = (selector: string) => {
  const i = css.indexOf(selector);
  expect(i, `a rule for ${selector}`).toBeGreaterThanOrEqual(0);
  const open = css.indexOf("{", i);
  return css.slice(open + 1, css.indexOf("}", open));
};

let host: HTMLDivElement;
let root: Root;
let vv: { width: number; height: number; offsetTop: number; handlers: Record<string, Set<() => void>> };
function installViewport(height: number) {
  vv = { width: 390, height, offsetTop: 0, handlers: {} };
  const add = (type: string, f: () => void) => ((vv.handlers[type] ??= new Set()).add(f));
  const remove = (type: string, f: () => void) => vv.handlers[type]?.delete(f);
  Object.defineProperty(window, "visualViewport", {
    configurable: true,
    value: { get width() { return vv.width; }, get height() { return vv.height; }, get offsetTop() { return vv.offsetTop; }, addEventListener: add, removeEventListener: remove },
  });
}
const dispatchViewport = () => act(() => vv.handlers.resize?.forEach((f) => f()));

function seed(live: boolean) {
  const cur = { ...newSession("s1", "dun", "/w", "hz"), items: live ? [{ kind: "agent" as const, text: "hi" }] : [] };
  const sessions: Record<string, typeof cur> = { [cur.key]: cur };
  if (live) {
    const parked = { ...newSession("s2", "dun", "/w2", "hz"), items: [{ kind: "agent" as const, text: "parked" }] };
    sessions[parked.key] = parked;
  }
  store.set({
    host: "hz",
    hosts: [],
    conns: {},
    sessions: sessions as any,
    wins: { w1: { id: "w1", kind: "session", host: "hz", workspace: "hz", agent: "dun", sessionId: "s1", cwd: "/w" } } as any,
    mru: ["w1"],
    phone: true,
    switcher: false,
  });
}

const renderPhone = () => act(() => root.render(<Phone />));
const railEl = () => host.querySelector<HTMLElement>(".rail");
const pWin = () => host.querySelector<HTMLElement>(".pWin")!;

beforeEach(() => {
  installViewport(800);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
});

describe("the rail narrows the conversation column", () => {
  it("with live things the rail is a flex sibling after .pWin, narrowing it by --rw at 44px", () => {
    seed(true);
    renderPhone();
    expect(host.querySelector(".phone")!.classList.contains("kb")).toBe(false);
    const rail = railEl()!;
    expect(rail).toBeTruthy();
    expect(rail.dataset.side).toBe("right");
    expect(host.querySelectorAll("[data-pip]").length).toBeGreaterThan(0);
    // Beside, not over: the rail is .pWin's next sibling in the flex row,
    // so the column gives up exactly the rail's width and nothing sits
    // under the rail. An overlay would leave .pWin full width.
    const body = host.querySelector(".pBody")!;
    expect([...body.children].map((c) => c.className)).toEqual(["pWin ", "rail"]);
    expect(pWin().nextElementSibling).toBe(rail);
    expect(rail.style.position).toBe(""); // not absolute/fixed
    expect(rail.style.flex).toBe("0 0 auto");
    expect(rail.style.width).toBe("var(--pip)");
    expect(rail.style.getPropertyValue("--pip")).toBe("44px");
    expect(rail.style.getPropertyValue("--rw")).toBe("var(--pip)");
    // The CSS side of the same contract: .pWin absorbs, the rail takes
    // --rw, and --rw tracks --pip.
    expect(rule(".pWin")).toContain("flex: 1 1 auto");
    expect(rule(".pWin")).toContain("min-width: 0");
    expect(rule(".phone .rail")).toContain("flex: 0 0 auto");
    expect(rule(".phone .rail")).toContain("width: var(--rw)");
    expect(css).toContain("--rw: var(--pip)");
    expect(css).toContain("--pip: 44px");
  });

  it("narrowing tracks --pip, not a hardcoded width, at a second pip size", () => {
    seed(true);
    renderPhone();
    const rail = railEl()!;
    // A second --pip size: set ONLY --pip. --rw must still be defined
    // as var(--pip), so it resolves to the new size rather than a
    // hardcoded 36px (or the old 44px) the test just set itself.
    act(() => {
      rail.style.setProperty("--pip", "36px");
    });
    expect(rail.style.getPropertyValue("--pip")).toBe("36px");
    expect(rail.style.getPropertyValue("--rw")).toBe("var(--pip)");
    expect(rail.style.width).toBe("var(--pip)"); // still the variable
    expect(rule(".phone .rail")).toContain("width: var(--rw)");
    expect([...host.querySelector(".pBody")!.children].map((c) => c.className)).toEqual(["pWin ", "rail"]);
    expect(pWin().nextElementSibling).toBe(rail);
  });

  it("on a chat's resource tab no rail is mounted: the tabs' strip under the title bar says how each stands", () => {
    seed(true);
    act(() => store.set((st) => ({ wins: { ...st.wins, r1: { id: "r1", kind: "artifact", host: "hz", ask: "", n: -1, name: "notes.md", of: "hz/dun/s1", path: "/w/notes.md" } } as any, mru: ["r1", "w1"], layout: { root: { t: "leaf", id: "t1", tabs: ["w1", "r1"], active: 1 }, focus: "t1", last: null, zoom: null } })));
    renderPhone();
    expect(railEl()).toBeNull();
    expect([...host.querySelector(".pBody")!.children].map((c) => c.className)).toEqual(["pWin "]);
    act(() => store.set({ layout: { root: null, focus: null, last: null, zoom: null } }));
  });

  it("with no live things no rail is mounted and the column is not narrowed", () => {
    seed(false);
    renderPhone();
    expect(railEl()).toBeNull();
    expect(host.querySelector("[data-pip]")).toBeNull();
    expect([...host.querySelector(".pBody")!.children].map((c) => c.className)).toEqual(["pWin "]);
    expect(pWin()).toBeTruthy();
  });
});

describe("the keyboard hides the rail", () => {
  it("hides the rail and leaves the composer full width while up, shows it again when down", () => {
    seed(true);
    renderPhone();
    expect(railEl()).toBeTruthy();
    expect(host.querySelector(".pComposerProbe")).toBeTruthy();

    vv.height = 500; // 800 -> 500: past the 120px .kb threshold
    dispatchViewport();
    expect(host.querySelector(".phone")!.classList.contains("kb")).toBe(true);
    expect(railEl()).toBeNull(); // hidden, not covered: unmounted
    expect(rule(".phone.kb .rail")).toContain("display: none");
    // The composer keeps the full row: only .pWin remains in .pBody.
    expect([...host.querySelector(".pBody")!.children].map((c) => c.className)).toEqual(["pWin "]);
    expect(host.querySelector(".pComposerProbe")).toBeTruthy();

    vv.height = 800;
    dispatchViewport();
    expect(host.querySelector(".phone")!.classList.contains("kb")).toBe(false);
    expect(railEl()).toBeTruthy();
    expect(pWin().nextElementSibling).toBe(railEl());
  });
});
