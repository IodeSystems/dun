import { describe, expect, it } from "vitest";
import { applyUpdate, newSession } from "../session";
import type { ProjectNode } from "./api";
import { findNode, nodeMark, ownerOf, rows, sessionsByNode, slugPreview, splitDone, validSlug, type SessRef } from "./model";

const node = (path: string, extra: Partial<ProjectNode> = {}): ProjectNode => ({ path, name: path.split("/").pop()!, title: path.split("/").pop()!, status: "active", created: "2026-12-11T10:00:00Z", ...extra });

const tree: ProjectNode[] = [
  node("/h/work", {
    root: true,
    children: [
      node("/h/work/login", { sessions: [{ agent: "dun", sessionId: "s1", state: "asking" }], children: [node("/h/work/login/deep")] }),
      node("/h/work/old", { status: "done", done: "2026-12-10T00:00:00Z" }),
      node("/h/work/older", { status: "done", done: "2026-12-09T00:00:00Z" }),
      node("/h/work/goals/x", { rel: "goals/x" }),
    ],
  }),
];

const ref = (sessionId: string, cwd: string, state: SessRef["state"], extra: Partial<SessRef> = {}): SessRef => ({ host: "box", agent: "dun", sessionId, cwd, title: sessionId, state, ...extra });

describe("projects model", () => {
  it("finds nodes and owners by path prefix", () => {
    expect(findNode(tree, "/h/work/login/deep")?.name).toBe("deep");
    expect(ownerOf(tree, "/h/work/login/deep/src")?.path).toBe("/h/work/login/deep");
    expect(ownerOf(tree, "/h/work/loginx")?.path).toBe("/h/work"); // a prefix of the name is not the folder
    expect(ownerOf(tree, "/h/elsewhere")).toBeUndefined();
  });

  it("groups sessions under the deepest node, its own first, each once", () => {
    const refs = [
      ref("s1", "/h/work/login", "idle", { key: "box/dun/s1" }), // the desk holds it: its state wins
      ref("s2", "/h/work/login/deep/pkg", "working"),
      ref("s3", "/h/work/goals/x", "idle"),
      ref("s4", "/h/work/README", "ended"),
      ref("s5", "/h/work/login", "idle", { host: "other" }), // another host's
    ];
    const by = sessionsByNode(tree, "box", refs);
    expect(by.get("/h/work/login")?.map((r) => [r.sessionId, r.state, !!r.key])).toEqual([["s1", "idle", true]]);
    expect(by.get("/h/work/login/deep")?.map((r) => r.sessionId)).toEqual(["s2"]);
    expect(by.get("/h/work/goals/x")?.map((r) => r.sessionId)).toEqual(["s3"]);
    expect(by.get("/h/work")?.map((r) => r.sessionId)).toEqual(["s4"]);
    // Not held by the desk: the gateway's state ("asking" is waiting on you).
    expect(sessionsByNode(tree, "box", []).get("/h/work/login")?.[0].state).toBe("waiting");
  });

  it("marks a node by its status and its sessions", () => {
    const n = node("/p");
    expect(nodeMark(n).mark).toBe("active");
    expect(nodeMark(n, [ref("a", "/p", "idle")]).mark).toBe("idle");
    expect(nodeMark(n, [ref("a", "/p", "idle"), ref("b", "/p", "working")])).toMatchObject({ mark: "working", live: 1, total: 2 });
    expect(nodeMark(n, [ref("a", "/p", "waiting")]).mark).toBe("waiting");
    const fin = node("/p", { status: "finishing", teardown: { session: "dun:a", started: "", from: "/AGENTS.md" } });
    expect(nodeMark(fin, [ref("a", "/p", "working")]).mark).toBe("finishing");
    expect(nodeMark(fin, [ref("a", "/p", "waiting")])).toMatchObject({ mark: "waiting", word: "finishing: waiting on you" });
    expect(nodeMark({ ...fin, teardown: { ...fin.teardown!, stalled: true } }).mark).toBe("stalled");
    expect(nodeMark(node("/p", { status: "done" }), [ref("a", "/p", "working")]).mark).toBe("done");
  });

  it("collapses the done ones under Done (n), newest first", () => {
    const [open, done] = splitDone(tree[0].children);
    expect(open.map((n) => n.name)).toEqual(["login", "x"]);
    expect(done.map((n) => n.name)).toEqual(["old", "older"]);
    const r = rows(tree, new Set(), new Set());
    expect(r.map((x) => (x.kind === "node" ? x.n.name : `Done (${x.count})`))).toEqual(["work", "login", "deep", "x", "Done (2)"]);
    const opened = rows(tree, new Set(["/h/work"]), new Set(["/h/work/login"]));
    expect(opened.map((x) => (x.kind === "node" ? `${x.depth}:${x.n.name}` : "done"))).toEqual(["0:work", "1:login", "1:x", "done", "1:old", "1:older"]);
  });

  it("previews the gateway's slug", () => {
    expect(slugPreview("Fix the login redirect for SSO users. It loops.")).toBe("fix-login-redirect-sso-users");
    expect(slugPreview("Please add a dark mode")).toBe("add-dark-mode");
    expect(slugPreview("Don't break prod")).toBe("dont-break-prod");
    expect(slugPreview("日本語")).toBe("goal");
    expect(validSlug("a-b.c_d")).toBe(true);
    expect(validSlug("a--b")).toBe(false);
    expect(validSlug("Ab")).toBe(false);
  });
});

describe("a project's instructions in a session", () => {
  it("is its own collapsed item, and the prompt after it a message of its own", () => {
    let s = newSession("s1", "dun", "/p");
    s = applyUpdate(s, {
      sessionUpdate: "user_message_chunk",
      content: { type: "text", text: "[Startup instructions from the project work (/p/AGENTS.md), …]\n\nMake a worktree.", _meta: { "dunacp/instructions": { kind: "startup", from: "work", file: "/p/AGENTS.md" } } },
    });
    s = applyUpdate(s, { sessionUpdate: "user_message_chunk", content: { type: "text", text: "Fix the login" } });
    expect(s.items).toEqual([
      { kind: "user", text: "Make a worktree.", instr: { kind: "startup", from: "work", file: "/p/AGENTS.md" } },
      { kind: "user", text: "Fix the login" },
    ]);
  });
});
