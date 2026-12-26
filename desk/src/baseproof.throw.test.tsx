// @vitest-environment happy-dom
// The base desk with the ask layer throwing (docs/product.md principle 12,
// "Two layers"): every ask part a base surface draws or computes throws,
// the side bar's ask sections, a session's tree, the tab head's links,
// the chat's ask lines and its live request's card, In this chat, the
// phone's count; the desk is whole all the same, on a laptop and a phone
// (testdesk.tsx, as baseproof.test.tsx with the layer absent). And a
// broken Asks view, whose switch is kept in this browser, gives the desk
// back, now and on the next load. Grouped by what was asked (nav/grouping.ts),
// the same: every session still a plain row in its folder.

import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

const boom = () => {
  throw new Error("the ask layer throws (a test)");
};

vi.mock("./asks/AsksView", async (orig) => ({ ...(await orig<object>()), AsksView: boom }));
vi.mock("./plans/ChatAsks", async (orig) => ({ ...(await orig<object>()), WaitingLink: boom, YourAsksLink: boom, AskLine: boom, callOutcomes: boom, resolvedAsks: boom, answerNotice: boom, callToPerson: boom, changesPlans: boom }));
vi.mock("./plans/AskCard", async (orig) => ({ ...(await orig<object>()), AskCard: boom }));
vi.mock("./artifact/InThisChat", async (orig) => ({ ...(await orig<object>()), InThisChat: boom }));
vi.mock("./artifact/ResourceWin", async (orig) => ({ ...(await orig<object>()), resDot: boom }));
vi.mock("./nav/tree", async (orig) => ({ ...(await orig<object>()), sessionTree: boom, tasksOf: boom, summaryText: boom }));
vi.mock("./plans/waitqueue", async (orig) => ({ ...(await orig<object>()), queueOf: boom }));
vi.mock("./overview/overview", async (orig) => ({ ...(await orig<object>()), ownedItems: boom }));
vi.mock("./plans/plans", async (orig) => ({ ...(await orig<object>()), asksOfSession: boom, liveAskOf: boom }));
vi.mock("./yourasks/yourasks", async (orig) => ({ ...(await orig<object>()), bySession: boom }));
vi.mock("./nav/askrows", async (orig) => ({ ...(await orig<object>()), asksByChat: boom, askOfRow: boom, rowAsk: boom }));

const { baseWorks, cleanup, drawn, groupedWorks, seed, tiersWork } = await import("./testdesk");
const { GROUPING_KEY } = await import("./nav/grouping");
const { asksViewOn, reloadAsksViewForTest, setAsksView } = await import("./asks/toggle");
const { rec } = await import("./debug/recorder");
const { resetAskSafeForTest } = await import("./asklayer");

/** The ask parts that threw and were held (the debug panel's Errors): where each was. */
const held = () => [...new Set(rec.errors.items().map((e) => /^ask layer: (.+?): the ask layer throws/.exec(e.message)?.[1]).filter(Boolean))];

// Where each throw was held, on a laptop and on a phone.
const LAPTOP = ["chat: In this chat", "chat: a call to the person", "chat: a plan call", "chat: its ask lines", "chat: the answered asks", "chat: the calls' outcomes", "chat: the live request", "side bar: Overview", "side bar: Waiting on you", "side bar: Your asks", "side bar: a session's tree", "tab head"];
const PHONE = ["chat: In this chat", "chat: its asks' links", "chat: the live request", "phone: Waiting on you's count", "side bar: Your asks"];

// Every gateway request: not here.
globalThis.fetch = (async () => new Response("", { status: 404 })) as any;

afterEach(() => {
  cleanup();
  rec.clear();
  resetAskSafeForTest();
  reloadAsksViewForTest();
});

describe("the base desk, with the ask layer throwing", () => {
  for (const phone of [false, true])
    it(`is whole: its session's row, tab, chat, composer and permission; the side bar's Active and Recent (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      await baseWorks(await drawn(), phone);
      await tiersWork();
      expect(held()).toEqual(expect.arrayContaining(phone ? PHONE : LAPTOP)); // each threw, and was held there
    });

  for (const phone of [false, true])
    it(`grouped by what was asked, is whole, every session a plain row in its folder, its recent ones under Recent (${phone ? "phone" : "laptop"})`, async () => {
      seed(phone);
      localStorage.setItem(GROUPING_KEY, "on");
      await baseWorks(await drawn(), phone);
      await groupedWorks();
      expect(held()).toEqual(expect.arrayContaining([...(phone ? PHONE : LAPTOP), "side bar: the rows' asks", "side bar: a row's ask"]));
    });

  it("a broken Asks view turns its switch off and draws the desk, which a reload keeps", async () => {
    seed(false);
    setAsksView(true);
    const el = await drawn();
    expect(asksViewOn()).toBe(false);
    expect(localStorage.getItem("dun-acp.asksView")).toBeNull(); // the next load draws the desk too
    expect(el.querySelector(".toast")?.textContent).toContain("The Asks view failed to show");
    await baseWorks(el, false);
  });
});

describe("the desk-wide error screen", () => {
  it("draws Sessions on Try again, never the broken Asks view again", async () => {
    const { Boundary } = await import("./debug/Boundary");
    const { createRoot } = await import("react-dom/client");
    setAsksView(true);
    let fail = true;
    const Body = () => {
      if (fail) throw new Error("the desk failed (a test)");
      return <p className="drawn">drawn</p>;
    };
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    await act(async () =>
      root.render(
        <Boundary where="desk" onReset={() => setAsksView(false)}>
          <Body />
        </Boundary>,
      ),
    );
    expect(el.querySelector(".boundary")).not.toBeNull();
    fail = false;
    await act(async () => [...el.querySelectorAll("button")].find((b) => b.textContent === "Try again")!.click());
    expect(asksViewOn()).toBe(false);
    expect(el.querySelector(".drawn")).not.toBeNull();
    act(() => root.unmount());
  });
});
