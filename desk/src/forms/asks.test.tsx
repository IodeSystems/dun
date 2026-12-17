// @vitest-environment happy-dom
// Every ask as one choice list (docs/dun-acp.md "Asking the person: one
// choice list"): a permission (the narrowest allow first, refusals muted,
// "Reject, and tell the agent…"), dun's ask_user (a click answers, no
// Submit; recommended highlighted; "Something else…"; Skip declines), a
// form with fields (Send at the right, Esc skip), and the answered line.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyNotes, newSession, type Ask } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { PermissionCard as AskCard, permissionOrder } from "../plans/AskCard";
import { FormCard, singleChoice } from "./FormCard";
import { Answered } from "./ChoiceList";
import { formOf } from "./form";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
let answers: any[];
let asked: [string, any][];
beforeEach(() => {
  answers = [];
  asked = [];
  store.setConnForTest("box", "fake", { state: "open", request: async (m: string, p: any) => (asked.push([m, p]), {}) as any });
  const s = applyNotes(newSession("s1", "fake", "/w", "box"), [], 0);
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

const ask = (method: string, params: any): Ask => ({ method, params, rid: "1", answer: (r) => void answers.push(r) });
const rows = () => [...host.querySelectorAll<HTMLElement>('[role="option"]')];
const labels = () => rows().map((r) => r.querySelector(".chLabel")!.textContent);
const on = () => rows().find((r) => r.getAttribute("aria-selected") === "true")?.querySelector(".chLabel")?.textContent;
const key = (k: string, el: Element = host.querySelector(".choices")!) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true })));
const type = (el: HTMLInputElement, v: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, v);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });

const PERM = {
  sessionId: "s1",
  toolCall: { title: "Run rm -rf build/", kind: "execute", rawInput: { command: "rm -rf build/" } },
  options: [
    { optionId: "ra", name: "Reject always", kind: "reject_always" },
    { optionId: "r", name: "Reject", kind: "reject_once" },
    { optionId: "aa", name: "Allow always", kind: "allow_always" },
    { optionId: "a", name: "Allow once", kind: "allow_once" },
  ],
};

describe("a permission", () => {
  it("lists the narrowest allow first and highlighted, the refusals last and muted, the command above", () => {
    expect(permissionOrder(PERM.options).map((o) => o.kind)).toEqual(["allow_once", "allow_always", "reject_once", "reject_always"]);
    act(() => root.render(<AskCard ask={ask("session/request_permission", PERM)} cwd="/w" host="box" skey="box/fake/s1" />));
    expect(host.querySelector(".chQ")!.textContent).toBe("Run rm -rf build/");
    expect(host.querySelector(".tcmd")!.textContent).toBe("$ rm -rf build/");
    expect(labels()).toEqual(["Allow once", "Allow always", "Reject", "Reject always"]);
    expect(on()).toBe("Allow once");
    expect(rows().map((r) => r.className.includes("muted"))).toEqual([false, false, true, true]);
    expect(host.querySelector<HTMLInputElement>("input.chFree.row")!.placeholder).toBe("Reject, and tell the agent…");
  });

  it("answers on a number key and folds to one line in the log", () => {
    act(() => root.render(<AskCard ask={ask("session/request_permission", PERM)} cwd="/w" host="box" skey="box/fake/s1" />));
    key("2");
    expect(answers).toEqual([{ outcome: { outcome: "selected", optionId: "aa" } }]);
    expect(store.get().sessions["box/fake/s1"].items.at(-1)).toEqual({ kind: "answered", question: "Run rm -rf build/", answer: "Allow always", no: false, detail: "$ rm -rf build/" });
  });

  it("rejects, and sends the words as the next message", async () => {
    act(() => root.render(<AskCard ask={ask("session/request_permission", PERM)} cwd="/w" host="box" skey="box/fake/s1" />));
    const input = host.querySelector<HTMLInputElement>("input.chFree")!;
    key("5"); // its number puts the caret in it
    expect(document.activeElement).toBe(input);
    type(input, "use make clean instead");
    key("Enter", input);
    await act(async () => {});
    expect(answers).toEqual([{ outcome: { outcome: "selected", optionId: "r" } }]);
    expect(asked.some(([m, p]) => m === "session/prompt" && JSON.stringify(p).includes("use make clean instead"))).toBe(true);
  });
});

const ASK_USER = {
  message: "Which database should the tests use?",
  requestedSchema: {
    type: "object",
    properties: {
      db: { type: "string", title: "Which database should the tests use?", description: "fast; no docker needed · matches production", enum: ["SQLite in memory", "Postgres in docker"] },
      other: { type: "string", title: "Your answer", _meta: { _askUserQuestionCustomAnswer: true } },
    },
    required: ["db"],
  },
  // As dun sends it (internal/acp/elicit.go askMeta; docs/acp.md "The choice list").
  _meta: {
    dun: {
      question: "Which database should the tests use?",
      agent: "dun",
      options: [
        { value: "SQLite in memory", detail: "fast; no docker needed", recommended: true },
        { value: "Postgres in docker", detail: "matches production" },
      ],
      recommended: ["SQLite in memory"],
      freeText: true,
      skip: true,
      multi: false,
      index: 1,
      deadline: new Date(Date.now() + 299_000).toISOString(),
      timeoutSeconds: 299,
      onTimeout: "it picks SQLite",
    },
  },
};
// The same question, closed (dunctl ask --closed), with no skip, the person's second since their prompt.
const CLOSED = { ...ASK_USER, _meta: { dun: { ...ASK_USER._meta.dun, freeText: false, skip: false, index: 2, deadline: undefined, timeoutSeconds: undefined } } };

describe("dun's ask_user, one choice", () => {
  it("is a choice list: details, recommended highlighted, Something else… second to last, Skip last; a quiet deadline", () => {
    expect(singleChoice(formOf(ASK_USER))?.name).toBe("db");
    act(() => root.render(<FormCard ask={ask("elicitation/create", ASK_USER)} />));
    expect(host.querySelector(".chQ")!.textContent).toBe("Which database should the tests use?");
    expect(labels()).toEqual(["SQLite in memory", "Postgres in docker", "Skip"]);
    expect(rows().map((r) => r.querySelector(".chDetail")?.textContent ?? null)).toEqual(["fast; no docker needed", "matches production", null]);
    expect(rows()[0].querySelector(".chRec")!.textContent).toBe("recommended");
    expect(on()).toBe("SQLite in memory");
    expect([...host.querySelectorAll(".chNum")].map((n) => n.textContent)).toEqual(["1", "2", "3", "4"]); // Something else… is 3
    expect(host.querySelector(".chTextRow input")!.getAttribute("placeholder")).toBe("Something else…");
    expect(rows()[2].className).toContain("muted");
    expect(host.querySelector(".chTime")!.textContent).toMatch(/^decides itself in 4:5\d · then it picks SQLite$/);
    expect(host.textContent).not.toContain("Submit");
  });

  it("answers on a click, with no Submit", () => {
    act(() => root.render(<FormCard ask={ask("elicitation/create", ASK_USER)} />));
    act(() => rows()[1].click());
    expect(answers).toEqual([{ action: "accept", content: { db: "Postgres in docker" } }]);
  });

  it("sends the person's own words from Something else…", () => {
    act(() => root.render(<FormCard ask={ask("elicitation/create", ASK_USER)} />));
    const input = host.querySelector<HTMLInputElement>(".chTextRow input")!;
    type(input, "DuckDB");
    key("Enter", input);
    expect(answers).toEqual([{ action: "accept", content: { other: "DuckDB" } }]);
  });

  it("declines on Skip and on Esc", () => {
    act(() => root.render(<FormCard ask={ask("elicitation/create", ASK_USER)} />));
    key("4");
    key("Escape");
    expect(answers).toEqual([{ action: "decline" }, { action: "decline" }]);
    expect(host.querySelector(".chEsc")!.textContent).toBe("Esc skip");
    expect(host.textContent).not.toContain("Question 1");
  });

  it("offers no Something else… without freeText, no Skip without skip (Esc cancels), and says Question 2", () => {
    act(() => root.render(<FormCard ask={ask("elicitation/create", CLOSED)} />));
    expect(labels()).toEqual(["SQLite in memory", "Postgres in docker"]);
    expect(host.querySelector(".chTextRow")).toBeNull();
    expect(host.textContent).toContain("Question 2");
    expect(host.textContent).not.toContain("decides itself");
    key("Escape");
    expect(answers).toEqual([{ action: "cancel" }]);
  });
});

describe("a form with fields", () => {
  const FORM = { message: "Sign in", requestedSchema: { type: "object", properties: { user: { type: "string", title: "User" }, key: { type: "string", title: "API key", writeOnly: true } }, required: ["user"] } };
  it("keeps its fields, the secret a password field; Esc skip on the left, Send on the right", () => {
    act(() => root.render(<FormCard ask={ask("elicitation/create", FORM)} />));
    expect(host.querySelector(".chQ")!.textContent).toBe("Sign in");
    expect(host.querySelector<HTMLInputElement>('input[type="password"]')).not.toBeNull();
    const btns = [...host.querySelectorAll(".askButtons button")].map((b) => [b.textContent, b.className]);
    expect(btns).toEqual([
      ["Esc skip", "chEsc"],
      ["Send", "primary"],
    ]);
    act(() => host.querySelector<HTMLButtonElement>(".chEsc")!.click());
    expect(answers).toEqual([{ action: "decline" }]);
  });
});

describe("an answered ask", () => {
  it("is one line, the question shown again on a click", () => {
    act(() =>
      root.render(
        <Answered question="Run rm -rf build/" answer="Allow once">
          $ rm -rf build/
        </Answered>,
      ),
    );
    const line = host.querySelector<HTMLButtonElement>(".ansLine")!;
    expect(line.textContent).toBe("Run rm -rf build/ · you chose Allow once");
    expect(host.querySelector(".ansFull")).toBeNull();
    act(() => line.click());
    expect(host.querySelector(".ansFull")!.textContent).toBe("$ rm -rf build/");
  });
});
