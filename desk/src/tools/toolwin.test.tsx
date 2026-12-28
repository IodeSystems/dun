// @vitest-environment happy-dom
// A tool call in a window of its own (tools/ToolWin.tsx; docs/dun-acp.md
// "Tool calls"): opened from its line, it shows the call's name, title,
// status, whole input and output, its ACP updates folded; a live ask on the
// call is its card, answerable there; a running ask_user with no question
// open says which state it is in and offers the move (Ask again, End call,
// Stop turn); the header links back to the session that made it. A question for a session the desk does not
// hold is left open, not refused (the stuck ask_user, Carl 2026-12-17).

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { applyUpdate, newSession, type Session } from "../session";
import * as store from "../store";
import * as wm from "../wm";
import { ToolRun } from "./ToolRun";
import { AGENT_GONE, asksPerson, NO_QUESTION, NOT_ON_DESK, OWN_UI, ToolWin } from "./ToolWin";
import { commandLines, commandShown, exitTrailer, shellWords } from "./argfmt";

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
    // A row each: what it is and what it set; a row opens its JSON.
    const rows = [...host.querySelectorAll<HTMLButtonElement>(".twAcpRow")];
    expect(rows.map((r) => r.querySelector(".twAcpWhat")!.textContent)).toEqual(["started", "update"]);
    expect(rows[0].textContent).toContain('in_progress · title "Run the tests" · execute · input');
    expect(host.querySelector(".twRaw")).toBeNull();
    act(() => rows[1].click());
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

  it("says an agent that is not dun asks in its own interface, and offers Stop turn", () => {
    const s = session((x) => ({ ...askCall(x), working: true }));
    act(() => root.render(<ToolWin win={win(s)} />));
    const line = host.querySelector(".twNoAsk")!;
    expect(line.textContent).toContain(OWN_UI);
    const stop = [...line.querySelectorAll("button")].find((b) => b.textContent === "Stop turn")!;
    act(() => stop.click());
    expect(sent).toEqual([["session/cancel", { sessionId: "s1", _meta: { "dun/stopTurn": true } }]]);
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

describe("a proposal asked of the session's clients", () => {
  it("is the proposal card's, not a chat line: the desk leaves the request open", async () => {
    const s = session((x) => x);
    let settled = "";
    store
      .handleRequestForTest("box", "fake", "session/request_permission", { sessionId: "s1", toolCall: { title: "Approve reply for Dana" }, _meta: { "dunacp/proposal": { id: "pag1" } } }, "7")
      .then(() => (settled = "answered"), () => (settled = "refused"));
    await new Promise((r) => setTimeout(r, 0));
    expect(settled).toBe("");
    expect(store.get().sessions[s.key].ask).toBeUndefined();
  });
});

// Carl's stuck call (2026-12-17), as the model wrote it.
const CARL = `dunctl ask "Which repos should get a Makefile and bin/doctor so an Ubuntu Docker image with Go installed can bring them up?" --option "samapi, tileapi and chromeapi" --detail "pros: all three get make doctor / make dev; cons: three repos to write and verify; risk: none." --option "samapi only" --detail "pros: smallest change; cons: tileapi and chromeapi stay without a Makefile." --recommend "samapi, tileapi and chromeapi"`;

describe("a command, one argument a line", () => {
  it("splits as the shell would, each word as written", () => {
    expect(commandLines(CARL)).toEqual([
      "dunctl ask",
      '"Which repos should get a Makefile and bin/doctor so an Ubuntu Docker image with Go installed can bring them up?"',
      '--option "samapi, tileapi and chromeapi"',
      '--detail "pros: all three get make doctor / make dev; cons: three repos to write and verify; risk: none."',
      '--option "samapi only"',
      '--detail "pros: smallest change; cons: tileapi and chromeapi stay without a Makefile."',
      '--recommend "samapi, tileapi and chromeapi"',
    ]);
    expect(shellWords(`echo 'a b' c\\ d --x=1`)).toEqual(["echo", "'a b'", "c\\ d", "--x=1"]);
    expect(commandLines("go test ./... -run TestX -count 1")).toEqual(["go test ./...", "-run TestX", "-count 1"]);
  });
  it("leaves a command that is more than one program as written", () => {
    for (const c of ["make && make test", "ls | wc -l", 'echo "$(date)"', "cat <<EOF\nx\nEOF", "echo 'open"]) {
      expect(commandLines(c)).toBeNull();
      expect(commandShown(c)).toBe(c);
    }
  });
  it("reads the exit line off dun's output", () => {
    expect(exitTrailer("boom\n[exit: status 2]")).toEqual({ text: "boom", exit: "2" });
    expect(exitTrailer("fine\n")).toBeNull();
  });
});

describe("the window's input and output", () => {
  it("shows a command one argument a line, with its cwd and timeout, and Copy for each", () => {
    const s = session((x) =>
      applyUpdate(applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "bash: dunctl ask", name: "exec", kind: "execute", status: "in_progress", rawInput: { command: CARL, cwd: "/w/proj/sub", timeout: 120 } }), {
        sessionUpdate: "tool_call_update",
        toolCallId: "c1",
        status: "failed",
        content: [{ type: "content", content: { type: "text", text: "dunctl ask: no answer\n[exit: status 1]" } }],
      }),
    );
    act(() => root.render(<ToolWin win={win(s)} />));
    const pre = host.querySelector(".twPre")!.textContent!;
    expect(pre.split(" \\\n    ")).toEqual(["$ dunctl ask", ...commandLines(CARL)!.slice(1)]);
    expect(host.textContent).toContain("cwd /w/proj/sub");
    expect(host.textContent).toContain("timeout 120");
    expect(host.querySelector(".toolBody")!.textContent).toBe("dunctl ask: no answer");
    expect(host.querySelector(".twExit")!.textContent).toBe("exit 1");
    expect([...host.querySelectorAll(".twCopy")].map((b) => b.getAttribute("title"))).toEqual(["Copy the input", "Copy the output"]);
  });

  it("shows another tool's arguments as pretty JSON, long strings whole", () => {
    const long = "x".repeat(500);
    const s = session((x) => applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "write", name: "file_write", kind: "edit", status: "in_progress", rawInput: { path: "a.txt", content: long } }));
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twPre")!.textContent).toBe(JSON.stringify({ path: "a.txt", content: long }, null, 2));
  });

  it("keeps stdout and stderr apart when the agent does", () => {
    const s = session((x) =>
      applyUpdate(applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "make", kind: "execute", status: "in_progress", rawInput: { command: "make" } }), {
        sessionUpdate: "tool_call_update",
        toolCallId: "c1",
        status: "completed",
        rawOutput: { stdout: "built\n", stderr: "warning: x\n", exitCode: 0 },
      }),
    );
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twOut:not(.twErr)")!.textContent).toBe("built");
    expect(host.querySelector(".twErr")!.textContent).toBe("warning: x");
    expect(host.querySelector(".twExit")!.textContent).toBe("exit 0");
  });
});

describe("End call", () => {
  const running = (x: Session) => ({
    ...applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "bash: sleep", name: "exec", kind: "execute", status: "in_progress", rawInput: { command: "sleep 600" } }),
    working: true,
  });
  const offer = (reqs: [string, any][]) =>
    store.setConnForTest("box", "fake", {
      state: "open",
      init: { agentCapabilities: { _meta: { "dun/toolEnd": { method: "_dun/tool/end" } } } },
      request: async (m: string, p: any) => (reqs.push([m, p]), { ended: true }),
      notify: () => {},
    } as any);
  const endBtn = () => [...host.querySelectorAll("button")].find((b) => b.textContent === "End call");

  it("ends a running call alone, with the reason given", async () => {
    const reqs: [string, any][] = [];
    offer(reqs);
    const s = session(running);
    act(() => root.render(<ToolWin win={win(s)} />));
    const input = host.querySelector<HTMLInputElement>(".twReason")!;
    const btn = endBtn()!;
    expect(btn).toBeTruthy();
    // Primary on the right: the reason, then the button.
    expect(input.compareDocumentPosition(btn) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    act(() => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      set.call(input, "it hangs");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => btn.click());
    expect(reqs).toEqual([["_dun/tool/end", { sessionId: "s1", toolCallId: "c1", reason: "it hangs" }]]);
  });

  it("sends an empty reason when none is given", async () => {
    const reqs: [string, any][] = [];
    offer(reqs);
    const s = session(running);
    act(() => root.render(<ToolWin win={win(s)} />));
    await act(async () => endBtn()!.click());
    expect(reqs).toEqual([["_dun/tool/end", { sessionId: "s1", toolCallId: "c1", reason: "" }]]);
  });

  it("is not offered when the agent does not offer it", () => {
    const s = session(running);
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(endBtn()).toBeUndefined();
    expect(host.querySelector(".twReason")).toBeNull();
  });

  it("is not offered for a call that ended", () => {
    offer([]);
    const s = session((x) => applyUpdate(running(x), { sessionUpdate: "tool_call_update", toolCallId: "c1", status: "failed", content: [{ type: "content", content: { type: "text", text: "The user ended this call: it hangs" } }] }));
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(endBtn()).toBeUndefined();
    expect(host.querySelector(".toolBody")!.textContent).toBe("The user ended this call: it hangs");
  });
});

describe("a lone dunctl ask, named exec after a reload", () => {
  it("is a question to the person", () => {
    expect(asksPerson({ name: "exec", kind: "execute", rawInput: { command: CARL } })).toBe(true);
    expect(asksPerson({ name: "exec", kind: "execute", rawInput: { command: "  /usr/local/bin/dunctl ask q --option a" } })).toBe(true);
    expect(asksPerson({ name: "exec", kind: "execute", rawInput: { command: "dunctl plan show" } })).toBe(false);
    expect(asksPerson({ name: "exec", kind: "execute", rawInput: { command: "echo dunctl ask" } })).toBe(false);
  });
  it("from an agent without dun's call controls, says it asks in its own interface", () => {
    store.setConnForTest("box", "fake", { state: "open", init: { agentCapabilities: { _meta: { "dun/stopTurn": true, "dun/toolEnd": null } } }, request: async () => ({}), notify: () => {} } as any);
    const s = session((x) => ({ ...applyUpdate(x, { sessionUpdate: "tool_call", toolCallId: "c1", title: "bash: dunctl ask", name: "exec", kind: "execute", status: "in_progress", rawInput: { command: CARL } }), working: true }));
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twNoAsk")!.textContent).toContain(OWN_UI);
    expect([...host.querySelectorAll(".twNoAsk button")].some((b) => b.textContent === "Stop turn")).toBe(true);
  });
});

describe("a running ask with no question on the desk (Carl 2026-12-18)", () => {
  const dun = (reqs: [string, any][], refuse = "") =>
    store.setConnForTest("box", "fake", {
      state: "open",
      init: { agentCapabilities: { _meta: { "dun/toolEnd": { method: "_dun/tool/end" }, "dun/askAgain": { method: "_dun/ask/again" } } } },
      request: async (m: string, p: any) => {
        reqs.push([m, p]);
        if (refuse) throw new Error(refuse);
        return { asked: true };
      },
      notify: () => {},
    } as any);
  const btn = (name: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === name);

  it("offers Ask again, primary on the right, and asks it through the agent", async () => {
    const reqs: [string, any][] = [];
    dun(reqs);
    const s = session((x) => ({ ...askCall(x), working: true }));
    act(() => root.render(<ToolWin win={win(s)} />));
    const line = host.querySelector(".twNoAsk")!;
    expect(line.textContent).toContain(NOT_ON_DESK);
    const again = btn("Ask again")!;
    expect(again.classList.contains("primary")).toBe(true);
    expect(line.querySelector("span")!.compareDocumentPosition(again) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(btn("Stop turn")).toBeUndefined(); // End call is the other move
    expect(btn("End call")).toBeTruthy();
    await act(async () => again.click());
    expect(reqs).toEqual([["_dun/ask/again", { sessionId: "s1", toolCallId: "c1" }]]);
  });

  it("says why when dun is not asking it, and leaves End call", async () => {
    dun([], "dun is not asking this call's question now: End call ends it");
    const s = session((x) => ({ ...askCall(x), working: true }));
    act(() => root.render(<ToolWin win={win(s)} />));
    await act(async () => btn("Ask again")!.click());
    expect(host.querySelector(".twNoAsk")!.textContent).toBe("dun is not asking this call's question now: End call ends it");
    expect(btn("Ask again")).toBeUndefined();
    expect(btn("End call")).toBeTruthy();
    expect(NO_QUESTION).toMatch(/^dun is not asking/);
  });

  it("says the agent's process stopped when it did", () => {
    dun([]);
    const s = session((x) => ({ ...askCall(x), connected: false }));
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twNoAsk")!.textContent).toBe(AGENT_GONE);
    expect(btn("Ask again")).toBeUndefined();
  });

  it("a call the bridge ended with its turn says so in its status, and asks nothing", () => {
    dun([]);
    const s = session((x) =>
      applyUpdate(askCall(x), {
        sessionUpdate: "tool_call_update",
        toolCallId: "c1",
        status: "failed",
        content: [{ type: "content", content: { type: "text", text: "Not running: its turn ended before the call returned." } }],
        _meta: { dun: { ended: "turn" } },
      }),
    );
    act(() => root.render(<ToolWin win={win(s)} />));
    expect(host.querySelector(".twMeta .tstat")!.textContent).toBe("✕ turn ended");
    expect(host.querySelector(".twNoAsk")).toBeNull();
    expect(btn("End call")).toBeUndefined();
  });
});

describe("the way back to who made it", () => {
  it("opens the session's window from the header, quiet", () => {
    const s = session((x) => ({ ...askCall(x), title: "merge train" }));
    act(() => root.render(<ToolWin win={win(s)} />));
    const link = host.querySelector<HTMLButtonElement>(".twHead .twMaker")!;
    expect(link.textContent).toBe("merge train");
    act(() => link.click());
    const w = Object.values(store.get().wins).find((x: any) => x.kind === "session") as any;
    expect(w && w.sessionId).toBe("s1");
    expect(wm.leafOf(store.get().layout, w.id)).toBeTruthy();
  });

  it("a sub-agent's job opens the sub-agent's own session, the window openAgent opens", () => {
    const s = session((x) => ({ ...x, jobs: [{ id: 4, cmd: "make", state: "running", started: new Date().toISOString(), owner: "child 2" }] }));
    act(() => root.render(<ToolWin win={{ ...win(s), call: "job:child 2:4", job: { id: 4, owner: "child 2" } }} />));
    const link = host.querySelector<HTMLButtonElement>(".twHead .twMaker")!;
    expect(link.textContent).toBe("sub-agent 2");
    act(() => link.click());
    const subs = () => Object.values(store.get().wins).filter((x: any) => x.kind === "session" && x.sessionId === s.id + ".2");
    expect(subs()).toEqual([expect.objectContaining({ agent: s.agent, host: s.host })]);
    act(() => void store.openAgent(s.host, s.id + ".2"));
    expect(subs()).toHaveLength(1);
  });
});
