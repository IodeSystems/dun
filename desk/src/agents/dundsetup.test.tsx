// @vitest-environment happy-dom
// A host in setup mode (agents/Agents.tsx DundSetup; internal/acpgw
// setup.go; docs/product.md "Phase 0, step by step" step 9): its gateway
// has no dund it can use, so the host is one row, what is wrong on the
// left and one action on the right. The row follows the host's status
// (GET /setup?wait=1, answered when it changes); Set up is POST /setup;
// when dund is usable the host's agents and its model are read again, no
// reload. A push (_dun/model with "setup") puts a host in setup mode.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

type Status = Record<string, unknown>;
let calls: string[] = [];
let up = false;
let waits: ((s: Status) => void)[] = [];
let postAnswer: Status = {};

const stopped = (): Status => ({ up: false, host: "box", problem: "stopped", say: "dund isn't running on box", detail: "dun is installed; dund is not running.", action: "setup", key: "k1" });

vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    calls.push(`${method} ${path}`);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status });
    if (path.startsWith("/h/box/setup?wait=1")) {
      return new Promise<Response>((resolve, reject) => {
        waits.push((s) => resolve(json(s)));
        init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
      });
    }
    if (path === "/h/box/setup" && method === "POST") return json(postAnswer);
    if (path.startsWith("/h/box/model")) return json({ host: "box", schema: 1, epoch: "e1", seq: 1, snapshot: true, records: [] });
    if (path.startsWith("/hosts")) return json({ self: "box", hosts: [box()] });
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const { NoAgents } = await import("./Agents");

const box = () =>
  up
    ? { name: "box", self: true, reachable: true, agents: [{ name: "dun", running: false, kind: "dun" }], dund: { up: true, host: "box" } }
    : { name: "box", self: true, reachable: true, agents: [], dund: stopped() };

function Host() {
  const h = store.useStore((s) => s.hosts.find((x) => x.name === "box"));
  if (!h) return null;
  return h.agents.length === 0 ? <NoAgents h={h} /> : <p>agents: {h.agents.map((a) => a.name).join(", ")}</p>;
}

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => {});
};
const row = () => el.querySelector(".dsRow") as HTMLElement | null;
const button = () => row()?.querySelector("button") as HTMLButtonElement | null;
const release = async (s: Status) => {
  const w = waits;
  waits = [];
  for (const f of w) f(s);
  await flush();
};

beforeEach(async () => {
  calls = [];
  up = false;
  waits = [];
  postAnswer = { ...stopped(), state: "starting", detail: "Starting dund.", key: "k2" };
  store.set({ host: "box", hosts: [box() as any] });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root.render(<Host />));
  await flush();
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
});

describe("a host in setup mode", () => {
  it("is one row: what is wrong on the left, Set up on the right, and nothing else", () => {
    expect(row()).toBeTruthy();
    expect(row()!.querySelector(".dsSay")!.textContent).toBe("dund isn't running on box");
    expect(row()!.textContent).toContain("dun is installed; dund is not running.");
    expect(row()!.lastElementChild).toBe(button());
    expect(button()!.textContent).toBe("Set up");
    expect(el.querySelectorAll("button")).toHaveLength(1);
    expect(el.textContent).not.toContain("No ACP agents here");
    // It follows the host's status, from the key it has.
    expect(calls).toContain("GET /h/box/setup?wait=1&have=k1");
  });

  it("Set up starts dund; when dund is up the host's agents and model are read, no reload", async () => {
    await act(async () => button()!.click());
    await flush();
    expect(calls).toContain("POST /h/box/setup");
    expect(button()).toBeNull();
    expect(row()!.textContent).toContain("Starting dund…");
    up = true;
    await release({ up: true, host: "box" });
    expect(calls).toContain("GET /hosts?fresh=1");
    expect(calls.some((c) => c.startsWith("GET /h/box/model"))).toBe(true);
    expect(row()).toBeNull();
    expect(el.textContent).toBe("agents: dun");
  });

  it("dund coming up by itself takes the host out of setup mode too", async () => {
    up = true;
    await release({ up: true, host: "box" });
    expect(el.textContent).toBe("agents: dun");
  });

  it("a failed start says why, and its action is Try again", async () => {
    await release({ ...stopped(), problem: "failed", detail: "dund did not start.", error: "dun dund wake: cannot open dund.log", key: "k3" });
    expect(row()!.textContent).toContain("dund did not start.");
    expect(row()!.querySelector("[role=alert]")!.textContent).toBe("dun dund wake: cannot open dund.log");
    expect(button()!.textContent).toBe("Try again");
    expect(calls).toContain("GET /h/box/setup?wait=1&have=k3");
  });

  it("an old dund's one action is Restart dund", async () => {
    await release({ up: false, host: "box", problem: "old", say: "dund is older than this gateway on box", detail: "dund v0.25.0-585 does not keep the host's model: restart it onto dun v0.26.0.", action: "restart", key: "k4" });
    expect(row()!.querySelector(".dsSay")!.textContent).toBe("dund is older than this gateway on box");
    expect(button()!.textContent).toBe("Restart dund");
  });

  it("no dun and nothing to install it from: the words, no action", async () => {
    await release({ up: false, host: "box", problem: "missing", say: "dund isn't running on box", detail: "dun isn't installed here, and this gateway has no release to install it from: install dun on box, then refresh.", key: "k5" });
    expect(row()!.textContent).toContain("install dun on box");
    expect(button()).toBeNull();
  });

  it("a push puts a host with agents in setup mode", async () => {
    up = true;
    await release({ up: true, host: "box" });
    expect(el.textContent).toBe("agents: dun");
    await act(async () => store.onSetupNote("box", { ...stopped(), problem: "unreachable", detail: "dund's socket is there but does not answer (/run/dund.sock)." } as any));
    await flush();
    expect(store.get().hosts[0].dund?.up).toBe(false);
    expect(row()!.textContent).toContain("does not answer (/run/dund.sock)");
    expect(el.textContent).not.toContain("agents: dun");
  });
});
