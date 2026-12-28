// @vitest-environment happy-dom
// An ask or a step a message names (address.ts proseAddress; remark.ts,
// AddrLink.tsx): a link that opens it in the Plans window.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
vi.mock("../net", () => ({ gwFetch: () => new Promise(() => {}), gwSocket: () => ({}) }));

const { Markdown } = await import("../markdown/Markdown");
const store = await import("../store");

let root: Root;
let el: HTMLDivElement;
beforeEach(() => {
  el = document.createElement("div");
  document.body.append(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  vi.restoreAllMocks();
});

const links = () => [...el.querySelectorAll<HTMLAnchorElement>('a[data-kind="addr"]')];

describe("addresses in a message", () => {
  it("link asks and steps, in prose and inline code, and leave other words", () => {
    act(() => root.render(<Markdown text={"Your ask ya3 waits on 20261217-150405#3@hz, see `ask:pa67`; issue#3 and C# stay."} cwd="/w" host="box" />));
    expect(links().map((a) => a.textContent)).toEqual(["ya3", "20261217-150405#3@hz", "ask:pa67"]);
    expect(links()[1].title).toBe("Open step 3 of 20261217-150405 on hz");
  });
  it("open what they name, on the address's host else the chat's", () => {
    act(() => root.render(<Markdown text={"ya3 20261217-150405#3@hz pa67"} cwd="/w" host="box" />));
    const views = links().map((a) => {
      act(() => a.click());
      const w = store.get().wins[store.PLANS_WIN];
      return w?.kind === "plans" ? w.view : undefined;
    });
    expect(views).toEqual([
      { host: "box", yourAsk: "ya3" },
      { host: "hz", session: "20261217-150405", step: "3" },
      { host: "box", ask: "pa67" },
    ]);
  });
});
