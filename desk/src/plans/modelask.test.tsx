// @vitest-environment happy-dom
// A spawn's model move is dund's ask, kind model (docs/dun-acp.md "Model
// approvals (as built)"): on no step, it reads from GET /plans, and its
// answer bar is Deny on the left, Allow <to> instead of <from> and Allow once
// (the primary) on the right; each posts its choice.

import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it } from "vitest";
import { AskAnswerBar } from "./AskAnswerBar";
import { answerBody, MODEL_ONCE, toAsk } from "./plans";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let posts: { url: string; body: any }[] = [];
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 });
  if (init?.method === "POST") {
    posts.push({ url: String(url), body: JSON.parse(String(init.body)) });
    return new Response('{"sent":"a sub-agent on local/big: you chose \\"Allow once\\""}', { status: 200 });
  }
  return new Response("", { status: 404 });
}) as any;

const row = {
  id: "pa9",
  session: "d0",
  agent: "dun",
  sessionId: "d0",
  cwd: "/w/api",
  step: "",
  stepTitle: "a sub-agent on local/big",
  kind: "model",
  question: "The main agent wants a sub-agent on big on local, which costs more. Allow it?",
  options: [{ label: "Allow once" }, { label: "Allow big on local instead of picked, this session" }, { label: "Deny for this session" }],
  recommend: "Allow once",
};

afterEach(() => {
  posts = [];
  document.body.innerHTML = "";
});

describe("a model ask", () => {
  it("reads on no step, and answers by its choice only", () => {
    const a = toAsk("h", row);
    expect(a?.kind).toBe("model");
    expect(a?.step).toBe("");
    expect(answerBody({ id: "pa9", kind: "model" }, { choice: MODEL_ONCE })).toEqual({ id: "pa9", choice: "Allow once" });
    expect(answerBody({ id: "pa9", kind: "model", options: a!.options }, { choice: "Deny for this session" })).toEqual({ id: "pa9", choice: "Deny for this session" });
    expect(answerBody({ id: "pa9", kind: "model", options: a!.options }, { choice: "Allow everything" })).toMatch(/Allow it once/);
    expect(answerBody({ id: "pa9", kind: "model" }, { note: "sure" })).toMatch(/Allow it once/);
    expect(answerBody({ id: "pa9", kind: "model" }, { reject: true })).toEqual({ id: "pa9", reject: true });
  });

  it("is Deny left, Allow for this session, Allow once the primary right", async () => {
    const a = toAsk("h", row)!;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => root.render(<AskAnswerBar a={a} />));
    const buttons = [...host.querySelectorAll(".plActs button")] as HTMLButtonElement[];
    expect(buttons.map((b) => b.textContent)).toEqual(["Deny for this session", "Allow big on local instead of picked, this session", "Allow once"]);
    expect(buttons.map((b) => b.className === "primary")).toEqual([false, false, true]);
    expect(host.querySelector("textarea, .plOpts")).toBeNull();
    await act(async () => buttons[2].click());
    expect(posts.map((p) => p.body)).toEqual([{ id: "pa9", choice: "Allow once" }]);
    expect(host.textContent).toContain('you chose "Allow once"');
    root.unmount();
  });
});
