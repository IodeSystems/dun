// @vitest-environment happy-dom
// The base desk with the ask layer absent (docs/product.md principle 12,
// "Two layers"): a gateway with no /plans, no /asks/yours and no model, so
// no ask record anywhere; the desk is whole, on a laptop and a phone
// (testdesk.tsx). baseproof.throw.test.tsx is the same desk with every ask
// part throwing. Each also draws the side bar grouped by what was asked
// (nav/grouping.ts on): every session still a plain row in its folder.
// Off, the side bar's Pinned, Active and Recent hold, and Recent's search works (testdesk.tsx tiersWork).
// A browser that kept the removed Asks view's switch on (localStorage
// dun-acp.asksView, docs/notes/desk-asks.md phase g) just gets the desk.

import { afterEach, describe, expect, it } from "vitest";
import { askMissing, refreshPlans } from "./plans/plans";
import { GROUPING_KEY } from "./nav/grouping";
import { baseWorks, cleanup, drawn, groupedWorks, seed, tiersWork } from "./testdesk";

// Every gateway request: not here (an old host; no ask data at all).
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

afterEach(cleanup);

describe("the base desk, with the ask layer absent", () => {
  for (const phone of [false, true])
    it(`is whole: its session's row, tab, chat, composer and permission; the side bar's Active and Recent (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      await baseWorks(await drawn(), phone);
      await tiersWork();
    });
});

describe("the base desk grouped by what was asked, with the ask layer absent", () => {
  for (const phone of [false, true])
    it(`is whole, every session a plain row in its folder, its recent ones under Recent (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      localStorage.setItem(GROUPING_KEY, "on");
      await baseWorks(await drawn(), phone);
      await groupedWorks();
    });
});

describe("the base desk, with the removed Asks view's switch still on in this browser", () => {
  for (const phone of [false, true])
    it(`is the desk, whole (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      localStorage.setItem("dun-acp.asksView", "on");
      const el = await drawn();
      expect(el.querySelector(".asksDesk, .asksPhone")).toBeNull();
      await baseWorks(el, phone);
      await tiersWork();
    });
});

describe("an ask on a host with no asks", () => {
  it("is read, then says it can't be read: never Reading… for good", async () => {
    expect(askMissing("old", true)).toBe("reading");
    expect(askMissing("gone", false)).toBe("unread"); // an unreachable host is never read
    await refreshPlans("old", true); // its gateway answers 404
    expect(askMissing("old", true)).toBe("unread");
  });
});
