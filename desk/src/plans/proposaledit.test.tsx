// @vitest-environment happy-dom
// Correcting a proposal on the desk (docs/decisions.md "Correcting a
// proposal", Carl 2026-12-22): each edit a row in the proposal (old → new
// title, the fields changed, who, when; the detail folded); an approval
// names the version on screen, and a stale one says what changed and
// approves the new version once it shows; Withdraw (left of Approve) needs
// a reason and posts it.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { AskCard } from "./AskCard";
import { answerBody, editChanges, resetPlansForTest, toAsk } from "./plans";
import { editHead } from "./ProposalEdits";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
let answer: () => Response = () => new Response(JSON.stringify({ sent: "ok" }), { status: 200 });
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  const u = String(url);
  if (u.endsWith("/api/graphql")) return new Response("404 page not found", { status: 404 }); // an older host: the routes
  if (init?.method === "POST") {
    posts.push({ url: u, body: JSON.parse(String(init.body)) });
    if (u.endsWith("/plans/withdraw")) return new Response(JSON.stringify({ sent: "step 1: you withdrew it: Dana answered" }), { status: 200 });
    return answer();
  }
  return new Response(JSON.stringify({ plans: [], asks: [], askSteps: [] }), { status: 200 });
}) as any;

const v1 = { title: "Propose post to #team", use: "post to #team", why: "Carl asked", artifacts: [{ name: "post", text: "Friday: shipped it." }] };
const v2 = { title: "Propose post to #team about Friday", use: "post to #team about Friday", why: "Carl asked", artifacts: [{ name: "post", text: "Friday: shipped the login fix." }] };
const row = (version: number) => ({
  id: "pa1",
  session: "s1",
  agent: "dun",
  sessionId: "s1",
  cwd: "/w",
  step: "1",
  kind: "approve",
  question: "Approve post?",
  use: v2.use,
  artifacts: [{ label: "post", name: "post", text: v2.artifacts[0].text }],
  version,
  edits: [{ id: "pa1", session: "s1", step: "1", kind: "revised", version: 2, by: "discussion", at: "2026-12-22T14:02:00Z", before: v1, after: v2 }],
});

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  posts = [];
  answer = () => new Response(JSON.stringify({ sent: "ok" }), { status: 200 });
  resetPlansForTest();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const button = (t: string) => [...host.querySelectorAll<HTMLButtonElement>(".plActs button")].find((b) => b.textContent === t);
const type = (v: string) =>
  act(async () => {
    const ta = host.querySelector<HTMLTextAreaElement>(".plNote textarea")!;
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(ta, v);
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  });

describe("a proposal's edits", () => {
  it("reads as one row: old → new title, the other fields by name, who, when", () => {
    const a = toAsk("hz", row(2))!;
    expect(a.version).toBe(2);
    expect(editHead(a.edits![0], new Date("2026-12-22T18:00:00Z"))).toBe("Revised in discussion, 14:02: v1 → v2: “Propose post to #team” → “Propose post to #team about Friday”; use, artifacts changed");
    expect(editHead({ kind: "withdrawn", version: 2, by: "person", at: "", reason: "not now" })).toBe("Withdrawn by you: not now");
  });

  it("shows in the proposal, its fields folded; Withdraw sits left of Approve", async () => {
    await act(async () => root.render(<AskCard a={toAsk("hz", row(2))!} />));
    const edit = host.querySelector(".obEdits details")!;
    expect(edit.hasAttribute("open")).toBe(false);
    expect(edit.querySelector("summary")!.textContent).toContain("v1 → v2");
    expect(edit.querySelector("del")!.textContent).toBe("Propose post to #team");
    const acts = [...host.querySelectorAll(".plActs button")].map((b) => b.textContent);
    expect(acts.slice(-2)).toEqual(["Withdraw", "Approve"]);
  });

  it("a question's revision shows its options old → new, and its question once (it is the title)", () => {
    const e = { kind: "revised" as const, version: 2, by: "discussion", at: "",
      before: { title: "Which db?", question: "Which db?", options: ["SQLite", "Postgres"] },
      after: { title: "Which store for the cache?", question: "Which store for the cache?", options: ["SQLite", "Redis"] } };
    expect(editChanges(e)).toEqual([
      { field: "title", was: "Which db?", now: "Which store for the cache?" },
      { field: "options", was: "SQLite, Postgres", now: "SQLite, Redis" },
    ]);
    expect(editHead(e)).toBe("Revised in discussion: v1 → v2: “Which db?” → “Which store for the cache?”; options changed");
    // Options alone: the row names them.
    const o = { ...e, after: { ...e.before, options: ["SQLite", "Redis"] } };
    expect(editChanges(o)).toEqual([{ field: "options", was: "SQLite, Postgres", now: "SQLite, Redis" }]);
    // A question apart from its title: said as the question.
    const q = { ...e, before: { title: "Step 3", question: "Which db?" }, after: { title: "Step 3", question: "Which cache?" } };
    expect(editChanges(q)).toEqual([{ field: "question", was: "Which db?", now: "Which cache?" }]);
  });

  it("shows a question's new options in its row, folded", async () => {
    const r = row(2) as any;
    r.edits = [{ kind: "revised", version: 2, by: "discussion", at: "", before: { title: "Which db?", options: ["SQLite", "Postgres"] }, after: { title: "Which db?", options: ["SQLite", "Redis"] } }];
    await act(async () => root.render(<AskCard a={toAsk("hz", r)!} />));
    const f = [...host.querySelectorAll(".obEditFields > div")].find((d) => d.querySelector("dt")!.textContent === "options")!;
    expect([f.querySelector("del")!.textContent, f.querySelector("ins")!.textContent]).toEqual(["SQLite, Postgres", "SQLite, Redis"]);
  });

  it("an approval names the version shown", () => {
    expect(answerBody(toAsk("hz", row(2))!, { approve: true })).toEqual({ id: "pa1", version: 2, approve: true });
  });

  it("a stale approval says what changed and Approve waits for the new version", async () => {
    answer = () =>
      new Response(
        "the proposal changed since it was shown: you were shown version 2 of proposal pa1 and it is at version 3 now. What changed:\nproposal pa1 (step 1) revised by agent, v2 → v3: why \"Carl asked\" → \"Carl wants it Friday\"\nRead it again and answer the version you see.",
        { status: 400 },
      );
    await act(async () => root.render(<AskCard a={toAsk("hz", row(2))!} />));
    await act(async () => button("Approve")!.click());
    await flush();
    expect(host.querySelector(".plStale")!.textContent).toContain('revised by agent, v2 → v3: why "Carl asked" → "Carl wants it Friday"');
    expect(button("Approve")!.disabled).toBe(true);
    answer = () => new Response(JSON.stringify({ sent: "step 1: you approved post" }), { status: 200 });
    await act(async () => root.render(<AskCard a={toAsk("hz", row(3))!} />));
    expect(host.querySelector(".plStale")!.textContent).toContain("It changed to v3");
    await act(async () => button("Approve")!.click());
    await flush();
    expect(posts.at(-1)!.body).toEqual({ id: "pa1", version: 3, approve: true });
  });

  it("Withdraw needs a reason, then posts it", async () => {
    await act(async () => root.render(<AskCard a={toAsk("hz", row(2))!} />));
    await act(async () => button("Withdraw")!.click());
    expect(button("Withdraw")!.disabled).toBe(true);
    await type("Dana answered it herself");
    await act(async () => button("Withdraw")!.click());
    await flush();
    expect(posts).toEqual([{ url: "/h/hz/plans/withdraw", body: { id: "pa1", reason: "Dana answered it herself" } }]);
    expect(host.querySelector(".plSaid")!.textContent).toContain("you withdrew it");
  });
});
