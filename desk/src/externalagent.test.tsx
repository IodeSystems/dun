// @vitest-environment happy-dom
// An agent other than dun in the desk (agents/zdr.ts; docs/dun-acp.md "The
// data policy", "Isolation profiles"): its start is a pick without zero
// data retention, asked about first (Deny, Allow for this session, Allow
// once, the primary on the right) unless blessed; under a minimum it runs
// at no profile, confirmed with the passkey or the code; both at once are
// one approval. The agent picker marks it as a model's row is marked.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const stamp = (name: string) => ({ name, revision: "v0.51", hash: name + "-hash" });
let min = "";
const answer = () => ({
  profiles: ["open", "loose", "balanced", "secure", "paranoid"].map(stamp),
  minimum: { system: min ? stamp(min) : {}, host: {} },
  effective: min ? stamp(min) : {},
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
const zdr = await import("./agents/zdr");

const WARN = "Claude Code can't honour zero data retention here: whether its provider keeps this session's data is up to your account with it, which dun cannot see";
const claude = (blessed = false) => ({ name: "claude", running: true, kind: "claude", title: "Claude Code", label: "Claude Code", noZdr: blessed ? "no ZDR · blessed" : "no ZDR", blessed, warn: WARN });

describe("an agent's no-ZDR mark", () => {
  afterEach(() => zdr.forgetAllowed());
  it("asks unless blessed or allowed for this session; dun is never marked", () => {
    expect(zdr.agentNoZdr({ name: "dun", running: true, kind: "dun" })).toBeNull();
    expect(zdr.startAsks("box", { name: "dun", running: true, kind: "dun" })).toBe(false);
    expect(zdr.startAsks("box", claude())).toBe(true);
    expect(zdr.startAsks("box", claude(true))).toBe(false);
    expect(zdr.withMark("Claude Code", claude())).toBe("Claude Code · no ZDR");
    expect(zdr.withMark("Claude Code", claude(true))).toBe("Claude Code · no ZDR · blessed");
    zdr.allowForSession("box", "claude");
    expect(zdr.startAsks("box", claude())).toBe(false);
    expect(zdr.sessionYes("box", claude())).toBe(true);
    expect(zdr.startAsks("other", claude())).toBe(true);
  });
});

describe("New session with an agent other than dun", () => {
  let el: HTMLDivElement;
  let root: Root;
  const flush = async () => {
    for (let i = 0; i < 8; i++) await act(async () => {});
  };
  const button = (text: string) => [...el.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
  const open = async (blessed = false) => {
    store.set({ host: "box", hosts: [{ name: "box", reachable: true, home: "/home/c", agents: [{ name: "dun", running: true, kind: "dun", default: true }, claude(blessed)] } as any], sessions: {}, wins: {}, phone: false, conns: {} });
    await act(async () => root.render(<picker.FolderPicker />));
    await act(async () => picker.pickFolder({ host: "box", agent: "claude", cwd: "/home/c/src" }));
    await flush();
  };
  beforeEach(() => {
    approveProps = null;
    min = "";
    el = document.createElement("div");
    document.body.appendChild(el);
    root = createRoot(el);
  });
  afterEach(() => {
    act(() => root.unmount());
    el.remove();
    zdr.forgetAllowed();
    vi.restoreAllMocks();
  });

  it("marks it in the agent picker, offers no profile, and asks before it starts", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await open();
    const sel = el.querySelector('select[aria-label="Agent on box"]') as HTMLSelectElement;
    expect([...sel.options].map((o) => o.textContent)).toContain("Claude Code · no ZDR");
    expect(el.querySelector('select[aria-label="Isolation profile"]')).toBeNull();

    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).not.toHaveBeenCalled();
    const ask = el.querySelector('[aria-label="Without zero data retention"]')!;
    expect(ask.textContent).toContain(WARN);
    expect([...ask.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Deny", "Allow for this session", "Allow once"]); // the primary on the right
    await act(async () => button("Deny")!.click());
    await flush();
    expect(start).not.toHaveBeenCalled();

    await act(async () => button("Start session here")!.click());
    await act(async () => button("Allow once")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "claude", "/home/c/src", "new", { withoutZdr: true });
    expect(zdr.startAsks("box", claude())).toBe(true); // once is once
  });

  it("Allow for this session: its later starts go unasked, with the yes", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await open();
    await act(async () => button("Start session here")!.click());
    await act(async () => button("Allow for this session")!.click());
    await flush();
    expect(start).toHaveBeenLastCalledWith("box", "claude", "/home/c/src", "new", { withoutZdr: true });
    await open();
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(el.querySelector('[aria-label="Without zero data retention"]')).toBeNull();
    expect(start).toHaveBeenCalledTimes(2);
    expect(start).toHaveBeenLastCalledWith("box", "claude", "/home/c/src", "new", { withoutZdr: true });
  });

  it("a blessed one starts unasked", async () => {
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await open(true);
    const sel = el.querySelector('select[aria-label="Agent on box"]') as HTMLSelectElement;
    expect([...sel.options].map((o) => o.textContent)).toContain("Claude Code · no ZDR · blessed");
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "claude", "/home/c/src", "new", undefined);
  });

  it("under a minimum, one approval answers both: no profile, and no ZDR", async () => {
    min = "secure";
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await open();
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(el.querySelector('[aria-label="Without zero data retention"]')).toBeNull(); // not a second prompt
    expect(approveProps.action).toBe("Start without ZDR or a profile");
    const v = JSON.parse(atob(approveProps.ask.value));
    expect(v).toMatchObject({ agent: "claude", profile: "", hash: "", minimum: "secure@v0.51" });
    expect(v.summary).toContain("no isolation profile");
    expect(v.summary).toContain(WARN);
    await act(async () => button("Start without ZDR or a profile")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "claude", "/home/c/src", "new", { profileApproval: v.request, withoutZdr: true });
  });

  it("a start from the switcher or a project is handed to the folder picker to ask", async () => {
    store.set({ host: "box", hosts: [{ name: "box", reachable: true, home: "/home/c", agents: [claude()] } as any], sessions: {}, wins: {}, phone: false, conns: {} });
    picker.closePicker();
    expect(await store.startSession("box", "claude", "/home/c/src")).toBeUndefined();
    expect(picker.pickerOpen()).toBe(true);
    picker.closePicker();
  });

  it("under a minimum, a blessed one is asked only for the profile", async () => {
    min = "secure";
    const start = vi.spyOn(store, "startSession").mockResolvedValue(undefined);
    await open(true);
    await act(async () => button("Start session here")!.click());
    await flush();
    expect(approveProps.action).toBe("Start with no profile");
    const v = JSON.parse(atob(approveProps.ask.value));
    await act(async () => button("Start with no profile")!.click());
    await flush();
    expect(start).toHaveBeenCalledWith("box", "claude", "/home/c/src", "new", { profileApproval: v.request });
  });
});
