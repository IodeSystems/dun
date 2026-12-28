// @vitest-environment happy-dom
// A harness review's proposal is reported through Report a bug (Carl
// 2026-12-18: "offer the user to review and submit the friction report"):
// "Report to <the tracker>" opens the form prefilled with the items
// ticked, each with its cost; nothing is sent until the form's own Report,
// what the person edited is what goes, and then the answer carries the
// report's ref. Cancel sends nothing. With no tracker: that, and Copy.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

let available = true;
vi.mock("../debug/reports", async (orig) => {
  const real: any = await orig();
  return { ...real, info: async () => (available ? { available: true, label: "dun's tracker" } : { available: false }) };
});
vi.mock("../debug/report", () => ({ buildReport: () => ({ attached: "the debug report" }), reportJSON: () => "{}" }));

const { BugDialog } = await import("../debug/BugDialog");
const { AskCard } = await import("./AskCard");
const { toAsk } = await import("./plans");
const { frictionReport } = await import("./friction");

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  const u = String(url);
  if (u.endsWith("/debug/info")) return new Response(JSON.stringify({ available: true, label: "dun's tracker" }), { status: 200 });
  if (u.endsWith("/api/graphql")) return new Response("404 page not found", { status: 404 }); // an older host: the routes
  if (init?.method === "POST") {
    const body = JSON.parse(String(init.body));
    posts.push({ url: u, body: u.endsWith("/debug/report") ? JSON.parse(body.payload) : body });
    if (u.endsWith("/debug/report")) return new Response(JSON.stringify({ issue: "i_7", url: "https://t.example/i_7" }), { status: 200 });
    return new Response(JSON.stringify({ sent: "Reported 1, 3 as i_7." }), { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

const row = {
  id: "review:ab12",
  session: "review:ab12",
  agent: "fake",
  sessionId: "",
  cwd: "/w/site",
  step: "",
  kind: "approve",
  goal: "Harness review of “Users migration”",
  question: "Report the items ticked: you read the report, edit it if you like, and send it with Report a bug.",
  use: "you read the report, edit it if you like, and send it with Report a bug",
  at: "2026-12-16T10:00:00Z",
  artifacts: [1, 2, 3].map((n) => ({ label: `${n}. item ${n}`, name: `${n}. item ${n}`, text: `why ${n}` })),
  review: {
    kind: "harness",
    of: "Users migration",
    taskKind: "plan a release",
    items: [
      { n: 1, title: "dunctl plan show lies", body: "It showed another plan.", sort: "defect", cost: "3 tool calls" },
      { n: 2, title: "dunctl help is long", body: "It scrolled.", sort: "friction", cost: "11 tool calls" },
      { n: 3, title: "dunctl rename needs the id", body: "It looked it up.", sort: "friction", cost: "14 tool calls, about 6 minutes", recurs: true },
    ],
  },
};

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  posts = [];
  available = true;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const primary = () => host.querySelector<HTMLButtonElement>(".plActs button.primary")!;
const form = () => host.querySelector<HTMLFormElement>("form.bugForm");
const textArea = () => host.querySelector<HTMLTextAreaElement>("#bugText")!;
const type = (ta: HTMLTextAreaElement, v: string) =>
  act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(ta, v);
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  });

describe("a harness review's friction report", () => {
  it("is one report of the items ticked, each with its cost and recurrence; a bug when one is a defect", () => {
    const a = toAsk("hz", row)!;
    expect(a.review!.items[2]).toEqual({ n: 3, title: "dunctl rename needs the id", body: "It looked it up.", sort: "friction", cost: "14 tool calls, about 6 minutes", recurs: true });
    expect(frictionReport(a.review!, [1, 3])).toEqual({
      kind: "bug",
      text:
        "Friction in dun, found by a harness review of a closed session (task: plan a release).\n\n" +
        "1. dunctl plan show lies\nDefect. Cost: 3 tool calls. First seen.\nIt showed another plan.\n\n" +
        "3. dunctl rename needs the id\nFriction. Cost: 14 tool calls, about 6 minutes. Recurs: in the harness log from earlier reviews.\nIt looked it up.",
    });
    expect(frictionReport(a.review!, [2]).kind).toBe("feature");
  });

  it("opens Report a bug prefilled; Cancel sends nothing; the form's Report sends the edited words, then the answer with its ref", async () => {
    const a = toAsk("hz", row)!;
    await act(async () =>
      root.render(
        <>
          <AskCard a={a} />
          <BugDialog />
        </>,
      ),
    );
    await flush();
    expect(primary().textContent).toBe("Report to dun's tracker");
    expect([...host.querySelectorAll(".plActs button")].map((b) => b.textContent)).toEqual(["Reject", "Discuss", "Report to dun's tracker"]);

    // Opened, then cancelled: nothing sent, the proposal still open.
    await act(async () => primary().click());
    await flush();
    expect(form()).not.toBeNull();
    expect(textArea().value).toContain("3. dunctl rename needs the id\nFriction. Cost: 14 tool calls, about 6 minutes. Recurs");
    expect(host.querySelector<HTMLInputElement>('input[name="bugKind"]')!.checked).toBe(true); // a bug: item 1 is a defect
    const [attach, shot] = [...form()!.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect([attach.checked, shot.checked]).toEqual([false, false]);
    const cancel = [...form()!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "Cancel")!;
    await act(async () => cancel.click());
    expect(form()).toBeNull();
    expect(posts).toEqual([]);
    expect(primary().textContent).toBe("Report to dun's tracker");

    // Item 2 unticked, the words edited, then the form's own Report.
    const picks = [...host.querySelectorAll<HTMLInputElement>(".obArt input.obPick")];
    act(() => picks[1].click());
    await act(async () => primary().click());
    await flush();
    expect(textArea().value).not.toContain("dunctl help is long");
    const edited = textArea().value.replace("It looked it up.", "It looked it up, twice.");
    await type(textArea(), edited);
    expect(posts).toEqual([]);
    const send = form()!.querySelector<HTMLButtonElement>('button[type="submit"]')!;
    expect(send.textContent).toBe("Report to dun's tracker");
    await act(async () => send.click());
    await flush();
    await flush();
    expect(posts.map((p) => p.url)).toEqual(["/debug/report", "/h/hz/plans/answer"]);
    expect(posts[0].body).toMatchObject({ kind: "bug", text: edited.trim() });
    expect(posts[0].body.report).toBeUndefined();
    expect(posts[0].body.screenshot).toBeUndefined();
    expect(posts[1].body).toEqual({ id: "review:ab12", approve: true, items: [1, 3], report: { issue: "i_7", url: "https://t.example/i_7" } });
    expect(form()!.textContent).toContain("Reported as i_7");
    expect(host.querySelector(".plSaid")!.textContent).toBe("Sent: Reported 1, 3 as i_7.");
  });

  it("with no tracker says so and offers Copy of the items ticked; nothing is sent", async () => {
    available = false;
    let copied = "";
    Object.defineProperty(navigator, "clipboard", { value: { writeText: async (t: string) => void (copied = t) }, configurable: true });
    await act(async () => root.render(<AskCard a={toAsk("hz", row)!} />));
    await flush();
    expect(host.querySelector(".plActs [role=status]")!.textContent).toBe("Bug reports are not set up here");
    expect(primary().textContent).toBe("Copy");
    await act(async () => primary().click());
    await flush();
    expect(copied).toBe(frictionReport(toAsk("hz", row)!.review!, [1, 2, 3]).text);
    expect(primary().textContent).toBe("Copied");
    expect(posts).toEqual([]);
  });
});
