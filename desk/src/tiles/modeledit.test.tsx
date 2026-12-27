// @vitest-environment happy-dom
// A provider's model, URL or key edited from its host's window
// (tiles/ModelEdit.tsx, HostWindow.tsx's Providers; the gateway's
// POST /models and POST /edit-model, internal/acpgw/modelsearch.go and
// dunmodel.go): Edit… opens nothing by itself, Find searches the
// provider's models by its name (its saved URL and key stay on the host),
// a pick fills the model, Save right and Cancel left; a URL change the
// gateway refuses without its key says the gateway's words and asks for
// the key; the saved key is never shown; a peer provider edits its model
// only.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const NEEDS_KEY = "a url change needs the key for the new url in the same edit (the saved key is not sent to a new url)";
let calls: [string, string, any][] = [];
let facts: any;
let shares: any;
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    if (String(path).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (method !== "GET") calls.push([method, path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    const m = path.match(/^\/h\/([^/]+)\/(.*)$/);
    const route = m ? m[2] : path;
    if (route === "host") return json(facts);
    if (route === "shares") return shares ? json(shares) : new Response("no", { status: 404 });
    if (route === "models") {
      if (body.provider === "dead") return json({ ok: true, models: [], why: "status 401: bad key" });
      const all = ["gpt-4o", "gpt-4o-mini", "claude-sonnet-4"];
      return json({ ok: true, models: all.filter((x) => x.includes((body.query ?? "").toLowerCase())) });
    }
    if (route === "edit-model") {
      const p = facts.providers.find((x: any) => x.name === body.provider);
      if (p.kind === "peer" && (body.url || body.key)) return new Response(`provider ${p.name} is shared by another host: its url and key are not edited here\n`, { status: 400 });
      if (body.url && !body.key && p.key) return new Response(NEEDS_KEY + "\n", { status: 400 });
      return json({ ok: true, provider: p.name, url: body.url ?? "", model: body.model, keySet: !!(body.key || p.key), configured: true });
    }
    if (route === "updates") return json({ self: { current: "v1", state: "current", release: true }, installs: [] });
    if (path.startsWith("/hosts")) return json({ self: "hz", hosts: [] });
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const { forgetKnown } = await import("./hostwin");
const { HostWindow } = await import("./HostWindow");

const hz = {
  name: "hz",
  self: true,
  reachable: true,
  home: "/home/c",
  agents: [{ name: "dun", running: true, kind: "dun", label: "dun v0.24.2 · managed", default: true, dun: { configured: true, setup: false, provider: "openrouter", model: "gpt-4o", keySet: true } }],
};

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => {});
};
const all = (sel: string, from: ParentNode = document) => [...from.querySelectorAll(sel)] as HTMLElement[];
const button = (text: string, from: ParentNode = document) => all("button", from).find((b) => b.textContent?.trim() === text) as HTMLButtonElement | undefined;
const sec = (name: string) => el.querySelector(`section[aria-label="${name}"]`) as HTMLElement;
const form = (name: string) => el.querySelector(`form[aria-label="Edit ${name} on hz"]`) as HTMLFormElement | null;
const input = (f: HTMLElement, label: string) => {
  const l = all("label", f).find((x) => x.textContent!.startsWith(label))!;
  return f.querySelector(`[id="${l.getAttribute("for")}"]`) as HTMLInputElement;
};
const type = async (i: HTMLInputElement, v: string) => {
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(i, v);
    i.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const submit = async (f: Element) => {
  await act(async () => f.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await flush();
};
const click = async (b: HTMLElement | undefined | null) => {
  expect(b).toBeTruthy();
  await act(async () => b!.click());
  await flush();
};
const edit = (name: string) => click(sec("Providers").querySelector(`[aria-label="Edit ${name}…"]`) as HTMLElement);

beforeEach(async () => {
  calls = [];
  shares = null;
  forgetKnown();
  vi.restoreAllMocks();
  facts = {
    host: "hz",
    started: new Date().toISOString(),
    hidden: [],
    turns: 0,
    mcp: [],
    providers: [
      { name: "openrouter", at: "openrouter.ai", key: true, active: true, zdr: "openrouter" },
      { name: "ollama", at: "127.0.0.1", local: true, zdr: "local" },
      { name: "dead", at: "dead.example", key: true, zdr: "none" },
      { name: "desktop:corrallm", kind: "peer", zdr: "shared" },
    ],
  };
  store.set({ host: "hz", hosts: [hz as any], sessions: {}, wins: {}, phone: false, conns: {} });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root.render(<HostWindow host="hz" />));
  await flush();
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("a provider's Edit… in its host's window", () => {
  it("opens nothing by itself; Edit… opens the edit, its model the one dun uses, Cancel left, Save right; the saved key is never shown", async () => {
    expect(el.querySelector("form")).toBeNull();
    await edit("openrouter");
    const f = form("openrouter")!;
    expect(input(f, "Model").value).toBe("gpt-4o");
    expect(all(".msButtons button", f).map((b) => b.textContent)).toEqual(["Cancel", "Save"]);
    const key = input(f, "New key");
    expect(key.type).toBe("password");
    expect(key.value).toBe("");
    expect(key.placeholder).toBe("new key (blank keeps the saved one)");
    await click(button("Cancel", f));
    expect(form("openrouter")).toBeNull();
    expect(calls).toEqual([]);
  });

  it("Find searches the provider's models by its name; a pick fills the model; Save edits it", async () => {
    await edit("openrouter");
    const f = form("openrouter")!;
    await type(input(f, "Model"), "mini");
    await click(button("Find", f));
    expect(calls).toEqual([["POST", "/h/hz/models", { provider: "openrouter", query: "mini" }]]);
    const list = el.querySelector('[aria-label="Models on openrouter"]') as HTMLElement;
    expect(all("button", list).map((b) => b.textContent)).toEqual(["gpt-4o-mini"]);
    await click(button("gpt-4o-mini", list));
    expect(input(f, "Model").value).toBe("gpt-4o-mini");
    expect(el.querySelector('[aria-label="Models on openrouter"]')).toBeNull();
    calls = [];
    await submit(f);
    expect(calls).toEqual([["POST", "/h/hz/edit-model", { provider: "openrouter", model: "gpt-4o-mini" }]]);
    expect(form("openrouter")).toBeNull();
  });

  it("says plainly when a provider lists none, and why", async () => {
    await edit("dead");
    const f = form("dead")!;
    expect(input(f, "Model").value).toBe(""); // dun's model is not on it
    await click(button("Find", f));
    expect(el.querySelector('[aria-label="Models on dead"]')!.textContent).toBe("dead listed none: status 401: bad key");
  });

  it("a URL change the gateway refuses without its key: its words, the key asked for, then the edit with both", async () => {
    await edit("openrouter");
    const f = form("openrouter")!;
    await type(input(f, "New URL"), "https://other.example/v1");
    await submit(f);
    expect(calls).toEqual([["POST", "/h/hz/edit-model", { provider: "openrouter", model: "gpt-4o", url: "https://other.example/v1" }]]);
    expect(f.querySelector('[role="alert"]')!.textContent).toBe(NEEDS_KEY);
    const key = input(f, "Key for the new URL");
    expect(key.placeholder).toBe("key for the new URL");
    expect(key.required).toBe(true);
    expect(button("Save", f)!.disabled).toBe(true);
    await type(key, "sk-new");
    expect(button("Save", f)!.disabled).toBe(false);
    calls = [];
    await submit(f);
    expect(calls).toEqual([["POST", "/h/hz/edit-model", { provider: "openrouter", model: "gpt-4o", url: "https://other.example/v1", key: "sk-new" }]]);
    expect(form("openrouter")).toBeNull();
  });

  it("a key change alone is sent with the model; a provider with no key saved says the key is optional", async () => {
    await edit("ollama");
    const f = form("ollama")!;
    expect(input(f, "New key").placeholder).toBe("key (optional)");
    await type(input(f, "Model"), "qwen3");
    await type(input(f, "New key"), "sk-ollama");
    await submit(f);
    expect(calls).toEqual([["POST", "/h/hz/edit-model", { provider: "ollama", model: "qwen3", key: "sk-ollama" }]]);
  });

  it("the row dun's model is on says it; the edit says once that sessions restart on the change", async () => {
    const row = all(".hwRow", sec("Providers")).find((r) => r.textContent!.includes("openrouter"))!;
    expect(row.textContent).toContain("openrouter · dun's model: gpt-4o · openrouter.ai");
    await edit("openrouter");
    const f = form("openrouter")!;
    const notes = all(".hwNote", f).map((n) => n.textContent);
    expect(notes).toEqual(["Saving makes it dun's model on hz. dun's sessions there restart on the change: an idle one now, a busy one when its turn ends."]);
  });

  it("a provider this host shares out: the edit names who else a new URL or key reaches", async () => {
    act(() => root.unmount());
    shares = { host: "hz", offers: [{ kind: "provider", name: "openrouter", hosts: ["mac"] }], received: [], uses: [] };
    root = createRoot(el);
    await act(async () => root.render(<HostWindow host="hz" />));
    await flush();
    await edit("openrouter");
    const f = form("openrouter")!;
    expect(f.textContent).toContain("Shared with mac: a new URL or key here is what mac uses too.");
    await edit("ollama");
    expect(form("ollama")!.textContent).not.toContain("Shared with");
  });

  it("a provider another host shares: shown, Edit… its model only, no URL or key", async () => {
    const row = all(".hwRow", sec("Providers")).find((r) => r.textContent!.includes("corrallm"))!;
    expect(row.textContent).toContain("corrallm · from desktop · its key stays there");
    await edit("corrallm");
    const f = form("corrallm")!;
    expect(all("input", f)).toHaveLength(1);
    expect(f.textContent).toContain("Its URL and key are its owner's: only the model is chosen here.");
    await click(button("Find", f));
    expect(calls).toEqual([["POST", "/h/hz/models", { provider: "desktop:corrallm", query: "" }]]);
    calls = [];
    await type(input(f, "Model"), "claude-sonnet-4");
    await submit(f);
    expect(calls).toEqual([["POST", "/h/hz/edit-model", { provider: "desktop:corrallm", model: "claude-sonnet-4" }]]);
  });
});
