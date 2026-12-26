// @vitest-environment happy-dom
// The base desk with the ask layer absent (docs/product.md principle 12,
// "Two layers"): a gateway with no /plans, no /asks/yours and no model, so
// no ask record anywhere; the desk is whole, on a laptop and a phone
// (testdesk.tsx). baseproof.throw.test.tsx is the same desk with every ask
// part throwing.

import { afterEach, describe, expect, it } from "vitest";
import { askMissing, refreshPlans } from "./plans/plans";
import { baseWorks, cleanup, drawn, seed } from "./testdesk";

// Every gateway request: not here (an old host; no ask data at all).
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

afterEach(cleanup);

describe("the base desk, with the ask layer absent", () => {
  for (const phone of [false, true])
    it(`is whole: its session's row, tab, chat, composer and permission (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      await baseWorks(await drawn(), phone);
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
