// @vitest-environment happy-dom
// Watches and living artifacts in the plan view (living.ts, Living.tsx;
// docs/dun-acp.md "Watches and artifacts in the desk"): a line each and
// nothing open by itself; opened, an artifact renders and its controls
// end with the primary on the right; a scripted one says it is its
// script's; a raw one is edited in place from its version; pinned, it
// shows open; a step's watch is a line under the step with Check now.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as store from "../store";
import * as wm from "../wm";
import { PlansWin } from "./PlansWin";
import { resetPlansForTest, setPlansForTest } from "./plans";
import { agoOf, artifactsOf, isPinned, modeWord, POLL_MS, runWord, RUN_POLL_MS, setPinned, stateWords, toItem, toRun, type LiveItem } from "./living";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const NOW = Date.parse("2026-12-17T12:00:00Z");
const items = [
  { key: "status.md", kind: "artifact", mode: "scripted", file: "status.md", format: "markdown", command: "./status.sh", script: "status.sh", on: "plan change", fields: ["artifact: status.md", "render: ./status.sh", "on: plan change"], fails: 0, version: "v1", last: { n: 3, kind: "run", by: "dun", at: "2026-12-17T11:58:00Z", ms: 40, exit: 0, bytes: 9, changed: true } },
  { key: "notes.md", kind: "artifact", mode: "raw", step: "1", file: "notes.md", format: "markdown", fields: ["artifact: notes.md"], fails: 0, version: "n1", changed: "2026-12-17T10:00:00Z" },
  { key: "step-1", kind: "watch", mode: "watch", step: "1", command: "gh run list", every: "5m", onChange: "close it when green", fields: ["watch: gh run list", "every: 5m"], fails: 0, checked: "2026-12-17T11:57:00Z", changed: "2026-12-17T10:00:00Z", last: { n: 2, kind: "run", by: "dun", at: "2026-12-17T11:57:00Z", ms: 5, exit: 0, bytes: 6 } },
  { key: "plan.mmd", kind: "artifact", mode: "derived", file: "plan.mmd", format: "mermaid", on: "plan change", fields: [], fails: 0, version: "m1" },
];

let posts: { url: string; body: any }[] = [];
let gets: string[] = [];
let rawStatus = 200;
// Mutable fixture state for the redraw/poke tests: the file's text and the
// item's running flag, both moved by the test to stand for the host rerunning.
let statusFile = "# All green\n";
let statusRunning = false;
globalThis.fetch = (async (url: string, init?: RequestInit) => {
  if (String(url).endsWith("/api/graphql")) return new Response("404", { status: 404 }); // an older host: the old routes (gql/client.ts)
  const u = String(url);
  if (init?.method === "POST") {
    const body = JSON.parse(String(init.body));
    posts.push({ url: u, body });
    if (u.includes("/plans/living/raw") && rawStatus !== 200) return new Response("the file changed since you opened it", { status: rawStatus });
    return new Response(JSON.stringify(items.find((x) => x.key === body.key)), { status: 200 });
  }
  gets.push(u);
  if (u.includes("/plans/living/file") && u.includes("key=status.md")) return new Response(statusFile, { status: 200 });
  if (u.includes("/plans/living/file") && u.includes("key=notes.md")) return new Response("my notes\n", { status: 200 });
  if (u.includes("/plans/living/runs")) return new Response(JSON.stringify({ runs: [items[0].last, { n: 2, kind: "script", by: "you", at: "2026-12-17T11:00:00Z", ms: 0, bytes: 20 }] }), { status: 200 });
  if (u.includes("/plans/living/run?")) return new Response("# Was green then\n", { status: 200 });
  if (u.includes("/plans/living/script")) return new Response(JSON.stringify({ key: "status.md", field: "render", command: "./status.sh", file: "status.sh", text: "echo '# All green'\n" }), { status: 200 });
  if (u.includes("/plans/living?")) return new Response(JSON.stringify({ items: statusRunning ? items.map((x) => (x.key === "status.md" ? { ...x, running: true } : x)) : items }), { status: 200 });
  return new Response("", { status: 404 });
}) as any;

const planRow = { session: "d1", agent: "dun", sessionId: "d1", name: "ship", cwd: "/w/site", goal: "Ship it", closed: 0, total: 1, asks: 0, spawnedBy: "", steps: [{ id: "1", title: "Wait for CI", status: "blocked", blockedBy: "CI" }] };

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  posts = [];
  gets = [];
  rawStatus = 200;
  statusFile = "# All green\n";
  statusRunning = false;
  items[0].version = "v1";
  localStorage.clear();
  resetPlansForTest();
  store.set({ host: "hz", hosts: [{ name: "hz", self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  setPlansForTest("hz", { plans: [planRow], asks: [] });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const button = (text: string, within: ParentNode = host) => [...within.querySelectorAll("button")].find((b) => b.textContent === text) as HTMLButtonElement | undefined;
const click = (b: HTMLElement | undefined) => act(() => b!.click());
const render = async () => {
  act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
  await flush();
  await flush();
};

describe("the items, read", () => {
  it("reads rows defensively and words their state", () => {
    expect(toItem({ kind: "artifact" })).toBeUndefined();
    const all = items.map(toItem) as LiveItem[];
    expect(all.map((x) => x.mode)).toEqual(["scripted", "raw", "watch", "derived"]);
    expect(stateWords(all[2], NOW)).toBe("checked 3 min ago · changed 2 h ago");
    expect(stateWords(all[0], NOW)).toBe("rendered 2 min ago");
    expect(stateWords({ ...all[0], running: true }, NOW)).toBe("running…");
    expect(stateWords({ ...all[0], paused: true, fails: 3, last: { ...all[0].last!, exit: 1, error: "exited 1" } }, NOW)).toBe("paused · failing 3× · rendered 2 min ago");
    expect(all.map(modeWord)).toEqual(["kept by its script", "edited by hand", "watch", "kept by dun"]);
    expect(runWord(toRun({ n: 1, kind: "edit", by: "owner" })!)).toBe("edited by the owner");
    expect(runWord(toRun({ n: 1, kind: "run", by: "dun", error: "timed out after 1m0s and was killed" })!)).toBe("timed out after 1m0s and was killed");
    expect(agoOf("nope")).toBe("");
    // The plan's list: the step's watch stays on its step; pinned first, dun's diagram last.
    expect(artifactsOf(all, (k) => k === "notes.md").map((x) => x.key)).toEqual(["notes.md", "status.md", "plan.mmd"]);
    setPinned("hz", "d1", "status.md", true);
    expect(isPinned("hz", "d1", "status.md")).toBe(true);
    setPinned("hz", "d1", "status.md", false);
    expect(isPinned("hz", "d1", "status.md")).toBe(false);
  });
});

describe("the plan view", () => {
  it("shows a line each: the plan's artifacts open (the person's), plan.mmd folded; the step's watch under its step", async () => {
    await render();
    const names = [...host.querySelectorAll(".lvItem .lvName")].map((b) => b.textContent);
    expect(names).toEqual(["status.md", "notes.md", "plan.mmd"]);
    const open = (n: string) => button(n)!.getAttribute("aria-expanded");
    expect([open("status.md"), open("notes.md"), open("plan.mmd")]).toEqual(["true", "true", "false"]);
    expect(host.querySelectorAll(".lvOpen")).toHaveLength(2);
    // Shut again, it stays shut: the person's.
    click(button("status.md"));
    expect(open("status.md")).toBe("false");
    expect(host.querySelectorAll(".lvOpen")).toHaveLength(1);
    const w = host.querySelector(".plWatch")!;
    expect(w.previousElementSibling!.className).toContain("plStep");
    expect(w.querySelector(".lvState")!.textContent).toMatch(/^checked .* · changed /);
    click(button("Check now", w));
    expect(posts).toEqual([{ url: "/h/hz/plans/living/poke", body: { session: "d1", key: "step-1" } }]);
  });

  it("opens a scripted artifact: rendered, its script's, Run now on the right; its definition and history", async () => {
    await render();
    await flush();
    const open = host.querySelector(".lvOpen")!;
    expect(open.querySelector(".md h1")!.textContent).toBe("All green");
    expect(open.querySelector(".lvNote")!.textContent).toContain("Its script writes this file");
    const acts = [...open.querySelector(".lvActs")!.querySelectorAll("button")].map((b) => b.textContent);
    expect(acts).toEqual(["Definition", "Edit script", "Pause", "Discuss", "Pin", "Run now"]);
    expect(open.querySelector(".lvActs button:last-child")!.className).toBe("lvQuiet lvMain"); // on the right, in bold words: the page leads, not its controls;
    click(button("Run now", open));
    await flush();
    expect(posts.at(-1)).toEqual({ url: "/h/hz/plans/living/poke", body: { session: "d1", key: "status.md" } });
    click(button("Pause", open));
    await flush();
    expect(posts.at(-1)!.body).toEqual({ session: "d1", key: "status.md", paused: true });
    click(button("Definition", open));
    await flush();
    const def = open.querySelector(".lvDef")!;
    expect(def.querySelector(".lvFields")!.textContent).toBe("artifact: status.md\nrender: ./status.sh\non: plan change");
    expect(def.textContent).toContain("status.sh");
    expect(def.textContent).toContain("echo '# All green'");
    const hist = [...def.querySelectorAll(".lvRuns li")].map((li) => li.textContent);
    expect(hist).toHaveLength(2);
    expect(hist[1]).toContain("script edited by you");
  });

  it("edits a script in place, Save on the right", async () => {
    await render();
    await flush();
    click(button("Edit script"));
    await flush();
    const ta = host.querySelector(".lvEdit textarea") as HTMLTextAreaElement;
    expect(ta.value).toBe("echo '# All green'\n");
    expect([...host.querySelectorAll(".lvEdit .plActs button")].map((b) => b.textContent)).toEqual(["Cancel", "Save"]);
    const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    act(() => {
      set.call(ta, "echo '# Red'\n");
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    });
    click(button("Save"));
    await flush();
    expect(posts.at(-1)).toEqual({ url: "/h/hz/plans/living/script", body: { session: "d1", key: "status.md", text: "echo '# Red'\n" } });
    expect(host.querySelector(".lvEdit")).toBeNull();
  });

  it("edits a raw artifact from its version, and says when it moved on", async () => {
    await render();
    await flush();
    const open = button("notes.md")!.closest(".lvItem")!.querySelector(".lvOpen")!;
    expect([...open.querySelectorAll(".lvActs button")].map((b) => b.textContent)).toEqual(["Definition", "Discuss", "Pin", "Edit"]);
    click(button("Edit", open));
    await flush();
    const ta = host.querySelector(".lvEdit textarea") as HTMLTextAreaElement;
    expect(ta.value).toBe("my notes\n");
    const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    act(() => {
      set.call(ta, "my notes, and yours\n");
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    });
    rawStatus = 409;
    click(button("Save"));
    await flush();
    expect(posts.at(-1)).toEqual({ url: "/h/hz/plans/living/raw", body: { session: "d1", key: "notes.md", text: "my notes, and yours\n", version: "n1" } });
    expect(host.querySelector(".lvEdit .plErr")!.textContent).toContain("It changed while you edited it");
  });

  it("shows a pinned one open", async () => {
    setPinned("hz", "d1", "notes.md", true);
    await render();
    expect(host.querySelector(".lvItem .lvName")!.textContent).toBe("notes.md");
    expect(host.querySelector(".lvItem .lvOpen")).toBeTruthy();
    expect(button("Unpin")).toBeTruthy();
  });

  it("redraws the artifact when the host reruns it and its version moves", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
      await flush();
        await flush();
      const open = host.querySelector(".lvOpen")!;
      expect(open.querySelector(".md h1")!.textContent).toBe("All green");
      // The host reruns the script: a new version and new text land.
      items[0].version = "v2";
      statusFile = "# Now red\n";
      await act(async () => {
        vi.advanceTimersByTime(POLL_MS);
      });
      await flush();
      expect(host.querySelector(".lvOpen")!.querySelector(".md h1")!.textContent).toBe("Now red");
      expect(gets.some((u) => u.includes("key=status.md") && u.includes("v=v2"))).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  it("pokes it: shows it running, then the new output when the run ends", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      act(() => root.render(<PlansWin view={{ host: "hz", session: "d1" }} />));
      await flush();
        await flush();
      const open = host.querySelector(".lvOpen")!;
      expect(open.querySelector(".md h1")!.textContent).toBe("All green");
      // The person pokes it. The stub is primed with the item running, which
      // is what the host's next listing reports after the poke.
      statusRunning = true;
      click(button("Run now", open));
      await flush();
      expect(posts.at(-1)).toEqual({ url: "/h/hz/plans/living/poke", body: { session: "d1", key: "status.md" } });
      const running = host.querySelector(".lvOpen")!;
      expect(button("Running…", running)!.disabled).toBe(true);
      expect(host.querySelector(".lvItem .lvState")!.textContent).toBe("running…");
      // The run ends with a new version and new text: the poll picks it up.
      statusRunning = false;
      items[0].version = "v2";
      statusFile = "# Now red\n";
      await act(async () => {
        vi.advanceTimersByTime(RUN_POLL_MS);
      });
      await flush();
      const done = host.querySelector(".lvOpen")!;
      expect(done.querySelector(".md h1")!.textContent).toBe("Now red");
      // The new output is the host's rerun, fetched at the moved version — not
      // the text that was already on screen.
      expect(gets.some((u) => u.includes("key=status.md") && u.includes("v=v2"))).toBe(true);
      expect(button("Run now", done)!.disabled).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("steps through the kept versions from the definition's history", async () => {
    await render();
    await flush();
    click(button("Definition"));
    await flush();
    const open = host.querySelector(".lvOpen")!;
    const def = open.querySelector(".lvDef")!;
    // Its triggers and its last run, as well as its fields and script.
    expect(def.textContent).toContain("on plan change");
    expect(def.textContent).toMatch(/last run .* · 40 ms · exit 0/);
    const hist = [...def.querySelectorAll<HTMLElement>(".lvRuns li button")];
    expect(hist).toHaveLength(2);
    // Step back to the newest kept render, then to now.
    click(hist[0]);
    await flush();
    const past = open.querySelector(".lvPast")!;
    expect(past.querySelector(".lvNote")!.textContent).toContain("#3");
    expect(past.querySelector(".md h1")!.textContent).toBe("Was green then");
    click(button("Back to now", past));
    await flush();
    expect(open.querySelector(".lvPast")).toBeNull();
    expect(open.querySelector(".md h1")!.textContent).toBe("All green");
  });

  it("discusses it: opens the owner's session as ongoing work, and opens no fork", async () => {
    store.set({
      sessions: { "hz/dun/d1": { id: "d1", key: "hz/dun/d1", host: "hz", workspace: "hz", agent: "dun", cwd: "/w/site", items: [], tools: {}, plan: [], modes: [], config: [], commands: [], working: false, connected: true, queued: [] } as any },
    });
    await render();
    await flush();
    click(button("Discuss"));
    await flush();
    // The owner's own session opens as ongoing work: a window for hz/dun/d1.
    const wins = Object.values(store.get().wins).filter((w) => w.kind === "session");
    expect(wins).toHaveLength(1);
    expect(wins[0]).toMatchObject({ host: "hz", agent: "dun", sessionId: "d1" });
    // No fork: the session is the one already held, and nothing was posted.
    expect(Object.keys(store.get().sessions)).toEqual(["hz/dun/d1"]);
    expect(posts).toEqual([]);
  });
});
