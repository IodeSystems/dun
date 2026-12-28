// @vitest-environment happy-dom
// A session's sandbox in the desk (sandbox.ts): the words and
// the system changes (the confirmation's value is what the gateway checks,
// field by field), New session's choice (the minimum by default; one below
// it confirmed first, then started with the confirmation's request), and
// the weight's label.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const stamp = (name: string) => ({ name, revision: "v0.51", hash: name + "-hash" });
const answer = (min = "secure") => ({
  sandboxes: ["open", "loose", "balanced", "secure", "paranoid"].map(stamp),
  minimum: { system: stamp("balanced"), host: stamp(min) },
  effective: stamp(min),
  subjects: { system: "sandbox.minimum", host: "sandbox.minimum.h", loosen: "sandbox.loosen.h" },
  system: true,
  sessions: [],
});
let approveProps: any;
let served: any = null; // the host's answer, when a test sets one
vi.mock("./net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string) => {
    const json = (j: unknown) => new Response(JSON.stringify(j), { status: 200 });
    if (path === "/h/box/host/sandboxes") return json(served ?? answer());
    if (path.startsWith("/h/box/fs/dirs")) return json({ entries: [], files: 0 });
    return new Response("not here", { status: 404 });
  },
}));
vi.mock("./relay/Approve", () => ({
  Approve: (p: any) => {
    approveProps = p;
    return (
      <div className="approve">
        {p.children}
        <button onClick={p.onCancel}>Cancel</button>
        <button className="primary" onClick={() => p.onDone({})}>
          {p.action}
        </button>
      </div>
    );
  },
}));
vi.mock("./relay/app", async (orig) => ({ ...(await orig<any>()), hostByLabel: () => ({ ref: { mailbox: "mbox-box" } }) }));

const store = await import("./store");
const picker = await import("./FolderPicker");
const { belowMinimumWords, defaultAsk, loosenAsk, loosens, minimumAsk, needsConfirm, startMeta, toSandboxes, sessionSandbox } = await import("./sandbox");
const withDefault = (host: string, start: string) => ({
  ...answer(),
  default: { system: stamp("balanced"), host: host ? stamp(host) : { name: "", revision: "", hash: "" } },
  start: stamp(start),
  subjects: { ...answer().subjects, systemDefault: "sandbox.default", hostDefault: "sandbox.default.h" },
});
const { weightOf } = await import("./tiles/composer");
const { layoutConfig } = await import("./forms/settings");

describe("sandboxes' words and changes", () => {
  it("orders the ladder, none below open; a start below the minimum is confirmed", () => {
    expect(loosens("secure", "open")).toBe(true);
    expect(loosens("secure", "paranoid")).toBe(false);
    expect(loosens("open", "none")).toBe(true);
    const p = toSandboxes(answer());
    expect(needsConfirm(p, "balanced")).toBe(true);
    expect(needsConfirm(p, "secure")).toBe(false);
    expect(needsConfirm(toSandboxes({ ...answer(), minimum: { ...answer().minimum, error: "bad hash" } }), "paranoid")).toBe(true);
  });
  it("confirms exactly the session, agent, sandbox and hash; sets a minimum as the stamp", () => {
    const p = toSandboxes(answer());
    const a = loosenAsk(p, { request: "r1", agent: "dun", sandbox: "open@v0.51", hash: "open-hash", minimum: "secure@v0.51", summary: "s" });
    expect(a.subject).toBe("sandbox.loosen.h");
    expect(JSON.parse(atob(a.value!))).toEqual({ request: "r1", agent: "dun", sandbox: "open@v0.51", hash: "open-hash", minimum: "secure@v0.51", summary: "s" });
    const m = minimumAsk(p, "system", "paranoid");
    expect(m.subject).toBe("sandbox.minimum");
    expect(JSON.parse(atob(m.value!))).toEqual(stamp("paranoid"));
    expect(minimumAsk(p, "host", "none").value).toBe("");
  });
  it("sets a default as the stamp; says when the default is below the minimum; a host before defaults starts at the minimum", () => {
    const p = toSandboxes(withDefault("paranoid", "paranoid"));
    expect(p.start.name).toBe("paranoid");
    const d = defaultAsk(p, "host", "paranoid");
    expect(d).toMatchObject({ op: "set", subject: "sandbox.default.h" });
    expect(JSON.parse(atob(d.value!))).toEqual(stamp("paranoid"));
    expect(defaultAsk(p, "system", "none")).toMatchObject({ subject: "sandbox.default", value: "" });
    expect(belowMinimumWords(p)).toBe("");
    expect(belowMinimumWords(toSandboxes(withDefault("open", "secure")))).toBe("Below this host's minimum (secure): new sessions start at secure.");
    expect(belowMinimumWords(toSandboxes(withDefault("", "secure")))).toBe("Below this host's minimum (secure): new sessions start at secure."); // the system's balanced
    const before = toSandboxes(answer());
    expect(before.start.name).toBe("secure");
    expect(before.subjects.hostDefault).toBe("");
  });
  it("a host from before 2026-12-17 (its answer's profiles) is sent the old keys", () => {
    const { sandboxes, ...rest } = answer();
    const old = toSandboxes({ ...rest, profiles: sandboxes, sessions: [{ agent: "dun", session: "s1", profile: "open", below: true }] });
    expect(old.old).toBe(true);
    expect(old.sandboxes.map((s) => s.name)).toEqual(["open", "loose", "balanced", "secure", "paranoid"]);
    expect(old.sessions[0].sandbox).toBe("open");
    expect(startMeta(old, "open", "r1")).toEqual({ profile: "open", profileApproval: "r1" });
    expect(startMeta(toSandboxes(answer()), "open", "r1")).toEqual({ sandbox: "open", sandboxApproval: "r1" });
    const a = loosenAsk(old, { request: "r1", agent: "dun", sandbox: "open@v0.51", hash: "open-hash", summary: "s" });
    expect(JSON.parse(atob(a.value!))).toEqual({ request: "r1", agent: "dun", profile: "open@v0.51", hash: "open-hash", summary: "s" });
  });
  it("the weight's label names the sandbox; it is not among the other options", () => {
    const opt = { id: "sandbox", name: "Sandbox", category: "_sandbox", type: "select" as const, current: "secure", choices: [{ value: "secure", name: "secure" }] };
    const w = weightOf(layoutConfig([opt]))!;
    expect(w.label).toBe("Settings: sandbox secure"); // no model option here
    expect(w.sandbox?.id).toBe("sandbox");
    expect(w.rest).toEqual([]);
    expect(sessionSandbox([opt])).toBe("secure");
    expect(sessionSandbox([])).toBeUndefined();
    // A dun from before 2026-12-17 calls it profile.
    expect(sessionSandbox([{ ...opt, id: "profile", category: "_profile" }])).toBe("secure");
  });
});

describe("New session's sandbox", () => {
  let el: HTMLDivElement;
  let root: Root;
  const flush = async () => {
    for (let i = 0; i < 8; i++) await act(async () => {});
  };
  // How it runs (profile, outbox, sandbox) is folded under one line: opened, the choices show.
  const showHow = () => {
    const b = el.querySelector<HTMLButtonElement>(".pkHow");
    if (b && b.getAttribute("aria-expanded") === "false") act(() => b.click());
  };
  const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
  beforeEach(() => {
    approveProps = null;
    served = null;
    store.set({ host: "box", hosts: [{ name: "box", reachable: true, home: "/home/c", agents: [{ name: "dun", running: true, kind: "dun", default: true }] } as any], sessions: {}, wins: {}, phone: false, conns: {} });
    el = document.createElement("div");
    document.body.appendChild(el);
    root = createRoot(el);
  });
  afterEach(() => {
    act(() => root.unmount());
    el.remove();
    vi.restoreAllMocks();
  });

  it("folds how it runs under one line that says it; opened, each choice says what it does", async () => {
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    const how = el.querySelector<HTMLButtonElement>(".pkHow")!;
    expect(how.textContent).toBe("How it runs: sandbox secure");
    expect(how.getAttribute("aria-expanded")).toBe("false");
    expect(el.querySelector('select[aria-label="Sandbox"]')).toBeNull();
    showHow();
    expect(el.querySelector('select[aria-label="Sandbox"]')).toBeTruthy();
    expect([...el.querySelectorAll(".pkWhy")].map((w) => w.textContent!.split(":")[0])).toEqual(["How the agent works, fixed for the session", "The outbox, fixed for the session", "Its sandbox"]);
  });

  it("starts at the minimum by default; one below it is confirmed first, then started with the request", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel = el.querySelector('select[aria-label="Sandbox"]') as HTMLSelectElement;
    expect(sel.value).toBe("secure");
    expect([...sel.options].map((o) => o.textContent)).toContain("sandbox: secure — minimum");

    await act(async () => {
      sel.value = "open";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).not.toHaveBeenCalled();
    expect(approveProps.action).toBe("Start at open");
    expect(approveProps.at).toBe("mbox-box");
    const v = JSON.parse(atob(approveProps.ask.value));
    expect(v).toMatchObject({ agent: "dun", sandbox: "open@v0.51", hash: "open-hash", minimum: "secure@v0.51" });
    expect(v.session).toBeUndefined();
    const bs = [...el.querySelectorAll(".approve button")].map((b) => b.textContent);
    expect(bs).toEqual(["Cancel", "Start at open"]); // the action on the right
    await act(async () => button("Start at open")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "dun", "/home/c/src", "new", { sandbox: "open", sandboxApproval: v.request });
  });

  it("starts at the host's default; looser than it, at the minimum, starts at once", async () => {
    served = withDefault("paranoid", "paranoid");
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel = el.querySelector('select[aria-label="Sandbox"]') as HTMLSelectElement;
    expect(sel.value).toBe("paranoid");
    const words = [...sel.options].map((o) => o.textContent);
    expect(words).toContain("sandbox: paranoid — default");
    expect(words).toContain("sandbox: secure — minimum");
    await act(async () => {
      sel.value = "secure";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(approveProps).toBeNull();
    expect(start).toHaveBeenCalledWith("box", "dun", "/home/c/src", "new", { sandbox: "secure" });
  });

  it("under a default, a pick below the minimum still confirms first", async () => {
    served = withDefault("paranoid", "paranoid");
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel = el.querySelector('select[aria-label="Sandbox"]') as HTMLSelectElement;
    await act(async () => {
      sel.value = "balanced";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).not.toHaveBeenCalled();
    expect(approveProps.action).toBe("Start at balanced");
  });

  it("a stricter one starts at once", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel = el.querySelector('select[aria-label="Sandbox"]') as HTMLSelectElement;
    await act(async () => {
      sel.value = "paranoid";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(approveProps).toBeNull();
    expect(start).toHaveBeenCalledWith("box", "dun", "/home/c/src", "new", { sandbox: "paranoid" });
  });

  it("offers the work-style profile: the host's default first, a pick sent and kept as the person's default", async () => {
    localStorage.removeItem("dunacp.profile");
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel = el.querySelector('select[aria-label="Profile"]') as HTMLSelectElement;
    expect([...sel.options].map((o) => o.textContent)).toEqual(["profile: host's default", "profile: vanilla", "profile: task-driver"]);
    expect(sel.value).toBe("");
    await act(async () => {
      sel.value = "task-driver";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "dun", "/home/c/src", "new", { sandbox: "secure", profile: "task-driver" });
    expect(localStorage.getItem("dunacp.profile")).toBe("task-driver");
    localStorage.removeItem("dunacp.profile");
  });

  it("offers the outbox beside the profile: the host's default first, a pick sent and kept as the person's default", async () => {
    localStorage.removeItem("dunacp.outbox");
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel = el.querySelector('select[aria-label="Outbox"]') as HTMLSelectElement;
    expect([...sel.options].map((o) => o.textContent)).toEqual(["outbox: host's default", "outbox: on", "outbox: off"]);
    expect(sel.value).toBe("");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).toHaveBeenLastCalledWith("box", "dun", "/home/c/src", "new", { sandbox: "secure" });
    expect(localStorage.getItem("dunacp.outbox")).toBeNull();
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    showHow();
    const sel2 = el.querySelector('select[aria-label="Outbox"]') as HTMLSelectElement;
    await act(async () => {
      sel2.value = "on";
      sel2.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).toHaveBeenLastCalledWith("box", "dun", "/home/c/src", "new", { sandbox: "secure", outbox: true });
    expect(localStorage.getItem("dunacp.outbox")).toBe("on");
    localStorage.removeItem("dunacp.outbox");
  });
});
