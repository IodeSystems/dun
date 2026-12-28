// @vitest-environment happy-dom
// The settings' row "Sub-agents at once": each reachable host's agents.max
// from /nudges with where it comes from; Save posts the number, Reset to
// default posts reset; the host's env var shows read-only with why; a host
// without /nudges is left out. Run with TZ=UTC.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import { resetGql } from "../gql/client";
import { SUBAGENTS_LABEL, SUBAGENTS_NOTE, SubAgentsSettings } from "./SubAgentsSettings";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

type Row = { value: number; source: string };
const calls: { path: string; method: string; body?: string }[] = [];
let answers: Record<string, Row | null> = {};
/** Whether the host's path serves /api/ (the ops nudges, setNudge); else the old route. */
let api = false;
const setting = (r: Row) => ({ key: "agents.max", value: r.value, default: 2, source: r.source, env: "DUN_AGENTS_MAX", min: 1, max: 16 });
vi.mock("../net", () => ({
  gwFetch: async (path: string, init?: RequestInit) => {
    calls.push({ path, method: init?.method ?? "GET", body: init?.body as string | undefined });
    const host = path.split("/")[2];
    if (path.endsWith("/api/graphql")) {
      if (!api) return new Response("", { status: 404 }); // the old route, here
      const d = JSON.parse(init!.body as string);
      const b = d.variables.body;
      if (b) answers[host] = b.reset ? { value: 2, source: "default" } : { value: Number(b.value), source: "file" };
      const s = setting(answers[host]!);
      const v = { settings: [{ ...s, value: String(s.value), default: "2", min: "1", max: "16" }], message: null };
      return new Response(JSON.stringify({ data: { dun: { v1: { [b ? "setNudge" : "nudges"]: v } } } }), { status: 200 });
    }
    const r = answers[host];
    if (!r) return new Response("", { status: 404 });
    if (init?.method === "POST") {
      const b = JSON.parse(init.body as string);
      answers[host] = b.reset ? { value: 2, source: "default" } : { value: b.value, source: "file" };
    }
    return new Response(JSON.stringify({ settings: [setting(answers[host]!)] }), { status: 200 });
  },
}));
vi.mock("../hosts", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../hosts")>()),
  hostPath: (host: string, route: string) => `/h/${host}/${route}`,
}));

let el: HTMLDivElement;
let root: Root;
beforeEach(() => {
  calls.length = 0;
  api = false;
  resetGql();
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const hosts = (...names: string[]) => store.set({ hosts: names.map((name) => ({ name, reachable: true, agents: [] })) as any });
const input = () => el.querySelector("input[type=number]") as HTMLInputElement;
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === text) as HTMLButtonElement | undefined;

function type(v: string) {
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  set.call(input(), v);
  input().dispatchEvent(new Event("input", { bubbles: true }));
}

describe("SubAgentsSettings", () => {
  it("one host: the default, Save posts the number, Reset to default posts reset", async () => {
    answers = { box: { value: 2, source: "default" } };
    hosts("box");
    await act(async () => root.render(<SubAgentsSettings />));
    expect(el.textContent).toContain(SUBAGENTS_LABEL);
    expect(el.textContent).toContain("Default.");
    expect(el.textContent).toContain(SUBAGENTS_NOTE);
    expect(input().value).toBe("2");
    expect(button("Save")).toBeUndefined();
    expect(button("Reset to default")).toBeUndefined();

    await act(async () => type("4"));
    const btns = [...el.querySelectorAll("button")].map((b) => b.textContent);
    expect(btns[btns.length - 1]).toBe("Save"); // the primary action, right
    await act(async () => button("Save")!.click());
    expect(calls.find((c) => c.method === "POST" && c.path.endsWith("/nudges"))).toEqual({ path: "/h/box/nudges", method: "POST", body: '{"key":"agents.max","value":4}' });
    expect(el.textContent).toContain("Set here (default 2).");
    expect(button("Save")).toBeUndefined();

    calls.length = 0;
    await act(async () => button("Reset to default")!.click());
    expect(calls.find((c) => c.method === "POST" && c.path.endsWith("/nudges"))?.body).toBe('{"key":"agents.max","reset":true}');
    expect(input().value).toBe("2");
    expect(el.textContent).toContain("Default.");
  });

  it("out of range: no save, the range said", async () => {
    answers = { box: { value: 2, source: "default" } };
    hosts("box");
    await act(async () => root.render(<SubAgentsSettings />));
    await act(async () => type("40"));
    expect(button("Save")!.disabled).toBe(true);
    expect(el.textContent).toContain("1 to 16.");
  });

  it("the env var wins: read-only, and why", async () => {
    answers = { box: { value: 6, source: "env" } };
    hosts("box");
    await act(async () => root.render(<SubAgentsSettings />));
    expect(input().disabled).toBe(true);
    expect(input().value).toBe("6");
    expect(el.textContent).toContain("Set by DUN_AGENTS_MAX=6 in this host's environment, which wins over this setting.");
    expect(el.querySelectorAll("button").length).toBe(0);
  });

  it("two hosts: a row each, named; a host without /nudges is left out", async () => {
    answers = { a: { value: 3, source: "file" }, b: { value: 2, source: "default" }, old: null };
    hosts("a", "b", "old");
    await act(async () => root.render(<SubAgentsSettings />));
    const labels = [...el.querySelectorAll("label")].map((l) => l.textContent?.trim());
    expect(labels).toEqual([`${SUBAGENTS_LABEL} on a`, `${SUBAGENTS_LABEL} on b`]);
    expect([...el.querySelectorAll("input")].map((i) => (i as HTMLInputElement).value)).toEqual(["3", "2"]);
  });

  it("where the path serves /api/: the ops, their Longs as numbers, no route", async () => {
    api = true;
    answers = { box: { value: 3, source: "file" } };
    hosts("box");
    await act(async () => root.render(<SubAgentsSettings />));
    expect(input().value).toBe("3");
    await act(async () => type("5"));
    await act(async () => button("Save")!.click());
    expect(input().value).toBe("5");
    expect(calls.every((c) => c.path === "/h/box/api/graphql")).toBe(true);
    expect(JSON.parse(calls[calls.length - 1].body!).variables).toEqual({ body: { key: "agents.max", value: "5" } });
  });
});
