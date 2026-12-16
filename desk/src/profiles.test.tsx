// @vitest-environment happy-dom
// A session's isolation profile in the desk (profiles.ts): the words and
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
  profiles: ["open", "loose", "balanced", "secure", "paranoid"].map(stamp),
  minimum: { system: stamp("balanced"), host: stamp(min) },
  effective: stamp(min),
  subjects: { system: "profile.minimum", host: "profile.minimum.h", loosen: "profile.loosen.h" },
  system: true,
  sessions: [],
});
let approveProps: any;
vi.mock("./net", () => ({
  gwSocket: () => {
    throw new Error("no sockets here");
  },
  gwFetch: async (path: string) => {
    const json = (j: unknown) => new Response(JSON.stringify(j), { status: 200 });
    if (path === "/h/box/host/profiles") return json(answer());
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
const { loosenAsk, loosens, minimumAsk, needsConfirm, toProfiles, sessionProfile } = await import("./profiles");
const { weightOf } = await import("./tiles/composer");
const { layoutConfig } = await import("./forms/settings");

describe("profiles' words and changes", () => {
  it("orders the ladder, none below open; a start below the minimum is confirmed", () => {
    expect(loosens("secure", "open")).toBe(true);
    expect(loosens("secure", "paranoid")).toBe(false);
    expect(loosens("open", "none")).toBe(true);
    const p = toProfiles(answer());
    expect(needsConfirm(p, "balanced")).toBe(true);
    expect(needsConfirm(p, "secure")).toBe(false);
    expect(needsConfirm(toProfiles({ ...answer(), minimum: { ...answer().minimum, error: "bad hash" } }), "paranoid")).toBe(true);
  });
  it("confirms exactly the session, agent, profile and hash; sets a minimum as the stamp", () => {
    const p = toProfiles(answer());
    const a = loosenAsk(p, { request: "r1", agent: "dun", profile: "open@v0.51", hash: "open-hash", minimum: "secure@v0.51", summary: "s" });
    expect(a.subject).toBe("profile.loosen.h");
    expect(JSON.parse(atob(a.value!))).toEqual({ request: "r1", agent: "dun", profile: "open@v0.51", hash: "open-hash", minimum: "secure@v0.51", summary: "s" });
    const m = minimumAsk(p, "system", "paranoid");
    expect(m.subject).toBe("profile.minimum");
    expect(JSON.parse(atob(m.value!))).toEqual(stamp("paranoid"));
    expect(minimumAsk(p, "host", "none").value).toBe("");
  });
  it("the weight's label names the profile; it is not among the other options", () => {
    const opt = { id: "profile", name: "Isolation profile", category: "_profile", type: "select" as const, current: "secure", choices: [{ value: "secure", name: "secure" }] };
    const w = weightOf(layoutConfig([opt]))!;
    expect(w.label).toBe("Settings: profile secure"); // no model option here
    expect(w.profile?.id).toBe("profile");
    expect(w.rest).toEqual([]);
    expect(sessionProfile([opt])).toBe("secure");
    expect(sessionProfile([])).toBeUndefined();
  });
});

describe("New session's profile", () => {
  let el: HTMLDivElement;
  let root: Root;
  const flush = async () => {
    for (let i = 0; i < 8; i++) await act(async () => {});
  };
  const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
  beforeEach(() => {
    approveProps = null;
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

  it("starts at the minimum by default; one below it is confirmed first, then started with the request", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    const sel = el.querySelector('select[aria-label="Isolation profile"]') as HTMLSelectElement;
    expect(sel.value).toBe("secure");
    expect([...sel.options].map((o) => o.textContent)).toContain("secure — minimum");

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
    expect(v).toMatchObject({ agent: "dun", profile: "open@v0.51", hash: "open-hash", minimum: "secure@v0.51" });
    expect(v.session).toBeUndefined();
    const bs = [...el.querySelectorAll(".approve button")].map((b) => b.textContent);
    expect(bs).toEqual(["Cancel", "Start at open"]); // the action on the right
    await act(async () => button("Start at open")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "dun", "/home/c/src", "new", { profile: "open", profileApproval: v.request });
  });

  it("a stricter one starts at once", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "dun", cwd: "/home/c/src" }));
    await flush();
    const sel = el.querySelector('select[aria-label="Isolation profile"]') as HTMLSelectElement;
    await act(async () => {
      sel.value = "paranoid";
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(approveProps).toBeNull();
    expect(start).toHaveBeenCalledWith("box", "dun", "/home/c/src", "new", { profile: "paranoid" });
  });
});
