// @vitest-environment happy-dom
// New session's note for a dun with no model (agents/Agents.tsx
// AgentSetupNote; aw4 i_1m9kaehh92jdt7mwnewjpb): not the gateway's "run
// `dun --setup` on the host" but Set up a model, which opens the setup
// form on a click only; the save goes to that host's /setup-model, the
// hosts are fetched again, and the note is gone once the agent reads
// configured. Another agent's note is the gateway's words.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let calls: [string, string, any][] = [];
let configured = false;
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    // An older host: no /api/, so the routes (gql/opsrest.test.ts has the ops).
    if (path.endsWith("/api/graphql")) return new Response("404 page not found", { status: 404 });
    if (method !== "GET") calls.push([method, path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    const m = path.match(/^\/h\/([^/]+)\/(.*)$/);
    const route = m ? m[2] : path;
    if (route === "shares") return new Response("no", { status: 404 });
    if (route === "host/local-models") return json({ servers: [] });
    if (route === "host/model-check") return json({ ok: true, models: ["m1"] });
    if (route === "setup-model") {
      configured = true;
      return json({ ok: true, provider: "llm.example", url: body.url, model: body.model, keySet: true, configured: true });
    }
    if (path.startsWith("/hosts")) return json({ self: "box", hosts: [box()] });
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const { AgentSetupNote } = await import("./Agents");

const NOTE = "dun needs a model: run `dun --setup` on the host (or /login in dun's TUI)";
const dun = () => ({ name: "dun", running: false, kind: "dun", setup: configured ? undefined : NOTE, dun: configured ? { configured: true, setup: false, model: "m1" } : { configured: false, setup: true } });
const box = () => ({ name: "box", self: true, reachable: true, agents: [dun()] });

function Note() {
  const st = store.useStore((s) => s);
  return <AgentSetupNote a={st.hosts.find((h) => h.name === "box")?.agents[0]} host="box" />;
}

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => {});
};
const all = (sel: string) => [...el.querySelectorAll(sel)] as HTMLElement[];
const button = (text: string) => all("button").find((b) => b.textContent?.trim() === text) as HTMLButtonElement | undefined;
const field = (placeholder: string) => el.querySelector(`input[placeholder="${placeholder}"]`) as HTMLInputElement;
const type = async (i: HTMLInputElement, v: string) => {
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(i, v);
    i.dispatchEvent(new Event("input", { bubbles: true }));
  });
};

beforeEach(async () => {
  calls = [];
  configured = false;
  store.set({ host: "box", hosts: [box() as any] });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root.render(<Note />));
  await flush();
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("New session's note for a dun with no model", () => {
  it("offers Set up a model, not the terminal step; nothing opens by itself", () => {
    expect(el.textContent).toContain("dun has no model on box: nothing it starts can work until it has one.");
    expect(el.textContent).not.toContain("dun --setup");
    expect(button("Set up a model")).toBeTruthy();
    expect(el.querySelector("form")).toBeNull();
  });

  it("the form saves on the host, Cancel left and Save right; the hosts are fetched again and the note goes", async () => {
    await act(async () => button("Set up a model")!.click());
    await flush();
    expect(all(".msButtons button").map((b) => b.textContent)).toEqual(["Cancel", "Save"]);
    await type(field("https://provider/v1"), "https://llm.example/v1");
    await type(field("key (stays on this host)"), "sk-box");
    await type(field("model (or part of one, then Search)"), "m1");
    await act(async () => el.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await flush();
    expect(calls).toEqual([
      ["POST", "/h/box/host/model-check", { url: "https://llm.example/v1", key: "sk-box" }],
      ["POST", "/h/box/setup-model", { url: "https://llm.example/v1", key: "sk-box", model: "m1" }],
    ]);
    expect(el.textContent).toBe("");
  });

  it("Cancel closes the form and sends nothing", async () => {
    await act(async () => button("Set up a model")!.click());
    await flush();
    await act(async () => button("Cancel")!.click());
    await flush();
    expect(el.querySelector("form")).toBeNull();
    expect(calls).toEqual([]);
  });
});

describe("another agent's note", () => {
  it("is the gateway's words", async () => {
    act(() => root.unmount());
    root = createRoot(el);
    await act(async () => root.render(<AgentSetupNote a={{ name: "codex", running: false, setup: "codex needs a login" }} host="box" />));
    expect(el.textContent).toBe("codex needs a login");
  });
});
