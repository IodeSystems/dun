// @vitest-environment happy-dom
// The Asks view's chats (Carl 2026-12-21: "the asks UI should not have
// generic text box, and we should use the standard chat interface for
// starting the discussion"): a new ask is a session's own chat, and an
// item's discussion is its sub-agent's chat, started by Discuss; no box of
// the view's own. What each item's Discuss opens (discussTarget), and the
// first message of the desk's discussion box sent once (the walk saw it
// twice, one "queued").

import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ItemDiscussion } from "../plans/Discussion";
import { applyNotes, newSession } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { discussTarget, FocusPane } from "./AskPane";
import { AskGroups, FreshChat, NewAsk, rightOf } from "./AsksView";
import { lastFolder, newAskIn, routeNow } from "./data";
import type { Context } from "./model";
import { chatRec, planRec, questionRec, asksOfRecs } from "../model/testrecs";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const H = "hz";
const greet: Context = { host: H, path: "/w/greet", title: "greet" };
const site: Context = { host: H, path: "/w/site", title: "site" };
let reqs: [string, any][];
let has: Record<string, number>;
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  reqs = [];
  has = {};
  const main = applyNotes(newSession("d7", "dun", "/w/greet", H), [], 0);
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: { [main.key]: main }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  store.setConnForTest(H, "dun", {
    state: "open",
    init: { agentCapabilities: { _meta: { "dun/discuss": { method: "_dun/discuss" } } } },
    request: async (m: string, p: any) => {
      reqs.push([m, p]);
      if (m === "session/new") return { sessionId: "n1" };
      if (m !== "_dun/discuss") return {};
      if (!has[p.step] && p.start) has[p.step] = 2 + Object.keys(has).length;
      return { agent: has[p.step] ?? 0, started: false };
    },
    notify: () => {},
  } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest(H, "dun", null);
});

const discusses = () => reqs.filter(([m]) => m === "_dun/discuss").map(([, p]) => p);
const settle = () => act(async () => new Promise((r) => setTimeout(r, 0)));

describe("an item's discussion in the Asks view", () => {
  it("starts at once, is its sub-agent's own chat with the session window's composer, and has no box of its own", async () => {
    const s = { host: H, agent: "dun", sessionId: "d7", cwd: "/w/greet" } as any;
    await act(async () => root.render(<ItemDiscussion chat host={H} s={s} parent={`${H}/dun/d7`} of={{ item: "/w/site/notes.md", made: "wrote", underStep: "2" }} prefill="About notes.md: " />));
    await settle();
    await settle();
    expect(discusses().map((p) => [p.step, p.start])).toEqual([
      ["item:/w/site/notes.md", false], // looked up
      ["item:/w/site/notes.md", true], // Discuss was pressed to open it: started
    ]);
    expect(host.querySelector(".plQAsk")).toBeNull(); // no box of its own
    const composer = host.querySelector<HTMLTextAreaElement>(`#p-${H}\\/dun\\/d7\\.2`);
    expect(composer).toBeTruthy(); // the sub-agent's session window, its composer
    expect(composer!.value).toBe("About notes.md: "); // the item quoted, in its composer
  });

  it("the desk's discussion box sends its first message once", async () => {
    const s = { host: H, agent: "dun", sessionId: "d7", cwd: "/w/greet" } as any;
    await act(async () => root.render(<ItemDiscussion host={H} s={s} parent={`${H}/dun/d7`} of={{ step: "2", ask: "pa1" }} />));
    await settle();
    const box = host.querySelector<HTMLTextAreaElement>(".plQAsk")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, "Why now?");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => box.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    await settle();
    const sub = store.get().sessions[`${H}/dun/d7.2`];
    const sent = [...sub.queued.map((q: any) => q.text), ...sub.items.filter((i: any) => i.kind === "user").map((i: any) => i.text)];
    expect(sent.filter((t) => t === "Why now?")).toHaveLength(1);
  });
});

describe("a new ask", () => {
  it("is New ask, a new session in the context's folder whose chat is the session window's", async () => {
    await act(async () => root.render(<NewAsk c={greet} />));
    await act(async () => host.querySelector<HTMLButtonElement>("button")!.click());
    await settle();
    const created = reqs.find(([m]) => m === "session/new");
    expect(created?.[1].cwd).toBe("/w/greet");
    const key = routeNow().fresh!;
    expect(key).toBe(`${H}/dun/n1`);
    await act(async () => root.render(<FreshChat skey={key} c={greet} />));
    expect(host.querySelector(`#p-${H}\\/dun\\/n1`)).toBeTruthy(); // the standard composer
    expect(host.textContent).toContain("New ask");
  });
});

describe("what Discuss opens", () => {
  const p = planRec(
    "r1",
    greet.path,
    [
      { id: "1", title: "Check the readme", status: "doing", owner: "child 2", files: ["README.md"] },
      { id: "2", title: "Write the site notes", status: "todo", needs: ["1"], files: ["/w/site/notes.md"] },
      { id: "3", title: "Wait for the site", status: "todo", needs: ["2"], xneeds: [{ plan: "r2", step: "1", title: "Publish the site", state: "waiting" }] },
    ],
    { tracked: [{ step: "2", title: "Site notes", status: "doing", worker: "o1" }] },
  );
  const ship = asksOfRecs(
    [greet, site],
    [
      chatRec("r1", greet.path, { title: "Ship", plan: "plan:r1", ask: { state: "working", tree: ["r1", "r1.2", "o1"] } }),
      chatRec("r1.2", greet.path, { parent: { id: "r1" } }),
      chatRec("o1", site.path, { parent: { id: "r1" }, spawned: true }),
      p,
    ],
  ).find((a) => a.title === "Ship")!;
  const item = (step: number, kind: string) => ship.steps[step].items.find((i) => i.kind === kind)!;

  it("a file: its own discussion, on the session that wrote it", () => {
    const t = discussTarget(ship, "item:" + item(1, "file").key)!;
    expect(t.of).toEqual({ item: "/w/site/notes.md", made: "wrote", underStep: "2" });
    expect(t.node?.id).toBe("o1");
    expect(t.about).toBe("notes.md");
  });

  it("a linked plan: its step's discussion, the item quoted in the composer", () => {
    const t = discussTarget(ship, "item:" + item(2, "linked").key)!;
    expect(t.of).toEqual({ step: "3", ask: "" });
    expect(t.prefill).toBe('About "Publish the site · step 1": ');
  });

  it("a sub-agent: none, its own chat is the item; a step with items: the step's", () => {
    expect(discussTarget(ship, "item:" + item(0, "agent").key)).toBeUndefined();
    expect(discussTarget(ship, "step:1")!.of).toEqual({ step: "1", ask: "" });
    expect(discussTarget(ship, "step:2")!.of).toEqual({ step: "2", ask: "" }); // its owner and its report are items
  });
});

describe("an ask's row, on its right", () => {
  it("says the act it opens on when it needs the person, how long when it works, done when done", () => {
    const now = Date.parse("2026-12-21T10:06:00Z");
    const at = Date.parse("2026-12-21T10:00:00Z");
    expect(rightOf({ state: "needs", need: "approve" } as any, now)).toBe("Approve ›");
    expect(rightOf({ state: "needs", need: "review 3 items" } as any, now)).toBe("Review 3 items ›");
    expect(rightOf({ state: "working", updated: at } as any, now)).toBe("6m");
    expect(rightOf({ state: "planning", updated: at } as any, now)).toBe("6m");
    expect(rightOf({ state: "done" } as any, now)).toBe("done");
  });
});

// Round 2 of desk-asks-view (George, the phone): five taps to ask, the
// folder picked again each time; and rows cut off what is needed to decide.
describe("the phone", () => {
  it("starts New ask in the folder last asked in, per host; the first folder before any", async () => {
    localStorage.clear();
    expect(newAskIn([greet, site], H)?.path).toBe(greet.path);
    await act(async () => root.render(<NewAsk c={site} />));
    await act(async () => host.querySelector<HTMLButtonElement>("button")!.click());
    await settle();
    expect(lastFolder(H)).toBe(site.path);
    if (routeNow().fresh) expect(routeNow().context).toBe(site.host + "\n" + site.path); // started from another context's line: that context is shown
    expect(newAskIn([greet, site], H)?.path).toBe(site.path); // remembered
    expect(newAskIn([greet, site], "other")?.path).toBe(greet.path); // another host's: its own (none here: the first)
    expect(newAskIn([greet], H)?.path).toBe(greet.path); // a folder no longer a context: the first
    localStorage.clear();
  });

  it("holds the rows while the pointer is on the list, a row saying what changed where it is, and sorts once it leaves", async () => {
    const a = { key: "a", state: "working", title: "Fix the build", signal: "running", context: greet } as any;
    const b = { key: "b", state: "working", title: "Write the note", signal: "running", context: greet } as any;
    const rows = () => [...host.querySelectorAll(".asksRow")].map((r) => r.textContent ?? "");
    await act(async () => root.render(<AskGroups asks={[a, b]} />));
    const list = host.querySelector(".asksList")!;
    await act(async () => void list.dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" })));
    const b2 = { ...b, state: "needs", title: "Write the release note", need: "approve" };
    await act(async () => root.render(<AskGroups asks={[a, b2]} />));
    expect(rows()[0]).toContain("Fix the build"); // held: b stays below a
    expect(rows()[1]).toContain("Write the release note"); // with its new title
    await act(async () => void list.dispatchEvent(new PointerEvent("pointerout", { bubbles: true, pointerType: "mouse" })));
    expect(rows()[0]).toContain("Write the release note"); // left: it sorts into Needs you
  });

  it("lets a row's title and signal wrap to two lines, not cut off", async () => {
    const a = { key: "k", state: "needs", title: "Write the release note for Friday's release of greet", signal: "Step 1 of 1 · Proposal: the release note for Friday, saved as release-note.md", need: "approve", context: greet } as any;
    await act(async () => root.render(<AskGroups asks={[a]} tagged />));
    expect(host.querySelector(".asksRow")!.classList.contains("wrap")).toBe(true);
    await act(async () => root.render(<AskGroups asks={[a]} />));
    expect(host.querySelector(".asksRow")!.classList.contains("wrap")).toBe(false); // the laptop's: one line each
    const css = readFileSync("src/asks/asks.css", "utf8"); // vitest runs in desk/
    expect(css).toMatch(/\.asksRow\.wrap \.asksRowTitle, \.asksRow\.wrap \.asksRowSignal \{[^}]*white-space: normal[^}]*-webkit-line-clamp: 2/);
  });

  it("a finished ask's focus, the plan column not beside it (the phone's), leads with its steps and what each made, each openable; nothing needs you is a quiet line", async () => {
    const fin = planRec("d7", greet.path, [{ id: "1", title: "Draft the post", status: "done", files: ["post.md"] }, { id: "2", title: "Proposal: post for #team", status: "dropped" }], { goal: "Post", closed: 2 }, true);
    const w = questionRec({ id: "pa1", session: "d7", step: "2", kind: "approve", question: "Post it?", status: "withdrawn",
      artifacts: [{ text: "Friday.", name: "post" }], edits: [{ id: "pa1", session: "d7", step: "2", kind: "withdrawn", version: 1, by: "discussion", at: "2026-12-22T10:00:00Z", reason: "drop this" }] });
    const d7 = chatRec("d7", greet.path, { title: "Post for the team", last: "Dropped it.", plan: "plan:d7", ask: { state: "done", signal: "Dropped it.", tree: ["d7"] } });
    const [a] = asksOfRecs([greet], [d7, fin, w]);
    expect(a.state).toBe("done");
    await act(async () => root.render(<FocusPane a={a} focus="" />));
    const text = host.textContent ?? "";
    expect(text).toContain("Draft the post · done");
    expect(text).toContain("Proposal: post for #team · withdrawn");
    expect(text).toContain("post.md · wrote");
    expect(text).toContain("Withdrawn by its discussion: drop this");
    expect(text).toContain("Nothing needs you here.");
    expect(text).not.toContain("Pick a step");
    const step = [...host.querySelectorAll("button")].find((b) => b.textContent?.startsWith("✓Draft the post"))!;
    await act(async () => step.click());
    expect(routeNow().open).toBe("step:1");
    const file = [...host.querySelectorAll("button")].find((b) => b.textContent === "post.md · wrote")!;
    await act(async () => file.click());
    expect(routeNow().open).toBe("item:file:/w/greet/post.md");
  });

  it("with the plan column beside it (the laptop's), a finished ask's focus is its result: its last words and its files, each openable, the steps not again", async () => {
    const fin = planRec("d7", greet.path, [{ id: "1", title: "Draft the post", status: "done", files: ["post.md"] }, { id: "2", title: "Proposal: post for #team", status: "dropped" }], { goal: "Post", closed: 2 }, true);
    const d7 = chatRec("d7", greet.path, { title: "Post for the team", last: "Dropped it.", plan: "plan:d7", ask: { state: "done", signal: "Dropped it.", tree: ["d7"] } });
    const [a] = asksOfRecs([greet], [d7, fin]);
    await act(async () => root.render(<FocusPane a={a} focus="" beside />));
    const text = host.textContent ?? "";
    expect(text).toContain("Dropped it.");
    expect(text).toContain("post.md · wrote");
    expect(text).toContain("Nothing needs you here.");
    expect(text).not.toContain("Draft the post");
    expect(text).not.toContain("Proposal: post for #team");
    expect(text).not.toContain("$DUN_PLAN");
    const file = [...host.querySelectorAll("button")].find((b) => b.textContent === "post.md · wrote")!;
    await act(async () => file.click());
    expect(routeNow().open).toBe("item:file:/w/greet/post.md");
  });
});
