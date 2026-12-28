// @vitest-environment happy-dom
// Instant open (docs/product.md tenet 9, flow F16): a new chat's id is made
// on this device, so its screen shows before its session/new answers, with
// its state in place; what is typed meanwhile waits in its queue, kept on
// this device until the host has it, and goes once; a start that fails
// says so in place, with Retry.

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AcpError } from "./acp";
import { readKept, writeKept } from "./keptqueue";
import { isDeviceSessionId, newSessionId } from "./sessionid";
import { SessionTile } from "./tiles/SessionTile";
import * as projects from "./projects/api";
import * as store from "./store";
import * as wm from "./wm";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;

const H = "hz";

/** A request the test answers when it likes. */
interface Held {
  method: string;
  params: any;
  resolve: (v: any) => void;
  reject: (e: Error) => void;
}
let held: Held[];
let answer: (method: string, params: any) => any; // undefined: held for the test
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  held = [];
  answer = () => undefined;
  store.set({ host: H, hosts: [{ name: H, self: true, reachable: true, agents: [{ name: "dun", running: true }] } as any], conns: {}, sessions: {}, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, switcher: false });
  store.setConnForTest(H, "dun", {
    state: "open",
    init: {},
    request: (method: string, params: any) => {
      const v = answer(method, params);
      if (v !== undefined) return Promise.resolve(v);
      return new Promise((resolve, reject) => held.push({ method, params, resolve, reject }));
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

const settle = () => act(async () => new Promise((r) => setTimeout(r, 0)));
const of = (m: string) => held.filter((h) => h.method === m);
const prompts = () => of("session/prompt").map((h) => h.params.prompt.map((b: any) => b.text).join(""));

describe("a device-made session id", () => {
  it("has the engine's time first and a random part that is never all digits", () => {
    const id = newSessionId(new Date(2026, 11, 23, 10, 15, 2));
    expect(id.startsWith("20261223-101502-")).toBe(true);
    expect(isDeviceSessionId(id)).toBe(true);
    expect(isDeviceSessionId("20261223-101502-2")).toBe(false);
    expect(isDeviceSessionId("20261223-101502-12345678")).toBe(false);
    expect(new Set(Array.from({ length: 50 }, () => newSessionId())).size).toBe(50);
  });
});

describe("a new session opens at once", () => {
  it("shows its chat, starting, with the composer, before session/new answers", async () => {
    const sid = (await store.startSession(H, "dun", "/w/recipes", "new"))!;
    const key = `${H}/dun/${sid}`;
    // The start is on its way and has not answered.
    const start = of("session/new");
    expect(start).toHaveLength(1);
    expect(start[0].params._meta.dun.id).toBe(sid);
    expect(isDeviceSessionId(sid)).toBe(true);
    await act(async () => root.render(<SessionTile skey={key} />));
    expect(host.textContent).toContain("What you send now waits and goes once it is ready.");
    expect(host.querySelector<HTMLTextAreaElement>(`textarea[data-chat="${CSS.escape(key)}"]`)?.disabled).toBe(false);
    // It answers: started, under the device's id.
    await act(async () => start[0].resolve({ sessionId: sid }));
    await settle();
    expect(host.textContent).not.toContain("What you send now waits");
    expect(store.get().sessions[key].connected).toBe(true);
    const win = Object.values(store.get().wins).find((w) => w.kind === "session") as any;
    expect(win.sessionId).toBe(sid);
    expect(win.start).toBeUndefined(); // answered: a reload loads it
  });
});

describe("the composer's queue while the session starts", () => {
  it("holds what is typed, keeps it on the device, and sends it once when the session is ready", async () => {
    const sid = (await store.startSession(H, "dun", "/w/recipes", "new"))!;
    const key = `${H}/dun/${sid}`;
    store.send(key, "what is in the pancakes recipe?");
    expect(store.get().sessions[key].queued.map((q) => q.text)).toEqual(["what is in the pancakes recipe?"]);
    expect(readKept(key).queued.map((q) => q.text)).toEqual(["what is in the pancakes recipe?"]); // survives a reload
    await act(async () => root.render(<SessionTile skey={key} />));
    expect(host.textContent).toContain("waits for the agent");
    expect(prompts()).toEqual([]); // nothing sent before the session is ready
    await act(async () => of("session/new")[0].resolve({ sessionId: sid }));
    await settle();
    expect(prompts()).toEqual(["what is in the pancakes recipe?"]);
    expect(store.get().sessions[key].queued).toEqual([]);
    // Sent, not answered: still kept, as sent, until its turn answers.
    expect(readKept(key)).toMatchObject({ queued: [], sent: [{ text: "what is in the pancakes recipe?" }] });
    await act(async () => of("session/prompt")[0].resolve({ stopReason: "end_turn" }));
    await settle();
    expect(readKept(key)).toEqual({ queued: [], sent: [] });
    expect(prompts()).toHaveLength(1); // once
  });

  it("can be taken back into the composer before it is sent", async () => {
    const sid = (await store.startSession(H, "dun", "/w/recipes", "new"))!;
    const key = `${H}/dun/${sid}`;
    store.send(key, "how many eggs?");
    await act(async () => root.render(<SessionTile skey={key} />));
    const edit = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "edit")!;
    await act(async () => edit.click());
    expect(store.get().sessions[key].queued).toEqual([]);
    expect(readKept(key).queued).toEqual([]);
    expect(host.querySelector<HTMLTextAreaElement>(`textarea[data-chat="${CSS.escape(key)}"]`)!.value).toBe("how many eggs?");
  });

  it("after a reload, sends what was held, and not what the log shows delivered", async () => {
    const sid = newSessionId();
    const key = `${H}/dun/${sid}`;
    // An earlier page: one message held, one sent whose turn had not answered.
    writeKept(key, { queued: [{ id: "q-held", text: "held one", atts: [], state: "queued" }], sent: [{ id: "q-sent", text: "sent one", atts: [] }] });
    // The log the host replays has the sent one.
    const conn: any = { state: "open", init: {}, notify: () => {} };
    conn.request = (method: string, params: any) => {
      if (method === "session/load") {
        store.handleNotifyForTest(H, "dun", "session/update", { sessionId: sid, update: { sessionUpdate: "user_message_chunk", content: { type: "text", text: "sent one" } } });
        return Promise.resolve({});
      }
      return new Promise((resolve, reject) => held.push({ method, params, resolve, reject }));
    };
    store.setConnForTest(H, "dun", conn);
    store.attachSession(H, "dun", sid, "/w/recipes");
    await settle();
    await settle();
    expect(prompts()).toEqual(["held one"]);
  });
});

describe("a start that fails", () => {
  it("says so in place, with Retry, which starts it again under the same id", async () => {
    const sid = (await store.startSession(H, "dun", "/w/recipes", "new"))!;
    const key = `${H}/dun/${sid}`;
    store.send(key, "kept through the failure");
    await act(async () => of("session/new")[0].reject(new Error("dund did not answer")));
    await settle();
    await act(async () => root.render(<SessionTile skey={key} />));
    expect(host.textContent).toContain("The agent did not start: dund did not answer");
    const retry = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "Retry")!;
    await act(async () => retry.click());
    const again = of("session/new");
    expect(again).toHaveLength(2);
    expect(again[1].params._meta.dun.id).toBe(sid);
    expect(host.textContent).not.toContain("did not start");
    await act(async () => again[1].resolve({ sessionId: sid }));
    await settle();
    expect(store.get().sessions[key].connected).toBe(true);
    expect(prompts()).toEqual(["kept through the failure"]);
  });

  it("a reload as it started starts it again; a host that has it by then loads it", async () => {
    const sid = newSessionId();
    const key = `${H}/dun/${sid}`;
    const w = { id: "w1", kind: "session", host: H, workspace: H, agent: "dun", sessionId: sid, cwd: "/w/recipes", start: {} } as any;
    store.reattachForTest(w);
    expect(store.get().sessions[key].starting).toBeTruthy();
    await settle();
    const start = of("session/new");
    expect(start[0].params._meta.dun.id).toBe(sid);
    await act(async () => start[0].reject(new AcpError({ code: -32053, message: "session id is taken" })));
    await settle();
    expect(of("session/load").map((h) => h.params.sessionId)).toEqual([sid]);
    expect(store.get().sessions[key].starting).toBeUndefined();
  });
});

describe("adding a context", () => {
  it("lists the folder at once, before the host answers; a refusal takes it out again", async () => {
    // The host's path serves /api/: the mark is the mutation markProject.
    const pending: ((r: unknown) => void)[] = [];
    const was = globalThis.fetch;
    globalThis.fetch = ((url: string, init?: RequestInit) => {
      if (String(url).endsWith("/api/graphql")) {
        const batch = Array.isArray(JSON.parse(String(init?.body)));
        return new Promise<Response>((r) => pending.push((v) => r(new Response(JSON.stringify(batch ? [v] : v)))));
      }
      return Promise.resolve(new Response(JSON.stringify({ home: "/w", projects: [], stored: true }), { headers: { "Content-Type": "application/json" } }));
    }) as any;
    try {
      await projects.refreshProjects(H, true);
      const marked = projects.markProject(H, "/w/recipes");
      expect(projects.projectsOf(H)?.projects.map((n) => n.title)).toEqual(["recipes"]); // shown now
      await vi.waitFor(() => expect(pending).toHaveLength(1));
      pending[0]({ errors: [{ message: "no such folder", extensions: { status: 400 } }] });
      await expect(marked).rejects.toThrow("no such folder");
      expect(projects.projectsOf(H)?.projects).toEqual([]);
      const again = projects.markProject(H, "/w/recipes");
      await vi.waitFor(() => expect(pending).toHaveLength(2));
      pending[1]({ data: { dun: { v1: { markProject: { home: "/w", projects: [{ path: "/w/recipes", name: "recipes", title: "recipes", status: "active", created: "" }], stored: true } } } } });
      await again;
      expect(projects.projectsOf(H)?.projects.map((n) => n.path)).toEqual(["/w/recipes"]);
    } finally {
      globalThis.fetch = was;
    }
  });
});
