// @vitest-environment happy-dom
// Sharing between hosts on the page (tiles/Shares.tsx, HostWindow.tsx;
// docs/mockups/routing.html): a host window's Providers and MCP servers
// rows with what is shared and from where, Offered to <host> with its Use
// on <host>… dialog (scope and mode; Cancel left, Use it right), the
// Share… dialog (the cap required; on an owner in a system the system's
// approval, the owner drafting the offer; in none, recorded on the owner),
// the Map's SVG, and New host's "a model another host shares".

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

let calls: [string, string, any][] = [];
let shares: Record<string, any> = {};
let facts: any;
let failCheck = "";
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (method !== "GET") calls.push([method, path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    const m = path.match(/^\/h\/([^/]+)\/(.*)$/);
    const [host, route] = m ? [decodeURIComponent(m[1]), m[2]] : ["", path];
    if (route === "host") return json(facts);
    if (route === "shares") return shares[host] ? json(shares[host]) : new Response("no", { status: 404 });
    if (route === "shares/offers/check" && failCheck) return new Response(failCheck, { status: 400 });
    if (route === "shares/offers/check") return json({ subject: `${body.kind}:${host}:${body.name}`, value: btoa(JSON.stringify(body)), offer: body });
    if (route === "shares/offers") return json({ ...body, at: "2026-12-15T10:00:00Z", approval: "local", today: {} });
    if (route === "shares/use") return json({ ...body, on: method === "PUT" });
    if (route === "providers/bless") {
      const p = facts.providers.find((x: any) => x.name === body.provider);
      return json({ provider: { ...p, blessed: body.blessed && !body.model, blessedModels: undefined }, message: "ok" });
    }
    if (route === "setup-model") return json({ ok: true, provider: body.provider, model: body.model, configured: true });
    if (route === "host/local-models") return json({ servers: [] });
    if (route === "models") {
      if (body.url === "https://dead.example/v1") return json({ ok: true, models: [], why: "status 401: bad key" });
      const all = ["gpt-4o", "gpt-4o-mini", "claude-sonnet-4"];
      return json({ ok: true, models: all.filter((x) => x.includes((body.query ?? "").toLowerCase())) });
    }
    if (route === "host/model-check") return json({ ok: true, models: ["gpt-4o", "gpt-4o-mini", "claude-sonnet-4"] });
    if (route === "updates") return json({ self: { current: "v1", state: "current", release: true }, installs: [] });
    if (path.startsWith("/hosts")) return json({ self: "hz", hosts: [] });
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const { forgetKnown } = await import("./hostwin");
const { HostWindow } = await import("./HostWindow");
const { ShareDialogs, openShareMap, closeShareDialog } = await import("./Shares");
const { ModelSetup } = await import("./ModelSetup");
const app = await import("../relay/app");
const { SysError } = await import("../relay/syscalls");

const hz = { name: "hz", self: true, reachable: true, home: "/home/c", agents: [{ name: "dun", running: true, kind: "dun", label: "dun v0.24.2 · managed", default: true }] };
const desktop = { name: "desktop", reachable: true, agents: [] };

const hzShares = () => ({
  host: "hz",
  offers: [{ kind: "provider", name: "ollama", hosts: ["mac"], capUSD: 3, zdr: true, zdrHow: "local", today: { mac: { usd: 0.4, calls: 2 } } }],
  received: [
    {
      host: "desktop",
      online: true,
      path: "lan",
      latencyMs: 3.2,
      offers: [
        { kind: "provider", name: "corrallm", id: "desktop:corrallm", capUSD: 5, zdr: true, zdrHow: "gateway", used: true, models: ["qwen3", "glm-5.3"] },
        { kind: "mcp", name: "github", id: "desktop:github" },
        { kind: "mcp", name: "linear", id: "desktop:linear" },
      ],
    },
    { host: "mac", online: true, path: "lan", latencyMs: 1, offers: [] },
  ],
  uses: [
    { id: "desktop:github", kind: "mcp", host: "desktop", name: "github", scope: "host", mode: "scripted", on: true },
    { id: "desktop:corrallm", kind: "provider", host: "desktop", name: "corrallm", scope: "host", on: true },
  ],
});

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => {});
};
const all = (sel: string, from: ParentNode = document) => [...from.querySelectorAll(sel)] as HTMLElement[];
const button = (text: string, from: ParentNode = document) => all("button", from).find((b) => b.textContent?.trim() === text) as HTMLButtonElement | undefined;
const sec = (name: string) => el.querySelector(`section[aria-label="${name}"]`) as HTMLElement;
const dialog = () => document.querySelector('[role="dialog"]') as HTMLElement | null;
const rows = (name: string) => all(".hwRow", sec(name)).map((r) => [r.querySelector(".hwT")!.textContent, r.querySelector(".hwM")!.textContent]);
const type = async (input: HTMLInputElement, v: string) => {
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(input, v);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const submit = async (form: Element) => {
  await act(async () => form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await flush();
};
const click = async (b: HTMLElement | undefined) => {
  expect(b).toBeTruthy();
  await act(async () => b!.click());
  await flush();
};

async function render(node: React.ReactNode) {
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () =>
    root.render(
      <>
        {node}
        <ShareDialogs />
      </>,
    ),
  );
  await flush();
}

beforeEach(() => {
  calls = [];
  failCheck = "";
  forgetKnown();
  vi.restoreAllMocks();
  facts = {
    host: "hz",
    started: new Date().toISOString(),
    hidden: [],
    turns: 0,
    mcp: [
      { id: "desktop:github", transport: "host", from: "desktop", via: "mcpx", on: true, state: "" },
      { id: "bash", transport: "stdio", via: "mcpx", on: true, state: "stopped" },
    ],
    providers: [
      { name: "ollama", at: "127.0.0.1", local: true, zdr: "local" },
      { name: "openrouter", at: "openrouter.ai", key: true, zdr: "openrouter" },
      { name: "desktop:corrallm", kind: "peer", active: true, zdr: "shared" },
    ],
  };
  shares = { hz: hzShares(), desktop: { host: "desktop", offers: [{ kind: "mcp", name: "linear", hosts: ["hz"] }], received: [], uses: [] } };
  store.set({ host: "hz", hosts: [hz as any, desktop as any], sessions: {}, wins: {}, phone: false, conns: {} });
});
afterEach(() => {
  act(() => closeShareDialog());
  act(() => root.unmount());
  el.remove();
});

describe("a host window's sharing", () => {
  beforeEach(async () => {
    await render(<HostWindow host="hz" />);
  });

  it("says what is shared with whom, what comes from where, and how", () => {
    expect(rows("Providers")).toEqual([
      ["ollama · on this machine · ZDR: local", "shared with mac · mac $0.40 today"],
      ["openrouter · openrouter.ai · key here", "this host only"],
      ["corrallm · from desktop · its key stays there · ZDR: gateway", "peer link · 3 ms · cap $5/day"],
    ]);
    expect(rows("MCP servers")).toEqual([
      ["github · from desktop", "every session · scripted · 3 ms"],
      ["bash · stdio", "this host only"],
    ]);
    expect(rows("Offered to hz")).toEqual([["linear · from desktop · not used yet", "3 ms"]]);
    expect(dialog()).toBeNull(); // nothing opens by itself
  });

  it("says when the owner is offline, faint, and changes nothing", async () => {
    shares.hz.received[0] = { host: "desktop", online: false, offers: [] };
    act(() => root.unmount());
    el.remove();
    await render(<HostWindow host="hz" />);
    const r = all(".hwRow", sec("Providers"))[2];
    expect(r.querySelector(".hwM")!.textContent).toBe("desktop is offline");
    expect(r.querySelector(".hwR.faint")).toBeTruthy();
    expect(all(".hwRow", sec("MCP servers"))[0].querySelector(".hwM")!.textContent).toBe("desktop is offline");
    expect(sec("Offered to hz")).toBeNull();
    expect(calls).toEqual([]);
  });

  it("Use on hz…: every session, scripted, by default; one folder or one session, inline; Cancel left, Use it right", async () => {
    await click(button("Use on hz…", sec("Offered to hz")));
    const d = dialog()!;
    expect(d.getAttribute("aria-label")).toBe("Use linear on hz");
    expect(all(".shActs button", d).map((b) => b.textContent)).toEqual(["Cancel", "Use it"]);
    const scopes = all('input[name="shScope"]', d) as HTMLInputElement[];
    expect(scopes.map((s) => s.checked)).toEqual([true, false, false]);
    const modes = all('input[name="shMode"]', d) as HTMLInputElement[];
    expect(modes.map((s) => s.checked)).toEqual([true, false]);
    // one folder, inline
    await type(d.querySelector('[aria-label="The folder"]') as HTMLInputElement, "~/src/horizon");
    await click(modes[1]);
    expect((all('input[name="shScope"]', d) as HTMLInputElement[]).map((s) => s.checked)).toEqual([false, true, false]);
    await click(button("Use it", d));
    expect(calls).toContainEqual(["PUT", "/h/hz/shares/use", { kind: "mcp", id: "desktop:linear", scope: "folder", path: "/home/c/src/horizon", mode: "inline" }]);
    expect(dialog()).toBeNull();
  });

  it("Use on hz…: Cancel uses nothing", async () => {
    await click(button("Use on hz…", sec("Offered to hz")));
    await click(button("Cancel", dialog()!));
    expect(dialog()).toBeNull();
    expect(calls).toEqual([]);
  });

  it("Share…: with which hosts, a cap required, the owner's ZDR answer (no vouch); Cancel left, Share right; an owner in no system records it", async () => {
    const openrouter = all(".hwRow", sec("Providers"))[1];
    await click(openrouter.querySelector('[aria-label="Share openrouter…"]') as HTMLElement);
    const d = dialog()!;
    expect(d.querySelector("h3")!.textContent).toBe("Share openrouter from hz");
    expect(all(".shActs button", d).map((b) => b.textContent)).toEqual(["Cancel", "Share"]);
    expect(d.textContent).toContain("Every call asks for zero data retention; hz decides it by its own config: ZDR: OpenRouter.");
    expect(d.textContent).not.toContain("vouch");
    expect(d.textContent).toContain("hz is in no system: the offer is recorded on hz and takes effect at once");
    expect(d.textContent).not.toContain("local approval");
    const share = button("Share", d)!;
    expect(share.disabled).toBe(true); // no host yet
    const hosts = all('.shFr input[type="checkbox"]', d).slice(0, 2) as HTMLInputElement[];
    expect(hosts.map((h) => h.parentElement!.textContent)).toEqual(["desktop", "mac"]);
    expect(all('.shFr input[type="checkbox"]', d)).toHaveLength(2); // the hosts, and no ZDR box
    await click(hosts[0]);
    expect(share.disabled).toBe(false);
    // The cap is not optional.
    const cap = d.querySelector('[aria-label="Daily cap per host, in USD"]') as HTMLInputElement;
    expect(cap.value).toBe("5");
    await type(cap, "");
    expect(share.disabled).toBe(true);
    expect(d.querySelector(".shProblem")!.textContent).toBe("A daily cap is required: the most each host may spend a day.");
    await type(cap, "2");
    await click(share);
    expect(calls).toEqual([["PUT", "/h/hz/shares/offers", { kind: "provider", name: "openrouter", hosts: ["desktop"], capUSD: 2 }]]);
    expect(dialog()).toBeNull();
  });

  it("Bless is asked first in the row (Cancel left, Bless right); Unbless goes at once; a provider with ZDR has neither", async () => {
    facts.providers.push({ name: "fireworks", at: "api.fireworks.ai", key: true, zdr: "none" });
    act(() => root.unmount());
    el.remove();
    await render(<HostWindow host="hz" />);
    const row = () => all(".hwRow", sec("Providers")).find((r) => r.textContent!.includes("fireworks"))!;
    expect(row().textContent).toContain("fireworks · api.fireworks.ai · key here · no ZDR");
    expect(all(".hwRow", sec("Providers"))[1].querySelector('[aria-label^="Bless"]')).toBeNull(); // openrouter honours ZDR
    await click(row().querySelector('[aria-label="Bless fireworks"]') as HTMLElement);
    const ask = sec("Providers")!.querySelector(".hwBlessAsk")!;
    expect(ask.textContent).toContain('Bless fireworks: its models without zero data retention run without asking, marked "no ZDR · blessed".');
    expect(all("button", ask).map((b) => b.textContent)).toEqual(["Cancel", "Bless"]);
    expect(calls).toEqual([]);
    await click(button("Bless", ask as HTMLElement));
    expect(calls).toEqual([["POST", "/h/hz/providers/bless", { provider: "fireworks", model: "", blessed: true }]]);
    await vi.waitFor(() => expect(row().textContent).toContain("no ZDR · blessed"));
    calls.length = 0;
    await click(row().querySelector('[aria-label="Unbless fireworks"]') as HTMLElement);
    expect(calls).toEqual([["POST", "/h/hz/providers/bless", { provider: "fireworks", model: "", blessed: false }]]);
    await vi.waitFor(() => expect(row().textContent).not.toContain("blessed"));
  });

  it("an MCP server's Share… asks no cap or models", async () => {
    await click(all(".hwRow", sec("MCP servers"))[1].querySelector(".hwShare") as HTMLElement);
    const d = dialog()!;
    expect(d.querySelector('[aria-label="Daily cap per host, in USD"]')).toBeNull();
    await click(all('.shFr input[type="checkbox"]', d)[1]);
    await click(button("Share", d));
    expect(calls).toEqual([["PUT", "/h/hz/shares/offers", { kind: "mcp", name: "bash", hosts: ["mac"] }]]);
  });
});

describe("an owner in a system", () => {
  it("on an owner in a system, Share… is the system's change: the owner drafts it, a code approves it; Stop sharing is its withdrawal", async () => {
    shares.hz = { ...hzShares(), system: true };
    shares.hz.offers[0].subject = "provider:hz:ollama";
    await render(<HostWindow host="hz" />);
    const asked: unknown[] = [];
    const codes: string[] = [];
    vi.spyOn(app, "startChange").mockImplementation(async (ask) => {
      asked.push(ask);
      return {
        hash: "",
        summary: "offer",
        needs: ["totp"],
        host: "hz",
        at: "mb-hz",
        done: null,
        approve: async (how) => {
          const code = typeof how === "string" ? how : how.totp;
          codes.push(code);
          if (code === "000000") throw new SysError(401, "the authenticator code is not right");
          return { approved: { hash: "h", summary: "offer", method: "totp", fate: { status: "applied" } }, approval: how as { totp: string } };
        },
      };
    });
    await click(all(".hwRow", sec("Providers"))[0].querySelector(".hwShare") as HTMLElement);
    let d = dialog()!;
    expect(d.textContent).toContain("a change to the system: a passkey or your authenticator; it takes effect on hz once approved");
    expect(d.textContent).not.toContain("local approval");
    expect(all(".sysButtons button", d).map((b) => b.textContent)).toEqual(["Stop sharing", "Cancel", "Share"]);
    const code = d.querySelector("#approveCode") as HTMLInputElement;
    await type(code, "000000");
    await submit(d.querySelector("form.approve")!);
    await vi.waitFor(() => expect(d.textContent).toContain("That code is not right"));
    await type(d.querySelector("#approveCode") as HTMLInputElement, "123456");
    await submit(d.querySelector("form.approve")!);
    await vi.waitFor(() => expect(dialog()).toBeNull());
    const offer = { kind: "provider", name: "ollama", hosts: ["mac"], capUSD: 3 };
    expect(calls).toEqual([["POST", "/h/hz/shares/offers/check", offer]]); // drafted once, by the owner; nothing PUT
    expect(asked).toEqual([{ op: "offer", subject: "provider:hz:ollama", value: btoa(JSON.stringify(offer)) }]);
    expect(codes).toEqual(["000000", "123456"]);

    await click(all(".hwRow", sec("Providers"))[0].querySelector(".hwShare") as HTMLElement);
    await click(button("Stop sharing", dialog()!));
    d = dialog()!;
    expect(d.textContent).toContain("Stop sharing ollama with mac");
    expect(all(".sysButtons button", d).map((b) => b.textContent)).toEqual(["Back", "Stop sharing"]);
    await type(d.querySelector("#approveCode") as HTMLInputElement, "654321");
    await submit(d.querySelector("form.approve")!);
    await vi.waitFor(() => expect(dialog()).toBeNull());
    expect(asked[1]).toEqual({ op: "withdraw", subject: "provider:hz:ollama" });
    expect(calls.filter(([m]) => m === "DELETE" || m === "PUT")).toEqual([]);
  });

  it("an owner the system's draft refuses: the owner's reason, nothing approved", async () => {
    shares.hz = { ...hzShares(), system: true };
    await render(<HostWindow host="hz" />);
    const spy = vi.spyOn(app, "startChange");
    await click(all(".hwRow", sec("MCP servers"))[1].querySelector(".hwShare") as HTMLElement);
    const d = dialog()!;
    await click(all('.shFr input[type="checkbox"]', d)[1]);
    failCheck = 'no MCP server "bash" defined on this host';
    await type(d.querySelector("#approveCode") as HTMLInputElement, "123456");
    await submit(d.querySelector("form.approve")!);
    await vi.waitFor(() => expect(d.textContent).toContain('no MCP server "bash" defined on this host'));
    expect(spy).not.toHaveBeenCalled();
  });
});

describe("the Map", () => {
  it("asks every host and draws who uses what, by which path", async () => {
    shares.hz.offers[0].today = {}; // mac has made no call today
    await render(null);
    act(() => openShareMap());
    await flush();
    const d = dialog()!;
    expect(d.getAttribute("aria-label")).toBe("Map: who uses what");
    const svg = d.querySelector("svg.shMap")!;
    expect(all("[data-node]", svg).map((n) => n.getAttribute("data-node"))).toEqual(["hz", "desktop", "mac"]);
    const edge = (k: string) => svg.querySelector(`[data-edge="${k}"]`) as SVGGElement;
    expect(edge("desktop>hz").textContent).toBe("github, corrallm · peer link");
    expect(edge("desktop>hz").classList.contains("used")).toBe(true);
    expect(edge("hz>mac").textContent).toBe("ollama offered"); // mac's /shares did not answer, and the owner counts no call
    expect(edge("hz>mac").querySelector("path")!.getAttribute("stroke-dasharray")).toBe("4 4");
  });
});

describe("New host's model step", () => {
  it("offers a model another host shares, and makes it dun's there", async () => {
    await render(<ModelSetup host="hz" />);
    const list = document.querySelector('[aria-label="Models other hosts share with hz"]') as HTMLElement;
    expect(list.textContent).toContain("corrallm · from desktop · qwen3, glm-5.3 · cap $5/day · 3 ms");
    await click(button("Use it", list));
    const sel = list.querySelector('select[aria-label="Model"]') as HTMLSelectElement;
    expect([...sel.options].map((o) => o.value)).toEqual(["qwen3", "glm-5.3"]);
    await act(async () => {
      sel.value = "glm-5.3";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await click(all('button[type="submit"]', list)[0]);
    expect(calls).toEqual([
      ["PUT", "/h/hz/shares/use", { kind: "provider", id: "desktop:corrallm" }],
      ["POST", "/h/hz/setup-model", { provider: "desktop:corrallm", model: "glm-5.3" }],
    ]);
  });

  it("says nothing when no host shares a model", async () => {
    shares = {};
    await render(<ModelSetup host="hz" />);
    expect(document.querySelector('[aria-label="Models other hosts share with hz"]')).toBeNull();
    expect(document.querySelector('input[placeholder="https://provider/v1"]')).toBeTruthy(); // the URL and key, as before
  });

  const field = (ph: string) => document.querySelector(`input[placeholder="${ph}"]`) as HTMLInputElement;
  const foundList = () => document.querySelector('[aria-label="Models on hz"]') as HTMLElement | null;

  it("Search lists the provider's models matching what is typed, and picking one completes the setup — no terminal on the host", async () => {
    shares = {};
    await render(<ModelSetup host="hz" />);
    // Search waits for the URL: the provider is reached through it.
    expect((button("Search") as HTMLButtonElement).disabled).toBe(true);
    await type(field("https://provider/v1"), "https://prov.example/v1");
    await type(field("key (stays on this host)"), "sk-test");
    await type(field("model (or part of one, then Search)"), "gpt");
    await click(button("Search"));
    expect([...foundList()!.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["gpt-4o", "gpt-4o-mini"]);
    expect(calls).toEqual([["POST", "/h/hz/models", { url: "https://prov.example/v1", key: "sk-test", query: "gpt" }]]);
    // The pick completes the setup through the existing save: the key is checked
    // with the provider, then the picked model is saved — the form clears, as on
    // any save, and the key never outlives it.
    await click(button("gpt-4o-mini", foundList()!));
    expect(calls.slice(1)).toEqual([
      ["POST", "/h/hz/host/model-check", { url: "https://prov.example/v1", key: "sk-test" }],
      ["POST", "/h/hz/setup-model", { url: "https://prov.example/v1", key: "sk-test", model: "gpt-4o-mini" }],
    ]);
    expect(foundList()).toBeNull(); // the pick used the results and closed them
    expect(field("key (stays on this host)").value).toBe("");
  });

  it("says when nothing matched, and what the provider said when it did not answer", async () => {
    shares = {};
    await render(<ModelSetup host="hz" />);
    await type(field("https://provider/v1"), "https://prov.example/v1");
    await type(field("model (or part of one, then Search)"), "nomatch");
    await click(button("Search"));
    expect(foundList()!.textContent).toContain("No model on hz matches nomatch.");
    expect(calls).toEqual([["POST", "/h/hz/models", { url: "https://prov.example/v1", query: "nomatch" }]]);
    await type(field("https://provider/v1"), "https://dead.example/v1");
    await type(field("model (or part of one, then Search)"), "");
    await click(button("Search"));
    expect(foundList()!.textContent).toContain("hz listed none: status 401: bad key");
  });
});
