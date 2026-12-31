// @vitest-environment happy-dom
// The fresh user's story, end to end in the New host window (docs/dun-acp.md
// "A window per host"; the issue's steps 2-4): the pairing line with Copy
// and "Download and check it first"; the machine reports; Approve with its
// name and the authenticator's code (a wrong one said, and tried again);
// the host joins with no dun, which is installed; dun has no model, and a
// key the provider refuses is said before anything is saved; then a key it
// takes, and the first session's folder. And each step's failure: a code
// that expired, one someone guessed wrong, an approval the hosts refused.
// The pairing's crypto is relay/interop.test.ts's (against the Go host);
// here the relay and the host are fakes, and the gateway's routes answer
// from a table.

import { act } from "react";
import { SysError } from "../relay/syscalls";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

// ---- the relay: a code, then the machine's hello (each test drives it)

type Ctl = { accept: (v: any) => void; fail: (e: unknown) => void; expires: number };
let ctl: Ctl;
let issued = 0;
vi.mock("../relay/pair", async (orig) => {
  const real: any = await orig();
  return {
    ...real,
    issue: async () => {
      issued++;
      let accept!: (v: any) => void, fail!: (e: unknown) => void;
      const p = new Promise((res, rej) => ((accept = res), (fail = rej)));
      ctl = { accept, fail, expires: Date.now() + 10 * 60_000 };
      return { code: `7-guitar-orbit-velvet${issued > 1 ? issued : ""}`, nameplate: 7, get expires() { return ctl.expires; }, accept: () => p, cancel: () => {} };
    },
  };
});

// ---- the host's side of the pairing: its hello, and what the hosts say to the approval

let confirmWith: [string, string | undefined][] = [];
let confirmAnswer: () => Promise<any> = async () => ({});
let hostNumber = ""; // the number the host prints (its hello asked: increment d); "" none
vi.mock("../relay/flows", async (orig) => {
  const real: any = await orig();
  return {
    ...real,
    issuerPending: async (_ch: unknown, sys: { totpPending?: string }) => ({
      hello: { t: "hello", kind: "host", name: "pi5", sign: "", dh: "" },
      // The first host: no host has the secret yet (the app holds it).
      first: !!sys.totpPending,
      ask: (name?: string) => ({ op: "add", kind: "host", key: "a2V5", dh: "ZGg=", name: name ?? "pi5" }),
      admit: async () => {},
      needsNumber: hostNumber !== "",
      checkNumber: async (t: string) => t === hostNumber,
      confirmFirst: (code: string, name?: string) => {
        confirmWith.push([code, name]);
        return confirmAnswer();
      },
      join: (_r: unknown, a: { totp?: string }, name?: string) => {
        confirmWith.push([a.totp ?? "passkey", name]);
        return confirmAnswer();
      },
      refuse: async () => {},
    }),
  };
});

// ---- the gateway's routes

let hosts: any[] = [];
let posts: [string, any][] = [];
let providerTakes = "right";
vi.mock("../net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (init?.method === "POST") posts.push([path, body]);
    const json = (j: unknown, status = 200) => new Response(JSON.stringify(j), { status, headers: { "content-type": "application/json" } });
    if (path.startsWith("/hosts")) return json({ self: "", hosts });
    if (path === "/h/pantry/agents/install") {
      hosts = hosts.map((h) => ({ ...h, agents: [{ name: "dun.managed", running: false, kind: "dun", label: "dun v0.24.3 · managed", default: true, dun: { configured: false, setup: true } }], install: { kind: "dun", state: "done" } }));
      return json(hosts[0]);
    }
    if (path === "/h/pantry/agents") return json(hosts[0]);
    if (path === "/h/pantry/host/local-models") return json({ servers: [] });
    if (path === "/h/pantry/host/model-check") return json(body.key === providerTakes ? { ok: true, models: ["m1"] } : { ok: false, refused: true, error: "the provider refused the key (401)" });
    if (path === "/h/pantry/setup-model") {
      hosts = hosts.map((h) => ({ ...h, agents: h.agents.map((a: any) => ({ ...a, dun: { configured: true, setup: false, model: "m1" } })) }));
      return json({ ok: true });
    }
    return new Response("not here", { status: 404 });
  },
}));

const store = await import("../store");
const app = await import("../relay/app");
const { createSystem } = await import("../relay/flows");
const { generate } = await import("../relay/devkey");
const { fromBase32, hotp, totpCounter } = await import("../relay/system");
const picker = await import("../FolderPicker");
const { NewHost } = await import("./NewHost");

let el: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => {});
};
/** Waits for the window to say so: the approval's checks are WebCrypto's, which settle off the microtask queue. */
const until = (f: () => void) => vi.waitFor(async () => {
  await act(async () => {});
  f();
});
const step = (id: string) => el.querySelector(`[data-step="${id}"]`) as HTMLElement;
const state = (id: string) => step(id).dataset.state;
const type = (input: HTMLInputElement, v: string) => {
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  set.call(input, v);
  input.dispatchEvent(new Event("input", { bubbles: true }));
};
const click = async (b: Element | null | undefined) => {
  expect(b, "the button").toBeTruthy();
  await act(async () => (b as HTMLButtonElement).click());
  await flush();
};
const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const submit = async (form: Element) => {
  await act(async () => form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await flush();
};

beforeEach(async () => {
  issued = 0;
  hosts = [];
  posts = [];
  confirmWith = [];
  confirmAnswer = async () => ({});
  hostNumber = "";
  const { keys } = await generate();
  const made = await createSystem("Personal", "Chrome on Linux", keys, "https://app.example");
  vi.spyOn(app, "deviceKeys").mockResolvedValue(keys);
  vi.spyOn(app, "memberKey").mockResolvedValue(undefined);
  vi.spyOn(app, "adopt").mockResolvedValue(undefined);
  app.testSet({ on: true, sys: made.sys, publicURL: "https://app.example" });
  store.set({ host: "", hosts: [], sessions: {}, wins: {}, phone: false });
  el = document.createElement("div");
  document.body.appendChild(el);
  root = createRoot(el);
  await act(async () => root.render(<NewHost />));
  await flush();
});
afterEach(() => {
  act(() => root.unmount());
  el.remove();
  vi.restoreAllMocks();
  app.testSet({ on: false, sys: null });
});

describe("the fresh user's New host window", () => {
  it("walks pairing, approval, dun, a model and the first session", async () => {
    // 1. The line: the pairing code and the relay, Copy, and the script to read first.
    const line = el.querySelector('[aria-label="The install line"]')!.textContent;
    // The separate user first (trust: root once); your own user is the less isolated line.
    expect(line).toBe("curl -fsSL https://app.example/install.sh | sh -s -- --pair 7-guitar-orbit-velvet --relay https://app.example --user dun");
    expect(step("run").textContent).toContain("it asks for root once");
    await click(button("Run it as your own user instead"));
    expect(el.querySelector('[aria-label="The install line"]')!.textContent).toBe("curl -fsSL https://app.example/install.sh | sh -s -- --pair 7-guitar-orbit-velvet --relay https://app.example");
    expect(step("run").textContent).toContain("less isolated");
    await click(button("Run it as a separate user (recommended)"));
    expect(button("Copy")).toBeTruthy();
    expect(step("run").querySelector("summary")!.textContent).toBe("Download and check it first");
    expect(state("run")).toBe("now");
    expect(state("approve")).toBe("todo");

    // The machine runs it: it reports, and asks to be approved.
    await act(async () => ctl.accept({}));
    await flush();
    expect(state("run")).toBe("ok");
    expect(state("approve")).toBe("now");
    const name = el.querySelector("#nhName") as HTMLInputElement;
    expect(name.value).toBe("pi5"); // its hostname, renamable

    // A wrong code: said, nothing sent, and tried again (the first host's code is checked here).
    await act(async () => type(el.querySelector("#nhCode") as HTMLInputElement, "000000"));
    await submit(el.querySelector(".nhForm")!);
    await until(() => expect(state("approve")).toBe("bad"));
    expect(step("approve").textContent).toContain("That code is not right");
    expect(confirmWith).toEqual([]);

    // The right code, and a new name: it joins.
    hosts = [{ name: "pantry", reachable: true, agents: [], agentSetup: { install: ["dun"] } }];
    const code = await hotp(fromBase32(app.get().sys!.totpPending!), totpCounter(Date.now() / 1000));
    await act(async () => {
      type(el.querySelector("#nhName") as HTMLInputElement, "pantry");
      type(el.querySelector("#nhCode") as HTMLInputElement, code);
    });
    await submit(el.querySelector(".nhForm")!);
    await until(() => expect(state("approve")).toBe("ok"));
    expect(confirmWith).toEqual([[code, "pantry"]]);

    // 3. It has no dun: Install dun.
    hosts = [{ name: "pantry", reachable: true, agents: [], agentSetup: { install: ["dun"] } }];
    await act(async () => store.refreshHosts());
    await flush();
    expect(state("dun")).toBe("now");
    expect(step("dun").textContent).toContain("No dun on pantry");
    await click(button("Install dun"));
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(state("dun")).toBe("ok");
    });
    expect(posts.map((p) => p[0])).toContain("/h/pantry/agents/install");

    // 4. dun has no model: the window says nothing works until it has one.
    expect(state("model")).toBe("now");
    expect(step("model").textContent).toContain("nothing here works until it has one");
    expect(state("session")).toBe("todo");
    const field = (ph: string) => step("model").querySelector(`input[placeholder^="${ph}"]`) as HTMLInputElement;
    await act(async () => {
      type(field("https://"), "https://llm.example/v1");
      type(field("key"), "wrong");
      type(field("model"), "m1");
    });
    await submit(step("model").querySelector("form")!);
    await until(() => expect(step("model").textContent).toContain("the provider refused the key (401)"));
    expect(field("key").value).toBe(""); // the key is dropped
    expect(posts.some((p) => p[0].endsWith("/setup-model"))).toBe(false); // nothing saved
    await act(async () => type(field("key"), "right"));
    await submit(step("model").querySelector("form")!);
    await until(() => expect(state("model")).toBe("ok"));
    expect(posts.find((p) => p[0].endsWith("/setup-model"))![1]).toEqual({ url: "https://llm.example/v1", key: "right", model: "m1" });

    // 5. The first session: a folder on it.
    expect(state("session")).toBe("now");
    const pick = vi.spyOn(picker, "pickFolder").mockImplementation(() => {});
    await click(button("Pick a folder"));
    expect(pick).toHaveBeenCalledWith(expect.objectContaining({ host: "pantry", agent: "dun.managed" }));
  });
});

describe("the pairing's failures", () => {
  it("a code that expired: said, with New code", async () => {
    // The code's time runs out, and the relay lets go of it.
    ctl.expires = Date.now() - 1;
    await act(async () => ctl.fail(new Error("the relay closed the nameplate")));
    await flush();
    expect(state("run")).toBe("bad");
    expect(step("run").textContent).toContain("The code expired before the machine reported");
    await click(button("New code"));
    expect(issued).toBe(2);
    expect(el.querySelector('[aria-label="The install line"]')!.textContent).toContain("--pair 7-guitar-orbit-velvet2");
  });

  it("a code someone guessed wrong: spent, said so", async () => {
    const { WrongCodeError } = await import("../relay/pair");
    await act(async () => ctl.fail(new WrongCodeError()));
    await flush();
    expect(state("run")).toBe("bad");
    expect(step("run").textContent).toContain("someone is guessing");
  });

  it("a later host: approved at a host of the system (a wrong code said there), then a join the host refused spends the pairing", async () => {
    app.testSet({ sys: { ...app.get().sys!, totpPending: undefined } }); // a later host: the system's hosts check the code
    const approvals: string[] = [];
    let wrong = true;
    const asked: unknown[] = [];
    vi.spyOn(app, "startChange").mockImplementation(async (ask) => {
      asked.push(ask);
      return {
        hash: "",
        summary: "add host pi5",
        needs: ["totp"],
        host: "desktop",
        at: "mb-desktop",
        done: null,
        approve: async (how) => {
          approvals.push(typeof how === "string" ? how : how.totp);
          if (wrong) throw new SysError(401, "the authenticator code is not right");
          return { approved: { hash: "h", summary: "add host pi5", method: "totp", fate: { status: "applied" }, totp_secret: "c2VjcmV0" }, approval: how as { totp: string } };
        },
      };
    });
    await act(async () => ctl.accept({}));
    await flush();
    expect(el.querySelector("#nhCode")).toBeNull(); // not the first host's form: the Approve window's
    await act(async () => type(el.querySelector("#approveCode") as HTMLInputElement, "000000"));
    await submit(el.querySelector("form.approve")!);
    await until(() => expect(el.textContent).toContain("That code is not right"));
    expect(confirmWith).toEqual([]);
    expect(asked).toEqual([{ op: "add", kind: "host", key: "a2V5", dh: "ZGg=", name: "pi5" }]);
    wrong = false;
    confirmAnswer = async () => {
      throw new Error("pi5 did not join: the code is used");
    };
    await act(async () => type(el.querySelector("#approveCode") as HTMLInputElement, "123456"));
    await submit(el.querySelector("form.approve")!);
    await until(() => expect(state("approve")).toBe("bad"));
    expect(approvals).toEqual(["000000", "123456"]);
    expect(confirmWith).toEqual([["123456", "pi5"]]);
    expect(step("approve").textContent).toContain("This pairing is spent");
    expect(button("New code")).toBeTruthy();
  });

  it("a host that prints a number: typed first, then the code; a wrong one spends the pairing", async () => {
    hostNumber = "42";
    await act(async () => ctl.accept({}));
    await flush();
    expect(step("approve").textContent).toContain("Type the number shown on pi5.");
    expect(el.querySelector("#nhCode")).toBeNull();
    await act(async () => type(el.querySelector("#nhNumber") as HTMLInputElement, "42"));
    await submit(el.querySelector(".nhForm")!);
    await until(() => expect(el.querySelector("#nhCode")).toBeTruthy());
    expect(el.querySelector("#nhNumber")).toBeNull();
    // Again, typed wrong.
    await click(button("Refuse"));
    await click(button("New code"));
    await act(async () => ctl.accept({}));
    await flush();
    await act(async () => type(el.querySelector("#nhNumber") as HTMLInputElement, "41"));
    await submit(el.querySelector(".nhForm")!);
    await until(() => expect(state("approve")).toBe("bad"));
    expect(step("approve").textContent).toContain("The number did not match.");
    expect(confirmWith).toEqual([]);
  });

  it("Refuse: nothing is added", async () => {
    await act(async () => ctl.accept({}));
    await flush();
    await click(button("Refuse"));
    expect(state("approve")).toBe("bad");
    expect(step("approve").textContent).toContain("You refused it");
    expect(confirmWith).toEqual([]);
  });
});

