// @vitest-environment happy-dom
// The settings' row "Agents may run scripts on any site": read from each
// reachable host's /browser/settings, off by default, a click PATCHes it;
// a host from before the setting (404) is not shown.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import { SCRIPTS_EXPOSES, SCRIPTS_LABEL, ScriptSettings } from "./ScriptSettings";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const calls: { path: string; method: string; body?: string }[] = [];
let answers: Record<string, boolean | null> = {};
vi.mock("../net", () => ({
  gwFetch: async (path: string, init?: RequestInit) => {
    calls.push({ path, method: init?.method ?? "GET", body: init?.body as string | undefined });
    const host = path.split("/")[2];
    const v = answers[host];
    if (v === null || v === undefined) return new Response("", { status: 404 });
    if (init?.method === "PATCH") answers[host] = JSON.parse(init.body as string).scriptsAnySite;
    return new Response(JSON.stringify({ scriptsAnySite: answers[host] }), { status: 200 });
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
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

const hosts = (...names: string[]) => store.set({ hosts: names.map((name) => ({ name, reachable: true, agents: [] })) as any });

describe("ScriptSettings", () => {
  it("one host: off by default, the plain line, a click turns it on", async () => {
    answers = { box: false };
    hosts("box");
    await act(async () => root.render(<ScriptSettings />));
    const box = el.querySelector("input[type=checkbox]") as HTMLInputElement;
    expect(el.textContent).toContain(SCRIPTS_LABEL);
    expect(el.textContent).toContain(SCRIPTS_EXPOSES);
    expect(box.checked).toBe(false);
    await act(async () => box.click());
    expect(calls.find((c) => c.method === "PATCH")).toEqual({ path: "/h/box/browser/settings", method: "PATCH", body: '{"scriptsAnySite":true}' });
    expect((el.querySelector("input[type=checkbox]") as HTMLInputElement).checked).toBe(true);
  });

  it("two hosts: a row each, named; a host without the setting is left out", async () => {
    answers = { a: true, b: false, old: null };
    hosts("a", "b", "old");
    await act(async () => root.render(<ScriptSettings />));
    const labels = [...el.querySelectorAll("label")].map((l) => l.textContent?.trim());
    expect(labels).toEqual([`${SCRIPTS_LABEL} on a`, `${SCRIPTS_LABEL} on b`]);
    expect([...el.querySelectorAll("input")].map((i) => (i as HTMLInputElement).checked)).toEqual([true, false]);
  });
});
