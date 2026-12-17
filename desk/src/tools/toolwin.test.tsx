// @vitest-environment happy-dom
// A tool call in a window of its own (tools/ToolWin.tsx; docs/dun-acp.md
// "Tool calls"): opened from its line, it shows the call's name, title,
// status, whole input and output, its ACP updates folded; a live ask on the
// call is its card, answerable there; a running ask_user with no question
// open says so, with Stop turn. A question for a session the desk does not
// hold is left open, not refused (the stuck ask_user, Carl 2026-12-17).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyUpdate, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { ToolRun } from "./ToolRun";
import { NO_QUESTION, ToolWin } from "./ToolWin";

(globalThis as any).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.fetch = async () => new Response("", { status: 404 });

let host: HTMLDivElement;
let root: Root;
let sent: [string, any][];

function session(f: (s: Session) => Session): Session {
  const s = f(newSession("s1", "fake", "/w/proj", "box"));
  store.set({ host: "box", hosts: [], conns: {}, sessions: { [s.key]: s }, wins: {}, layout: wm.empty, phone: false, popout: null, sidenav: true, toast: undefined, toastAction: undefined });
  return s;
}

const askCall = (s: Session) =>
  applyUpdate(s, { sessionUpdate: "tool_call", toolCallId: "c1", title: "ask_user: Which repos?", name: "ask_user", kind: "other", status: "in_progress", rawInput: { question: "Which repos?", options: ["a", "b"] } });

const win = (s: Session) => ({ id: "tool:" + s.key + ":c1", kind: "tool" as const, host: "box", agent: "fake", sessionId: "s1", cwd: "/w/proj", call: "c1" });

beforeEach(() => {
  sent = [];
  store.setConnForTest("box", "fake", { state: "open", request: async () => ({}) as any, notify: (m: string, p: any) => void sent.push([m, p]) } as any);
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  store.setConnForTest("box", "fake", null);
});

describe("the tool window", () => {
  it("opens from a call's line", () => {
    const s = session((x) =>
      applyUpdate(applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "Run the tests", kind: "execute", status: "in_progress", rawInput: { command: "go test ./..." } }), {
        sessionUpdate: "tool_call_update",
        toolCallId: "c1",
        status: "completed",
      }),
    );
    act(() => root.render(<ToolRun skey={s.key} entries={[{ at: 0, t: store.get().sessions[s.key].tools.c1 }]} cwd="/w/proj" host="box" live={false} />));
    const open = host.querySelector<HTMLButtonElement>('button[aria-label="Open in a window"]')!;
    expect(open).toBeTruthy();
    act(() => open.click());
    const w = store.get().wins["tool:" + s.key + ":c1"];
    expect(w).toEqual({ id: "tool:" + s.key + ":c1", kind: "tool", host: "box", agent: "fake", sessionId: "s1", cwd: "/w/proj", call: "c1" });
    expect(wm.leafOf(store.get().layout, w.id)).toBeTruthy();
  });

  it("shows the call whole: name, title, status, input, output; its ACP updates folded", () => {
    const long = Array.from({ length: 30 }, (_, i) => "line " + i).join("\n");
    const s = session((x) =>
      applyUpdate(applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "Run the tests", name: "bash", kind: "execute", status: "in_progress", rawInput: { command: "go test ./..." } }), {
        sessionUpdate: "tool_call_update",
        toolCallId: "c1",
        status: "completed",
        content: [{ type: "content", content: { type: "text", text: long } }],
      }),
    );
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twTitle")!.textContent).toBe("Run the tests");
    expect(host.querySelector(".twName")!.textContent).toBe("bash");
    expect(host.querySelector(".twMeta .tstat")!.textContent).toBe("done");
    expect(host.querySelector(".twPre")!.textContent).toBe("$ go test ./...");
    expect(host.querySelector(".toolBody")!.textContent).toContain("line 29"); // whole, not folded
    expect(host.querySelector(".tmore")).toBeNull();
    const raw = host.querySelector<HTMLButtonElement>(".twRawBtn")!;
    expect(raw.textContent).toContain("ACP updates (2)");
    expect(raw.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector(".twRaw")).toBeNull();
    act(() => raw.click());
    expect(host.querySelector(".twRaw")!.textContent).toContain('"sessionUpdate": "tool_call_update"');
  });

  it("an ask_user's input is its arguments, pretty", () => {
    const s = session(askCall);
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twPre")!.textContent).toBe(JSON.stringify({ question: "Which repos?", options: ["a", "b"] }, null, 2));
  });

  it("has the live ask's card, answerable there", () => {
    const answers: any[] = [];
    const s = session((x) => ({
      ...askCall(x),
      working: true,
      ask: {
        method: "elicitation/create",
        rid: "7",
        params: { sessionId: "s1", toolCallId: "c1", mode: "form", message: "Which repos?", requestedSchema: { type: "object", properties: { answer: { type: "string", enum: ["a", "b"] } } } },
        answer: (r) => void answers.push(r),
      },
    }));
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.textContent).not.toContain(NO_QUESTION);
    const a = [...host.querySelectorAll<HTMLElement>('[role="option"]')].find((r) => r.textContent?.includes("a"))!;
    expect(a).toBeTruthy();
    act(() => a.click());
    expect(answers).toEqual([{ action: "accept", content: { answer: "a" } }]);
  });

  it("says plainly when a running ask_user has no question open, and offers Stop turn", () => {
    const s = session((x) => ({ ...askCall(x), working: true }));
    act(() => root.render(<ToolWin win={win(s)} />));
    const line = host.querySelector(".twNoAsk")!;
    expect(line.textContent).toContain(NO_QUESTION);
    const stop = [...line.querySelectorAll("button")].find((b) => b.textContent === "Stop turn")!;
    act(() => stop.click());
    expect(sent).toEqual([["session/cancel", { sessionId: "s1" }]]);
  });

  it("says nothing of a question for a call that ended", () => {
    const s = session((x) => applyUpdate(askCall(x), { sessionUpdate: "tool_call_update", toolCallId: "c1", status: "completed" }));
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twNoAsk")).toBeNull();
  });
});

describe("a question for a session the desk does not hold", () => {
  it("is left open, not refused: the gateway keeps it a live ask", async () => {
    session((x) => x);
    let settled = "";
    store
      .handleRequestForTest("box", "fake", "elicitation/create", { sessionId: "other", message: "Which?" }, "3")
      .then(() => (settled = "answered"), () => (settled = "refused"));
    await new Promise((r) => setTimeout(r, 0));
    expect(settled).toBe("");
    const other = await store.handleRequestForTest("box", "fake", "fs/read_text_file", { sessionId: "other" }).then(
      () => "answered",
      () => "refused",
    );
    expect(other).toBe("refused");
  });
});
