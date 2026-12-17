import { describe, expect, it } from "vitest";
import { askMetaOf, contentOf, countdown, formOf, initialValues, isSecret, outcomeText, validate } from "./form";
import { costText, currentName, goalPending, grouped, layoutConfig, meter, tokens } from "./settings";
import { applyNotes, applyUpdate, askTitle, newSession, toConfig, toUsage } from "../session";

const custom = { _askUserQuestionCustomAnswer: true, jetbrains: { air: { customAnswer: true } } };

// dun's question form (internal/acp/elicit.go).
const dunAsk = {
  sessionId: "s1",
  mode: "form",
  message: "Which colour?",
  requestedSchema: {
    type: "object",
    title: "dun asks",
    properties: {
      answer: { type: "string", title: "Choose one", enum: ["Red", "Green", "Blue"], default: "Green" },
      other: { type: "string", title: "Other", description: "Your own answer", _meta: custom },
      key: { type: "string", title: "API key", _meta: { secret: true, dun: { secret: true } } },
    },
  },
  _meta: { dun: { recommended: ["Green"], deadline: "2026-12-11T10:00:00Z", onTimeout: "the question closes", agent: "dun", seq: 2, question: "Which colour?" } },
};

describe("formOf", () => {
  it("maps dun's question: a choice, its custom answer right after it, a secret", () => {
    const f = formOf(dunAsk);
    expect(f.fields.map((x) => [x.name, x.kind])).toEqual([
      ["answer", "choice"],
      ["other", "text"],
      ["key", "text"],
    ]);
    expect(f.custom).toEqual({ field: "other", with: "answer" });
    const key = f.fields[2];
    expect(key.kind === "text" && key.secret).toBe(true);
    expect(initialValues(f)).toEqual({ answer: "Green", other: "", key: "" });
  });

  it("maps every kind of field", () => {
    const f = formOf({
      message: "m",
      requestedSchema: {
        required: ["name", "tags"],
        properties: {
          name: { type: "string", title: "Name", minLength: 2 },
          email: { type: "string", format: "email" },
          size: { type: "string", oneOf: [{ const: "s", title: "Small" }, { const: "l", title: "Large" }], default: "l" },
          tags: { type: "array", items: { anyOf: [{ const: "a", title: "A" }, { const: "b", title: "B" }] }, default: ["b", "zz"] },
          n: { type: "integer", minimum: 1, maximum: 5, default: 3 },
          x: { type: "number" },
          ok: { type: "boolean", default: true },
          pw: { type: "string", writeOnly: true, default: "leak" },
          obj: { type: "object", title: "Weird" },
        },
      },
    });
    const by = Object.fromEntries(f.fields.map((x) => [x.name, x]));
    expect(by.name).toMatchObject({ kind: "text", required: true, minLength: 2 });
    expect(by.email).toMatchObject({ kind: "text", format: "email" });
    expect(by.size).toMatchObject({ kind: "choice", default: "l", choices: [{ value: "s", label: "Small" }, { value: "l", label: "Large" }] });
    expect(by.tags).toMatchObject({ kind: "multi", required: true, default: ["b"] });
    expect(by.n).toMatchObject({ kind: "number", integer: true, minimum: 1, maximum: 5, default: 3 });
    expect(by.ok).toMatchObject({ kind: "boolean", default: true });
    expect(by.pw).toMatchObject({ kind: "text", secret: true, default: undefined }); // a secret's default is never shown
    expect(by.obj).toMatchObject({ kind: "text", fallback: "object" });
    expect(initialValues(f)).toMatchObject({ n: "3", ok: true, tags: ["b"], size: "l", pw: "" });
  });

  it("says when a form cannot be shown, and never throws", () => {
    expect(formOf({ mode: "url", message: "m" }).unusable).toMatch(/forms only/);
    expect(formOf({ message: "m" }).unusable).toMatch(/no fields/);
    expect(formOf(null).unusable).toBeTruthy();
    expect(formOf({ requestedSchema: { properties: { a: null, b: 7 } } }).fields.map((x) => x.kind)).toEqual(["text", "text"]);
  });

  it("knows secrets and custom answers by their marks", () => {
    expect(isSecret({ _meta: { secret: true } })).toBe(true);
    expect(isSecret({ _meta: { dun: { secret: true } } })).toBe(true);
    expect(isSecret({ format: "password" })).toBe(true);
    expect(isSecret({ title: "key" })).toBe(false);
  });
});

describe("the answer", () => {
  const f = formOf(dunAsk);
  it("sends the pick, the secret as typed, and leaves empty fields out", () => {
    const v = { ...initialValues(f), key: " sk-1 " };
    expect(validate(f, v)).toEqual({});
    expect(contentOf(f, v)).toEqual({ answer: "Green", key: " sk-1 " });
  });
  it("lets typed words win over a single pick", () => {
    expect(contentOf(f, { answer: "Red", other: "purple", key: "" })).toEqual({ other: "purple" });
  });
  it("sends several picks with the words", () => {
    const m = formOf({ requestedSchema: { properties: { answer: { type: "array", items: { type: "string", enum: ["a", "b"] } }, other: { type: "string", _meta: custom } } } });
    expect(contentOf(m, { answer: ["a"], other: "c" })).toEqual({ answer: ["a"], other: "c" });
  });
  it("validates required fields, lengths, formats and numbers", () => {
    const g = formOf({
      requestedSchema: {
        required: ["name", "pick", "tags", "n"],
        properties: {
          name: { type: "string", minLength: 3 },
          pick: { type: "string", enum: ["a"] },
          tags: { type: "array", items: { type: "string", enum: ["a", "b"] }, maxItems: 1 },
          n: { type: "integer", minimum: 2 },
          mail: { type: "string", format: "email" },
        },
      },
    });
    expect(validate(g, { name: "", pick: "", tags: [], n: "", mail: "" })).toEqual({ name: "Required", pick: "Pick one", tags: "Pick at least one", n: "Required" });
    expect(validate(g, { name: "ab", pick: "a", tags: ["a", "b"], n: "1.5", mail: "x" })).toEqual({
      name: "At least 3 characters",
      tags: "Pick at most 1",
      n: "A whole number",
      mail: "Not an email address",
    });
    expect(contentOf(g, { name: "abc", pick: "a", tags: ["a"], n: "4", mail: "" })).toEqual({ name: "abc", pick: "a", tags: ["a"], n: 4 });
  });
  it("does not require a choice the custom answer replaces", () => {
    const g = formOf({ requestedSchema: { required: ["answer"], properties: { answer: { type: "string", enum: ["a"] }, other: { type: "string", _meta: custom } } } });
    expect(validate(g, { answer: "", other: "mine" })).toEqual({});
    expect(validate(g, { answer: "", other: "" })).toEqual({ answer: "Pick one" });
  });
});

describe("dun's _meta", () => {
  it("reads the recommended options, deadline, asker and number", () => {
    const m = askMetaOf(dunAsk);
    expect(m).toMatchObject({ recommended: ["Green"], agent: "dun", index: 2, question: "Which colour?", onTimeout: "the question closes" });
    expect(m.deadline).toBe(Date.parse("2026-12-11T10:00:00Z"));
    expect(askMetaOf({})).toEqual({ recommended: [], details: {}, freeText: undefined, skip: undefined, multi: undefined, deadline: undefined, onTimeout: undefined, agent: undefined, index: undefined, question: undefined });
  });
  it("counts down", () => {
    expect(countdown(102_000)).toBe("1:42");
    expect(countdown(3_723_000)).toBe("1:02:03");
    expect(countdown(-5)).toBe("0:00");
  });
});

describe("the log", () => {
  it("shows a form and its outcome, a secret as given", () => {
    let s = newSession("s1", "fake", "/w", "h");
    s = applyNotes(s, [
      { method: "_dunacp/form", params: { formId: "f1", message: "Which colour?", requestedSchema: dunAsk.requestedSchema } },
      { method: "_dunacp/form_done", params: { formId: "f1", action: "accept", content: { answer: "Red", other: "" }, secret: ["key"] } },
      { method: "_dunacp/form", params: { formId: "f2", message: "Again?", requestedSchema: dunAsk.requestedSchema } },
      { method: "_dunacp/form_done", params: { formId: "f2", action: "withdrawn" } },
    ]);
    expect(s.items).toEqual([
      expect.objectContaining({ kind: "form", formId: "f1", outcome: "Choose one: Red · API key: (secret given)" }),
      expect.objectContaining({ kind: "form", formId: "f2", outcome: expect.stringMatching(/^no longer asked/) }),
    ]);
    expect(outcomeText(dunAsk.requestedSchema, { action: "accept", content: { answer: "Blue" } })).toBe("Blue");
    expect(outcomeText({ properties: { s: { type: "string", oneOf: [{ const: "l", title: "Large" }] } } }, { action: "accept", content: { s: "l" } })).toBe("Large");
    expect(outcomeText(undefined, { action: "decline" })).toBe("declined");
  });
  it("titles an open question", () => {
    expect(askTitle({ method: "elicitation/create", params: { message: "Pick" }, answer: () => {} })).toBe("Pick");
    expect(askTitle({ method: "session/request_permission", params: { toolCall: { title: "Edit a.go" } }, answer: () => {} })).toBe("Edit a.go");
  });
});

// dun's config options (docs/acp.md "Config options").
const dunConfig = [
  {
    id: "model",
    name: "Model",
    category: "model",
    type: "select",
    currentValue: "anthropic/sonnet",
    options: [
      { group: "anthropic", name: "Anthropic", options: [{ value: "anthropic/opus", name: "Opus" }, { value: "anthropic/sonnet", name: "Sonnet" }] },
      { group: "local", name: "Local", options: [{ value: "local/qwen", name: "Qwen" }] },
    ],
  },
  { id: "effort", name: "Thinking", category: "thought_level", type: "select", currentValue: "2.5", options: [{ value: "2.5", name: "medium (2.5)", description: "medium tier" }] },
  { id: "mode", name: "Run until", category: "mode", type: "select", currentValue: "goal", _meta: { dun: { goalPending: true } }, options: [{ value: "off", name: "off" }, { value: "goal", name: "goal" }] },
  { id: "turn_cap", name: "Turn cap", category: "_turn_cap", type: "select", currentValue: "off", options: [{ value: "off", name: "off" }] },
  { id: "fast", name: "Fast", type: "boolean", currentValue: true },
  { id: "bad" },
];

describe("config options", () => {
  it("keeps every readable option, groups flattened with their names", () => {
    const c = toConfig(dunConfig);
    expect(c.map((o) => o.id)).toEqual(["model", "effort", "mode", "turn_cap", "fast"]);
    const m = c[0];
    expect(m.type === "select" && m.choices).toEqual([
      { value: "anthropic/opus", name: "Opus", group: "Anthropic", description: undefined },
      { value: "anthropic/sonnet", name: "Sonnet", group: "Anthropic", description: undefined },
      { value: "local/qwen", name: "Qwen", group: "Local", description: undefined },
    ]);
    expect(m.type === "select" && grouped(m.choices).map(([g, cs]) => [g, cs.length])).toEqual([
      ["Anthropic", 2],
      ["Local", 1],
    ]);
    expect(currentName(c[1])).toBe("medium (2.5)");
    expect(currentName(c[4])).toBe("on");
  });
  it("places model and thinking by the message bar, Run until with the turn cap", () => {
    const l = layoutConfig(toConfig(dunConfig));
    expect(l.pickers.map((o) => o.id)).toEqual(["model", "effort"]);
    expect(l.mode?.id).toBe("mode");
    expect(l.cap?.id).toBe("turn_cap");
    expect(l.rest.map((o) => o.id)).toEqual(["fast"]);
    expect(goalPending(l.mode)).toBe(true);
    expect(goalPending(l.cap)).toBe(false);
  });
  it("follows config_option_update and usage_update, from a replay too", () => {
    let s = newSession("s1", "fake", "/w", "h");
    s = applyUpdate(s, { sessionUpdate: "config_option_update", configOptions: dunConfig });
    expect(s.config).toHaveLength(5);
    s = applyNotes(s, [{ method: "session/update", params: { update: { sessionUpdate: "usage_update", used: 50_000, size: 200_000, cost: { amount: 0.4213, currency: "USD", _meta: { estimate: true } } } } }]);
    expect(s.usage).toEqual({ used: 50_000, size: 200_000, cost: { amount: 0.4213, currency: "USD", estimate: true } });
    s = applyUpdate(s, { sessionUpdate: "usage_update", used: "x" });
    expect(s.usage?.used).toBe(50_000); // a usage it cannot read keeps the last
  });
});

describe("usage", () => {
  it("meters the context", () => {
    expect(meter({ used: 50, size: 100 })).toMatchObject({ pct: "50%", level: "ok" });
    expect(meter({ used: 75, size: 100 }).level).toBe("warn");
    expect(meter({ used: 95, size: 100 }).level).toBe("full");
    expect(meter({ used: 5, size: 0 }).pct).toBe("0%");
    expect(meter({ used: 128_000, size: 200_000 }).text).toBe("128k / 200k tokens");
    expect(tokens(1_250_000)).toBe("1.3M");
  });
  it("says the cost, ≈ when estimated", () => {
    expect(costText({ amount: 1.5, currency: "USD", estimate: false })).toBe("$1.50");
    expect(costText({ amount: 0.4213, currency: "USD", estimate: true })).toBe("≈ $0.4213");
    expect(costText({ amount: 3, currency: "credits", estimate: false })).toBe("3 credits");
    expect(toUsage({ used: 1, size: 2 })).toEqual({ used: 1, size: 2, cost: undefined });
    expect(toUsage({ used: 1, size: 2, _meta: { dun: { answeredBy: "local-qwen4-35b-a3b" } } })?.answeredBy).toBe("local-qwen4-35b-a3b");
    expect(toUsage({ used: 1, size: 2, _meta: { dun: {} } })?.answeredBy).toBeUndefined();
  });
});
